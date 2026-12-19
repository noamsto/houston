package runs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noamsto/houston/crewfeed"
	"github.com/noamsto/houston/crewview"
	"github.com/noamsto/houston/hook"
	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/tmux"
)

// A super crew's scoped events tail is its bus's only one: it feeds the
// identity fold and the activity feed, and an older feed page rereads it with
// `--crew`, never the unscoped view of the folder it was found in.
func TestScopedBusFeedsAndRescansByCrew(t *testing.T) {
	store := t.TempDir()
	writeEvents(t, store, dispatchRow(1000, "feat/a")+statusRow(1100, "feat/a", "working"))
	var calls [][]string
	run := fileCrew(map[string]string{"/r|c1": store})
	e := newEventTails(func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return run(ctx, dir, args...)
	})
	feed := crewfeed.NewStore()
	bus := superBus("c1")

	e.advanceScoped(context.Background(), bus, "/r", "c1", feed)
	p, err := feed.Page(bus, "c1", 0, 0)
	if err != nil || len(p.Entries) == 0 {
		t.Fatalf("feed page = %+v, %v; want the crew's entries", p, err)
	}
	if id := e.identity(bus)["feat/a"]; id.crew != "c1" {
		t.Errorf("identity = %+v, want feat/a of c1", id)
	}

	calls = nil
	if _, err := e.rescan(context.Background(), bus); err != nil {
		t.Fatalf("rescan: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("rescan ran crew %d times, want once", len(calls))
	}
	i := slices.Index(calls[0], "--crew")
	if i < 0 || i+1 >= len(calls[0]) || calls[0][i+1] != "c1" {
		t.Errorf("rescan argv = %v, want --crew c1", calls[0])
	}
}

const (
	superCrewID  = "2000-7" // the super agent's crew
	otherCrewID  = "3000-1" // a live crew of another dispatcher, greater id
	superPanePID = 100
	superPID     = 101 // the super agent's dispatcher, a child of its pane's shell
)

// superRunner is a crew runner that answers `crew crews` with a fixed table
// and records the folder each listing ran in; every other call goes to dash.
type superRunner struct {
	mu    sync.Mutex
	table string
	err   error
	dirs  []string
	dash  crewview.Runner
}

func (f *superRunner) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if len(args) == 0 || args[0] != "crews" {
		return f.dash(ctx, dir, args...)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs = append(f.dirs, dir)
	if f.err != nil {
		return nil, f.err
	}
	return []byte(f.table), nil
}

func (f *superRunner) listings() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.dirs)
}

// crewsTable is `crew crews` output with one row per "id pid alive" triple.
func crewsTable(rows ...[3]string) string {
	var b strings.Builder
	b.WriteString("crew_id\tlast_event_s\tfirst_event_s\tworkers\tpid\talive\n")
	for _, r := range rows {
		b.WriteString(r[0] + "\t1\t1\t0\t" + r[1] + "\t" + r[2] + "\n")
	}
	return b.String()
}

// superEnv is a super pane %9 in window super:0 (@crew_name dispatcher, no git
// root) whose cwd lists the super crew (pid 101, under the pane's shell) and
// another dispatcher's live crew (pid 555, not under it).
type superEnv struct {
	cwd, state string
	dirs       map[string]string
	wins       []tmux.WindowOptions
	panes      []tmux.PaneOptions
	views      *fakeViews
	runner     *superRunner
}

func newSuperEnv(t *testing.T) *superEnv {
	t.Helper()
	cwd, state := t.TempDir(), t.TempDir()
	dirs := map[string]string{cwd + "|" + superCrewID: state}
	return &superEnv{
		cwd: cwd, state: state, dirs: dirs,
		wins:  []tmux.WindowOptions{{Session: "super", Window: 0, CrewName: dispatcherCrewName}},
		panes: []tmux.PaneOptions{superPane(cwd, superPanePID)},
		views: &fakeViews{views: map[string]crewview.Overview{superBus(superCrewID): overviewOf(nil)}},
		runner: &superRunner{
			table: crewsTable([3]string{superCrewID, "101", "yes"}, [3]string{otherCrewID, "555", "yes"}),
			dash:  fileCrew(dirs),
		},
	}
}

func superPane(cwd string, panePID int) tmux.PaneOptions {
	return tmux.PaneOptions{PaneID: "%9", Target: "super:0", CrewRole: tmux.CrewRoleSuper, Cwd: cwd, StartPath: cwd, PanePID: panePID, ClaudeStatus: "idle 1 "}
}

func (e *superEnv) scanner() *CrewSource {
	s := crewScanner(e.dirs, e.views, e.wins, e.panes)
	s.crewRun = e.runner.run
	s.events = newEventTails(e.runner.run)
	s.procs = fakeProcs{parents: map[int]int{superPID: superPanePID}}
	return s
}

func scanAt(t *testing.T, s *CrewSource, at time.Time) map[string]Run {
	t.Helper()
	s.now = func() time.Time { return at }
	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	return got
}

func TestScanJoinsTheSuperPaneToItsCrew(t *testing.T) {
	e := newSuperEnv(t)
	s := e.scanner()
	got := scanAt(t, s, time.UnixMilli(busFixtureNow))

	d, ok := got["%9"]
	if !ok || d.Crew == nil {
		t.Fatalf("no crew layer on the super pane: %v", keysOf(got))
	}
	if d.Role != RoleDispatcher || d.Crew.Name != superCrewID || !d.Crew.Super || d.CrewBus != superBus(superCrewID) {
		t.Errorf("super pane = role %q crew %+v bus %q, want dispatcher of %s, super, on %s", d.Role, d.Crew, d.CrewBus, superCrewID, superBus(superCrewID))
	}
	want := [3]string{superBus(superCrewID), e.cwd, superCrewID}
	if !slices.Contains(e.views.ensuredCrew, want) {
		t.Errorf("EnsureCrew calls = %v, want %v", e.views.ensuredCrew, want)
	}
	if len(e.views.ensured) != 0 {
		t.Errorf("Ensure calls = %v, want none: the super bus is crew-scoped", e.views.ensured)
	}
	if dirs := e.runner.listings(); !slices.Equal(dirs, []string{e.cwd}) {
		t.Errorf("crew crews ran in %v, want once in the pane's cwd", dirs)
	}
}

func TestScanFindsTheSuperPaneInAnyWindow(t *testing.T) {
	for name, crewName := range map[string]string{"no crew name": "", "worker codename": "bronze"} {
		t.Run(name, func(t *testing.T) {
			e := newSuperEnv(t)
			e.wins[0].CrewName = crewName
			got := scanAt(t, e.scanner(), time.UnixMilli(busFixtureNow))
			if d, ok := got["%9"]; !ok || d.Crew == nil || !d.Crew.Super || d.Crew.Name != superCrewID {
				t.Errorf("super pane = %+v, want it pinned to %s", d, superCrewID)
			}
		})
	}

	t.Run("pid outside the pane is still refused", func(t *testing.T) {
		e := newSuperEnv(t)
		e.wins[0].CrewName = ""
		s := e.scanner()
		s.procs = fakeProcs{parents: map[int]int{superPID: 1}}
		if d := scanAt(t, s, time.UnixMilli(busFixtureNow))["%9"]; d.Crew != nil && d.Crew.Super {
			t.Errorf("super pane = %+v, want no pin", d)
		}
	})
}

// The agent moves into repos as it works: discovery must follow the launch
// folder, not the cwd, and the card must keep no project from that repo.
func TestScanPinsTheSuperPaneWhoseCwdIsInsideARepo(t *testing.T) {
	e := newSuperEnv(t)
	repo := t.TempDir()
	e.panes[0].Cwd = repo
	e.wins[0].GitRoot, e.wins[0].Branch = repo, "feat/x"
	e.wins[0].PRNumber = "541"
	got := scanAt(t, e.scanner(), time.UnixMilli(busFixtureNow))
	d := got["%9"]
	if d.Crew == nil || !d.Crew.Super || d.Crew.Name != superCrewID {
		t.Fatalf("super pane = %+v, want it pinned to %s", d, superCrewID)
	}
	if d.Project != "" || d.Repo != "" || d.PR != nil || d.Branch != "" {
		t.Errorf("super pane keeps repo data %q/%q/%v/%q from its cwd", d.Project, d.Repo, d.PR, d.Branch)
	}
	if dirs := e.runner.listings(); !slices.Equal(dirs, []string{e.cwd}) {
		t.Errorf("crew crews ran in %v, want the start path %s", dirs, e.cwd)
	}
}

func TestScanNestsSuperWorkersFromTwoRepos(t *testing.T) {
	e := newSuperEnv(t)
	root := t.TempDir()
	repoH, repoD := filepath.Join(root, "houston"), filepath.Join(root, "dispatcher")
	row := func(ts int64, branch, repo string) string {
		return fmt.Sprintf(`{"ts":%d,"crew_id":%q,"kind":"dispatch","repo":%q,"branch":%q,"engine":"claude"}`+"\n", ts, superCrewID, repo, branch)
	}
	writeEvents(t, e.state, row(1000, "feat/a", repoH)+row(1000, "feat/b", repoD)+
		statusRowFor(1100, superCrewID, "feat/a", "working")+statusRowFor(1100, superCrewID, "feat/b", "working"))
	disp := &crewview.Dispatcher{Where: "here", Pane: new("%9"), PID: new(superPID), Alive: new(true)}
	wa, wb := viewWorkerFor(superCrewID, "feat/a", "working", 1), viewWorkerFor(superCrewID, "feat/b", "working", 1)
	wa.Dispatcher, wb.Dispatcher = disp, disp
	e.views.views[superBus(superCrewID)] = overviewOf(nil, wa, wb)
	e.dirs["/w/houston-wt"] = filepath.Join(repoH, "crew")
	e.dirs["/w/dispatcher-wt"] = filepath.Join(repoD, "crew")
	e.wins = append(e.wins,
		tmux.WindowOptions{Session: "h", Window: 1, Branch: "feat/a", GitRoot: "/w/houston-wt"},
		tmux.WindowOptions{Session: "h", Window: 2, Branch: "feat/b", GitRoot: "/w/dispatcher-wt"})
	e.panes = append(e.panes, agentPane("%1", "h:1"), agentPane("%2", "h:2"))

	got := scanAt(t, e.scanner(), time.UnixMilli(busFixtureNow))
	for pane, project := range map[string]string{"%1": "houston", "%2": "dispatcher"} {
		w, ok := got[pane]
		if !ok || w.Crew == nil {
			t.Fatalf("no worker run on %s: %v", pane, keysOf(got))
		}
		if w.Role != RoleWorker || w.Crew.Name != superCrewID || w.Project != project || w.Crew.Home != "" {
			t.Errorf("%s = role %q crew %q project %q home %q, want worker of %s in %s with no home", pane, w.Role, w.Crew.Name, w.Project, w.Crew.Home, superCrewID, project)
		}
	}
	if d := got["%9"]; d.Crew == nil || !d.Crew.Super || d.Crew.LiveWorkers != 2 {
		t.Errorf("super dispatcher crew = %+v, want super with 2 live workers", d.Crew)
	}
}

func TestSuperDiscoveryCachesAndFailsClosed(t *testing.T) {
	t0 := time.UnixMilli(busFixtureNow)
	crewOf := func(got map[string]Run) string {
		if r, ok := got["%9"]; ok && r.Crew != nil {
			return r.Crew.Name
		}
		return ""
	}

	t.Run("a known crew is kept without relisting, dropped when its pid dies", func(t *testing.T) {
		e := newSuperEnv(t)
		s := e.scanner()
		if c := crewOf(scanAt(t, s, t0)); c != superCrewID {
			t.Fatalf("first scan crew = %q", c)
		}
		if c := crewOf(scanAt(t, s, t0.Add(10*time.Second))); c != superCrewID {
			t.Errorf("cached scan crew = %q, want %s", c, superCrewID)
		}
		if n := len(e.runner.listings()); n != 1 {
			t.Errorf("crew crews ran %d times within the recheck window, want 1", n)
		}
		s.procs = fakeProcs{dead: map[int]bool{superPID: true}, parents: map[int]int{superPID: superPanePID}}
		if c := crewOf(scanAt(t, s, t0.Add(20*time.Second))); c != "" {
			t.Errorf("crew = %q after its pid died, want none", c)
		}
		if n := len(e.runner.listings()); n != 1 {
			t.Errorf("crew crews ran %d times, want the backoff to hold at 1", n)
		}
		s.procs = fakeProcs{parents: map[int]int{superPID: superPanePID}}
		if c := crewOf(scanAt(t, s, t0.Add(25*time.Second))); c != "" {
			t.Errorf("crew = %q: a failed check returned the old crew", c)
		}
		if c := crewOf(scanAt(t, s, t0.Add(superRecheck))); c != superCrewID {
			t.Errorf("crew = %q after the recheck interval, want %s", c, superCrewID)
		}
		if n := len(e.runner.listings()); n != 2 {
			t.Errorf("crew crews ran %d times, want a second listing after the recheck interval", n)
		}
	})

	t.Run("a relaunch in the same pane drops the crew", func(t *testing.T) {
		e := newSuperEnv(t)
		s := e.scanner()
		scanAt(t, s, t0)
		s.client = &fakeLister{steps: []fakeStep{{wins: e.wins, panes: []tmux.PaneOptions{superPane(e.cwd, 300)}}}}
		if c := crewOf(scanAt(t, s, t0.Add(5*time.Second))); c != "" {
			t.Errorf("crew = %q after the pane's pid changed, want none", c)
		}
		if n := len(e.runner.listings()); n != 1 {
			t.Errorf("crew crews ran %d times, want the backoff to hold at 1", n)
		}
	})

	t.Run("a failed listing joins nothing", func(t *testing.T) {
		e := newSuperEnv(t)
		e.runner.err = errors.New("crew too old")
		got := scanAt(t, e.scanner(), t0)
		if c := crewOf(got); c != "" {
			t.Errorf("crew = %q with crew crews failing, want none", c)
		}
		if len(e.views.ensuredCrew) != 0 {
			t.Errorf("EnsureCrew calls = %v, want none", e.views.ensuredCrew)
		}
	})

	t.Run("a failure is recorded once and cleared by a success", func(t *testing.T) {
		e := newSuperEnv(t)
		e.runner.err = errors.New("crew too old")
		s := e.scanner()
		scanAt(t, s, t0)
		first := s.supers["%9"]
		if first.err == "" || !strings.Contains(first.err, "crew too old") {
			t.Fatalf("err = %q, want the listing failure recorded", first.err)
		}
		scanAt(t, s, t0.Add(superRecheck))
		if n := len(e.runner.listings()); n != 2 {
			t.Fatalf("crew crews ran %d times, want a relist past the backoff", n)
		}
		if again := s.supers["%9"]; again.err != first.err {
			t.Errorf("err = %q after the same failure, want it unchanged (%q)", again.err, first.err)
		}
		e.runner.err = nil
		scanAt(t, s, t0.Add(2*superRecheck))
		if sc := s.supers["%9"]; sc.err != "" || sc.crew != superCrewID {
			t.Errorf("entry = %+v after a success, want the crew and no err", sc)
		}
	})

	t.Run("a missing cwd is recorded", func(t *testing.T) {
		e := newSuperEnv(t)
		gone := filepath.Join(e.cwd, "gone")
		t.Setenv("HOME", gone)
		e.panes = []tmux.PaneOptions{superPane(gone, superPanePID)}
		s := e.scanner()
		scanAt(t, s, t0)
		if got := s.supers["%9"].err; got != "super pane start path, cwd and home dir are all missing: "+gone {
			t.Errorf("err = %q, want the missing start path named", got)
		}
		if n := len(e.runner.listings()); n != 0 {
			t.Errorf("crew crews ran %d times with no cwd, want 0", n)
		}
	})

	t.Run("no super pane runs no listing", func(t *testing.T) {
		e := newSuperEnv(t)
		e.panes = []tmux.PaneOptions{dispatcherPane("%1", "super:0")}
		scanAt(t, e.scanner(), t0)
		if n := len(e.runner.listings()); n != 0 {
			t.Errorf("crew crews ran %d times with no super pane, want 0", n)
		}
	})
}

// A pane whose launch folder was removed (a reaped worktree) still finds its
// crew: discovery falls back to the cwd, then the home dir.
func TestSuperDiscoveryFallsBackFromARemovedStartPath(t *testing.T) {
	t0 := time.UnixMilli(busFixtureNow)
	gone := filepath.Join(t.TempDir(), "reaped-worktree")

	t.Run("the cwd stands in for the start path", func(t *testing.T) {
		e := newSuperEnv(t)
		e.panes[0].StartPath = gone
		got := scanAt(t, e.scanner(), t0)
		if d := got["%9"]; d.Crew == nil || !d.Crew.Super || d.Crew.Name != superCrewID {
			t.Fatalf("super pane = %+v, want it pinned to %s", d, superCrewID)
		}
		if dirs := e.runner.listings(); !slices.Equal(dirs, []string{e.cwd}) {
			t.Errorf("crew crews ran in %v, want the cwd %s", dirs, e.cwd)
		}
		want := [3]string{superBus(superCrewID), e.cwd, superCrewID}
		if !slices.Contains(e.views.ensuredCrew, want) {
			t.Errorf("EnsureCrew calls = %v, want %v", e.views.ensuredCrew, want)
		}
	})

	t.Run("the home dir stands in when neither folder exists", func(t *testing.T) {
		e := newSuperEnv(t)
		home := t.TempDir()
		t.Setenv("HOME", home)
		e.panes[0].StartPath, e.panes[0].Cwd = gone, gone
		got := scanAt(t, e.scanner(), t0)
		if d := got["%9"]; d.Crew == nil || !d.Crew.Super || d.Crew.Name != superCrewID {
			t.Fatalf("super pane = %+v, want it pinned to %s", d, superCrewID)
		}
		if dirs := e.runner.listings(); !slices.Equal(dirs, []string{home}) {
			t.Errorf("crew crews ran in %v, want the home dir %s", dirs, home)
		}
		want := [3]string{superBus(superCrewID), home, superCrewID}
		if !slices.Contains(e.views.ensuredCrew, want) {
			t.Errorf("EnsureCrew calls = %v, want %v", e.views.ensuredCrew, want)
		}
	})
}

// lockedBuffer is a log sink safe for the event tails' goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) count(s string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), s)
}

// A discovery problem warns once per distinct error, not once per recheck.
// slog.SetDefault is process-global, so this test must not call t.Parallel().
func TestSuperDiscoveryWarnsOncePerProblem(t *testing.T) {
	logs := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	const line = "super crew discovery"
	t0 := time.UnixMilli(busFixtureNow)

	e := newSuperEnv(t)
	e.runner.err = errors.New("crew too old")
	s := e.scanner()
	scanAt(t, s, t0)
	scanAt(t, s, t0.Add(superRecheck))
	if n := len(e.runner.listings()); n != 2 {
		t.Fatalf("crew crews ran %d times, want a relist past the backoff", n)
	}
	if n := logs.count(line); n != 1 {
		t.Errorf("%d discovery warnings after the same error twice, want 1", n)
	}

	e.runner.err = errors.New("crew exploded")
	scanAt(t, s, t0.Add(superRecheck+5*time.Second))
	if n := logs.count(line); n != 1 {
		t.Errorf("%d discovery warnings after a scan inside the backoff, want still 1", n)
	}
	scanAt(t, s, t0.Add(2*superRecheck))
	if n := logs.count(line); n != 2 {
		t.Errorf("%d discovery warnings after a different error, want 2", n)
	}
}

func TestScanSuperBusClaimsItsPaneBeforeARepoBus(t *testing.T) {
	e := newSuperEnv(t)
	repoBus := filepath.Join(t.TempDir(), "crew")
	e.dirs["/w/repo-wt"] = repoBus
	e.wins = append(e.wins, tmux.WindowOptions{Session: "r", Window: 1, Branch: "feat/x", GitRoot: "/w/repo-wt"})
	e.panes = append(e.panes, agentPane("%1", "r:1"))
	w := viewWorkerFor(otherCrewID, "feat/x", "working", 1)
	w.Dispatcher = &crewview.Dispatcher{Where: "here", Pane: new("%9"), PID: new(superPID), Alive: new(true)}
	e.views.views[repoBus] = overviewOf(nil, w)

	got := scanAt(t, e.scanner(), time.UnixMilli(busFixtureNow))
	d, ok := got["%9"]
	if !ok || d.Crew == nil {
		t.Fatalf("no crew layer on the super pane: %v", keysOf(got))
	}
	if d.Crew.Name != superCrewID || !d.Crew.Super || d.CrewBus != superBus(superCrewID) {
		t.Errorf("super pane = crew %+v bus %q, want the super crew %s on %s, not the repo bus's crew", d.Crew, d.CrewBus, superCrewID, superBus(superCrewID))
	}
}

// A super bus joins only the pid-verified discovered pane: a dispatcher record
// in its scoped view naming another pane never moves or copies the pin.
func TestScanSuperBusJoinsOnlyTheDiscoveredPane(t *testing.T) {
	e := newSuperEnv(t)
	e.wins = append(e.wins, tmux.WindowOptions{Session: "d", Window: 0, CrewName: dispatcherCrewName})
	e.panes = append(e.panes, dispatcherPane("%5", "d:0"))
	w := viewWorkerFor(superCrewID, "feat/x", "working", 1)
	w.Dispatcher = &crewview.Dispatcher{Where: "here", Pane: new("%5"), Alive: new(true)}
	e.views.views[superBus(superCrewID)] = overviewOf(nil, w)

	got := scanAt(t, e.scanner(), time.UnixMilli(busFixtureNow))
	d, ok := got["%9"]
	if !ok || d.Crew == nil || d.Crew.Name != superCrewID || !d.Crew.Super || d.CrewBus != superBus(superCrewID) {
		t.Fatalf("super pane = %+v, want the super crew %s joined on %s", d, superCrewID, superBus(superCrewID))
	}
	if o := got["%5"]; o.CrewBus == superBus(superCrewID) || o.Crew != nil && o.Crew.Super {
		t.Errorf("other pane = crew %+v bus %q, want no super run from the super bus", o.Crew, o.CrewBus)
	}
}

func TestBusProjectOfSuperBusIsEmpty(t *testing.T) {
	bus := superBus("c1")
	if p := busProject(bus); p != "" {
		t.Errorf("busProject(%q) = %q, want empty", bus, p)
	}
	if p := busProject("/w/houston/.git/crew"); p != "houston" {
		t.Errorf("busProject of a repo bus = %q, want houston", p)
	}

	s := &CrewSource{}
	if h, ok := s.crewHomes([]string{bus}, map[string]map[string]string{bus: {"c1": "%9"}})["c1"]; ok {
		t.Errorf("crew home = %q from a super bus, want none", h)
	}

	ids := map[string]map[string]crewIdentity{bus: {"feat/a": {crew: "c1", engineSessions: map[string]string{"sid-a": "c1"}}}}
	snap := []hub.SessionView{{SessionID: "sid-a", Agent: hook.AgentClaude, State: hook.StateEnded, CWD: "/gone"}}
	r, ok := attributeSessions(snap, nil, ids, nil, nil, func(string) (bool, error) { return false, nil })[sessionKeyFor("sid-a")]
	if !ok {
		t.Fatal("session not attributed to the super crew")
	}
	if r.Project != "" {
		t.Errorf("Project = %q, want empty for a super bus", r.Project)
	}
}
