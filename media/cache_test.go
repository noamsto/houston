package media

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

// clockFunc returns a clock the caller can move: now is the instant it reads.
func clockFunc(now *time.Time) func() time.Time {
	return func() time.Time { return *now }
}

// entryByName finds one entry of a listing, failing when it is absent.
func entryByName(t *testing.T, entries []Entry, name string) Entry {
	t.Helper()
	for _, e := range entries {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("%q is not listed: %v", name, entryNames(entries))
	return Entry{}
}

// appendManifest appends one line to a manifest, the way aeye appends a capture.
func appendManifest(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatalf("append to %s: %v", path, err)
	}
}

func TestCache(t *testing.T) {
	t.Run("N resolves are N-1 hits", func(t *testing.T) {
		f := newMergeFixture(t)
		listed, err := List(f.o)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		diagram := entryByName(t, listed, "pipeline")
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		c := NewCache(5*time.Second, 32, clockFunc(&now))

		const n = 5
		for i := range n {
			path, _, ok := c.Resolve(f.o, diagram.ID, "light")
			if !ok || path != eval(t, f.light) {
				t.Fatalf("resolve %d = %q, %v; want %q", i, path, ok, f.light)
			}
		}
		if hits, misses := c.Stats(); hits != n-1 || misses != 1 {
			t.Fatalf("stats = %d hits, %d misses; want %d, 1", hits, misses, n-1)
		}
		// The gallery's own listing is served by the same parse, and every
		// variant of it resolves without touching the transcript again.
		entries, err := c.List(f.o)
		if err != nil {
			t.Fatalf("cached List: %v", err)
		}
		if len(entries) != 4 {
			t.Fatalf("cached List = %v, want 4 entries", entryNames(entries))
		}
		for _, variant := range []string{"dark", "dark.svg", "light.svg"} {
			if _, _, ok := c.Resolve(f.o, diagram.ID, variant); !ok {
				t.Fatalf("cached resolve of %q failed", variant)
			}
		}
		if hits, misses := c.Stats(); hits != n+3 || misses != 1 {
			t.Fatalf("stats = %d hits, %d misses; want %d, 1", hits, misses, n+3)
		}
	})

	t.Run("appended manifest line misses", func(t *testing.T) {
		f := newMergeFixture(t)
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		c := NewCache(5*time.Second, 32, clockFunc(&now))

		first, err := c.List(f.o)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(first) != 4 {
			t.Fatalf("List = %v, want 4 entries", entryNames(first))
		}
		if hits, misses := c.Stats(); hits != 0 || misses != 1 {
			t.Fatalf("stats = %d hits, %d misses; want 0, 1", hits, misses)
		}

		// The stat is part of the cache key, so an append is seen at once —
		// the TTL covers only an unchanged stat.
		added := writeFile(t, filepath.Join(f.root, "images", "appended.png"), "appended-png")
		appendManifest(t, f.manifest, imageRow(added, "aeye", "2026-12-10T10:00:06Z", 0))

		second, err := c.List(f.o)
		if err != nil {
			t.Fatalf("List after append: %v", err)
		}
		if len(second) != 5 {
			t.Fatalf("List after append = %v, want 5 entries", entryNames(second))
		}
		if got := second[len(second)-1].Name; got != "appended.png" {
			t.Fatalf("newest entry = %q, want appended.png", got)
		}
		if hits, misses := c.Stats(); hits != 0 || misses != 2 {
			t.Fatalf("stats = %d hits, %d misses; want 0, 2", hits, misses)
		}
		if _, _, ok := c.Resolve(f.o, second[len(second)-1].ID, "dark"); !ok {
			t.Fatalf("the appended entry does not resolve")
		}
		if hits, misses := c.Stats(); hits != 1 || misses != 2 {
			t.Fatalf("stats = %d hits, %d misses; want 1, 2", hits, misses)
		}
	})

	t.Run("expired clock misses", func(t *testing.T) {
		f := newMergeFixture(t)
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		c := NewCache(5*time.Second, 32, clockFunc(&now))

		if _, err := c.List(f.o); err != nil {
			t.Fatalf("List: %v", err)
		}
		if _, err := c.List(f.o); err != nil {
			t.Fatalf("List: %v", err)
		}
		if hits, misses := c.Stats(); hits != 1 || misses != 1 {
			t.Fatalf("stats = %d hits, %d misses; want 1, 1", hits, misses)
		}

		now = now.Add(4 * time.Second) // still inside the TTL
		if _, err := c.List(f.o); err != nil {
			t.Fatalf("List: %v", err)
		}
		if hits, misses := c.Stats(); hits != 2 || misses != 1 {
			t.Fatalf("inside the TTL: stats = %d hits, %d misses; want 2, 1", hits, misses)
		}

		now = now.Add(2 * time.Second) // 6s after the entry was built
		if _, err := c.List(f.o); err != nil {
			t.Fatalf("List: %v", err)
		}
		if hits, misses := c.Stats(); hits != 2 || misses != 2 {
			t.Fatalf("after the TTL: stats = %d hits, %d misses; want 2, 2", hits, misses)
		}
	})

	t.Run("different runs do not share", func(t *testing.T) {
		// Each worktree is its own run: its own images dir, its own manifest
		// naming one image.
		a := t.TempDir()
		b := t.TempDir()
		aShot := writeFile(t, filepath.Join(a, "a.png"), "a")
		bShot := writeFile(t, filepath.Join(b, "b.png"), "b")
		writeManifest(t, a, "pane", imageRow(aShot, "aeye", "2026-12-10T10:00:01Z", 0))
		writeManifest(t, b, "pane", imageRow(bShot, "aeye", "2026-12-10T10:00:02Z", 0))
		oa := Options{IDs: []string{"pane"}, ManifestDir: a, Worktree: a}
		ob := Options{IDs: []string{"pane"}, ManifestDir: b, Worktree: b}

		if cacheKey(oa) == cacheKey(ob) {
			t.Fatalf("two worktrees share a cache key")
		}
		sa, sb := oa, oa
		sa.Session, sb.Session = "sess-a", "sess-b"
		if cacheKey(sa) == cacheKey(sb) {
			t.Fatalf("two sessions share a cache key")
		}

		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		c := NewCache(5*time.Second, 32, clockFunc(&now))

		entries, err := c.List(oa)
		if err != nil {
			t.Fatalf("List a: %v", err)
		}
		if !slices.Equal(entryNames(entries), []string{"a.png"}) {
			t.Fatalf("run a = %v, want [a.png]", entryNames(entries))
		}
		entries, err = c.List(ob)
		if err != nil {
			t.Fatalf("List b: %v", err)
		}
		if !slices.Equal(entryNames(entries), []string{"b.png"}) {
			t.Fatalf("run b = %v, want [b.png]", entryNames(entries))
		}
		if hits, misses := c.Stats(); hits != 0 || misses != 2 {
			t.Fatalf("stats = %d hits, %d misses; want 0, 2", hits, misses)
		}
		entries, err = c.List(oa)
		if err != nil {
			t.Fatalf("List a again: %v", err)
		}
		if !slices.Equal(entryNames(entries), []string{"a.png"}) {
			t.Fatalf("run a again = %v, want [a.png]", entryNames(entries))
		}
		if hits, misses := c.Stats(); hits != 1 || misses != 2 {
			t.Fatalf("stats = %d hits, %d misses; want 1, 2", hits, misses)
		}

		if _, err := c.List(sa); err != nil {
			t.Fatalf("List session a: %v", err)
		}
		if _, err := c.List(sb); err != nil {
			t.Fatalf("List session b: %v", err)
		}
		if hits, misses := c.Stats(); hits != 1 || misses != 4 {
			t.Fatalf("two sessions: stats = %d hits, %d misses; want 1, 4", hits, misses)
		}
		if _, err := c.List(sa); err != nil {
			t.Fatalf("List session a again: %v", err)
		}
		if hits, _ := c.Stats(); hits != 2 {
			t.Fatalf("a repeated session was not a hit: hits = %d", hits)
		}
	})

	t.Run("the 33rd run evicts", func(t *testing.T) {
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		c := NewCache(time.Minute, 32, clockFunc(&now))

		run := func(i int) Options { return Options{Session: fmt.Sprintf("sess-%d", i)} }
		for i := range 32 {
			if _, err := c.List(run(i)); err != nil {
				t.Fatalf("List %d: %v", i, err)
			}
		}
		if hits, misses := c.Stats(); hits != 0 || misses != 32 {
			t.Fatalf("stats = %d hits, %d misses; want 0, 32", hits, misses)
		}
		if _, err := c.List(run(0)); err != nil {
			t.Fatalf("List 0: %v", err)
		}
		if hits, misses := c.Stats(); hits != 1 || misses != 32 {
			t.Fatalf("repeated run: stats = %d hits, %d misses; want 1, 32", hits, misses)
		}

		// The 33rd insert evicts the least recently used, which is run 1 (run 0
		// was just touched), and leaves run 0 cached.
		if _, err := c.List(run(32)); err != nil {
			t.Fatalf("List 32: %v", err)
		}
		if _, err := c.List(run(1)); err != nil {
			t.Fatalf("List 1: %v", err)
		}
		if hits, misses := c.Stats(); hits != 1 || misses != 34 {
			t.Fatalf("after eviction: stats = %d hits, %d misses; want 1, 34", hits, misses)
		}
		if _, err := c.List(run(0)); err != nil {
			t.Fatalf("List 0: %v", err)
		}
		if hits, misses := c.Stats(); hits != 2 || misses != 34 {
			t.Fatalf("survivor: stats = %d hits, %d misses; want 2, 34", hits, misses)
		}
	})

	t.Run("concurrent misses publish once", func(t *testing.T) {
		f := newMergeFixture(t)
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		c := NewCache(time.Minute, 32, clockFunc(&now))
		key := cacheKey(f.o)

		// Every caller starts together, so most of them reach the publish lock
		// with the key still absent: this is the branch where a loser builds its
		// own listing, finds the winner's published key and returns without
		// inserting a second entry.
		const n = 8
		got := make([][]row, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(n)
		for i := range n {
			go func() {
				defer wg.Done()
				<-start
				got[i] = c.rows(f.o)
			}()
		}
		close(start)
		wg.Wait()

		// Whichever parse won the publish, every caller was served the same
		// listing.
		for i, rows := range got {
			if len(rows) != len(got[0]) {
				t.Fatalf("caller %d got %d rows, caller 0 got %d", i, len(rows), len(got[0]))
			}
		}

		c.mu.Lock()
		_, cached := c.runs[key]
		appended, used := 0, slices.Clone(c.used)
		for _, k := range used {
			if k == key {
				appended++
			}
		}
		hits, misses := c.hits, c.misses
		c.mu.Unlock()

		// Exactly one entry, and exactly one LRU slot for it: a duplicate
		// insert would append a second key that a later eviction could strand.
		if !cached || appended != 1 || len(used) != 1 {
			t.Fatalf("key cached = %v, %d entries in runs, used = %v; want one entry", cached, appended, used)
		}

		// Each call counts exactly one outcome while holding the first lock, and
		// a loser that finds the key already published still counts a miss (it
		// did build): so hits+misses == n however the racers interleaved.
		if hits+misses != n {
			t.Fatalf("stats = %d hits, %d misses; want hits+misses == %d", hits, misses, n)
		}
		// Two misses prove the duplicate-publish branch ran: each of those two
		// calls saw the key absent at the first lock, so of the two that reach
		// the publish lock, whichever loses finds the key the winner inserted and
		// returns without a second insert (which is why runs and used hold one
		// entry each above).
		if misses < 2 {
			t.Fatalf("stats = %d hits, %d misses; want at least two misses so the duplicate-publish branch is exercised", hits, misses)
		}

		// The single published entry is the one served afterwards.
		if rows := c.rows(f.o); len(rows) != len(got[0]) {
			t.Fatalf("rows after the race = %d, want %d", len(rows), len(got[0]))
		}
		if after, _ := c.Stats(); after != hits+1 {
			t.Fatalf("hits after the race = %d, want %d (a hit on the published entry)", after, hits+1)
		}
	})

	t.Run("resolve re-checks the file", func(t *testing.T) {
		f := newMergeFixture(t)
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		c := NewCache(time.Minute, 32, clockFunc(&now))

		diagram := entryByName(t, mustList(t, c, f.o), "pipeline")
		if _, _, ok := c.Resolve(f.o, diagram.ID, "light"); !ok {
			t.Fatalf("the light variant does not resolve before the swap")
		}

		// The listing inputs (manifest, transcript) are unchanged, so this is a
		// cache hit; the file itself is judged again at the point of use.
		outside := writeFile(t, filepath.Join(t.TempDir(), "outside.png"), "outside")
		if err := os.Remove(f.light); err != nil {
			t.Fatalf("remove light: %v", err)
		}
		if err := os.Symlink(outside, f.light); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if got, _, ok := c.Resolve(f.o, diagram.ID, "light"); ok {
			t.Fatalf("a light variant that now symlinks outside the roots resolved to %q", got)
		}
		if _, _, ok := c.Resolve(f.o, diagram.ID, "dark"); !ok {
			t.Fatalf("the dark variant stopped resolving")
		}
		// And the uncached listing rebuilds without the light variant at all.
		entries, err := List(f.o)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		rebuilt := entryByName(t, entries, "pipeline")
		if slices.Contains(rebuilt.Variants, "light") {
			t.Fatalf("a light variant symlinking outside the roots is still listed: %v", rebuilt.Variants)
		}
	})

	t.Run("nil cache passes through", func(t *testing.T) {
		f := newMergeFixture(t)
		var c *Cache // the server degrades to no caching when it holds none

		want, err := List(f.o)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		got, err := c.List(f.o)
		if err != nil {
			t.Fatalf("nil cache List: %v", err)
		}
		if !slices.EqualFunc(got, want, func(a, b Entry) bool { return a.ID == b.ID && a.TS == b.TS }) {
			t.Fatalf("nil cache listed %v, want %v", entryNames(got), entryNames(want))
		}

		diagram := entryByName(t, want, "pipeline")
		path, _, ok := c.Resolve(f.o, diagram.ID, "light")
		if !ok || path != eval(t, f.light) {
			t.Fatalf("nil cache resolve = %q, %v; want %q", path, ok, f.light)
		}
		if got, _, ok := c.Resolve(f.o, diagram.ID, "medium"); ok {
			t.Fatalf("nil cache resolved an unlisted variant to %q", got)
		}
		if hits, misses := c.Stats(); hits != 0 || misses != 0 {
			t.Fatalf("nil cache stats = %d hits, %d misses; want 0, 0", hits, misses)
		}
	})
}

// mustList lists one run through l, failing on a refusal, and returns the
// entries — the cache's List has the same shape as the package's.
func mustList(t *testing.T, l interface {
	List(Options) ([]Entry, error)
}, o Options) []Entry {
	t.Helper()
	entries, err := l.List(o)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return entries
}
