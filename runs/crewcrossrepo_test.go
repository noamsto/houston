package runs

import (
	"fmt"
	"os"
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

	wins := []tmux.WindowOptions{
		{Session: "h", Window: 1, CrewName: "dispatcher", GitRoot: "/wt/a", Branch: "main"},
		{Session: "h", Window: 2, Branch: branch, GitRoot: "/wt/b", CrewName: "violet"},
		{Session: "h", Window: 3, Branch: branch, GitRoot: "/wt/c"}, // same branch, another repo
	}
	panes := []tmux.PaneOptions{
		{PaneID: "%1", Target: "h:1", ClaudeStatus: "idle 1 "},
		{PaneID: "%2", Target: "h:2", ClaudeStatus: "processing 1 "},
		{PaneID: "%3", Target: "h:3", ClaudeStatus: "processing 1 "},
	}
	views := dispatcherOn(&fakeViews{views: map[string]crewview.Overview{busA: overviewOf(nil, viewWorker(branch, "working", "", 1))}}, busA, "c1", "%1", 0)
	sessions := fakeHookSessions{views: []hub.SessionView{
		{SessionID: "sid-live-old", Agent: hook.AgentClaude, State: hook.StateEnded, CWD: cwdB, GitBranch: branch},
		{SessionID: "sid-c", Agent: hook.AgentClaude, State: hook.StateEnded, CWD: cwdC, GitBranch: branch},
		{SessionID: "sid-live", Agent: hook.AgentClaude, State: hook.StateEnded, CWD: "/wt/gone"},
	}}
	s := crewScanner(map[string]string{
		"/wt/a": busA, "/wt/b": busB, "/wt/c": busC,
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

// git writes a row's repo symlink-resolved while a bus is built from the
// window's unresolved @git_root: a same-repo worker must still join.
func TestRepoBusOfFollowsASymlinkedRepo(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	bus := filepath.Join(link, "crew")
	id := crewIdentity{crew: "c1", repo: real}
	if got := repoBusOf("/home/crew", "c1", id, map[string]string{"/wt/a": bus}); got != bus {
		t.Errorf("repoBusOf = %q, want the known bus %q", got, bus)
	}
	if got := repoBusOf(bus, "c1", id, nil); got != filepath.Join(real, "crew") {
		t.Errorf("unknown repo bus = %q, want the row's spelling", got)
	}
	if got := repoBusOf(bus, "other", id, nil); got != bus {
		t.Errorf("another crew's row redirected the join to %q", got)
	}
}
