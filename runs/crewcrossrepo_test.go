package runs

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/noamsto/houston/crewview"
	"github.com/noamsto/houston/hook"
	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/tmux"
)

// A crew whose log lives in its own state dir, dispatcher in repo A and worker
// in repo B: crew's unscoped view of A omits the log, so houston reads it with
// --crew, takes the worker's repo from the dispatch row and joins on B's bus.
func TestScanNamesTheCrewOfAWorkerInAnotherRepo(t *testing.T) {
	const branch = "feat/9-x"
	repoA, repoB, repoC := t.TempDir(), t.TempDir(), t.TempDir()
	cwdB, cwdC := t.TempDir(), t.TempDir() // session cwds must exist for the checkout rule
	busA, busB, busC := filepath.Join(repoA, "crew"), filepath.Join(repoB, "crew"), filepath.Join(repoC, "crew")
	state := t.TempDir()
	writeEvents(t, state, fmt.Sprintf(`{"ts":1000,"crew_id":"c1","kind":"dispatch","repo":%q,"branch":%q,"engine":"claude","engine_session":"sid-live","name":"violet","tmux":"colour97"}`+"\n", repoB, branch)+
		statusRow(1100, branch, "working"))

	// A layout-1 crew with its bus in repo D: it keeps listing next to the
	// layout-2 crew, whose log sits in the state dir.
	const branchD = "feat/4-y"
	busD := t.TempDir()
	writeEvents(t, busD, dispatchRowFor(1000, "c9", branchD)+statusRowFor(1100, "c9", branchD, "working"))

	wins := []tmux.WindowOptions{
		{Session: "h", Window: 4, Branch: branchD, GitRoot: "/wt/d"},
		{Session: "h", Window: 1, CrewName: "dispatcher", GitRoot: "/wt/a", Branch: "main"},
		{Session: "h", Window: 2, Branch: branch, GitRoot: "/wt/b", CrewName: "violet"},
		{Session: "h", Window: 3, Branch: branch, GitRoot: "/wt/c"}, // same branch, another repo
	}
	panes := []tmux.PaneOptions{
		{PaneID: "%4", Target: "h:4", ClaudeStatus: "processing 1 "},
		{PaneID: "%1", Target: "h:1", ClaudeStatus: "idle 1 "},
		{PaneID: "%2", Target: "h:2", ClaudeStatus: "processing 1 "},
		{PaneID: "%3", Target: "h:3", ClaudeStatus: "processing 1 "},
	}
	views := dispatcherOn(&fakeViews{views: map[string]crewview.Overview{
		busA: overviewOf(nil, viewWorker(branch, "working", "", 1)),
		busD: overviewOf(nil, viewWorkerFor("c9", branchD, "working", 1)),
	}}, busA, "c1", "%1", 0)
	sessions := fakeHookSessions{views: []hub.SessionView{
		{SessionID: "sid-live-old", Agent: hook.AgentClaude, State: hook.StateEnded, CWD: cwdB, GitBranch: branch},
		{SessionID: "sid-c", Agent: hook.AgentClaude, State: hook.StateEnded, CWD: cwdC, GitBranch: branch},
		{SessionID: "sid-live", Agent: hook.AgentClaude, State: hook.StateEnded, CWD: "/wt/gone"},
	}}
	s := crewScanner(map[string]string{
		"/wt/a": busA, "/wt/b": busB, "/wt/c": busC, "/wt/d": busD,
		"/wt/a|c1": state,
	}, views, wins, panes, sessions)
	s.checkouts = &checkoutResolver{cache: map[string]checkoutEntry{}, left: 8, now: func() time.Time { return time.Unix(0, 0) }, run: func(cwd string) (string, string, error) {
		switch cwd {
		case cwdB:
			return repoB, branch, nil
		case cwdC:
			return repoC, branch, nil
		}
		return "", "", fmt.Errorf("no checkout")
	}}

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan failed")
	}
	w, found := got["%2"]
	if !found || w.Role != RoleWorker || w.Crew == nil || w.Crew.Name != "c1" {
		t.Fatalf("worker pane %%2 = %+v (crew %+v); keys %v", w, w.Crew, keysOf(got))
	}
	if w.Worktree != "/wt/b" {
		t.Errorf("Worktree = %q, want /wt/b", w.Worktree)
	}
	if r, found := got["%4"]; !found || r.Role != RoleWorker || r.Crew == nil || r.Crew.Name != "c9" {
		t.Errorf("layout-1 worker pane %%4 = %+v (crew %+v)", r, r.Crew)
	}
	if r, found := got["%3"]; found {
		t.Errorf("same-named branch in repo C joined the crew: %+v", r)
	}
	if r := got[sessionKeyFor("sid-live-old")]; r.Crew == nil || r.Crew.Name != "c1" {
		t.Errorf("finished session in the worker's worktree not attributed: %+v", r)
	}
	if r, found := got[sessionKeyFor("sid-c")]; found {
		t.Errorf("session in repo C attributed to the crew: %+v", r)
	}
	if r := got[sessionKeyFor("sid-live")]; r.Crew == nil || r.Crew.Name != "c1" {
		t.Errorf("session named by a dispatch row's engine_session not attributed: %+v", r)
	}
}

// git writes a row's repo symlink-resolved: a worker in a symlinked repo must
// still join, so crewDir spells the bus resolved too, for the main checkout
// and for its worktrees alike.
func TestWorkerBusAgreesWithCrewDirOnASymlinkedRepo(t *testing.T) {
	real := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", real}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x")
	wt := filepath.Join(t.TempDir(), "wt")
	run("worktree", "add", "-q", "-b", "feat/x", wt)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	s := &CrewSource{crewDirs: map[string]string{}}
	main, tree := s.crewDir(link), s.crewDir(wt)
	if main != tree {
		t.Fatalf("one repo has two buses: %q (via symlink) and %q (worktree)", main, tree)
	}
	id := crewIdentity{crew: "c1", repo: filepath.Join(realDir(real), ".git")}
	if got := workerBus("/home/crew", "c1", id); got != tree {
		t.Errorf("workerBus = %q, want %q", got, tree)
	}
	if got := workerBus(main, "other", id); got != main {
		t.Errorf("another crew's row redirected the join to %q", got)
	}
}
