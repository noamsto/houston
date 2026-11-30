package runs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/noamsto/houston/crewview"
	"github.com/noamsto/houston/tmux"
)

const fallbackCrew = "1000-1"

func statusRowFor(ts int64, crew, branch, state string) string {
	return fmt.Sprintf(`{"ts":%d,"crew_id":%q,"from":"worker:%s#s1","kind":"status","body":{"state":%q}}`+"\n", ts, crew, branch, state)
}

func dispatchRowFor(ts int64, crew, branch string) string {
	return fmt.Sprintf(`{"ts":%d,"crew_id":%q,"kind":"dispatch","branch":%q,"engine":"claude"}`+"\n", ts, crew, branch)
}

func viewWorkerFor(crew, branch, state string, updatedAt int64) crewview.Worker {
	w := viewWorker(branch, state, "", updatedAt)
	w.Crew = crew
	return w
}

// writeTaskHeader writes a hand-made WORKER_TASK.md: the two header fields the
// dispatcher stamps, task text that must never be read, a blank line, a body.
func writeTaskHeader(t *testing.T, dir, crew, pane string) {
	t.Helper()
	body := fmt.Sprintf("crew_id: %s\ndispatcher_pane: %s\nCloses #9\ntitle: do the thing\n\n# Task\nbody text\n", crew, pane)
	if err := os.WriteFile(filepath.Join(dir, "WORKER_TASK.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fallbackEnv is one bus whose dispatcher window sits on %1 and whose workers
// have task headers; crew's overview lists nothing unless a test says so.
type fallbackEnv struct {
	t      *testing.T
	bus    string
	events string
	dirs   map[string]string
	wins   []tmux.WindowOptions
	panes  []tmux.PaneOptions
	views  *fakeViews
	trees  map[string]string // branch -> worktree
}

func newFallbackEnv(t *testing.T) *fallbackEnv {
	t.Helper()
	repo := t.TempDir()
	e := &fallbackEnv{t: t, bus: t.TempDir(), dirs: map[string]string{}, trees: map[string]string{}}
	e.dirs[repo] = e.bus
	e.wins = []tmux.WindowOptions{{Session: "h", Window: 1, CrewName: "dispatcher", GitRoot: repo, Branch: "main"}}
	e.panes = []tmux.PaneOptions{{PaneID: "%1", Target: "h:1", ClaudeStatus: "idle 1 ", ServerStart: 1}}
	e.views = viewsOn(e.bus, overviewOf(nil))
	return e
}

// addWorker adds a worker window and pane, its bus rows for crew, and a header
// naming headerCrew and headerPane. It returns the worktree.
func (e *fallbackEnv) addWorker(crew, branch, pane, headerCrew, headerPane string) string {
	e.t.Helper()
	tree := e.t.TempDir()
	e.dirs[tree] = e.bus
	e.trees[branch] = tree
	win := len(e.wins) + 1
	target := fmt.Sprintf("h:%d", win)
	e.wins = append(e.wins, tmux.WindowOptions{Session: "h", Window: win, Branch: branch, GitRoot: tree, CrewName: "violet"})
	e.panes = append(e.panes, tmux.PaneOptions{PaneID: pane, Target: target, ClaudeStatus: "processing 1 ", ServerStart: 1})
	e.events += dispatchRowFor(1000, crew, branch) + statusRowFor(1100, crew, branch, "working")
	if headerCrew != "" {
		writeTaskHeader(e.t, tree, headerCrew, headerPane)
	}
	return tree
}

func (e *fallbackEnv) scan() map[string]Run {
	e.t.Helper()
	writeEvents(e.t, e.bus, e.events)
	got, ok := crewScanner(e.dirs, e.views, e.wins, e.panes).scan()
	if !ok {
		e.t.Fatal("scan failed")
	}
	return got
}

func crewNameOf(got map[string]Run, key string) string {
	if r, ok := got[key]; ok && r.Crew != nil {
		return r.Crew.Name
	}
	return ""
}

// An unregistered dispatcher's crew is named from the workers' own task
// headers: the dispatcher pane they vote for and the worker panes they sit in.
func TestScanNamesUnregisteredCrew(t *testing.T) {
	const branch = "feat/9-x"
	cases := map[string]struct {
		setup         func(e *fallbackEnv)
		workerFromBus bool // crew's view lists the worker, so its layer carries the bus
	}{
		"overview lists no worker": {setup: func(e *fallbackEnv) {}},
		"overview lists the worker without a dispatcher": {workerFromBus: true, setup: func(e *fallbackEnv) {
			w := viewWorkerFor(fallbackCrew, branch, "working", 1)
			w.Dispatcher = &crewview.Dispatcher{Where: "none"}
			e.views = viewsOn(e.bus, overviewOf(nil, w))
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newFallbackEnv(t)
			e.addWorker(fallbackCrew, branch, "%2", fallbackCrew, "%1")
			c.setup(e)
			got := e.scan()

			if r := got["%1"]; r.Role != RoleDispatcher {
				t.Errorf("%%1 Role = %q, want dispatcher; keys %v", r.Role, keysOf(got))
			}
			if n := crewNameOf(got, "%1"); n != fallbackCrew {
				t.Errorf("%%1 Crew.Name = %q, want %q; keys %v", n, fallbackCrew, keysOf(got))
			}
			if r := got["%1"]; r.CrewBus != "" {
				t.Errorf("%%1 CrewBus = %q, want empty: no crew view backs an unregistered dispatcher", r.CrewBus)
			}
			if n := crewNameOf(got, "%2"); n != fallbackCrew {
				t.Errorf("%%2 Crew.Name = %q, want %q; keys %v", n, fallbackCrew, keysOf(got))
			}
			if r, ok := got["%2"]; ok && (r.Role != RoleWorker || r.Branch != branch) {
				t.Errorf("%%2 = role %q branch %q, want worker on %s", r.Role, r.Branch, branch)
			}
			if r, ok := got["%2"]; ok && !c.workerFromBus && r.CrewBus != "" {
				t.Errorf("%%2 CrewBus = %q, want empty", r.CrewBus)
			}
		})
	}
}
