package speech

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testWAV returns a well-formed n-byte WAV file whose payload is filled with b.
func testWAV(n int, b byte) []byte {
	out := bytes.Repeat([]byte{b}, n)
	copy(out, "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(n-8))
	copy(out[8:], "WAVE")
	return out
}

func newTestCache(t *testing.T, dir string, maxBytes int64) *Cache {
	t.Helper()
	c := NewCache(dir, maxBytes, 5*time.Second)
	t.Cleanup(c.Close)
	return c
}

// counter is a synth that returns wav and counts its calls.
type counter struct {
	n   atomic.Int32
	wav []byte
}

func (s *counter) synth(context.Context) ([]byte, error) {
	s.n.Add(1)
	return s.wav, nil
}

// waitFor polls cond until it holds or a second passed.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func waiters(c *Cache, key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cl, ok := c.inflight[key]; ok {
		return cl.waiters
	}
	return 0
}

func inflightCall(t *testing.T, c *Cache, key string) *call {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	cl, ok := c.inflight[key]
	if !ok || cl == nil {
		t.Fatalf("no call in flight for %s", key)
	}
	return cl
}

func clipPath(dir, key string) string { return filepath.Join(dir, key+".wav") }

func clipFiles(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "*.wav"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestKey(t *testing.T) {
	if Key("a", "b") == Key("ab", "") {
		t.Fatal(`Key("a","b") == Key("ab","")`)
	}
	k := Key("a")
	if len(k) != 64 || strings.Trim(k, "0123456789abcdef") != "" {
		t.Fatalf("Key = %q, want 64 lowercase hex chars", k)
	}
	if want := "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb"; k != want {
		t.Fatalf(`Key("a") = %s, want sha256("a") %s`, k, want)
	}
}

func TestCacheHitSkipsSynth(t *testing.T) {
	dir := t.TempDir()
	key := Key("hit")
	s := &counter{wav: testWAV(100, 1)}

	c := NewCache(dir, 1<<20, 5*time.Second)
	for range 2 {
		got, err := c.Get(context.Background(), key, s.synth)
		if err != nil || !bytes.Equal(got, s.wav) {
			t.Fatalf("Get = %d bytes, %v", len(got), err)
		}
	}
	c.Close()
	if n := s.n.Load(); n != 1 {
		t.Fatalf("synth calls = %d, want 1", n)
	}

	fresh := &counter{wav: testWAV(100, 2)}
	got, err := newTestCache(t, dir, 1<<20).Get(context.Background(), key, fresh.synth)
	if err != nil || !bytes.Equal(got, s.wav) {
		t.Fatalf("Get from a new cache = %d bytes, %v; want the stored clip", len(got), err)
	}
	if n := fresh.n.Load(); n != 0 {
		t.Fatalf("synth calls after restart = %d, want 0", n)
	}
}

func TestCacheSharesInFlight(t *testing.T) {
	c := newTestCache(t, t.TempDir(), 1<<20)
	key := Key("shared")
	want := testWAV(100, 3)
	release := make(chan struct{})
	var calls atomic.Int32
	synth := func(ctx context.Context) ([]byte, error) {
		calls.Add(1)
		select {
		case <-release:
			return want, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	const n = 8
	results := make([][]byte, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { results[i], errs[i] = c.Get(context.Background(), key, synth) })
	}
	waitFor(t, "all waiters to join", func() bool { return waiters(c, key) == n })
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("synth calls = %d, want 1", got)
	}
	for i := range n {
		if errs[i] != nil || !bytes.Equal(results[i], want) {
			t.Fatalf("waiter %d: %d bytes, %v", i, len(results[i]), errs[i])
		}
	}
}

// TestGetTimedCreatorAndJoiner pins the accounting of the two GetTimed
// outcomes: the request that ran the synthesis reports its own store and
// eviction, the one that joined it reports Shared and neither.
func TestGetTimedCreatorAndJoiner(t *testing.T) {
	c := newTestCache(t, t.TempDir(), 1<<20)
	key := Key("timed-shared")
	want := testWAV(100, 6)
	both := make(chan struct{})
	var calls atomic.Int32
	synth := func(ctx context.Context) ([]byte, error) {
		calls.Add(1)
		select {
		case <-both:
			return want, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	var (
		wavs  [2][]byte
		stats [2]CacheStats
		errs  [2]error
	)
	var wg sync.WaitGroup
	wg.Go(func() { wavs[0], stats[0], errs[0] = c.GetTimed(context.Background(), key, synth) })
	waitFor(t, "the creator to run the synthesis", func() bool { return calls.Load() == 1 })
	wg.Go(func() { wavs[1], stats[1], errs[1] = c.GetTimed(context.Background(), key, synth) })
	// The synthesis is still blocked, so the second call must join the first.
	waitFor(t, "the joiner to arrive", func() bool { return waiters(c, key) == 2 })
	close(both)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("synth calls = %d, want 1", got)
	}
	for i := range 2 {
		if errs[i] != nil || !bytes.Equal(wavs[i], want) {
			t.Fatalf("caller %d: %d bytes, %v; want the synthesised clip", i, len(wavs[i]), errs[i])
		}
	}

	creator, joiner := stats[0], stats[1]
	if creator.Hit || creator.Shared {
		t.Errorf("creator: Hit %v, Shared %v; want both false", creator.Hit, creator.Shared)
	}
	if creator.Wait <= 0 {
		t.Errorf("creator: Wait = %v, want > 0", creator.Wait)
	}
	// The creator's synthesis wrote the clip to the t.TempDir cache and scanned
	// it for eviction, so both stages took measurable time.
	if creator.Store <= 0 {
		t.Errorf("creator: Store = %v, want > 0 (its synthesis wrote the clip)", creator.Store)
	}
	if creator.Evict <= 0 {
		t.Errorf("creator: Evict = %v, want > 0 (its synthesis evicted after the write)", creator.Evict)
	}
	if !joiner.Shared {
		t.Error("joiner: Shared = false, want true")
	}
	if joiner.Hit {
		t.Error("joiner: Hit = true, want false (the clip was not on disk when it arrived)")
	}
	if joiner.Store != 0 || joiner.Evict != 0 {
		t.Errorf("joiner: Store = %v, Evict = %v; want 0 and 0 (the creator stored)", joiner.Store, joiner.Evict)
	}
	if joiner.Wait <= 0 {
		t.Errorf("joiner: Wait = %v, want > 0", joiner.Wait)
	}

	hitWAV, hit, err := c.GetTimed(context.Background(), key, synth)
	if err != nil || !bytes.Equal(hitWAV, want) {
		t.Fatalf("third GetTimed = %d bytes, %v", len(hitWAV), err)
	}
	if !hit.Hit || hit.Shared {
		t.Errorf("third call: Hit %v, Shared %v; want true and false", hit.Hit, hit.Shared)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("synth calls after the third request = %d, want 1", got)
	}
}

func TestCacheLimitsConcurrency(t *testing.T) {
	c := newTestCache(t, t.TempDir(), 1<<20)
	var running, high, started atomic.Int32
	release := make(chan struct{}, 3)
	synth := func(ctx context.Context) ([]byte, error) {
		started.Add(1)
		now := running.Add(1)
		defer running.Add(-1)
		for {
			h := high.Load()
			if now <= h || high.CompareAndSwap(h, now) {
				break
			}
		}
		select {
		case <-release:
			return testWAV(100, 4), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range 3 {
		wg.Go(func() {
			_, errs[i] = c.Get(context.Background(), Key("limit", string(rune('a'+i))), synth)
		})
	}
	waitFor(t, "two syntheses to run", func() bool { return running.Load() == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := started.Load(); n != 2 {
		t.Fatalf("syntheses started with two slots held = %d, want 2", n)
	}
	release <- struct{}{}
	waitFor(t, "the third synthesis to start", func() bool { return started.Load() == 3 })
	release <- struct{}{}
	release <- struct{}{}
	wg.Wait()

	if h := high.Load(); h != 2 {
		t.Fatalf("concurrent syntheses high-water mark = %d, want 2", h)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Get %d: %v", i, err)
		}
	}
}

func TestCacheWaiterCancel(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir, 1<<20)
	key := Key("cancel")
	want := testWAV(100, 5)
	release := make(chan struct{})
	synthCtxErr := make(chan error, 1)
	synth := func(ctx context.Context) ([]byte, error) {
		select {
		case <-release:
			synthCtxErr <- ctx.Err()
			return want, nil
		case <-ctx.Done():
			synthCtxErr <- ctx.Err()
			return nil, ctx.Err()
		}
	}

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	errA := make(chan error, 1)
	go func() {
		_, err := c.Get(ctxA, key, synth)
		errA <- err
	}()
	type result struct {
		wav []byte
		err error
	}
	resB := make(chan result, 1)
	go func() {
		wav, err := c.Get(context.Background(), key, synth)
		resB <- result{wav, err}
	}()
	waitFor(t, "both waiters to join", func() bool { return waiters(c, key) == 2 })

	cancelA()
	select {
	case err := <-errA:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter A err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter A did not return after its context was cancelled")
	}

	close(release)
	if err := <-synthCtxErr; err != nil {
		t.Fatalf("synth context was cancelled with waiter A: %v", err)
	}
	b := <-resB
	if b.err != nil || !bytes.Equal(b.wav, want) {
		t.Fatalf("waiter B = %d bytes, %v", len(b.wav), b.err)
	}
	waitFor(t, "the clip to be stored", func() bool { return len(clipFiles(t, dir)) == 1 })
}

func TestCacheSynthErrorNotCached(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir, 1<<20)
	key := Key("fail")
	boom := errors.New("boom")
	release := make(chan struct{})
	var calls atomic.Int32
	synth := func(context.Context) ([]byte, error) {
		calls.Add(1)
		<-release
		return nil, boom
	}

	const n = 3
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { _, errs[i] = c.Get(context.Background(), key, synth) })
	}
	waitFor(t, "all waiters to join", func() bool { return waiters(c, key) == n })
	close(release)
	wg.Wait()

	for i, err := range errs {
		if !errors.Is(err, boom) {
			t.Fatalf("waiter %d err = %v, want boom", i, err)
		}
	}
	if files := clipFiles(t, dir); len(files) != 0 {
		t.Fatalf("a failed synthesis left files: %v", files)
	}
	if _, err := c.Get(context.Background(), key, synth); !errors.Is(err, boom) {
		t.Fatalf("second Get err = %v, want boom", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("synth calls = %d, want 2 (a failure is not cached)", got)
	}
}

func TestCacheEvictsOldest(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir, 3000)
	keys := []string{Key("k1"), Key("k2"), Key("k3"), Key("k4"), Key("k5")}
	s := &counter{wav: testWAV(1000, 6)}
	get := func(key string) {
		t.Helper()
		if _, err := c.Get(context.Background(), key, s.synth); err != nil {
			t.Fatalf("Get: %v", err)
		}
	}
	age := func(key string, d time.Duration) {
		t.Helper()
		at := time.Now().Add(-d)
		if err := os.Chtimes(clipPath(dir, key), at, at); err != nil {
			t.Fatal(err)
		}
	}
	exists := func(key string) bool {
		_, err := os.Stat(clipPath(dir, key))
		return err == nil
	}
	total := func() int64 {
		var n int64
		for _, f := range clipFiles(t, dir) {
			fi, err := os.Stat(f)
			if err != nil {
				t.Fatal(err)
			}
			n += fi.Size()
		}
		return n
	}

	for _, k := range keys[:3] {
		get(k)
	}
	age(keys[0], 4*time.Hour)
	age(keys[1], 3*time.Hour)
	age(keys[2], 2*time.Hour)
	get(keys[3])
	if exists(keys[0]) {
		t.Fatal("oldest clip survived eviction")
	}
	if n := total(); n > 3000 {
		t.Fatalf("cache holds %d bytes, bound 3000", n)
	}

	age(keys[1], 3*time.Hour)
	age(keys[2], 2*time.Hour)
	age(keys[3], time.Hour)
	before := s.n.Load()
	get(keys[1])
	if s.n.Load() != before {
		t.Fatal("a hit called synth")
	}
	get(keys[4])
	if !exists(keys[1]) {
		t.Fatal("a clip whose hit refreshed it was evicted")
	}
	if exists(keys[2]) {
		t.Fatal("the least recently used clip survived eviction")
	}
	if n := total(); n > 3000 {
		t.Fatalf("cache holds %d bytes, bound 3000", n)
	}
}

func TestCacheOversizedClipNotStored(t *testing.T) {
	dir := t.TempDir()
	c := newTestCache(t, dir, 500)
	s := &counter{wav: testWAV(1000, 7)}
	got, err := c.Get(context.Background(), Key("big"), s.synth)
	if err != nil || !bytes.Equal(got, s.wav) {
		t.Fatalf("Get = %d bytes, %v", len(got), err)
	}
	if files := clipFiles(t, dir); len(files) != 0 {
		t.Fatalf("a clip larger than the bound was stored: %v", files)
	}
}

func TestCacheLeavesForeignFiles(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.wav")
	outsideWAV := testWAV(200, 8)
	if err := os.WriteFile(outside, outsideWAV, 0o600); err != nil {
		t.Fatal(err)
	}
	linkKey := Key("link")
	if err := os.Symlink(outside, clipPath(dir, linkKey)); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	foreign := map[string][]byte{
		"notes.txt":   bytes.Repeat([]byte("n"), 10000),
		"backup.tmp":  []byte("mine"),
		"short.wav":   testWAV(100, 9),
		"UPPER.wav":   testWAV(100, 9),
		"subdir.tmp/": nil,
	}
	for name, data := range foreign {
		p := filepath.Join(dir, name)
		if data == nil {
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	staleTmp := filepath.Join(dir, Key("stale")+"-ABC.tmp")
	if err := os.WriteFile(staleTmp, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(staleTmp, old, old); err != nil {
		t.Fatal(err)
	}

	c := newTestCache(t, dir, 3000)
	if _, err := os.Stat(staleTmp); !os.IsNotExist(err) {
		t.Fatalf("stale temp file survived the startup scan: %v", err)
	}

	s := &counter{wav: testWAV(1000, 10)}
	for _, k := range []string{Key("f1"), Key("f2"), Key("f3"), Key("f4")} {
		if _, err := c.Get(context.Background(), k, s.synth); err != nil {
			t.Fatalf("Get: %v", err)
		}
	}
	stored := 0
	for _, f := range clipFiles(t, dir) {
		fi, err := os.Lstat(f)
		if err == nil && fi.Mode().IsRegular() && len(filepath.Base(f)) == 64+len(".wav") {
			stored++
		}
	}
	if n := stored; n != 3 {
		t.Fatalf("stored clips = %d, want 3 (foreign files do not count toward the bound)", n)
	}

	got, err := c.Get(context.Background(), linkKey, s.synth)
	if err != nil || !bytes.Equal(got, s.wav) {
		t.Fatalf("Get through a planted symlink = %d bytes, %v; want a fresh synthesis", len(got), err)
	}

	for name, data := range foreign {
		p := filepath.Join(dir, name)
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("foreign %s removed: %v", name, err)
		}
		if data == nil {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(b, data) || fi.Size() != int64(len(data)) {
			t.Fatalf("foreign %s changed", name)
		}
	}
	b, err := os.ReadFile(outside)
	if err != nil || !bytes.Equal(b, outsideWAV) {
		t.Fatalf("the symlink target outside the cache changed: %v", err)
	}
}

func TestCacheCorruptIsMiss(t *testing.T) {
	cases := map[string][]byte{
		"empty":     {},
		"not riff":  bytes.Repeat([]byte("x"), 100),
		"truncated": testWAV(1000, 11)[:500],
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			key := Key("corrupt", name)
			if err := os.WriteFile(clipPath(dir, key), bad, 0o600); err != nil {
				t.Fatal(err)
			}
			c := newTestCache(t, dir, 1<<20)
			s := &counter{wav: testWAV(100, 12)}
			got, err := c.Get(context.Background(), key, s.synth)
			if err != nil || !bytes.Equal(got, s.wav) {
				t.Fatalf("Get = %d bytes, %v", len(got), err)
			}
			if n := s.n.Load(); n != 1 {
				t.Fatalf("synth calls = %d, want 1", n)
			}
			b, err := os.ReadFile(clipPath(dir, key))
			if err != nil || !bytes.Equal(b, s.wav) {
				t.Fatalf("the bad file was not replaced: %v", err)
			}
		})
	}
}

func TestCacheAbandonedBeforeStart(t *testing.T) {
	c := newTestCache(t, t.TempDir(), 1<<20)
	release := make(chan struct{})
	var running atomic.Int32
	blocking := func(ctx context.Context) ([]byte, error) {
		running.Add(1)
		select {
		case <-release:
			return testWAV(100, 13), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	var wg sync.WaitGroup
	for _, k := range []string{Key("slot1"), Key("slot2")} {
		wg.Go(func() { _, _ = c.Get(context.Background(), k, blocking) })
	}
	waitFor(t, "both slots to be taken", func() bool { return running.Load() == 2 })

	queued := Key("queued")
	var queuedCalls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := c.Get(ctx, queued, func(context.Context) ([]byte, error) {
			queuedCalls.Add(1)
			return testWAV(100, 14), nil
		})
		errc <- err
	}()
	waitFor(t, "the queued waiter to join", func() bool { return waiters(c, queued) == 1 })
	cl := inflightCall(t, c, queued)
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("queued waiter err = %v, want context.Canceled", err)
	}

	close(release)
	wg.Wait()
	select {
	case <-cl.done:
	case <-time.After(time.Second):
		t.Fatal("the abandoned call never finished")
	}
	if n := queuedCalls.Load(); n != 0 {
		t.Fatalf("abandoned synth called %d times", n)
	}
}

func TestCacheSynthTimeout(t *testing.T) {
	c := NewCache(t.TempDir(), 1<<20, 50*time.Millisecond)
	t.Cleanup(c.Close)
	start := time.Now()
	_, err := c.Get(context.Background(), Key("slow"), func(ctx context.Context) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Get took %v", d)
	}
}

func TestCacheClose(t *testing.T) {
	dir := t.TempDir()
	c := NewCache(dir, 1<<20, 5*time.Second)
	started := make(chan struct{})
	var returned atomic.Bool
	synth := func(ctx context.Context) ([]byte, error) {
		close(started)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
		returned.Store(true)
		// A synthesis that ignores cancellation and succeeds anyway must
		// still not be written once the cache is closed.
		return testWAV(100, 15), nil
	}
	go func() { _, _ = c.Get(context.Background(), Key("closing"), synth) }()
	<-started

	c.Close()
	if !returned.Load() {
		t.Fatal("Close returned before the in-flight synthesis did")
	}
	if files := clipFiles(t, dir); len(files) != 0 {
		t.Fatalf("a clip was written after Close: %v", files)
	}

	s := &counter{wav: testWAV(100, 16)}
	if _, err := c.Get(context.Background(), Key("after"), s.synth); err == nil {
		t.Fatal("Get after Close succeeded")
	}
	if n := s.n.Load(); n != 0 {
		t.Fatalf("synth called %d times after Close", n)
	}
	c.Close()
}

func TestCacheModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "speech-cache")
	c := newTestCache(t, dir, 1<<20)
	if err := c.DiskErr(); err != nil {
		t.Fatalf("DiskErr = %v", err)
	}
	key := Key("modes")
	s := &counter{wav: testWAV(100, 17)}
	if _, err := c.Get(context.Background(), key, s.synth); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o700 {
		t.Fatalf("dir mode = %o, want 700", perm)
	}
	fi, err = os.Stat(clipPath(dir, key))
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("file mode = %o, want 600", perm)
	}
}

func TestCacheNoDisk(t *testing.T) {
	file := filepath.Join(t.TempDir(), "regular")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		dir     string
		diskErr bool
	}{
		{"no dir", "", false},
		{"uncreatable dir", filepath.Join(file, "cache"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestCache(t, tc.dir, 1<<20)
			if got := c.DiskErr() != nil; got != tc.diskErr {
				t.Fatalf("DiskErr = %v, want non-nil %v", c.DiskErr(), tc.diskErr)
			}
			key := Key("nodisk")
			want := testWAV(100, 18)
			release := make(chan struct{})
			var calls atomic.Int32
			synth := func(ctx context.Context) ([]byte, error) {
				calls.Add(1)
				select {
				case <-release:
					return want, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			const n = 4
			errs := make([]error, n)
			results := make([][]byte, n)
			var wg sync.WaitGroup
			for i := range n {
				wg.Go(func() { results[i], errs[i] = c.Get(context.Background(), key, synth) })
			}
			waitFor(t, "all waiters to join", func() bool { return waiters(c, key) == n })
			close(release)
			wg.Wait()
			for i := range n {
				if errs[i] != nil || !bytes.Equal(results[i], want) {
					t.Fatalf("waiter %d: %d bytes, %v", i, len(results[i]), errs[i])
				}
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("synth calls = %d, want 1", got)
			}
			if _, err := c.Get(context.Background(), key, synth); err != nil {
				t.Fatal(err)
			}
			if got := calls.Load(); got != 2 {
				t.Fatalf("synth calls without a disk = %d, want 2", got)
			}
		})
	}
}
