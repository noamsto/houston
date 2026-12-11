package speech

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxSyntheses = 2
	clipExt      = ".wav"
	tmpExt       = ".tmp"
	staleTmpAge  = time.Hour
)

var (
	errCacheClosed = errors.New("speech cache closed")
	errBadKey      = errors.New("speech cache key is not a Key")
)

// Key names a clip by the fields that determine its audio: the hex SHA-256 of
// the fields joined by NUL, so field boundaries cannot collide.
func Key(fields ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(fields, "\x00")))
	return hex.EncodeToString(sum[:])
}

// Cache holds synthesised clips on disk, one file per key, bounded in total
// size. Concurrent requests for one key share a single synthesis, and at most
// two syntheses run at once.
type Cache struct {
	root     *os.Root // nil when the disk layer is off
	diskErr  error
	maxBytes int64
	timeout  time.Duration
	slots    chan struct{}
	base     context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	evictMu  sync.Mutex

	mu       sync.Mutex
	inflight map[string]*call
	closed   bool
}

// call is one synthesis shared by every waiter for its key. wav, err, synth,
// store and evict are written before done is closed. waiters and started are
// guarded by Cache.mu.
type call struct {
	done      chan struct{}
	abandoned chan struct{}
	wav       []byte
	err       error
	synth     time.Duration
	store     time.Duration
	evict     time.Duration
	waiters   int
	started   bool
}

// CacheStats reports one Get's outcome and where its time went.
type CacheStats struct {
	Hit, Shared  bool          // Hit: read from disk. Shared: waited on another request's synthesis.
	Wait, Synth  time.Duration // Wait: whole call. Synth: the upstream synthesis (zero on a hit or when Shared).
	Store, Evict time.Duration // disk write, then the eviction scan (disjoint; zero unless this call stored)
}

// NewCache returns a cache storing clips in dir, created 0700 when missing.
// It never fails: with dir empty, or a dir it cannot create or open, it keeps
// no files (DiskErr says why) and still shares in-flight syntheses and limits
// their number. timeout bounds one synthesis.
func NewCache(dir string, maxBytes int64, timeout time.Duration) *Cache {
	base, cancel := context.WithCancel(context.Background())
	c := &Cache{
		maxBytes: maxBytes,
		timeout:  timeout,
		slots:    make(chan struct{}, maxSyntheses),
		base:     base,
		cancel:   cancel,
		inflight: map[string]*call{},
	}
	if dir == "" {
		return c
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		c.diskErr = err
		return c
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		c.diskErr = err
		return c
	}
	c.root = root
	c.evict()
	return c
}

// DiskErr reports why the disk layer is off for a named directory, else nil.
func (c *Cache) DiskErr() error { return c.diskErr }

// Get returns the clip for key, from disk or from synth. synth runs under the
// cache's own context and timeout, not ctx: a caller leaving early stops only
// its own wait, so a clip another caller needs is still made and stored.
func (c *Cache) Get(ctx context.Context, key string, synth func(context.Context) ([]byte, error)) ([]byte, error) {
	wav, _, err := c.GetTimed(ctx, key, synth)
	return wav, err
}

// GetTimed is Get, reporting where the time went.
func (c *Cache) GetTimed(ctx context.Context, key string, synth func(context.Context) ([]byte, error)) ([]byte, CacheStats, error) {
	start := time.Now()
	wav, stats, err := c.get(ctx, key, synth)
	stats.Wait = time.Since(start)
	return wav, stats, err
}

func (c *Cache) get(ctx context.Context, key string, synth func(context.Context) ([]byte, error)) ([]byte, CacheStats, error) {
	var stats CacheStats
	if !isKey(key) {
		return nil, stats, errBadKey
	}
	if c.isClosed() {
		return nil, stats, errCacheClosed
	}
	if wav, ok := c.read(key); ok {
		stats.Hit = true
		return wav, stats, nil
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, stats, errCacheClosed
	}
	cl, joined := c.inflight[key]
	if !joined {
		cl = &call{done: make(chan struct{}), abandoned: make(chan struct{})}
		c.inflight[key] = cl
		c.wg.Add(1)
		go c.run(key, cl, synth)
	}
	cl.waiters++
	c.mu.Unlock()

	select {
	case <-cl.done:
		// cl.synth, cl.store and cl.evict were written before done was
		// closed, and only this frame ran the closure, so only this frame
		// reports them.
		if joined {
			stats.Shared = true
		} else {
			stats.Synth, stats.Store, stats.Evict = cl.synth, cl.store, cl.evict
		}
		return cl.wav, stats, cl.err
	case <-ctx.Done():
		c.mu.Lock()
		cl.waiters--
		if cl.waiters == 0 && !cl.started {
			close(cl.abandoned)
			if c.inflight[key] == cl {
				delete(c.inflight, key)
			}
		}
		c.mu.Unlock()
		return nil, stats, ctx.Err()
	}
}

// Close cancels in-flight syntheses and waits for them. Later Gets fail.
func (c *Cache) Close() {
	c.mu.Lock()
	already := c.closed
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
	if !already && c.root != nil {
		_ = c.root.Close()
	}
}

func (c *Cache) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// run waits for a slot, synthesises, stores the clip and releases the
// waiters. It never holds c.mu across the synthesis or disk I/O, so other
// keys are never blocked behind it.
func (c *Cache) run(key string, cl *call, synth func(context.Context) ([]byte, error)) {
	defer c.wg.Done()
	defer close(cl.done)
	defer c.forget(key, cl)

	select {
	case c.slots <- struct{}{}:
	case <-cl.abandoned:
		cl.err = context.Canceled
		return
	case <-c.base.Done():
		cl.err = errCacheClosed
		return
	}
	defer func() { <-c.slots }()

	c.mu.Lock()
	// Both the slot and abandonment may have been ready at once; a call whose
	// waiters all left before it started must not spend a synthesis.
	if cl.waiters == 0 || c.closed {
		c.mu.Unlock()
		cl.err = context.Canceled
		return
	}
	cl.started = true
	c.mu.Unlock()

	// Another call for this key may have stored it while this one queued.
	if wav, ok := c.read(key); ok {
		cl.wav = wav
		return
	}

	ctx, cancel := context.WithTimeout(c.base, c.timeout)
	synthStart := time.Now()
	cl.wav, cl.err = synth(ctx)
	cl.synth = time.Since(synthStart)
	cancel()
	if cl.err == nil && c.base.Err() == nil {
		cl.store, cl.evict = c.store(key, cl.wav)
	}
}

func (c *Cache) forget(key string, cl *call) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight[key] == cl {
		delete(c.inflight, key)
	}
}

// read returns the stored clip for key and refreshes its mtime. Anything
// other than a regular file holding a complete WAV is a miss.
func (c *Cache) read(key string) ([]byte, bool) {
	if c.root == nil {
		return nil, false
	}
	name := key + clipExt
	fi, err := c.root.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	wav, err := c.root.ReadFile(name)
	if err != nil || !completeWAV(wav) {
		return nil, false
	}
	now := time.Now()
	_ = c.root.Chtimes(name, now, now)
	return wav, true
}

// store writes the clip atomically (temp file, then rename) and evicts. A
// clip larger than the whole bound is served but not kept. It reports the
// write and the eviction scan separately: they do not overlap.
func (c *Cache) store(key string, wav []byte) (write, evict time.Duration) {
	if c.root == nil || int64(len(wav)) > c.maxBytes || !completeWAV(wav) {
		return 0, 0
	}
	tmp := key + "-" + rand.Text() + tmpExt
	start := time.Now()
	err := c.root.WriteFile(tmp, wav, 0o600)
	if err == nil {
		err = c.root.Rename(tmp, key+clipExt)
	}
	if err != nil {
		_ = c.root.Remove(tmp)
		return time.Since(start), 0
	}
	write = time.Since(start)
	evictStart := time.Now()
	c.evict()
	return write, time.Since(evictStart)
}

// evict removes the least recently used clips until the total is within the
// bound, and temp files a crashed write left behind. It touches only regular
// files named by this cache's own scheme.
func (c *Cache) evict() {
	if c.root == nil {
		return
	}
	c.evictMu.Lock()
	defer c.evictMu.Unlock()

	d, err := c.root.Open(".")
	if err != nil {
		return
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return
	}

	var (
		clips []fs.FileInfo
		total int64
	)
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		name := e.Name()
		switch {
		case isClipName(name):
			clips = append(clips, fi)
			total += fi.Size()
		case isTmpName(name) && time.Since(fi.ModTime()) > staleTmpAge:
			_ = c.root.Remove(name)
		}
	}

	slices.SortFunc(clips, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, fi := range clips {
		if total <= c.maxBytes {
			break
		}
		if c.root.Remove(fi.Name()) == nil {
			total -= fi.Size()
		}
	}
}

func isKey(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func isClipName(name string) bool {
	key, ok := strings.CutSuffix(name, clipExt)
	return ok && isKey(key)
}

func isTmpName(name string) bool {
	if !strings.HasSuffix(name, tmpExt) || len(name) <= sha256.Size*2 {
		return false
	}
	return isKey(name[:sha256.Size*2]) && name[sha256.Size*2] == '-'
}

// completeWAV reports a RIFF/WAVE file at least as long as its header says.
func completeWAV(b []byte) bool {
	if !isWAV(b) {
		return false
	}
	size := binary.LittleEndian.Uint32(b[4:8])
	// Streaming encoders write 0 or the maximum when the length was unknown
	// when the header went out.
	return size == 0 || size == math.MaxUint32 || int64(size)+8 <= int64(len(b))
}
