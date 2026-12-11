package media

// The listing cache the serving step sits on. A gallery of N thumbnails would
// otherwise parse the whole transcript N times: the listing is fetched once and
// then every variant request resolves out of the same rows.
//
// The key cannot be the Options value — it holds two slices, so it is not a
// comparable Go value — so it is a derived signature string of everything the
// listing reads: the ids, session, worktree, manifest dir, transcript, engine,
// limit and roots, plus the manifest candidates' and the transcript's
// (path, size, mtime). That last part is what makes the cache correct rather
// than merely fast: an appended manifest line changes the stat, so the next
// request is a miss and the new image shows up, while the TTL only ever covers
// an unchanged stat — where nothing changed anyway.
//
// A nil *Cache is a working pass-through: the server holds a *Cache and degrades
// to no caching when it has none, so every method tolerates a nil receiver.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// defaultMaxRuns is how many runs a cache keeps when NewCache is given a
// maxRuns below 1.
const defaultMaxRuns = 32

// Cache is a small LRU of built listings, keyed by the signature of the inputs
// they were built from.
type Cache struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxRuns int
	now     func() time.Time
	runs    map[string]*cacheRun
	used    []string // keys, least recently used first
	hits    int
	misses  int
}

// cacheRun is one cached listing and the instant it stops being fresh.
type cacheRun struct {
	rows    []row
	expires time.Time
}

// NewCache returns a listing cache. ttl is how long an entry stays fresh after
// it was built; ttl <= 0 means entries never expire (a changed input still
// misses, because the signature carries the stat, so a TTL is only a bound on
// an input change that no longer exists). maxRuns is the number of runs kept —
// the least recently used is evicted past it — and maxRuns < 1 means
// defaultMaxRuns. now is the clock, nil meaning time.Now; tests pass a clock
// they can move.
func NewCache(ttl time.Duration, maxRuns int, now func() time.Time) *Cache {
	if now == nil {
		now = time.Now
	}
	if maxRuns < 1 {
		maxRuns = defaultMaxRuns
	}
	return &Cache{
		ttl:     ttl,
		maxRuns: maxRuns,
		now:     now,
		runs:    make(map[string]*cacheRun, maxRuns),
	}
}

// List is List(o), served from the cache when o's signature is fresh.
func (c *Cache) List(o Options) ([]Entry, error) {
	return entriesOf(c.rows(o)), nil
}

// Resolve is Resolve(o, id, variant), served from the cached rows. info is the
// file the point-of-use judgement admitted; see Resolve.
func (c *Cache) Resolve(o Options, id, variant string) (path string, info os.FileInfo, ok bool) {
	if id == "" {
		return "", nil, false
	}
	return resolveRows(c.rows(o), roots(o), id, variant)
}

// Stats reports how many listings the cache served and how many it had to
// build, so a test can prove one parse serves N requests.
func (c *Cache) Stats() (hits, misses int) {
	if c == nil {
		return 0, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.misses
}

// rows returns o's merged rows: the cached ones on a fresh hit, freshly built
// ones on a miss, an expiry, or a nil cache.
//
// Building the rows — reading and parsing the transcript — happens outside the
// cache mutex: holding it there would make one busy run's fetch block every
// other run's request. The lock is taken twice, to look up and to publish; a
// race that builds the same listing twice costs one parse and is harmless,
// because both results are the same.
func (c *Cache) rows(o Options) []row {
	if c == nil {
		return rowsFor(o)
	}
	key := cacheKey(o)
	c.mu.Lock()
	if run, ok := c.runs[key]; ok {
		if c.ttl > 0 && !c.now().Before(run.expires) {
			delete(c.runs, key)
			c.dropUsed(key)
		} else {
			c.hits++
			c.touchLocked(key)
			c.mu.Unlock()
			return run.rows
		}
	}
	c.misses++
	c.mu.Unlock()

	rows := rowsFor(o)

	c.mu.Lock()
	defer c.mu.Unlock()
	// A concurrent request may have published this key while we parsed. Either
	// listing is o's, so keep the published one and skip a second insert.
	if _, ok := c.runs[key]; ok {
		return rows
	}
	c.runs[key] = &cacheRun{rows: rows, expires: c.now().Add(c.ttl)}
	c.used = append(c.used, key)
	if len(c.used) > c.maxRuns {
		evict := c.used[0]
		c.used = c.used[1:]
		delete(c.runs, evict)
	}
	return rows
}

// touchLocked moves key to the most-recently-used end of the LRU order.
func (c *Cache) touchLocked(key string) {
	c.dropUsed(key)
	c.used = append(c.used, key)
}

// dropUsed removes key from the LRU order.
func (c *Cache) dropUsed(key string) {
	for i, k := range c.used {
		if k == key {
			c.used = append(c.used[:i], c.used[i+1:]...)
			return
		}
	}
}

// cacheKey is the signature of the inputs List reads: every Options field that
// selects a source or a root, plus the manifest candidates' and the transcript's
// (path, size, mtime). Every string is length-prefixed, so no two different
// input sets can spell the same key.
//
// Every candidate manifest's stat is included, not only the one the owner check
// accepts: the candidates are a handful of small files, and a stat that does not
// affect the listing can only cost one extra parse, never a stale listing.
func cacheKey(o Options) string {
	var b strings.Builder
	b.Grow(512)
	put := func(s string) {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	}
	put(strconv.Itoa(len(o.IDs)))
	for _, id := range o.IDs {
		put(id)
	}
	put(o.Session)
	put(o.Worktree)
	put(o.ManifestDir)
	put(o.Transcript)
	put(o.Engine)
	put(strconv.Itoa(o.Limit))

	rs := roots(o)
	put(strconv.Itoa(len(rs)))
	for _, r := range rs {
		put(r.Path)
		put(r.BasePrefix)
	}

	if o.ManifestDir != "" {
		for _, key := range o.IDs {
			if key == "" {
				continue
			}
			p := filepath.Join(o.ManifestDir, key+".jsonl")
			put(p)
			put(statSig(p))
		}
	}
	put(statSig(o.Transcript))
	return b.String()
}

// statSig is one file's (size, mtime) as it appears in the signature: "missing"
// when the file cannot be stat'ed, so a file that appears later changes the key.
func statSig(path string) string {
	if path == "" {
		return "none"
	}
	info, err := os.Stat(path)
	if err != nil {
		return "missing"
	}
	return strconv.FormatInt(info.Size(), 10) + ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}
