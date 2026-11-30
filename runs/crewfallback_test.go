package runs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noamsto/houston/crewview"
	"github.com/noamsto/houston/tmux"
)

func readHeader(dir string) (taskHeader, bool) {
	return readTaskHeader(dir, map[string]cachedHeader{})
}

func TestOpenRegular(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "reg")
	other := filepath.Join(dir, "other")
	for _, p := range []string{reg, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	regFI, _ := os.Lstat(reg)
	otherFI, _ := os.Lstat(other)

	t.Run("happy path", func(t *testing.T) {
		f, ok := openRegular(reg, regFI)
		if !ok || f == nil {
			t.Fatal("same regular file refused")
		}
		f.Close()
	})
	t.Run("different file refused", func(t *testing.T) {
		if f, ok := openRegular(reg, otherFI); ok {
			f.Close()
			t.Fatal("a file other than want was returned")
		}
	})
	t.Run("symlink refused", func(t *testing.T) {
		link := filepath.Join(dir, "link")
		if err := os.Symlink(reg, link); err != nil {
			t.Fatal(err)
		}
		if f, ok := openRegular(link, regFI); ok {
			f.Close()
			t.Fatal("symlink was followed")
		}
	})
	t.Run("fifo refused without blocking", func(t *testing.T) {
		fifo := filepath.Join(dir, "fifo")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		fifoFI, err := os.Lstat(fifo)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan bool, 1)
		go func() {
			var opened bool
			for _, want := range []os.FileInfo{regFI, fifoFI} {
				if f, ok := openRegular(fifo, want); ok {
					f.Close()
					opened = true
				}
			}
			done <- opened
		}()
		select {
		case opened := <-done:
			if opened {
				t.Fatal("fifo was returned")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("openRegular blocked on a fifo")
		}
	})
}

// addDispatcherPane adds a window stamped dispatcher with an agent pane.
func (e *fallbackEnv) addDispatcherPane(pane string) {
	win := len(e.wins) + 1
	e.wins = append(e.wins, tmux.WindowOptions{Session: "h", Window: win, CrewName: "dispatcher", GitRoot: e.wins[0].GitRoot, Branch: "main"})
	e.panes = append(e.panes, tmux.PaneOptions{PaneID: pane, Target: fmt.Sprintf("h:%d", win), ClaudeStatus: "idle 1 ", ServerStart: 1})
}

func inferredOf(got map[string]Run, key string) bool {
	r, ok := got[key]
	return ok && r.Crew != nil && r.Crew.Inferred
}

func TestFallbackRunsAreInferred(t *testing.T) {
	const branch = "feat/9-x"

	e := newFallbackEnv(t)
	e.addWorker(fallbackCrew, branch, "%2", fallbackCrew, "%1")
	got := e.scan()
	for _, key := range []string{"%1", "%2"} {
		if !inferredOf(got, key) {
			t.Errorf("%s = %+v, want a crew layer marked Inferred", key, got[key].Crew)
		}
	}
	if r := got["%2"]; r.State != "" || r.Question != nil || r.Worktree != "" || r.CrewBus != "" {
		t.Errorf("inferred worker carries more than identity: %+v", r)
	}

	// A worker crew's view lists is named by the view, which is no inference.
	e = newFallbackEnv(t)
	e.addWorker(fallbackCrew, branch, "%2", fallbackCrew, "%1")
	w := viewWorkerFor(fallbackCrew, branch, "working", 1)
	w.Dispatcher = &crewview.Dispatcher{Where: "none"}
	e.views = viewsOn(e.bus, overviewOf(nil, w))
	got = e.scan()
	if !inferredOf(got, "%1") {
		t.Errorf("%%1 = %+v, want Inferred", got["%1"].Crew)
	}
	if r := got["%2"]; r.Crew == nil || r.Crew.Inferred || r.Crew.Name != fallbackCrew {
		t.Errorf("%%2 = %+v, want the view's own layer, not Inferred", r.Crew)
	}
}

func TestScanRegistrationWinsOverFallback(t *testing.T) {
	const other = "1000-2"
	e := newFallbackEnv(t)
	e.addWorker(fallbackCrew, "feat/9-x", "%2", fallbackCrew, "%1")
	dispatcherOn(e.views, e.bus, other, "%1", 0)
	got := e.scan()
	if r := got["%1"]; r.Crew == nil || r.Crew.Name != other || r.Crew.Inferred {
		t.Errorf("%%1 = %+v, want crew %s registered there", r.Crew, other)
	}

	// A registered crew is never a fallback candidate, whatever its headers say.
	e = newFallbackEnv(t)
	e.addWorker(fallbackCrew, "feat/9-x", "%2", fallbackCrew, "%4")
	e.addDispatcherPane("%4")
	dispatcherOn(e.views, e.bus, fallbackCrew, "%1", 0)
	got = e.scan()
	if r := got["%1"]; r.Crew == nil || r.Crew.Name != fallbackCrew || r.Crew.Inferred {
		t.Errorf("%%1 = %+v, want the registered dispatcher", r.Crew)
	}
	if n := crewNameOf(got, "%4"); n != "" {
		t.Errorf("%%4 named %q from a header, although its crew is registered elsewhere", n)
	}
	if inferredOf(got, "%2") {
		t.Error("worker of a registered crew is Inferred")
	}
}

func TestScanFallbackFailsClosed(t *testing.T) {
	const branch = "feat/9-x"
	cases := map[string]struct {
		setup          func(e *fallbackEnv)
		workerNamed    bool
		dispatcherNone bool
	}{
		"header votes for an unlisted pane": {workerNamed: true, setup: func(e *fallbackEnv) {
			writeTaskHeader(t, e.trees[branch], fallbackCrew, "%9")
		}},
		"header crew differs from the bus crew": {setup: func(e *fallbackEnv) {
			writeTaskHeader(t, e.trees[branch], "1000-2", "%1")
		}},
		"header absent": {setup: func(e *fallbackEnv) {
			if err := os.Remove(filepath.Join(e.trees[branch], "WORKER_TASK.md")); err != nil {
				t.Fatal(err)
			}
		}},
		"header malformed": {setup: func(e *fallbackEnv) {
			writeTaskHeader(t, e.trees[branch], fallbackCrew, "%1; kill-server")
		}},
		"tmux server started after the header": {workerNamed: true, setup: func(e *fallbackEnv) {
			e.panes[0].ServerStart = 1 << 40
		}},
		"unknown server start": {workerNamed: true, setup: func(e *fallbackEnv) {
			e.panes[0].ServerStart = 0
		}},
		"window not stamped dispatcher": {workerNamed: true, setup: func(e *fallbackEnv) {
			e.wins[0].CrewName = ""
		}},
		"role pane": {workerNamed: true, setup: func(e *fallbackEnv) {
			e.panes[0].CrewRole = "critic"
		}},
		"pane without an agent": {workerNamed: true, setup: func(e *fallbackEnv) {
			e.panes[0].ClaudeStatus = ""
		}},
		"two voted panes": {workerNamed: true, setup: func(e *fallbackEnv) {
			e.addWorker(fallbackCrew, "feat/10-y", "%3", fallbackCrew, "%5")
			e.addDispatcherPane("%5")
		}},
		"two crews vote for one pane": {workerNamed: true, setup: func(e *fallbackEnv) {
			e.addWorker("1000-2", "feat/10-y", "%3", "1000-2", "%1")
		}},
		"a disagreeing crew still contests the pane": {workerNamed: true, setup: func(e *fallbackEnv) {
			e.addWorker("1000-2", "feat/10-y", "%3", "1000-2", "%1")
			e.addWorker("1000-2", "feat/11-z", "%4", "1000-2", "%5")
			e.addDispatcherPane("%5")
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newFallbackEnv(t)
			e.addWorker(fallbackCrew, branch, "%2", fallbackCrew, "%1")
			c.setup(e)
			got := e.scan()
			if r, ok := got["%1"]; ok && r.Crew != nil && r.Crew.Name != "" {
				t.Errorf("%%1 named %q: %+v", r.Crew.Name, r.Crew)
			}
			if r, ok := got["%5"]; ok && r.Crew != nil && r.Crew.Name != "" {
				t.Errorf("%%5 named %q: %+v", r.Crew.Name, r.Crew)
			}
			if n := crewNameOf(got, "%2"); (n == fallbackCrew) != c.workerNamed {
				t.Errorf("worker %%2 Crew.Name = %q, named = %v want %v", n, n == fallbackCrew, c.workerNamed)
			}
		})
	}
}

func TestInferDispatchersContestedByAnyRawVote(t *testing.T) {
	h := func(crew, pane string) taskHeader { return taskHeader{crewID: crew, dispatcherPane: pane, mtime: 10} }
	got := inferDispatchers(map[string][]taskHeader{
		"1000-1": {h("1000-1", "%1")},
		"1000-2": {h("1000-2", "%1"), h("1000-2", "%7")},
	}, func(string, int64) bool { return true })
	if len(got) != 0 {
		t.Errorf("got %v, want no pane named", got)
	}
}

func TestScanListedWorkerGetsNoFallbackLayer(t *testing.T) {
	const branch = "feat/9-x"
	e := newFallbackEnv(t)
	e.addWorker(fallbackCrew, branch, "%2", fallbackCrew, "%1")
	// The view says done while the pane is stamped past it: the view's own join
	// is refused, which is no reason to invent a second card.
	e.panes[1].ClaudeStatus = "processing 9999999999 "
	e.views = viewsOn(e.bus, overviewOf(nil, viewWorkerFor(fallbackCrew, branch, "done", 1)))
	got := e.scan()
	if inferredOf(got, "%2") {
		t.Errorf("listed worker also got a fallback card: keys %v %+v", keysOf(got), got["%2"].Crew)
	}
	if _, ok := got["crew/"+e.bus+"/"+branch]; !ok {
		t.Errorf("view's own card missing; keys %v", keysOf(got))
	}
}

func TestFallbackReRegistrationClearsInferred(t *testing.T) {
	e := newFallbackEnv(t)
	e.addWorker(fallbackCrew, "feat/9-x", "%2", fallbackCrew, "%1")
	r := NewRegistry(DefaultOrder)
	r.Apply(Delta{Source: "tmux", Key: "%1", Run: Run{Agent: "claude"}})

	apply := func() Run {
		t.Helper()
		got := e.scan()
		r.Apply(Delta{Source: "crew", Key: "%1", Run: got["%1"]})
		return firstRun(t, r)
	}
	if run := apply(); run.Crew == nil || !run.Crew.Inferred {
		t.Fatalf("before registration: %+v", run.Crew)
	}
	dispatcherOn(e.views, e.bus, fallbackCrew, "%1", 0)
	if run := apply(); run.Crew == nil || run.Crew.Name != fallbackCrew || run.Crew.Inferred {
		t.Errorf("after registration: %+v, want the same crew no longer Inferred", run.Crew)
	}
}

func TestFallbackUnknownMtimeRefusesTheDispatcher(t *testing.T) {
	e := newFallbackEnv(t)
	tree := e.addWorker(fallbackCrew, "feat/9-x", "%2", fallbackCrew, "%1")
	writeEvents(t, e.bus, e.events)
	s := crewScanner(e.dirs, e.views, e.wins, e.panes)
	s.taskHeaders = func(worktree string) (taskHeader, bool) {
		if worktree != tree {
			return taskHeader{}, false
		}
		return taskHeader{crewID: fallbackCrew, dispatcherPane: "%1"}, true
	}
	got, _ := s.scan()
	if n := crewNameOf(got, "%1"); n != "" {
		t.Errorf("%%1 named %q from a header with no known write time", n)
	}
	if n := crewNameOf(got, "%2"); n != fallbackCrew {
		t.Errorf("worker %%2 Crew.Name = %q, want it named", n)
	}
}

func TestFallbackHeaderReadsOnlyTheTwoFields(t *testing.T) {
	crew, pane, ok := parseTaskHeader([]byte("title: crew_id: 9-9\ncrew_id: 1000-1\r\nCloses #4\ndispatcher_pane:  %12 \ncrew_id: 5-5\n\ncrew_id: 7-7\ndispatcher_pane: %99\n"), false)
	if !ok || crew != "1000-1" || pane != "%12" {
		t.Errorf("got %q %q %v, want 1000-1 %%12 true", crew, pane, ok)
	}
}

func TestFallbackHeaderWithoutPaneStillNamesTheCrew(t *testing.T) {
	crew, pane, ok := parseTaskHeader([]byte("crew_id: 1000-1\n\nbody\n"), false)
	if !ok || crew != "1000-1" || pane != "" {
		t.Errorf("got %q %q %v", crew, pane, ok)
	}
}

func TestFallbackHeaderRejectsMalformed(t *testing.T) {
	for name, in := range map[string]string{
		"empty":             "",
		"no crew":           "dispatcher_pane: %1\n",
		"crew after blank":  "\ncrew_id: 1000-1\n",
		"crew shape":        "crew_id: c1\n",
		"crew with suffix":  "crew_id: 1000-1 x\n",
		"crew too long":     "crew_id: " + strings.Repeat("1", 21) + "-1\n",
		"pane shape":        "crew_id: 1000-1\ndispatcher_pane: 1\n",
		"pane with suffix":  "crew_id: 1000-1\ndispatcher_pane: %1;x\n",
		"pane empty value":  "crew_id: 1000-1\ndispatcher_pane:\n",
		"pane too many dig": "crew_id: 1000-1\ndispatcher_pane: %12345678901\n",
	} {
		if crew, pane, ok := parseTaskHeader([]byte(in), false); ok {
			t.Errorf("%s: accepted as %q %q", name, crew, pane)
		}
	}
}

func TestFallbackHeaderSizeCap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "WORKER_TASK.md")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// The fields sit past the cap: never seen.
	write(strings.Repeat("x: y\n", taskHeaderCap/5+10) + "crew_id: 1000-1\n")
	if h, ok := readHeader(dir); ok {
		t.Errorf("read a header past the cap: %+v", h)
	}

	// The cap cuts a line: the fragment is dropped rather than read short.
	pad := strings.Repeat("x: y\n", (taskHeaderCap-len("crew_id: 1000-1"))/5)
	write(pad + "crew_id: 1000-123456\n")
	if h, ok := readHeader(dir); ok {
		t.Errorf("read a truncated crew id: %+v", h)
	}
}

func TestFallbackHeaderRefusesNonRegularFiles(t *testing.T) {
	dir := t.TempDir()
	if _, ok := readHeader(dir); ok {
		t.Error("read a missing header")
	}

	real := filepath.Join(t.TempDir(), "real.md")
	if err := os.WriteFile(real, []byte("crew_id: 1000-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dir, "WORKER_TASK.md")); err != nil {
		t.Fatal(err)
	}
	if h, ok := readHeader(dir); ok {
		t.Errorf("followed a symlink: %+v", h)
	}

	fifoDir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(fifoDir, "WORKER_TASK.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan bool, 1)
	go func() {
		_, ok := readHeader(fifoDir)
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Error("read a FIFO")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading a FIFO header hung")
	}

	dirAsFile := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirAsFile, "WORKER_TASK.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := readHeader(dirAsFile); ok {
		t.Error("read a directory")
	}
}

func TestFallbackHeaderCachesByMtime(t *testing.T) {
	dir := t.TempDir()
	writeTaskHeader(t, dir, "1000-1", "%1")
	cache := map[string]cachedHeader{}
	h1, ok := readTaskHeader(dir, cache)
	if !ok || h1.crewID != "1000-1" || h1.mtime <= 0 || len(cache) != 1 {
		t.Fatalf("first read = %+v %v, cache %d", h1, ok, len(cache))
	}
	path := filepath.Join(dir, "WORKER_TASK.md")
	entry := cache[path]
	entry.header.crewID = "from-cache"
	cache[path] = entry
	if h, _ := readTaskHeader(dir, cache); h.crewID != "from-cache" {
		t.Errorf("unchanged file re-read: %+v", h)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := readTaskHeader(dir, cache); ok || len(cache) != 0 {
		t.Errorf("a removed header stayed cached (%d entries)", len(cache))
	}
}
