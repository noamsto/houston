package runs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/noamsto/houston/crewfeed"
	"github.com/noamsto/houston/crewview"
	"github.com/noamsto/houston/hook"
	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/tmux"
)

func TestSessionEpoch(t *testing.T) {
	tests := []struct {
		from string
		want int64
	}{
		{"worker:fix/412#s1788-42", 1788},
		{"worker:fix/412#s1", 1},
		{"worker:fix/412", 0},
		{"worker:a#sx-1", 0},
		{"worker:a#s-1", 0},
		{"worker:a#1788-42", 0},
		{"worker:a#s0-1", 0},
		{"role:fix/412:plan-critic", 0},
		{"dispatcher:c", 0},
		{"worker:feat/x#y#s99-1", 99},
	}
	for _, tc := range tests {
		if got := sessionEpoch(tc.from); got != tc.want {
			t.Errorf("sessionEpoch(%q) = %d, want %d", tc.from, got, tc.want)
		}
	}
}

func TestCrewDirFindsBusFromInsideAWorktree(t *testing.T) {
	// Worktree-per-branch is this project's mandated topology, and it is the
	// case that was broken: <worktree>/.git is a file, so the bus lives under
	// the main checkout's git dir, not the worktree's.
	main := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"commit", "-q", "--allow-empty", "-m", "seed"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = main
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git unavailable: %v %s", err, out)
		}
	}

	wt := filepath.Join(t.TempDir(), "wt")
	cmd := exec.Command("git", "worktree", "add", "-q", "-b", "feat/x", wt)
	cmd.Dir = main
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git worktree unavailable: %v %s", err, out)
	}

	busDir := filepath.Join(main, ".git", "crew")
	s := &CrewSource{crewDirs: map[string]string{}}
	if got := s.crewDir(wt); got != busDir {
		t.Fatalf("crewDir(worktree) = %q, want the main checkout's crew dir %q", got, busDir)
	}
}

func TestBusIdentitySeesAppendAfterCachedRead(t *testing.T) {
	bus := t.TempDir()
	writeEvents(t, bus, `{"ts":1000,"crew_id":"c1","kind":"dispatch","branch":"feat/x","engine_session":"s-1"}`+"\n")
	s := &CrewSource{events: newEventTails(fileCrew(map[string]string{"/wt": bus}))}
	tick := func() map[string]crewIdentity {
		s.events.advance(context.Background(), bus, "/wt", nil)
		return s.busIdentity(bus)
	}
	if ids := tick(); ids["feat/x"].engineSession != "s-1" {
		t.Fatalf("first read engineSession = %q, want s-1", ids["feat/x"].engineSession)
	}

	f, err := os.OpenFile(filepath.Join(bus, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"ts":1100,"crew_id":"c1","kind":"resume","branch":"feat/x","engine_session":"s-2"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	if ids := tick(); ids["feat/x"].engineSession != "s-2" {
		t.Fatalf("after append engineSession = %q, want s-2 — the cursor went stale", ids["feat/x"].engineSession)
	}
}

func TestTickCrewDeltasEvictsFinishedRunsAfterGrace(t *testing.T) {
	now := time.Now()
	const key = "crew/" + testBus + "/fix/412"
	current := map[string]Run{
		key: {Branch: "fix/412", State: StateDone, UpdatedAt: now.Add(-30 * time.Minute).Unix()},
	}
	seen := map[string]bool{key: true}

	deltas, newSeen := tickCrewDeltas(current, seen, now)

	var gone []Delta
	for _, d := range deltas {
		if d.Gone {
			gone = append(gone, d)
		}
	}
	if len(gone) != 1 {
		t.Fatalf("got %d Gone deltas, want exactly 1: %+v", len(gone), deltas)
	}
	if gone[0].Key != key {
		t.Errorf("Gone delta Key = %q, want %q verbatim — Registry.Apply matches on the key it was given", gone[0].Key, key)
	}
	if gone[0].Source != "crew" {
		t.Errorf("Gone delta Source = %q, want crew — Registry.Apply deletes r.layers[key][Source], so an empty Source silently no-ops eviction", gone[0].Source)
	}
	if newSeen[key] {
		t.Errorf("%s still present in the new seen set, want evicted", key)
	}
}

func TestTickCrewDeltasKeepsFreshlyFinishedRuns(t *testing.T) {
	now := time.Now()
	current := map[string]Run{
		"%307": {Branch: "fix/412", State: StateDone, UpdatedAt: now.Add(-1 * time.Minute).Unix()},
	}

	deltas, newSeen := tickCrewDeltas(current, map[string]bool{}, now)

	if len(deltas) != 1 || deltas[0].Gone {
		t.Fatalf("deltas = %+v, want one non-Gone delta for a freshly finished run", deltas)
	}
	if !newSeen["%307"] {
		t.Error("the pane key is missing from the new seen set, want present")
	}
}

func TestTickCrewDeltasKeepsAStaleReviewRun(t *testing.T) {
	now := time.Now()
	const key = "crew/" + testBus + "/fix/412"
	current := map[string]Run{
		key: {Branch: "fix/412", State: StateReview, UpdatedAt: now.Add(-7 * 24 * time.Hour).Unix()},
	}

	deltas, newSeen := tickCrewDeltas(current, map[string]bool{}, now)

	if len(deltas) != 1 || deltas[0].Gone {
		t.Fatalf("deltas = %+v, want one non-Gone delta — a stale review run is UI history, not evicted from the registry", deltas)
	}
	if !newSeen[key] {
		t.Errorf("%s missing from the new seen set, want present so it stays visible under All", key)
	}
}

func TestTickCrewDeltasNeverEvictsAQuietBlockedRun(t *testing.T) {
	now := time.Now()
	const key = "crew/" + testBus + "/fix/412"
	current := map[string]Run{
		key: {Branch: "fix/412", State: StateBlocked, UpdatedAt: now.Add(-24 * time.Hour).Unix()},
	}

	deltas, newSeen := tickCrewDeltas(current, map[string]bool{}, now)

	if len(deltas) != 1 || deltas[0].Gone {
		t.Fatalf("deltas = %+v, want one non-Gone delta — a quiet blocked run must never be evicted", deltas)
	}
	if !newSeen[key] {
		t.Errorf("%s missing from the new seen set, want present", key)
	}
}

func TestTickCrewDeltasKeepsADispatchedRunWithNoStatusYet(t *testing.T) {
	now := time.Now()
	const key = "crew/" + testBus + "/fix/412"
	current := map[string]Run{
		key: {Branch: "fix/412"},
	}

	deltas, newSeen := tickCrewDeltas(current, map[string]bool{}, now)

	if len(deltas) != 1 || deltas[0].Gone {
		t.Fatalf("deltas = %+v, want one non-Gone delta — a dispatch-only run has nothing to evict", deltas)
	}
	if !newSeen[key] {
		t.Errorf("%s missing from the new seen set, want present", key)
	}
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// testBus stands in for a bus directory in tests that never touch git.
const testBus = "/repo/.git/crew"

// testBusOf is the busOf a join test uses in place of CrewSource.crewDir:
// two worktrees of one repo share a bus, /other has its own, and anything
// else is unknown.
func testBusOf(root string) string {
	switch root {
	case "/wt/a", "/wt/b":
		return testBus
	case "/other":
		return "/other/.git/crew"
	}
	return ""
}

func agentPane(id, target string) tmux.PaneOptions {
	return tmux.PaneOptions{PaneID: id, Target: target, ClaudeStatus: "processing 1 "}
}

// agentPaneAt is agentPane with a controllable activity epoch (the second
// field of lazytmux's @claude_status), for exercising resolvePane's
// terminal-state timestamp rule. epoch 0 reproduces an unknown/missing epoch.
func agentPaneAt(id, target string, epoch int64) tmux.PaneOptions {
	status := "idle"
	if epoch != 0 {
		status = fmt.Sprintf("idle %d ", epoch)
	}
	return tmux.PaneOptions{PaneID: id, Target: target, ClaudeStatus: status}
}

func rolePane(id, target, role string) tmux.PaneOptions {
	return tmux.PaneOptions{PaneID: id, Target: target, ClaudeStatus: "waiting", CrewRole: role}
}

// piPane is an agent pane from the hooks-less side: agent-detect stamps
// @agent_screen ("<state> <epoch> [name=count ...]") instead of
// @claude_status, so the crew layer must recognize it as an agent pane too.
func piPane(id, target, state string, epoch int64) tmux.PaneOptions {
	return tmux.PaneOptions{PaneID: id, Target: target, AgentScreen: fmt.Sprintf("%s %d", state, epoch)}
}

// startAt is a procStartFunc that reports ts for every pid, for tests that
// don't care which pane's process was probed.
func startAt(ts int64) procStartFunc {
	return func(panePID int) int64 { return ts }
}

// startsByPID is a procStartFunc keyed by pane pid, for tests distinguishing
// which pane's process was probed.
func startsByPID(m map[int]int64) procStartFunc {
	return func(panePID int) int64 { return m[panePID] }
}

// noProbe fails the test if resolvePane's identity probe is ever called — for
// non-terminal cases, where it must not be reached.
func noProbe(t *testing.T) procStartFunc {
	return func(panePID int) int64 {
		t.Fatalf("procStart called with pid %d, want no probe on a non-terminal record", panePID)
		return 0
	}
}

// fakeHookSessions is a hookSessions whose Snapshot is pre-seeded, so tests
// exercise the crew join's engine-session gate without a real hub.
type fakeHookSessions struct {
	views []hub.SessionView
}

func (f fakeHookSessions) Snapshot() []hub.SessionView { return f.views }

func TestResolvePane(t *testing.T) {
	win := func(window int, branch, root string) tmux.WindowOptions {
		return tmux.WindowOptions{Session: "h", Window: window, Branch: branch, GitRoot: root}
	}

	tests := []struct {
		name     string
		wins     []tmux.WindowOptions
		panes    []tmux.PaneOptions
		wantPane string
		wantN    int
	}{
		{
			name:     "one candidate joins",
			wins:     []tmux.WindowOptions{win(1, "fix/412", "/wt/a")},
			panes:    []tmux.PaneOptions{agentPane("%307", "h:1")},
			wantPane: "%307",
			wantN:    1,
		},
		{
			name:  "no window on that branch",
			wins:  []tmux.WindowOptions{win(1, "main", "/wt/a")},
			panes: []tmux.PaneOptions{agentPane("%307", "h:1")},
			wantN: 0,
		},
		{
			name:  "two candidates are ambiguous",
			wins:  []tmux.WindowOptions{win(1, "fix/412", "/wt/a"), win(2, "fix/412", "/wt/b")},
			panes: []tmux.PaneOptions{agentPane("%307", "h:1"), agentPane("%308", "h:2")},
			wantN: 2,
		},
		{
			// Without the @claude_status clause the crew layer's Agent would
			// promote this shell into a listed run.
			name:  "the only pane is a shell",
			wins:  []tmux.WindowOptions{win(1, "fix/412", "/wt/a")},
			panes: []tmux.PaneOptions{{PaneID: "%9", Target: "h:1"}},
			wantN: 0,
		},
		{
			name:  "another bus holds the same branch name",
			wins:  []tmux.WindowOptions{win(1, "fix/412", "/other")},
			panes: []tmux.PaneOptions{agentPane("%307", "h:1")},
			wantN: 0,
		},
		{
			// A role grid puts the lead and its critic panes in the same
			// window; the lead here carries no @crew_role (the dispatcher's
			// real @crew_role=lead shape is TestResolvePaneJoinsTheGridLead).
			name: "role-grid panes don't make the join ambiguous",
			wins: []tmux.WindowOptions{win(1, "fix/412", "/wt/a")},
			panes: []tmux.PaneOptions{
				agentPane("%40", "h:1"),
				rolePane("%41", "h:1", "spec-critic"),
				rolePane("%42", "h:1", "plan-critic"),
			},
			wantPane: "%40",
			wantN:    1,
		},
		{
			name:  "an unknown root disqualifies its window",
			wins:  []tmux.WindowOptions{win(1, "fix/412", "/not/a/repo")},
			panes: []tmux.PaneOptions{agentPane("%307", "h:1")},
			wantN: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pane, n := resolvePane(testBus, "fix/412", "", 0, 0, "", nil, tc.wins, tc.panes, testBusOf, noProbe(t))
			if n != tc.wantN {
				t.Errorf("candidates = %d, want %d", n, tc.wantN)
			}
			if pane != tc.wantPane {
				t.Errorf("paneID = %q, want %q", pane, tc.wantPane)
			}
		})
	}
}

func TestResolvePaneJoinsTheGridLead(t *testing.T) {
	// A role grid's lead pane carries @crew_role=lead: it is the worker, so it
	// joins, while the critic panes in the same window still don't count.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	lead := func(status string) tmux.PaneOptions {
		return tmux.PaneOptions{PaneID: "%40", Target: "h:1", ClaudeStatus: status, CrewRole: "lead"}
	}
	critics := []tmux.PaneOptions{rolePane("%41", "h:1", "spec-critic"), rolePane("%42", "h:1", "plan-critic")}

	t.Run("non-terminal", func(t *testing.T) {
		panes := append([]tmux.PaneOptions{lead("processing 1 ")}, critics...)
		pane, n := resolvePane(testBus, "fix/412", StateRunning, 0, 0, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, noProbe(t))
		if n != 1 || pane != "%40" {
			t.Errorf("got (%q, %d), want (%%40, 1)", pane, n)
		}
	})

	t.Run("terminal", func(t *testing.T) {
		panes := append([]tmux.PaneOptions{lead("done 113 1")}, critics...)
		pane, n := resolvePane(testBus, "fix/412", StateDone, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(52))
		if n != 1 || pane != "%40" {
			t.Errorf("got (%q, %d), want (%%40, 1)", pane, n)
		}
	})
}

func TestResolvePaneKeepsTwoBusesApart(t *testing.T) {
	wins := []tmux.WindowOptions{
		{Session: "h", Window: 1, Branch: "main", GitRoot: "/wt/a"},
		{Session: "h", Window: 2, Branch: "main", GitRoot: "/other"},
	}
	panes := []tmux.PaneOptions{agentPane("%1", "h:1"), agentPane("%2", "h:2")}

	if pane, n := resolvePane(testBus, "main", "", 0, 0, "", nil, wins, panes, testBusOf, noProbe(t)); pane != "%1" || n != 1 {
		t.Errorf("bus A: got (%q, %d), want (%%1, 1) — the other bus's window must not count", pane, n)
	}
	if pane, n := resolvePane("/other/.git/crew", "main", "", 0, 0, "", nil, wins, panes, testBusOf, noProbe(t)); pane != "%2" || n != 1 {
		t.Errorf("bus B: got (%q, %d), want (%%2, 1)", pane, n)
	}
}

func TestResolvePaneTerminalStateSameSessionJoins(t *testing.T) {
	// The worker's own pane sits idle in its window after it finished — the
	// normal state until `crew reap` reclaims it. Pane epoch <= the terminal
	// record's timestamp means nothing touched the pane since: same session.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPaneAt("%307", "h:1", 100)}

	for _, state := range []State{StateDone, StateFailed} {
		pane, n := resolvePane(testBus, "fix/412", state, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
		if n != 1 || pane != "%307" {
			t.Errorf("state=%s: got (%q, %d), want (%%307, 1) — epoch <= record ts is the same session", state, pane, n)
		}
	}
}

func TestResolvePaneTerminalStateWithinGraceJoins(t *testing.T) {
	// The worker posts its terminal bus status and THEN ends its final turn,
	// so its own Stop hook stamps the pane's epoch seconds after the record
	// (observed +4s and +13s live). Inside the grace window it is still that
	// same finished session — join it, or the run splits into a history card
	// plus an anonymous live-pane card.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPaneAt("%307", "h:1", 113)}

	for _, state := range []State{StateDone, StateFailed} {
		pane, n := resolvePane(testBus, "fix/412", state, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
		if n != 1 || pane != "%307" {
			t.Errorf("state=%s: got (%q, %d), want (%%307, 1) — a pane stamped just after the record is the same session", state, pane, n)
		}
	}
}

func TestResolvePaneTerminalStateNewOccupantDoesNotJoin(t *testing.T) {
	// Issue #132's scenario: a new session took the pane after the old one
	// finished, and its first activity stamp lands beyond the grace window —
	// don't join the stale record onto it. The epoch is fixed, not derived from
	// terminalJoinGrace, so a too-large grace window fails this test.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPaneAt("%307", "h:1", 3700)}

	for _, state := range []State{StateDone, StateFailed} {
		pane, n := resolvePane(testBus, "fix/412", state, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
		if n != 0 || pane != "" {
			t.Errorf("state=%s: got (%q, %d), want (\"\", 0) — a newer pane epoch means a new occupant", state, pane, n)
		}
	}
}

func TestResolvePaneTerminalStateNewOccupantWithinGraceDoesNotJoin(t *testing.T) {
	// The grace window exists because the finished worker's own Stop hook
	// stamps the pane a few seconds after its bus record. It must not let a
	// genuinely new occupant in: an actively working pane (processing) within
	// the window is still issue #132's new session, not the finished worker.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{{PaneID: "%307", Target: "h:1", ClaudeStatus: "processing 130 "}}

	for _, state := range []State{StateDone, StateFailed} {
		pane, n := resolvePane(testBus, "fix/412", state, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
		if n != 0 || pane != "" {
			t.Errorf("state=%s: got (%q, %d), want (\"\", 0) — an actively working pane is a new occupant even inside grace", state, pane, n)
		}
	}
}

func TestResolvePaneTerminalStateIdleNewOccupantWithinGraceDoesNotJoin(t *testing.T) {
	// #158 — the finished pane's idle stamp and a new session's SessionStart
	// idle look the same; the engine's start time doesn't. The pane went idle
	// within grace (200), but its foreground engine started at 150, after the
	// record was written at 100 — too late to be the session that wrote it.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPaneAt("%307", "h:1", 200)}

	for _, state := range []State{StateDone, StateFailed} {
		pane, n := resolvePane(testBus, "fix/412", state, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(150))
		if n != 0 || pane != "" {
			t.Errorf("state=%s: got (%q, %d), want (\"\", 0) — an engine that started after the record is a new session", state, pane, n)
		}
	}
}

func TestResolvePaneJoinsPiPane(t *testing.T) {
	// A pi worker's pane carries @agent_screen and no @claude_status; the join
	// must recognize it as an agent pane, or the crew record splits into a
	// crew-only history card beside an anonymous live-pane card.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{piPane("%307", "h:1", "processing", 100)}

	pane, n := resolvePane(testBus, "fix/412", StateRunning, 0, 0, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, noProbe(t))
	if n != 1 || pane != "%307" {
		t.Errorf("got (%q, %d), want (%%307, 1) — a pi pane is an agent pane", pane, n)
	}
}

func TestResolvePanePiPaneTerminalIdentity(t *testing.T) {
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}

	// An at-rest pi session (agent-detect's idle) within grace is the finished
	// worker's own pane.
	t.Run("idle within grace joins", func(t *testing.T) {
		panes := []tmux.PaneOptions{piPane("%307", "h:1", "idle", 113)}
		pane, n := resolvePane(testBus, "fix/412", StateDone, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
		if n != 1 || pane != "%307" {
			t.Errorf("got (%q, %d), want (%%307, 1)", pane, n)
		}
	})

	// A working pi session within grace is a new occupant — rule 2, same as
	// the claude processing case.
	t.Run("processing within grace does not join", func(t *testing.T) {
		panes := []tmux.PaneOptions{piPane("%307", "h:1", "processing", 130)}
		pane, n := resolvePane(testBus, "fix/412", StateDone, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
		if n != 0 || pane != "" {
			t.Errorf("got (%q, %d), want (\"\", 0) — an actively working pi pane is a new occupant", pane, n)
		}
	})

	// A pi pane whose @agent_screen has no parseable epoch fails closed on a
	// terminal record.
	t.Run("unknown epoch does not join", func(t *testing.T) {
		panes := []tmux.PaneOptions{{PaneID: "%307", Target: "h:1", AgentScreen: "idle"}}
		pane, n := resolvePane(testBus, "fix/412", StateDone, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
		if n != 0 || pane != "" {
			t.Errorf("got (%q, %d), want (\"\", 0) — unknown @agent_screen epoch must fail closed", pane, n)
		}
	})
}

func TestResolvePaneTerminalStateUnknownEpochDoesNotJoin(t *testing.T) {
	// An unknown pane epoch (0) on a terminal record fails closed — identity
	// can't be confirmed either way.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPaneAt("%307", "h:1", 0)}

	for _, state := range []State{StateDone, StateFailed} {
		pane, n := resolvePane(testBus, "fix/412", state, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
		if n != 0 || pane != "" {
			t.Errorf("state=%s: got (%q, %d), want (\"\", 0) — unknown epoch must fail closed", state, pane, n)
		}
	}
}

func TestResolvePaneJoinsNonTerminal(t *testing.T) {
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPane("%307", "h:1")}

	// Non-terminal or zero state → join still works, regardless of epoch.
	for _, state := range []State{StateRunning, StateBlocked, StateReview, State("")} {
		pane, n := resolvePane(testBus, "fix/412", state, 0, 0, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, noProbe(t))
		if n != 1 {
			t.Errorf("state=%q: candidates = %d, want 1 — non-terminal must join", state, n)
		}
		if pane != "%307" {
			t.Errorf("state=%q: paneID = %q, want %%307", state, pane)
		}
	}
}

func TestResolvePaneZeroStateJoins(t *testing.T) {
	// Zero (empty) state means dispatch-only branch with no status yet —
	// join must proceed exactly as before.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "main", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPane("%1", "h:1")}

	pane, n := resolvePane(testBus, "main", "", 0, 0, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, noProbe(t))
	if n != 1 || pane != "%1" {
		t.Errorf("got (%q, %d), want (%%1, 1) — zero state on one branch must still join", pane, n)
	}
}

func TestResolvePaneTerminalSessionIdentity(t *testing.T) {
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPaneAt("%307", "h:1", 100)}

	tests := []struct {
		name    string
		start   int64
		session int64
		want    bool
	}{
		{"starts after the epoch", 60, 50, true},
		{"starts at the record", 100, 50, true},
		{"starts after the record", 101, 50, false},
		{"starts inside the slack before the epoch", 25, 50, true},
		{"starts before the epoch minus slack", 19, 50, false},
		{"unknown start", 0, 50, false},
		{"unknown session", 60, 0, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, state := range []State{StateDone, StateFailed} {
				pane, n := resolvePane(testBus, "fix/412", state, 100, tc.session, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(tc.start))
				got := n == 1 && pane == "%307"
				if got != tc.want {
					t.Errorf("state=%s start=%d session=%d: joined=%v, want %v", state, tc.start, tc.session, got, tc.want)
				}
			}
		})
	}
}

func TestResolvePaneTerminalEngineSessionIdentity(t *testing.T) {
	// #162: a /clear or /resume inside the same finished engine process starts
	// a new hook session id but leaves the process start time unchanged. When
	// the bus row names its engine session and the pane's hook session is
	// known, they must match; either side unknown falls back to the process
	// rule exactly.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{agentPaneAt("%307", "h:1", 100)}

	tests := []struct {
		name          string
		engineSession string
		paneSessions  map[string]hub.SessionView
		start         int64
		want          bool
	}{
		{"matching session joins", "sid-1", map[string]hub.SessionView{"%307": {SessionID: "sid-1"}}, 60, true},
		{"cleared session does not join", "sid-1", map[string]hub.SessionView{"%307": {SessionID: "sid-2"}}, 60, false},
		{"missing engine_session keeps process rule (joins)", "", map[string]hub.SessionView{"%307": {SessionID: "sid-2"}}, 60, true},
		{"missing engine_session keeps process rule (rejects)", "", map[string]hub.SessionView{"%307": {SessionID: "sid-2"}}, 150, false},
		{"unknown pane session keeps process rule (joins)", "sid-1", nil, 60, true},
		{"unknown pane session keeps process rule (rejects)", "sid-1", nil, 150, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, state := range []State{StateDone, StateFailed} {
				pane, n := resolvePane(testBus, "fix/412", state, 100, 50, tc.engineSession, tc.paneSessions, []tmux.WindowOptions{win}, panes, testBusOf, startAt(tc.start))
				got := n == 1 && pane == "%307"
				if got != tc.want {
					t.Errorf("state=%s: joined=%v, want %v", state, got, tc.want)
				}
			}
		})
	}
}

func TestResolvePaneTerminalPiNewOccupantDoesNotJoin(t *testing.T) {
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{piPane("%307", "h:1", "idle", 113)}

	pane, n := resolvePane(testBus, "fix/412", StateDone, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(150))
	if n != 0 || pane != "" {
		t.Errorf("got (%q, %d), want (\"\", 0) — a pi engine that started after the record is a new occupant", pane, n)
	}
}

func TestResolvePaneTerminalSiblingNewOccupantDoesNotMakeItAmbiguous(t *testing.T) {
	// The finished worker's own pane (%40, pid 1) sits idle alongside a brand
	// new occupant (%41, pid 2) that also went idle within grace. Only the
	// worker's engine started inside the session, so the join is unambiguous.
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	panes := []tmux.PaneOptions{
		{PaneID: "%40", Target: "h:1", ClaudeStatus: "idle 100 ", PanePID: 1},
		{PaneID: "%41", Target: "h:1", ClaudeStatus: "idle 150 ", PanePID: 2},
	}

	pane, n := resolvePane(testBus, "fix/412", StateDone, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startsByPID(map[int]int64{1: 60, 2: 150}))
	if n != 1 || pane != "%40" {
		t.Errorf("got (%q, %d), want (%%40, 1) — only the finished worker's own pane passes identity", pane, n)
	}
}

func TestScanRejectsStaleJoin(t *testing.T) {
	// Bus with a done status record: the worker ended, and — issue #132's
	// scenario — a new session has since taken over its pane (activity epoch
	// newer than the done record's timestamp).
	bus := t.TempDir()
	rec := `{"ts":1000,"crew_id":"c1","from":"worker:fix/412#s1","kind":"dispatch","branch":"fix/412","engine":"claude"}
{"ts":2000,"crew_id":"c1","from":"worker:fix/412#s1","kind":"status","body":{"state":"done"}}
`
	if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}

	s := crewScanner(
		map[string]string{"/wt/a": bus},
		viewsOn(bus, overviewOf(nil, viewWorker("fix/412", "done", "", 2))),
		[]tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}},
		[]tmux.PaneOptions{agentPaneAt("%307", "h:1", 999)},
	)

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}

	// The stale bus record must NOT join to the new occupant's pane.
	if r, found := got["%307"]; found {
		t.Errorf("run joined to pane %%307: %+v — a newer pane epoch means a new occupant", r)
	}

	// The run must appear under the crew/<bus>/<branch> fallback key.
	wantKey := "crew/" + bus + "/fix/412"
	r, found := got[wantKey]
	if !found {
		t.Fatalf("no run under %q — keys: %v", wantKey, keysOf(got))
	}
	if r.State != StateDone {
		t.Errorf("State = %s, want done", r.State)
	}
}

func TestScanJoinsTerminalRecordToItsOwnIdlePane(t *testing.T) {
	// Issue #132's regression case: the worker finished and its own pane
	// still sits idle in its window, untouched since — the normal state
	// until `crew reap` reclaims it. The run must still join to that pane,
	// not split into a stale history card plus an anonymous live-pane card.
	bus := t.TempDir()
	rec := `{"ts":1000,"crew_id":"c1","from":"worker:fix/412#s1","kind":"dispatch","branch":"fix/412","engine":"claude"}
{"ts":2000,"crew_id":"c1","from":"worker:fix/412#s1","kind":"status","body":{"state":"done"}}
`
	if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}

	s := crewScanner(
		map[string]string{"/wt/a": bus},
		viewsOn(bus, overviewOf(nil, viewWorker("fix/412", "done", "", 2))),
		[]tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}},
		[]tmux.PaneOptions{agentPaneAt("%307", "h:1", 2)},
	)
	s.procStart = startAt(1)

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}

	r, found := got["%307"]
	if !found {
		t.Fatalf("run did not join to pane %%307 — keys: %v, want the done record to join its own idle pane", keysOf(got))
	}
	if r.State != StateDone {
		t.Errorf("State = %s, want done", r.State)
	}

	wantKey := "crew/" + bus + "/fix/412"
	if _, found := got[wantKey]; found {
		t.Errorf("run also published under the fallback key %q — must not split into two cards", wantKey)
	}
}

func TestScanEngineSession(t *testing.T) {
	// #162: the bus row names its engine session; the pane's hook session must
	// match for a terminal join, so a /clear or /resume inside the same engine
	// process does not reattach the finished worker's record to the new session.
	bus := t.TempDir()
	rec := `{"ts":1000,"crew_id":"c1","from":"worker:fix/412#s1","kind":"dispatch","branch":"fix/412","engine":"claude","engine_session":"sid-1"}
{"ts":2000,"crew_id":"c1","from":"worker:fix/412#s1","kind":"status","body":{"state":"done"}}
`
	if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	wins := []tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}}
	now := time.Now().Unix()
	panes := []tmux.PaneOptions{{PaneID: "%307", Target: "h:1", ClaudeStatus: "idle 2 ", PanePID: 7, ServerPID: "4242", ServerStart: now - 3600}}
	view := func(sid string) hub.SessionView {
		return hub.SessionView{SessionID: sid, TmuxPane: "%307", TmuxServer: "4242", UpdatedAt: now, State: hook.StateWaiting}
	}

	t.Run("matching hook session joins", func(t *testing.T) {
		s := crewScanner(map[string]string{"/wt/a": bus}, viewsOn(bus, overviewOf(nil, viewWorker("fix/412", "done", "", 2))), wins, panes, fakeHookSessions{views: []hub.SessionView{view("sid-1")}})
		s.procStart = startAt(1)
		got, ok := s.scan()
		if !ok {
			t.Fatal("scan reported failure")
		}
		r, found := got["%307"]
		if !found {
			t.Fatalf("run did not join %%307 — keys: %v", keysOf(got))
		}
		if r.CrewSession != "sid-1" {
			t.Errorf("CrewSession = %q, want sid-1 from the bus identity", r.CrewSession)
		}
	})

	t.Run("cleared hook session does not join", func(t *testing.T) {
		s := crewScanner(map[string]string{"/wt/a": bus}, viewsOn(bus, overviewOf(nil, viewWorker("fix/412", "done", "", 2))), wins, panes, fakeHookSessions{views: []hub.SessionView{view("sid-2")}})
		s.procStart = startAt(1)
		got, ok := s.scan()
		if !ok {
			t.Fatal("scan reported failure")
		}
		if _, found := got["%307"]; found {
			t.Error("run joined %%307 despite a different hook session — a cleared session must not reattach")
		}
		if _, found := got["crew/"+bus+"/fix/412"]; !found {
			t.Fatalf("no fallback run — keys: %v", keysOf(got))
		}
	})
}

func TestScanRejectsIdleNewOccupantWithinGrace(t *testing.T) {
	// The production entry point for #158: a done status posted from
	// worker:fix/412#s1000-7 (session 1000) at ts 2000000 (UpdatedAt 2000)
	// left the worker's pane idle at epoch 2100 — within terminalJoinGrace of
	// the record — but the pane's foreground engine is what decides identity.
	bus := t.TempDir()
	rec := `{"ts":1000000,"crew_id":"c1","from":"worker:fix/412#s1000","kind":"dispatch","branch":"fix/412","engine":"claude"}
{"ts":2000000,"crew_id":"c1","from":"worker:fix/412#s1000-7","kind":"status","body":{"state":"done"}}
`
	if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	wins := []tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}}
	panes := []tmux.PaneOptions{{PaneID: "%307", Target: "h:1", ClaudeStatus: "idle 2100 ", PanePID: 4242}}

	t.Run("engine started after the record does not join", func(t *testing.T) {
		var gotPID int
		s := crewScanner(map[string]string{"/wt/a": bus}, viewsOn(bus, overviewOf(nil, viewWorker("fix/412", "done", "", 2000))), wins, panes)
		s.procStart = func(panePID int) int64 {
			gotPID = panePID
			return 2050
		}

		got, ok := s.scan()
		if !ok {
			t.Fatal("scan reported failure")
		}
		if gotPID != 4242 {
			t.Errorf("probe saw pid %d, want 4242", gotPID)
		}
		if _, found := got["%307"]; found {
			t.Error("joined to %307 despite the engine starting after the record")
		}
		wantKey := "crew/" + bus + "/fix/412"
		if _, found := got[wantKey]; !found {
			t.Fatalf("no run under %q — keys: %v", wantKey, keysOf(got))
		}
	})

	t.Run("engine started before the record joins", func(t *testing.T) {
		s := crewScanner(map[string]string{"/wt/a": bus}, viewsOn(bus, overviewOf(nil, viewWorker("fix/412", "done", "", 2000))), wins, panes)
		s.procStart = startAt(1500)

		got, ok := s.scan()
		if !ok {
			t.Fatal("scan reported failure")
		}
		if _, found := got["%307"]; !found {
			t.Fatalf("run did not join to %%307 — keys: %v", keysOf(got))
		}
	})
}

// writeBus creates a bus directory holding one dispatch record per branch: the
// identity side of a worker, whose state a test's view supplies.
func writeBus(t *testing.T, branches ...string) string {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	for _, br := range branches {
		fmt.Fprintf(&b, `{"ts":1000,"crew_id":"c1","kind":"dispatch","branch":%q,"engine":"claude"}`+"\n", br)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// busFixtureNow (ms) sits just after the 1000-ish bus timestamps writeBus and
// the inline fixtures use, so the stale-branch rule does not fire on them.
const busFixtureNow = 2000

// crewScanner builds a CrewSource whose bus lookup is pre-seeded, so scan()
// exercises the join without shelling out to git. views is crew's view per bus
// (nil lists no worker). procStart defaults to startAt(0) — unknown, so a
// terminal join fails closed unless a test overrides s.procStart. procs likewise knows no start time, so a crew with a
// pid file does not join its dispatcher pane unless a test overrides s.procs.
func crewScanner(dirs map[string]string, views crewViews, wins []tmux.WindowOptions, panes []tmux.PaneOptions, sessions ...hookSessions) *CrewSource {
	s := &CrewSource{
		client:   &fakeLister{steps: []fakeStep{{wins: wins, panes: panes}}},
		crewDirs: dirs,
		views:    views,

		procStart: startAt(0),
		procs:     fakeProcs{},
		now:       func() time.Time { return time.UnixMilli(busFixtureNow) },
	}
	s.events = newEventTails(fileCrew(dirs))
	if len(sessions) > 0 {
		s.sessions = sessions[0]
	}
	return s
}

// testViewGen is the generated_at of the views tests build; viewWorker derives
// age_sec from it, so a worker's UpdatedAt is exactly the time a test names.
const testViewGen = int64(4_000_000_000)

func viewWorker(branch, state, detail string, updatedAt int64) crewview.Worker {
	w := crewview.Worker{Crew: "c1", Branch: branch, Origin: crewview.OriginLocal, State: state, Engine: new("claude"), AgeSec: new(testViewGen - updatedAt)}
	if detail != "" {
		w.Detail = new(detail)
	}
	return w
}

func viewItem(kind, branch, message string) crewview.Item {
	return crewview.Item{ID: kind + ":c1:" + branch, Crew: "c1", Branch: branch, Origin: crewview.OriginLocal, Kind: kind, Message: message}
}

func overviewOf(items []crewview.Item, workers ...crewview.Worker) crewview.Overview {
	return crewview.Overview{SchemaVersion: 1, View: crewview.ViewOverview, GeneratedAt: testViewGen, Attention: items, Workers: workers}
}

// workingView lists each branch as a working c1 worker last stamped at 1 s,
// the time writeBus's dispatch rows carry.
func workingView(branches ...string) crewview.Overview {
	ov := overviewOf(nil)
	for _, b := range branches {
		ov.Workers = append(ov.Workers, viewWorker(b, "working", "", 1))
	}
	return ov
}

func workingOn(bus string, branches ...string) *fakeViews {
	return viewsOn(bus, workingView(branches...))
}

// blockedOn is a view of one worker asking its dispatcher, stamped at (unix s).
func blockedOn(bus, branch, detail string, at int64) *fakeViews {
	return viewsOn(bus, overviewOf([]crewview.Item{viewItem("blocked", branch, detail)}, viewWorker(branch, "blocked", detail, at)))
}

// dispatcherOn registers crew's dispatcher at pane (process pid, alive unless
// a probe says otherwise) in fv's view of bus, creating the view. Crew reports
// a dispatcher on its workers' rows, so a crew listing no worker gets a reaped
// anchor row to carry it.
func dispatcherOn(fv *fakeViews, bus, crew, pane string, pid int) *fakeViews {
	if fv.views == nil {
		fv.views = map[string]crewview.Overview{}
	}
	ov, ok := fv.views[bus]
	if !ok {
		ov = overviewOf(nil)
	}
	d := &crewview.Dispatcher{Where: "here", Pane: new(pane), PID: new(pid)}
	has := false
	ws := make([]crewview.Worker, len(ov.Workers))
	copy(ws, ov.Workers)
	for i := range ws {
		if ws[i].Crew == crew {
			ws[i].Dispatcher, has = d, true
		}
	}
	if !has {
		w := viewWorker("feat/anchor", "reaped", "", 1)
		w.Crew, w.Dispatcher = crew, d
		ws = append(ws, w)
	}
	ov.Workers = ws
	fv.views[bus] = ov
	return fv
}

func viewsOn(bus string, ov crewview.Overview) *fakeViews {
	return &fakeViews{views: map[string]crewview.Overview{bus: ov}}
}

// fakeViews is a crewViews over fixed views that records what scan asks of it.
type fakeViews struct {
	views       map[string]crewview.Overview // a bus absent here has no view
	status      map[string]crewview.Status   // zero reads ok when the bus has a view
	ensured     [][2]string                  // (bus, root) per Ensure call
	ensuredCrew [][3]string                  // (bus, root, crew) per EnsureCrew call
	retained    []map[string]bool
}

func (f *fakeViews) Ensure(bus, root string) { f.ensured = append(f.ensured, [2]string{bus, root}) }
func (f *fakeViews) EnsureCrew(bus, root, crew string) {
	f.ensuredCrew = append(f.ensuredCrew, [3]string{bus, root, crew})
}
func (f *fakeViews) Retain(buses map[string]bool) { f.retained = append(f.retained, buses) }

func (f *fakeViews) Latest(bus string) (crewview.Overview, crewview.Status, bool) {
	ov, ok := f.views[bus]
	st := f.status[bus]
	if ok && st.State == "" {
		st.State = crewview.StateOK
	}
	return ov, st, ok
}

func TestScanPublishesUnderTheJoinedPaneKey(t *testing.T) {
	bus := writeBus(t, "fix/412")
	s := crewScanner(
		map[string]string{"/wt/a": bus},
		workingOn(bus, "fix/412"),
		[]tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}},
		[]tmux.PaneOptions{agentPane("%307", "h:1")},
	)

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	r, found := got["%307"]
	if !found {
		t.Fatalf("no run under the pane key — keys %v", keysOf(got))
	}
	if r.Worktree != "/wt/a" {
		t.Errorf("Worktree = %q, want /wt/a — this string becomes the reply command's working directory", r.Worktree)
	}
	if r.CrewBus != bus {
		t.Errorf("CrewBus = %q, want %q", r.CrewBus, bus)
	}
}

func TestScanStampsProjectAndWorkerRole(t *testing.T) {
	bus := filepath.Join(t.TempDir(), "houston", ".git", "crew")
	if err := os.MkdirAll(bus, 0o755); err != nil {
		t.Fatal(err)
	}
	rec := `{"ts":1000,"crew_id":"c1","kind":"dispatch","branch":"fix/412","engine":"claude"}` + "\n"
	if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	s := crewScanner(
		map[string]string{"/wt/a": bus},
		workingOn(bus, "fix/412"),
		[]tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}},
		[]tmux.PaneOptions{agentPane("%307", "h:1")},
	)

	got, _ := s.scan()
	r := got["%307"]
	if r.Project != "houston" {
		t.Errorf("Project = %q, want houston — the repo owning the bus's .git", r.Project)
	}
	if r.Role != RoleWorker {
		t.Errorf("Role = %q, want worker", r.Role)
	}
}

// A worker's own "blocked" status posted to the bus is not a human prompt
// while a live dispatcher owns the crew: the dispatcher answers it.
func TestScanWorkerBlockedOnLiveDispatcherIsNotNeedsYou(t *testing.T) {
	bus := t.TempDir()
	statusTS := time.Now().Add(-60 * time.Second).UnixMilli()
	events := `{"ts":1000,"crew_id":"c1","kind":"dispatch","branch":"fix/412","engine":"claude"}` + "\n" +
		fmt.Sprintf(`{"ts":%d,"crew_id":"c1","from":"worker:fix/412#s1","kind":"status","body":{"state":"blocked","detail":"spec: which engine?"}}`, statusTS) + "\n"
	if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
	s := crewScanner(
		map[string]string{"/wt/a": bus},
		dispatcherOn(blockedOn(bus, "fix/412", "spec: which engine?", statusTS/1000), bus, "c1", "%1", 0),
		[]tmux.WindowOptions{
			{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"},
			{Session: "h", Window: 2, CrewName: "dispatcher"},
		},
		[]tmux.PaneOptions{
			agentPane("%307", "h:1"),
			{PaneID: "%1", Target: "h:2", ClaudeStatus: "idle 1 "},
		},
	)

	s.now = time.Now
	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	r, found := got["%307"]
	if !found {
		t.Fatalf("no run under the pane key — keys %v", keysOf(got))
	}
	if r.State == StateBlocked {
		t.Errorf("State = %q, want not blocked: the dispatcher is alive and owns the question", r.State)
	}
	if r.Question != nil {
		t.Errorf("Question = %+v, want none", r.Question)
	}
	if r.Crew == nil || r.Crew.Detail != "spec: which engine?" {
		t.Errorf("Crew = %+v, want Detail %q kept", r.Crew, "spec: which engine?")
	}
}

// With no dispatcher pane on record (a houston-minted crew, or one whose
// dispatcher is gone) nobody can answer the worker's question but the human.
func TestScanWorkerBlockedWithoutDispatcherNeedsYou(t *testing.T) {
	bus := t.TempDir()
	statusTS := time.Now().Add(-60 * time.Second).UnixMilli()
	events := `{"ts":1000,"crew_id":"c1","kind":"dispatch","branch":"fix/412","engine":"claude"}` + "\n" +
		fmt.Sprintf(`{"ts":%d,"crew_id":"c1","from":"worker:fix/412#s1","kind":"status","body":{"state":"blocked","detail":"spec: which engine?"}}`, statusTS) + "\n"
	if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
	s := crewScanner(
		map[string]string{"/wt/a": bus},
		blockedOn(bus, "fix/412", "spec: which engine?", statusTS/1000),
		[]tmux.WindowOptions{
			{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"},
			{Session: "h", Window: 2, CrewName: "dispatcher"},
		},
		[]tmux.PaneOptions{
			agentPane("%307", "h:1"),
			{PaneID: "%1", Target: "h:2", ClaudeStatus: "idle 1 "},
		},
	)

	s.now = time.Now
	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	r, found := got["%307"]
	if !found {
		t.Fatalf("no run under the pane key — keys %v", keysOf(got))
	}
	if r.State != StateBlocked {
		t.Errorf("State = %q, want blocked: no dispatcher can answer", r.State)
	}
	if r.Question == nil || r.Question.Via != "crew" || r.Question.Text != "spec: which engine?" {
		t.Errorf("Question = %+v, want the worker's question via crew", r.Question)
	}
}

func TestScanFallsBackWhenNoPaneJoins(t *testing.T) {
	t.Run("the only pane is a shell", func(t *testing.T) {
		bus := writeBus(t, "fix/412")
		s := crewScanner(
			map[string]string{"/wt/a": bus},
			workingOn(bus, "fix/412"),
			[]tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}},
			[]tmux.PaneOptions{{PaneID: "%9", Target: "h:1"}},
		)

		got, _ := s.scan()
		want := "crew/" + bus + "/fix/412"
		if _, found := got[want]; !found {
			t.Fatalf("no run under %q — keys %v", want, keysOf(got))
		}
		if _, found := got["%9"]; found {
			t.Error("the crew layer landed on a shell pane, which its Agent would promote into a listed run")
		}
		if got[want].Worktree != "/wt/a" {
			t.Errorf("Worktree = %q, want /wt/a — an unjoined branch still has a window", got[want].Worktree)
		}
	})

	t.Run("no window on that branch", func(t *testing.T) {
		bus := writeBus(t, "fix/412")
		s := crewScanner(
			map[string]string{"/wt/a": bus},
			workingOn(bus, "fix/412"),
			[]tmux.WindowOptions{{Session: "h", Window: 1, Branch: "main", GitRoot: "/wt/a"}},
			[]tmux.PaneOptions{agentPane("%1", "h:1")},
		)

		got, _ := s.scan()
		want := "crew/" + bus + "/fix/412"
		r, found := got[want]
		if !found {
			t.Fatalf("no run under %q — keys %v", want, keysOf(got))
		}
		// Deliberately not /wt/a: the root set comes only from live windows,
		// so falling back to one would hand this branch another worker's
		// checkout, and WORKER_TASK.md there outranks CREW_ID.
		if r.Worktree != "" {
			t.Errorf("Worktree = %q, want \"\" — no window carries this branch", r.Worktree)
		}
	})
}

func TestScanKeepsTwoBusesApart(t *testing.T) {
	busA := writeBus(t, "main")
	busB := writeBus(t, "main")
	s := crewScanner(
		map[string]string{"/wt/a": busA, "/other": busB},
		&fakeViews{views: map[string]crewview.Overview{busA: workingView("main"), busB: workingView("main")}},
		[]tmux.WindowOptions{
			{Session: "h", Window: 1, Branch: "main", GitRoot: "/wt/a"},
			{Session: "h", Window: 2, Branch: "main", GitRoot: "/other"},
		},
		nil,
	)

	got, _ := s.scan()
	keyA, keyB := "crew/"+busA+"/main", "crew/"+busB+"/main"
	if len(got) != 2 {
		t.Fatalf("%d runs, want 2 — two repos holding a main record must not collide: keys %v", len(got), keysOf(got))
	}
	if got[keyA].Worktree != "/wt/a" || got[keyB].Worktree != "/other" {
		t.Fatalf("worktrees crossed buses: %q and %q", got[keyA].Worktree, got[keyB].Worktree)
	}

	reg := NewRegistry(DefaultOrder)
	for key, r := range got {
		reg.Apply(Delta{Source: "crew", Key: key, Run: r})
	}
	snap := reg.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("Snapshot has %d runs, want 2: %+v", len(snap), snap)
	}
	if snap[0].ID == snap[1].ID {
		t.Errorf("both runs share the id %q", snap[0].ID)
	}
}

// errPaneLister answers the window query but fails the pane query, which is
// the half of the skip-the-tick rule the pane query added.
type errPaneLister struct{}

func (errPaneLister) ListWindowOptions() ([]tmux.WindowOptions, error) {
	return []tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}}, nil
}

func (errPaneLister) ListPaneOptions() ([]tmux.PaneOptions, error) {
	return nil, errors.New("tmux boom")
}

func TestScanSkipsTheTickOnAPaneQueryError(t *testing.T) {
	bus := writeBus(t, "fix/412")
	views := workingOn(bus, "fix/412")
	s := &CrewSource{client: errPaneLister{}, crewDirs: map[string]string{"/wt/a": bus}, views: views}
	if got, ok := s.scan(); ok {
		t.Fatalf("scan reported success with %v — a tmux error must skip the tick, not retire every branch", keysOf(got))
	}
	if len(views.ensured) != 0 || len(views.retained) != 0 {
		t.Errorf("Ensure %v Retain %v, want neither on a failed tmux query — Retain would stop every stream", views.ensured, views.retained)
	}
}

func TestTickCrewDeltasEmitsTheNewKeyBeforeTheOldGone(t *testing.T) {
	oldKey := "crew/" + testBus + "/fix/412"
	current := map[string]Run{"%307": {Branch: "fix/412", State: StateBlocked, UpdatedAt: time.Now().Unix()}}

	deltas, newSeen := tickCrewDeltas(current, map[string]bool{oldKey: true}, time.Now())

	if len(deltas) != 2 {
		t.Fatalf("deltas = %+v, want the new key's update and the old key's Gone", deltas)
	}
	if deltas[0].Gone || deltas[0].Key != "%307" {
		t.Fatalf("first delta = %+v, want the new key's update — a subscriber must never briefly hold neither key", deltas[0])
	}
	if !deltas[1].Gone || deltas[1].Key != oldKey {
		t.Fatalf("second delta = %+v, want Gone for %q", deltas[1], oldKey)
	}
	if newSeen[oldKey] {
		t.Error("the abandoned key is still in the new seen set")
	}
}

func TestKeyFlipBroadcastsTheNewRunThenRemovesTheOldID(t *testing.T) {
	oldKey := "crew/" + testBus + "/fix/412"
	blocked := Run{Agent: "claude", Branch: "fix/412", State: StateBlocked,
		Question: &Question{Text: "Keep the alias?", Via: "crew"}}

	reg := NewRegistry(DefaultOrder)
	reg.Apply(Delta{Source: "crew", Key: oldKey, Run: blocked})

	sub := reg.Subscribe()
	defer reg.Unsubscribe(sub)

	// The pane opened: scan() now resolves the same branch to %307.
	deltas, _ := tickCrewDeltas(map[string]Run{"%307": blocked}, map[string]bool{oldKey: true}, time.Now())
	for _, d := range deltas {
		reg.Apply(d)
	}

	first := <-sub
	if first.ID != idFor("%307") || first.Removed {
		t.Fatalf("first broadcast = %+v, want the new key's run", first)
	}
	second := <-sub
	if second.ID != idFor(oldKey) || !second.Removed {
		t.Fatalf("second broadcast = %+v, want Removed for the old id %q", second, idFor(oldKey))
	}
}

func TestPRNumberFromURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/x/y/pull/9":  "9",
		"https://github.com/x/y/pull/9x": "",
		"https://example.com/mr/9":       "",
		"https://github.com/x/y/pull/":   "",
	} {
		if got := prNumberFromURL(in); got != want {
			t.Errorf("prNumberFromURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRouteCrewQuestion(t *testing.T) {
	now := time.Unix(10_000, 0)
	blockedAt := func(ago time.Duration) crewBranch {
		return crewBranch{
			Run: Run{
				State:    StateBlocked,
				Question: &Question{Text: "which engine?", Via: "crew"},
				Crew:     &CrewRef{Name: "c1", Detail: "which engine?"},
			},
			blockedSince: now.Add(-ago).UnixMilli(),
		}
	}
	watchdog := crewBranch{Run: Run{
		State:    StateBlocked,
		Question: &Question{Text: crewWatchdogPromptNote, Via: "pane"},
		Crew:     &CrewRef{Name: "c1"},
	}}
	running := crewBranch{Run: Run{State: StateRunning, Crew: &CrewRef{Name: "c1"}}}

	cases := []struct {
		name         string
		b            crewBranch
		live         bool
		wantState    State
		wantQuestion bool
	}{
		{"live dispatcher, asked a minute ago", blockedAt(time.Minute), true, StateRunning, false},
		{"live dispatcher, silent past the window", blockedAt(crewDispatcherSilence + time.Minute), true, StateBlocked, true},
		{"live dispatcher, exactly at the window", blockedAt(crewDispatcherSilence), true, StateBlocked, true},
		{"no live dispatcher", blockedAt(time.Minute), false, StateBlocked, true},
		{"watchdog prompt, live dispatcher", watchdog, true, StateBlocked, true},
		{"watchdog prompt, no dispatcher", watchdog, false, StateBlocked, true},
		{"not blocked", running, true, StateRunning, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := routeCrewQuestion(c.b, c.live, now)
			if got.State != c.wantState {
				t.Errorf("State = %q, want %q", got.State, c.wantState)
			}
			if (got.Question != nil) != c.wantQuestion {
				t.Errorf("Question = %+v, want present=%v", got.Question, c.wantQuestion)
			}
			if c.b.Crew != nil && got.Crew != c.b.Crew {
				t.Errorf("Crew pointer changed — the routing must keep the card's detail")
			}
		})
	}

	t.Run("does not write through the cached branch", func(t *testing.T) {
		b := blockedAt(time.Minute)
		q := b.Question
		got := routeCrewQuestion(b, true, now)
		if got.Question != nil {
			t.Fatalf("Question = %+v, want nil", got.Question)
		}
		if b.Question != q || b.Question == nil || b.State != StateBlocked {
			t.Errorf("input mutated: State=%q Question=%+v", b.State, b.Question)
		}
		if got.Crew == nil || got.Crew.Detail != "which engine?" {
			t.Errorf("Crew = %+v, want Detail kept", got.Crew)
		}
	})
}

// dispatcherLive is a lookup in the tick's join, so it inherits every join
// rule; these cases pin the ones routing has always relied on plus the ids a
// crew report can carry.
func TestDispatcherLive(t *testing.T) {
	dispatcherWin := tmux.WindowOptions{Session: "h", Window: 2, CrewName: "dispatcher"}
	workerWin := tmux.WindowOptions{Session: "h", Window: 3, CrewName: "bronze"}
	claudePane := dispatcherPane("%1", "h:2")
	agentDetect := piPane("%1", "h:2", "idle", 1)
	agentDetect.PanePID = dispPanePID

	cases := []struct {
		name   string
		pane   *string // nil: crew reports no pane
		crewID string
		wins   []tmux.WindowOptions
		panes  []tmux.PaneOptions
		want   bool
	}{
		{"claude pane on a dispatcher window", new("%1"), "c1", []tmux.WindowOptions{dispatcherWin}, []tmux.PaneOptions{claudePane}, true},
		{"agent-detect pane", new("%1"), "c1", []tmux.WindowOptions{dispatcherWin}, []tmux.PaneOptions{agentDetect}, true},
		{"pane missing from the listing", new("%9"), "c1", []tmux.WindowOptions{dispatcherWin}, []tmux.PaneOptions{claudePane}, false},
		{"window is not a dispatcher", new("%1"), "c1", []tmux.WindowOptions{{Session: "h", Window: 2, CrewName: "bronze"}, workerWin}, []tmux.PaneOptions{claudePane}, false},
		{"no engine status", new("%1"), "c1", []tmux.WindowOptions{dispatcherWin}, []tmux.PaneOptions{{PaneID: "%1", Target: "h:2"}}, false},
		{"no pane reported", nil, "c1", []tmux.WindowOptions{dispatcherWin}, []tmux.PaneOptions{claudePane}, false},
		{"empty crew id", new("%1"), "", []tmux.WindowOptions{dispatcherWin}, []tmux.PaneOptions{claudePane}, false},
		{"surrounding whitespace", new("  %1\n"), "c1", []tmux.WindowOptions{dispatcherWin}, []tmux.PaneOptions{claudePane}, true},
		{"another crew", new("%1"), "c2", []tmux.WindowOptions{dispatcherWin}, []tmux.PaneOptions{claudePane}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ov := dispatcherOverview(crewDisp{crew: "c1", pane: c.pane, pid: new(dispPID)})
			joined := joinDispatchers(ov, c.wins, c.panes, nil, liveDispatcher())
			if got := dispatcherLive(joined, c.crewID); got != c.want {
				t.Errorf("dispatcherLive = %v, want %v (join %v)", got, c.want, joined)
			}
		})
	}
}

// A dispatcher crew reports (on its worker rows) gets the crew layer on its
// pane, which lists only beside the tmux layer.
func TestScanEmitsTheDispatcherLayer(t *testing.T) {
	bus := t.TempDir()
	wins := []tmux.WindowOptions{{Session: "h", Window: 2, CrewName: "dispatcher", GitRoot: "/wt/a"}}
	panes := []tmux.PaneOptions{dispatcherPane("%1", "h:2")}
	s := crewScanner(map[string]string{"/wt/a": bus}, dispatcherOn(&fakeViews{}, bus, "c1", "%1", dispPID), wins, panes)
	s.procs = liveDispatcher()

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	d, has := got["%1"]
	if !has {
		t.Fatalf("scan = %v, want the dispatcher pane", keysOf(got))
	}
	if d.Role != RoleDispatcher || d.Crew == nil || d.Crew.Name != "c1" || d.CrewBus != bus {
		t.Fatalf("dispatcher layer = %+v (crew %+v), want role dispatcher, crew c1, bus %q", d, d.Crew, bus)
	}
	if d.Agent != "" || d.State != "" || d.Question != nil || d.CrewSession != "" {
		t.Errorf("dispatcher layer carries an opinion it must leave to tmux/hooks: %+v", d)
	}

	reg := NewRegistry(DefaultOrder)
	reg.Apply(Delta{Source: "crew", Key: "%1", Run: d})
	if snap := reg.Snapshot(); len(snap) != 0 {
		t.Fatalf("a crew-only dispatcher key is listed: %+v", snap)
	}
	for _, td := range deltasFromTmux(wins, panes, func(string) string { return "houston" }) {
		reg.Apply(td)
	}
	snap := reg.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("Snapshot = %+v, want the one dispatcher run", snap)
	}
	r := snap[0]
	if r.Role != RoleDispatcher || r.Crew == nil || r.Crew.Name != "c1" || r.Crew.Codename != "dispatcher" {
		t.Errorf("composed run role %q crew %+v, want dispatcher with crew name c1 and the tmux codename", r.Role, r.Crew)
	}
	if r.CrewBus != bus || r.Project != "houston" {
		t.Errorf("composed CrewBus %q Project %q, want %q and houston", r.CrewBus, r.Project, bus)
	}
}

// One key holds one crew layer: a worker branch already joined to the pane
// keeps it.
func TestScanDispatcherJoinYieldsToAWorkerKey(t *testing.T) {
	bus := writeBus(t, "fix/412")
	s := crewScanner(
		map[string]string{"/wt/a": bus},
		dispatcherOn(workingOn(bus, "fix/412"), bus, "c1", "%307", 0),
		[]tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a", CrewName: "dispatcher"}},
		[]tmux.PaneOptions{agentPane("%307", "h:1")},
	)

	got, _ := s.scan()
	r, ok := got["%307"]
	if !ok {
		t.Fatalf("no run under the pane key — keys %v", keysOf(got))
	}
	if r.Role != RoleWorker || r.Branch != "fix/412" {
		t.Errorf("pane key holds role %q branch %q, want the worker", r.Role, r.Branch)
	}
}

// A crew whose dispatcher is gone — crew reports it dead or its process
// exited — cannot answer a worker's question: it reaches the human at once, and
// no dispatcher layer is emitted.
func TestScanWorkerQuestionWithAGoneDispatcher(t *testing.T) {
	cases := []struct {
		name    string
		alive   *bool // crew's verdict; nil: unknown
		probe   fakeProcs
		blocked bool
	}{
		{"live dispatcher", nil, liveDispatcher(), false},
		{"crew reports the dispatcher dead", new(false), liveDispatcher(), true},
		{"dispatcher process exited", nil, fakeProcs{dead: map[int]bool{dispPID: true}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bus := t.TempDir()
			statusTS := time.Now().Add(-60 * time.Second).UnixMilli()
			events := `{"ts":1000,"crew_id":"c1","kind":"dispatch","branch":"fix/412","engine":"claude"}` + "\n" +
				fmt.Sprintf(`{"ts":%d,"crew_id":"c1","from":"worker:fix/412#s1","kind":"status","body":{"state":"blocked","detail":"spec: which engine?"}}`, statusTS) + "\n"
			if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(events), 0o644); err != nil {
				t.Fatal(err)
			}
			views := dispatcherOn(blockedOn(bus, "fix/412", "spec: which engine?", statusTS/1000), bus, "c1", "%1", dispPID)
			views.views[bus].Workers[0].Dispatcher.Alive = c.alive
			worker := agentPane("%307", "h:1")
			s := crewScanner(
				map[string]string{"/wt/a": bus},
				views,
				[]tmux.WindowOptions{
					{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"},
					{Session: "h", Window: 2, CrewName: "dispatcher"},
				},
				[]tmux.PaneOptions{worker, dispatcherPane("%1", "h:2")},
			)
			s.procs = c.probe
			s.now = time.Now

			got, _ := s.scan()
			r := got["%307"]
			if blocked := r.State == StateBlocked && r.Question != nil; blocked != c.blocked {
				t.Errorf("worker State %q Question %+v, want blocked=%v", r.State, r.Question, c.blocked)
			}
			if _, joined := got["%1"]; joined == c.blocked {
				t.Errorf("dispatcher layer present = %v, want %v", joined, !c.blocked)
			}
		})
	}
}

// Every resolved bus is advanced once per scan, including one whose
// events.jsonl does not exist yet, so its feed has an epoch from the start.
func TestScanAdvancesTheFeedForEveryBus(t *testing.T) {
	logged := writeBus(t, "fix/412")
	bare := t.TempDir()
	s := crewScanner(
		map[string]string{"/wt/a": logged, "/wt/a2": logged, "/wt/b": bare},
		nil,
		[]tmux.WindowOptions{
			{Session: "h", Window: 1, GitRoot: "/wt/a"},
			{Session: "h", Window: 2, GitRoot: "/wt/a2"},
			{Session: "h", Window: 3, GitRoot: "/wt/b"},
		},
		nil,
	)
	s.feed = crewfeed.NewStore()

	if _, ok := s.scan(); !ok {
		t.Fatal("scan reported failure")
	}
	for _, bus := range []string{logged, bare} {
		if _, ok := s.feed.Epoch(bus, "c1"); !ok {
			t.Errorf("bus %s was not advanced", bus)
		}
	}
	p, err := s.feed.Page(logged, "c1", 0, 0)
	if err != nil || len(p.Entries) != 1 || p.Entries[0].Branch != "fix/412" {
		t.Errorf("logged bus page = %+v, %v; want the one dispatch entry", p, err)
	}
	p, err = s.feed.Page(bare, "c1", 0, 0)
	if err != nil || len(p.Entries) != 0 || p.Epoch == "" {
		t.Errorf("bare bus page = %+v, %v; want an empty page with an epoch", p, err)
	}
}

func TestBusCodenameYieldsToTmux(t *testing.T) {
	r := NewRegistry(DefaultOrder)
	r.Apply(Delta{Source: "tmux", Key: "%1", Run: Run{Agent: "claude", Crew: &CrewRef{Codename: "Ferris", Color: "#ff0000"}}})
	r.Apply(Delta{Source: "crew", Key: "%1", Run: Run{Crew: &CrewRef{Name: "c1", Codename: "brick", Color: "#af5f5f"}}})

	got := firstRun(t, r).Crew
	if got.Codename != "Ferris" || got.Color != "#ff0000" {
		t.Errorf("Crew = %+v, want tmux's codename and colour to win", got)
	}
}

func TestScanSetsCrewHomeFromTheBusNamingTheCrew(t *testing.T) {
	mk := func(name string) string {
		bus := filepath.Join(t.TempDir(), name, ".git", "crew")
		if err := os.MkdirAll(bus, 0o755); err != nil {
			t.Fatal(err)
		}
		return bus
	}
	log := func(bus, crew, branch string) {
		f, err := os.OpenFile(filepath.Join(bus, "events.jsonl"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		_, _ = fmt.Fprintf(f, `{"ts":1,"crew_id":%q,"kind":"dispatch","branch":%q,"engine":"claude"}`+"\n", crew, branch)
	}
	busA, busB := mk("alpha"), mk("beta")
	log(busA, "c1", "on-a")
	log(busB, "c2", "on-b")
	// A crew named in both buses' logs has no home.
	log(busA, "shared", "sh-a")
	log(busB, "shared", "sh-b")
	worker := func(crew, branch string) crewview.Worker {
		w := viewWorker(branch, "working", "", 1)
		w.Crew = crew
		return w
	}
	views := &fakeViews{views: map[string]crewview.Overview{
		busA: overviewOf(nil, worker("c1", "on-a"), worker("shared", "sh-a")),
		busB: overviewOf(nil, worker("c2", "on-b"), worker("shared", "sh-b")),
	}}

	s := crewScanner(map[string]string{"/a": busA, "/b": busB}, views,
		[]tmux.WindowOptions{{Session: "h", Window: 1, GitRoot: "/a"}, {Session: "h", Window: 2, GitRoot: "/b"}}, nil)
	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	home := func(branch string) string {
		for _, r := range got {
			if r.Branch == branch {
				return r.Crew.Home
			}
		}
		t.Fatalf("no run for %q: %v", branch, keysOf(got))
		return ""
	}
	for branch, want := range map[string]string{"on-a": "alpha", "on-b": "beta", "sh-a": "", "sh-b": ""} {
		if h := home(branch); h != want {
			t.Errorf("%s home = %q, want %q", branch, h, want)
		}
	}
}

func statusRow(ts int64, branch, state string) string {
	return fmt.Sprintf(`{"ts":%d,"crew_id":"c1","from":"worker:%s#s1","kind":"status","body":{"state":%q}}`+"\n", ts, branch, state)
}

func watchdogRow(ts int64, branch, detail string) string {
	return fmt.Sprintf(`{"ts":%d,"crew_id":"c1","from":"worker:%s#s1","kind":"status","body":{"state":"blocked","source":"watchdog","detail":%q}}`+"\n", ts, branch, detail)
}

func dispatchRow(ts int64, branch string) string {
	return fmt.Sprintf(`{"ts":%d,"crew_id":"c1","kind":"dispatch","branch":%q,"engine":"claude"}`+"\n", ts, branch)
}

func writeEvents(t *testing.T, bus, events string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(bus, "events.jsonl"), []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanListsNoBranchMissingFromTheView(t *testing.T) {
	bus := t.TempDir()
	writeEvents(t, bus, dispatchRow(1000, "fix/412")+statusRow(1100, "fix/412", "working")+dispatchRow(1000, "fix/413"))
	wins := []tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}}
	s := crewScanner(map[string]string{"/wt/a": bus}, workingOn(bus, "fix/413"), wins, nil)

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	if len(got) != 1 || got["crew/"+bus+"/fix/413"].Branch != "fix/413" {
		t.Errorf("scan listed %v, want only fix/413 — a bus branch crew's view leaves out is not listed", keysOf(got))
	}
}

func TestTickCrewDeltasGoneWhenAWorkerLeavesTheView(t *testing.T) {
	bus := writeBus(t, "fix/412")
	key := "crew/" + bus + "/fix/412"
	wins := []tmux.WindowOptions{{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}}
	views := workingOn(bus, "fix/412")
	s := crewScanner(map[string]string{"/wt/a": bus}, views, wins, nil)

	first, _ := s.scan()
	_, seen := tickCrewDeltas(first, map[string]bool{}, time.UnixMilli(busFixtureNow))
	if !seen[key] {
		t.Fatalf("first tick did not see %q: %v", key, seen)
	}

	views.views[bus] = workingView()
	second, _ := s.scan()
	deltas, _ := tickCrewDeltas(second, seen, time.UnixMilli(busFixtureNow))
	if len(deltas) != 1 || !deltas[0].Gone || deltas[0].Key != key {
		t.Errorf("deltas = %+v, want one Gone for %q", deltas, key)
	}
}

func TestCrewRunAbandoned(t *testing.T) {
	now := time.UnixMilli(1_000_000_000_000).Add(24 * time.Hour)
	old := now.Add(-crewStaleAfter - time.Minute).UnixMilli()
	recent := now.Add(-time.Hour).UnixMilli()
	branch := func(state State, last int64) crewBranch {
		return crewBranch{Run: Run{State: state}, lastActivity: last}
	}
	silent := func(state State, last int64) crewBranch {
		b := branch(state, last)
		b.workerSilent = true
		return b
	}
	tests := []struct {
		name                string
		b                   crewBranch
		windowless, dispAlv bool
		want                bool
	}{
		{"old and windowless", branch(StateRunning, old), true, false, true},
		{"recent", branch(StateRunning, recent), true, false, false},
		{"no activity timestamp", branch(StateRunning, 0), true, false, false},
		{"dispatcher alive", branch(StateRunning, old), true, true, false},
		{"dispatcher alive, worker silent, old", silent(StateRunning, old), true, true, true},
		{"dispatcher alive, worker silent, recent", silent(StateRunning, recent), true, true, false},
		{"dispatcher alive, worker silent, blocked", silent(StateBlocked, old), true, true, false},
		{"has a pane", branch(StateRunning, old), false, false, false},
		{"blocked", branch(StateBlocked, old), true, false, false},
	}
	for _, tc := range tests {
		if got := crewRunAbandoned(tc.b, tc.windowless, tc.dispAlv, now); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestScanDropsALongSilentWindowlessBranch(t *testing.T) {
	const t0 = int64(1_000_000_000_000)
	wins := []tmux.WindowOptions{{Session: "h", Window: 1, Branch: "other", GitRoot: "/wt/a"}}
	write := func(bus string) {
		writeEvents(t, bus, dispatchRow(t0, "fix/412")+statusRow(t0+1000, "fix/412", "working"))
	}
	registered := false // crew reports c1's dispatcher at %1
	scanAt := func(bus string, age time.Duration, panes []tmux.PaneOptions, wins []tmux.WindowOptions) map[string]Run {
		views := viewsOn(bus, overviewOf(nil, viewWorker("fix/412", "working", "", (t0+1000)/1000)))
		if registered {
			dispatcherOn(views, bus, "c1", "%1", 0)
		}
		s := crewScanner(map[string]string{"/wt/a": bus}, views, wins, panes)
		s.now = func() time.Time { return time.UnixMilli(t0 + 1000).Add(age) }
		got, ok := s.scan()
		if !ok {
			t.Fatal("scan reported failure")
		}
		return got
	}

	bus := t.TempDir()
	write(bus)
	key := "crew/" + bus + "/fix/412"
	if _, found := scanAt(bus, crewStaleAfter+time.Minute, nil, wins)[key]; found {
		t.Error("a windowless branch silent past crewStaleAfter is still listed")
	}
	if _, found := scanAt(bus, time.Hour, nil, wins)[key]; !found {
		t.Error("a recently active windowless branch was dropped")
	}

	registered = true
	withDispatcher := append(wins, tmux.WindowOptions{Session: "h", Window: 2, CrewName: "dispatcher"})
	panes := []tmux.PaneOptions{{PaneID: "%1", Target: "h:2", ClaudeStatus: "idle 1 "}}
	if _, found := scanAt(bus, crewStaleAfter+time.Minute, panes, withDispatcher)[key]; !found {
		t.Error("a branch whose dispatcher is alive was dropped")
	}
}

func TestScanDropsAFinishedWorkerUnderALiveDispatcher(t *testing.T) {
	const (
		t0     = int64(1_000_000_000_000)
		branch = "feat/303"
	)
	finished := statusRow(t0, branch, "pr_open") + statusRow(t0+1000, branch, "done") +
		fmt.Sprintf(`{"kind":"release","branch":%q,"ts":%d}`+"\n", branch, t0+2000) +
		fmt.Sprintf(`{"kind":"claim","branch":%q,"ts":%d}`+"\n", branch, t0+3000) +
		dispatchRow(t0+4000, branch) +
		watchdogRow(t0+5000, branch, "stalled: no output for 300s")
	asking := dispatchRow(t0, branch) + fmt.Sprintf(
		`{"ts":%d,"crew_id":"c1","from":"worker:%s#s1","kind":"status","body":{"state":"blocked","detail":"need a decision"}}`+"\n",
		t0+1000, branch)

	stalled := overviewOf([]crewview.Item{viewItem("stall", branch, "stalled: no output for 300s")},
		viewWorker(branch, "blocked", "", (t0+5000)/1000))
	blocked := overviewOf([]crewview.Item{viewItem("blocked", branch, "need a decision")},
		viewWorker(branch, "blocked", "need a decision", (t0+1000)/1000))

	tests := []struct {
		name      string
		events    string
		view      crewview.Overview
		lastTS    int64
		age       time.Duration
		wantFound bool
	}{
		{"finished, watchdog-only tail, past the stale window", finished, stalled, t0 + 5000, crewStaleAfter + time.Minute, false},
		{"finished, watchdog-only tail, recent", finished, stalled, t0 + 5000, time.Hour, true},
		{"worker's own blocked question, recent", asking, blocked, t0 + 1000, 2 * time.Minute, true},
		{"worker's own blocked question, past the stale window", asking, blocked, t0 + 1000, crewStaleAfter + time.Minute, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bus := t.TempDir()
			writeEvents(t, bus, tc.events)
			wins := []tmux.WindowOptions{
				{Session: "h", Window: 1, Branch: "other", GitRoot: "/wt/a"},
				{Session: "h", Window: 2, CrewName: "dispatcher"},
			}
			panes := []tmux.PaneOptions{{PaneID: "%1", Target: "h:2", ClaudeStatus: "idle 1 "}}
			s := crewScanner(map[string]string{"/wt/a": bus}, dispatcherOn(viewsOn(bus, tc.view), bus, "c1", "%1", 0), wins, panes)
			s.now = func() time.Time { return time.UnixMilli(tc.lastTS).Add(tc.age) }

			got, ok := s.scan()
			if !ok {
				t.Fatal("scan reported failure")
			}
			r, found := got["crew/"+bus+"/"+branch]
			if found != tc.wantFound {
				t.Fatalf("listed = %v, want %v; keys %v", found, tc.wantFound, keysOf(got))
			}
			if found && tc.events == finished && (r.State != StateRunning || r.Attention != AttentionStuck) {
				t.Errorf("State = %q Attention = %q, want running and stuck", r.State, r.Attention)
			}
		})
	}
}

func TestScanKeepsAStaleWindowlessWorkerWhoseDispatcherIsJoinedOnAnotherBus(t *testing.T) {
	const t0 = int64(1_000_000_000_000)
	busA, busB := t.TempDir(), t.TempDir()
	writeEvents(t, busB, dispatchRow(t0, "fix/412")+statusRow(t0+1000, "fix/412", "working"))
	wins := []tmux.WindowOptions{
		{Session: "h", Window: 1, Branch: "other", GitRoot: "/wt/a"},
		{Session: "h", Window: 3, Branch: "other2", GitRoot: "/wt/b"},
		{Session: "h", Window: 2, CrewName: "dispatcher"},
	}
	panes := []tmux.PaneOptions{{PaneID: "%1", Target: "h:2", ClaudeStatus: "idle 1 "}}
	views := dispatcherOn(&fakeViews{views: map[string]crewview.Overview{busB: overviewOf(nil, viewWorker("fix/412", "working", "", (t0+1000)/1000))}}, busA, "c1", "%1", 0)
	s := crewScanner(map[string]string{"/wt/a": busA, "/wt/b": busB}, views, wins, panes)
	s.now = func() time.Time { return time.UnixMilli(t0 + 1000).Add(crewStaleAfter + time.Minute) }

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	if _, found := got["crew/"+busB+"/fix/412"]; !found {
		t.Errorf("worker dropped although its crew's dispatcher is joined on another bus; keys %v", keysOf(got))
	}
}

func finishedJoinedWorker(now time.Time) Run {
	return Run{
		Agent: "claude", State: StateDone, Attention: AttentionDone, AttentionNote: "n",
		Role: RoleWorker, Project: "houston", Branch: "fix/412", Worktree: "/wt/a",
		CrewBus: testBus, CrewSession: "sess",
		PR:       &PRRef{Number: "9", URL: "https://github.com/x/y/pull/9"},
		Question: &Question{Text: "q", Via: "crew"},
		Crew: &CrewRef{
			Name: "c1", Codename: "mauve", Color: "#d75f87", Title: "fix it", Tier: "standard",
			Model: "sonnet", Detail: "all done", Sessions: 2, Home: "houston",
			Attention:  []CrewAttention{{ID: "merge_ready:c1:fix/412", Kind: "merge_ready", Severity: "info", Message: "ready"}},
			ViewNotice: "n",
		},
		Since: now.Add(-time.Hour).Unix(), UpdatedAt: now.Add(-30 * time.Minute).Unix(),
		Stale: true,
	}
}

func TestTickCrewDeltasKeepsIdentityOfAnEvictedPaneKeyedRun(t *testing.T) {
	now := time.Now()
	in := finishedJoinedWorker(now)
	deltas, newSeen := tickCrewDeltas(map[string]Run{"%307": in}, map[string]bool{"%307": true}, now)

	if len(deltas) != 1 || deltas[0].Gone || deltas[0].Key != "%307" || deltas[0].Source != "crew" {
		t.Fatalf("deltas = %+v, want one crew update for %%307", deltas)
	}
	if !newSeen["%307"] {
		t.Error("%307 missing from the new seen set")
	}
	got := deltas[0].Run
	if got.State != "" || got.Attention != "" || got.AttentionNote != "" || got.Question != nil ||
		got.UpdatedAt != 0 || got.Since != 0 || got.Crew.Detail != "" || got.Stale {
		t.Errorf("identity layer kept status fields: %+v", got)
	}
	if got.Agent != "claude" || got.Role != RoleWorker || got.Project != "houston" || got.Branch != "fix/412" ||
		got.Worktree != "/wt/a" || got.CrewBus != testBus || got.CrewSession != "sess" ||
		got.PR == nil || got.PR.Number != "9" {
		t.Errorf("identity layer lost identity fields: %+v", got)
	}
	want := *in.Crew
	want.Detail, want.Attention, want.ViewNotice = "", nil, ""
	if !reflect.DeepEqual(*got.Crew, want) {
		t.Errorf("Crew = %+v, want %+v", *got.Crew, want)
	}
	if in.Crew.Detail != "all done" || len(in.Crew.Attention) != 1 || in.Crew.ViewNotice != "n" {
		t.Error("identityOnly mutated the input's shared CrewRef")
	}
}

func TestTickCrewDeltasDropsAFinishedRemoteRun(t *testing.T) {
	now := time.Now()
	key := CrewRemoteKey("c1", "fix/412")
	deltas, newSeen := tickCrewDeltas(map[string]Run{key: finishedJoinedWorker(now)}, map[string]bool{key: true}, now)
	if len(deltas) != 1 || !deltas[0].Gone || deltas[0].Key != key || newSeen[key] {
		t.Errorf("deltas = %+v, want Gone for %q — a remote row has no pane to keep identity on", deltas, key)
	}
}

func TestTickCrewDeltasStillEvictsAWindowlessFinishedRun(t *testing.T) {
	now := time.Now()
	key := "crew/" + testBus + "/fix/412"
	deltas, _ := tickCrewDeltas(map[string]Run{key: finishedJoinedWorker(now)}, map[string]bool{key: true}, now)
	if len(deltas) != 1 || !deltas[0].Gone || deltas[0].Key != key {
		t.Errorf("deltas = %+v, want Gone for %q", deltas, key)
	}
}

func TestEvictedJoinedWorkerKeepsCrewIdentityWithoutCrewAttention(t *testing.T) {
	now := time.Now()
	reg := NewRegistry(DefaultOrder)
	reg.Apply(Delta{Source: "tmux", Key: "%307", Run: Run{
		Agent: "claude", State: StateIdle, Branch: "fix/412", UpdatedAt: now.Unix(),
		Tmux: &TmuxRef{PaneID: "%307"},
	}})
	deltas, _ := tickCrewDeltas(map[string]Run{"%307": finishedJoinedWorker(now)}, nil, now)
	for _, d := range deltas {
		reg.Apply(d)
	}

	var got *Run
	for _, r := range reg.Snapshot() {
		if r.Tmux != nil && r.Tmux.PaneID == "%307" {
			got = &r
		}
	}
	if got == nil {
		t.Fatal("pane run missing from the snapshot")
	}
	if got.Crew == nil || got.Crew.Name != "c1" || got.Project != "houston" || got.Role != RoleWorker {
		t.Errorf("composed run lost crew identity: crew=%+v project=%q role=%q", got.Crew, got.Project, got.Role)
	}
	if got.Attention == AttentionDone || got.Attention == AttentionStuck || got.State != StateIdle {
		t.Errorf("composed run state=%q attention=%q, want the live idle state and no crew attention", got.State, got.Attention)
	}
}

// crew's golden view over one bus: local workers key on their joined pane or
// crew/<bus>/<branch>, remote and peer rows on CrewRemoteKey.
func TestScanGoldenView(t *testing.T) {
	v := goldenView(t)
	bus := filepath.Join(t.TempDir(), "houston", ".git", "crew")
	if err := os.MkdirAll(bus, 0o755); err != nil {
		t.Fatal(err)
	}
	writeEvents(t, bus, `{"ts":1000,"crew_id":"c1","kind":"dispatch","branch":"feat/a","engine":"claude","engine_session":"sid-a"}`+"\n")
	wins := []tmux.WindowOptions{
		{Session: "h", Window: 1, Branch: "feat/a", GitRoot: "/wt/a"},
		{Session: "h", Window: 2, Branch: "feat/c", GitRoot: "/wt/a"},
	}
	panes := []tmux.PaneOptions{agentPane("%1", "h:1"), agentPane("%2", "h:2")}
	s := crewScanner(map[string]string{"/wt/a": bus}, viewsOn(bus, v), wins, panes)
	s.now = func() time.Time { return time.Unix(v.GeneratedAt, 0) }

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	want := []string{"%1", "%2"}
	for _, b := range []string{"feat/b", "feat/d", "feat/e", "feat/f", "feat/g", "feat/h", "feat/j"} {
		want = append(want, "crew/"+bus+"/"+b)
	}
	for _, b := range []string{"feat/p", "feat/q", "feat/r"} {
		want = append(want, CrewRemoteKey("c1", b))
	}
	if keys := keysOf(got); !reflect.DeepEqual(slices.Sorted(slices.Values(keys)), slices.Sorted(slices.Values(want))) {
		t.Fatalf("keys = %v, want %v", slices.Sorted(slices.Values(keys)), slices.Sorted(slices.Values(want)))
	}

	a := got["%1"]
	if a.Branch != "feat/a" || a.Role != RoleWorker || a.CrewBus != bus || a.Project != "houston" ||
		a.Worktree != "/wt/a" || a.CrewSession != "sid-a" || a.State != StateRunning || len(a.Crew.Attention) != 1 {
		t.Errorf("feat/a = %+v crew %+v", a, a.Crew)
	}
	if c := got["%2"]; c.Branch != "feat/c" || c.State != StateBlocked || c.Question == nil {
		t.Errorf("feat/c = %+v, want blocked with its question (no dispatcher to answer)", c)
	}
	r := got[CrewRemoteKey("c1", "feat/r")]
	if r.Role != RoleWorker || r.CrewBus != bus || r.Project != "houston" || r.Worktree != "" ||
		r.Crew.Origin != crewview.OriginRemote || r.Crew.Host != "halo" {
		t.Errorf("feat/r = %+v crew %+v, want a remote worker carrying the reporting bus and no worktree", r, r.Crew)
	}
}

// The dispatcher run carries crew's view: its errors as the notice and the
// crew's own items. Crew's overview is also where the dispatcher's pane comes
// from, so a view that is unsupported or unavailable (or not up yet) lists no
// dispatcher run at all: the pane stays with the tmux and hook layers.
func TestScanCarriesTheViewOnTheDispatcherRun(t *testing.T) {
	scan := func(t *testing.T, views func(bus string) *fakeViews) map[string]Run {
		t.Helper()
		bus := writeBus(t, "feat/a")
		wins := []tmux.WindowOptions{{Session: "h", Window: 2, CrewName: "dispatcher", GitRoot: "/wt/a"}}
		s := crewScanner(map[string]string{"/wt/a": bus}, views(bus), wins, []tmux.PaneOptions{dispatcherPane("%1", "h:2")})
		s.procs = liveDispatcher()
		got, ok := s.scan()
		if !ok {
			t.Fatal("scan reported failure")
		}
		return got
	}
	withStatus := func(st crewview.Status) func(string) *fakeViews {
		return func(bus string) *fakeViews { return &fakeViews{status: map[string]crewview.Status{bus: st}} }
	}

	for _, tc := range []struct {
		name   string
		status crewview.Status
		notice string
	}{
		{"unsupported", crewview.Status{State: crewview.StateUnsupported, Notice: "crew dash schema_version 2 is not supported"}, "crew dash schema_version 2 is not supported"},
		{"unavailable", crewview.Status{State: crewview.StateUnavailable, Notice: "crew view unavailable: exit 1"}, "crew view unavailable: exit 1"},
		{"starting", crewview.Status{State: crewview.StateStarting}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scan(t, withStatus(tc.status))
			if len(got) != 0 {
				t.Fatalf("keys = %v, want no runs — no view, no dispatcher join, no worker runs", keysOf(got))
			}
		})
	}

	t.Run("ok", func(t *testing.T) {
		v := goldenView(t)
		got := scan(t, func(bus string) *fakeViews { return dispatcherOn(viewsOn(bus, v), bus, "c1", "%1", dispPID) })
		d := got["%1"]
		if d.Role != RoleDispatcher || d.Crew == nil || d.Crew.ViewNotice != "peer nuc: sync stale: last ok 900s ago; peer halo: no snapshot yet" {
			t.Fatalf("dispatcher = %+v crew %+v, want the view's errors as its notice", d, d.Crew)
		}
		if it := d.Crew.Attention; len(it) != 1 || it[0].Kind != "hold_matured" || it[0].Since != v.GeneratedAt-120 {
			t.Errorf("dispatcher attention = %+v, want c1's hold_matured item since generated_at-120", it)
		}
	})
}

func TestScanEnsuresOneStreamPerBus(t *testing.T) {
	parent := t.TempDir()
	gone := filepath.Join(parent, "0gone")
	rootB, rootA1, rootA2 := filepath.Join(parent, "1b"), filepath.Join(parent, "2a"), filepath.Join(parent, "3a")
	for _, d := range []string{rootB, rootA1, rootA2} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	busA, busB := t.TempDir(), t.TempDir()
	unresolved := filepath.Join(parent, "4none")
	views := &fakeViews{}
	var wins []tmux.WindowOptions
	for i, root := range []string{rootA2, unresolved, rootA1, gone, rootB} {
		wins = append(wins, tmux.WindowOptions{Session: "h", Window: i, GitRoot: root})
	}
	s := crewScanner(map[string]string{rootA1: busA, rootA2: busA, gone: busB, rootB: busB, unresolved: ""}, views, wins, nil)

	if _, ok := s.scan(); !ok {
		t.Fatal("scan reported failure")
	}
	want := [][2]string{{busA, rootA1}, {busB, rootB}}
	slices.SortFunc(want, func(x, y [2]string) int { return strings.Compare(x[0], y[0]) })
	if !reflect.DeepEqual(views.ensured, want) {
		t.Errorf("Ensure calls = %v, want %v — once per bus, from its first existing root", views.ensured, want)
	}
	if len(views.retained) != 1 || !reflect.DeepEqual(views.retained[0], map[string]bool{busA: true, busB: true}) {
		t.Errorf("Retain calls = %v, want one with both live buses", views.retained)
	}
}

// joinedC1 is a scan over one bus whose c1 dispatcher is live at %1, with ov as
// crew's view; the returned fakeViews lets a test swap the view between ticks.
func joinedC1(t *testing.T, ov crewview.Overview) (*CrewSource, *fakeViews, string) {
	t.Helper()
	bus := writeBus(t, "feat/a")
	views := dispatcherOn(viewsOn(bus, ov), bus, "c1", "%1", dispPID)
	wins := []tmux.WindowOptions{{Session: "h", Window: 2, CrewName: "dispatcher", GitRoot: "/wt/a"}}
	s := crewScanner(map[string]string{"/wt/a": bus}, views, wins, []tmux.PaneOptions{dispatcherPane("%1", "h:2")})
	s.procs = liveDispatcher()
	return s, views, bus
}

func mustScan(t *testing.T, s *CrewSource) map[string]Run {
	t.Helper()
	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	return got
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(slices.Values(keysOf(m)))
}

// heldRun is r as a roster hold publishes it: unchanged, marked stale, with
// the held note.
func heldRun(r Run) Run {
	crew := *r.Crew
	crew.ViewNotice = crewRosterHeldNote
	r.Crew = &crew
	r.Stale = true
	return r
}

// crew dash still prints a line when its roster collect fails, with no workers
// and the failure in errors[]: that is not an empty crew, so the last listed
// workers stay (no Gone, blocked episodes kept), marked stale with the held
// note, their times unmoved though the view is newer, and the dispatcher says
// why.
func TestScanHoldsTheCrewLayerWhileTheRosterFails(t *testing.T) {
	v := goldenView(t)
	s, views, bus := joinedC1(t, v)
	tick1 := mustScan(t, s)

	failed := v
	failed.GeneratedAt = v.GeneratedAt + 300
	failed.Workers = []crewview.Worker{}
	failed.Errors = []string{"roster: crew crews: exit 1"}
	views.views[bus] = failed
	tick2 := mustScan(t, s)
	if !reflect.DeepEqual(sortedKeys(tick2), sortedKeys(tick1)) {
		t.Fatalf("keys = %v, want tick 1's %v", sortedKeys(tick2), sortedKeys(tick1))
	}
	for k, r := range tick1 {
		if k == "%1" {
			continue
		}
		if want := heldRun(r); !reflect.DeepEqual(tick2[k], want) {
			t.Errorf("%s = %+v\nwant %+v", k, tick2[k], want)
		}
	}
	d := tick2["%1"]
	if d.Crew == nil || !strings.Contains(d.Crew.ViewNotice, "roster: crew crews: exit 1") {
		t.Fatalf("dispatcher crew = %+v, want the roster error in its notice", d.Crew)
	}
	if !reflect.DeepEqual(d.Crew.Attention, tick1["%1"].Crew.Attention) {
		t.Errorf("dispatcher items = %+v, want tick 1's %+v", d.Crew.Attention, tick1["%1"].Crew.Attention)
	}

	views.views[bus] = workingView("feat/z")
	dispatcherOn(views, bus, "c1", "%1", dispPID)
	tick3 := mustScan(t, s)
	zKey := "crew/" + bus + "/feat/z"
	if want := []string{"%1", zKey}; !reflect.DeepEqual(sortedKeys(tick3), want) {
		t.Errorf("keys = %v, want %v — a clean view is used as is", sortedKeys(tick3), want)
	}
	if z := tick3[zKey]; z.Stale || z.Crew == nil || z.Crew.ViewNotice != "" {
		t.Errorf("feat/z = %+v, want neither stale nor a notice", z)
	}
	if d := tick3["%1"]; d.Crew == nil || d.Crew.ViewNotice != "" {
		t.Errorf("dispatcher crew = %+v, want the notice cleared", d.Crew)
	}
}

// When one crew's roster fails, that crew's non-peer workers are its last
// listed rows, held stale, while its peer rows (which crew still lists through
// another crew's roster) and every other crew's rows come from the view. The
// view carries a decoy for a held non-peer row, so a view row and a snapshot
// row tell apart.
func TestScanHoldsOneCrewWhoseRosterFails(t *testing.T) {
	v := goldenView(t)
	s, views, bus := joinedC1(t, v)
	tick1 := mustScan(t, s)

	held := v
	held.GeneratedAt = v.GeneratedAt + 300
	held.Workers = []crewview.Worker{}
	for _, w := range v.Workers {
		switch w.Branch {
		case "feat/a":
			w.State = "failed" // decoy: a held crew's non-peer row from the view
		case "feat/q":
			w.State = "working"
		case "feat/j":
			w.State = "pr_open"
		}
		held.Workers = append(held.Workers, w)
	}
	held.Workers = append(held.Workers, crewview.Worker{Crew: "c1", Branch: "feat/n", Origin: crewview.OriginPeer, Host: "nuc", State: "working", AgeSec: ip(10)})
	held.Errors = []string{"crew c1: workers: timeout", "crew c2: holds: lock busy"}
	views.views[bus] = held
	tick2 := mustScan(t, s)

	jKey := "crew/" + bus + "/feat/j"
	qKey, nKey := CrewRemoteKey("c1", "feat/q"), CrewRemoteKey("c1", "feat/n")
	wantKeys := append(sortedKeys(tick1), nKey)
	slices.Sort(wantKeys)
	if !reflect.DeepEqual(sortedKeys(tick2), wantKeys) {
		t.Fatalf("keys = %v, want %v", sortedKeys(tick2), wantKeys)
	}
	for k, r := range tick1 {
		if k == "%1" || k == jKey || k == qKey || (r.Crew != nil && r.Crew.Origin == crewview.OriginPeer) {
			continue
		}
		if want := heldRun(r); !reflect.DeepEqual(tick2[k], want) {
			t.Errorf("%s = %+v\nwant %+v", k, tick2[k], want)
		}
	}
	if j := tick2[jKey]; j.State != StateReview || j.UpdatedAt != held.GeneratedAt-30 || j.Stale || j.Crew == nil || j.Crew.ViewNotice != "" {
		t.Errorf("feat/j = %+v, want c2's worker from the new view, not stale", j)
	}
	if q := tick2[qKey]; q.State != StateRunning || q.Stale || q.Crew == nil || q.Crew.ViewNotice != "" {
		t.Errorf("feat/q = %+v, want the peer row's live state, not stale", q)
	}
	if p := tick2[CrewRemoteKey("c1", "feat/p")]; p.Stale || p.Crew == nil || p.Crew.ViewNotice != "" {
		t.Errorf("feat/p = %+v, want the peer row from the view, not stale", p)
	}
	if n := tick2[nKey]; n.Branch != "feat/n" || n.Stale || n.Crew == nil || n.Crew.ViewNotice != "" {
		t.Errorf("feat/n = %+v, want the new peer row, not stale", n)
	}
	if d := tick2["%1"]; d.Crew == nil || d.Crew.ViewNotice != "crew c1: workers: timeout" {
		t.Errorf("dispatcher crew = %+v, want only c1's error in c1's notice", d.Crew)
	}
}

// rosterFailed is crew's view when its whole roster collect failed, generated
// at gen.
func rosterFailed(gen int64) crewview.Overview {
	ov := overviewOf(nil)
	ov.GeneratedAt = gen
	ov.Errors = []string{"roster: crew crews: exit 1"}
	return ov
}

// askingC1 is joinedC1 over one windowless c1 worker asking its dispatcher a
// minute before testViewGen, with the clock at testViewGen.
func askingC1(t *testing.T) (*CrewSource, *fakeViews, string, string) {
	t.Helper()
	w := viewWorker("feat/a", "blocked", "which db?", testViewGen-60)
	s, views, bus := joinedC1(t, overviewOf([]crewview.Item{viewItem("blocked", "feat/a", "which db?")}, w))
	s.now = func() time.Time { return time.Unix(testViewGen, 0) }
	return s, views, bus, "crew/" + bus + "/feat/a"
}

// A held worker is routed every tick, not frozen: its question reaches the
// human once its dispatcher dies or stays silent, as it would unheld.
func TestScanRoutesAHeldWorkersQuestion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		procs fakeProcs
		now   int64
	}{
		{"dispatcher dies during the hold", fakeProcs{dead: map[int]bool{dispPID: true}}, testViewGen + 300},
		{"dispatcher silence elapses", liveDispatcher(), testViewGen + 20*60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, views, bus, key := askingC1(t)
			if r := mustScan(t, s)[key]; r.State != StateRunning || r.Question != nil {
				t.Fatalf("tick 1 = %+v, want the question routed to the live dispatcher", r)
			}

			views.views[bus] = rosterFailed(testViewGen + 300)
			s.procs = tc.procs
			s.now = func() time.Time { return time.Unix(tc.now, 0) }
			r := mustScan(t, s)[key]
			if r.State != StateBlocked || r.Question == nil || r.Question.Text != "which db?" || !r.Stale {
				t.Errorf("held = %+v, want needs-you with the question, stale", r)
			}
			if r.UpdatedAt != testViewGen-60 {
				t.Errorf("UpdatedAt = %d, want %d", r.UpdatedAt, testViewGen-60)
			}
		})
	}
}

// A tick with no view for the bus publishes no workers but keeps the roster
// snapshot, so a roster failure after it still holds.
func TestScanKeepsTheRosterSnapshotThroughAViewlessTick(t *testing.T) {
	s, views, bus, key := askingC1(t)
	s.procs = fakeProcs{dead: map[int]bool{dispPID: true}}
	tick1 := mustScan(t, s)
	if r := tick1[key]; r.State != StateBlocked {
		t.Fatalf("tick 1 = %+v, want needs-you", r)
	}

	ov := views.views[bus]
	delete(views.views, bus)
	if got := mustScan(t, s); len(got) != 0 {
		t.Errorf("viewless tick = %v, want no runs", sortedKeys(got))
	}

	views.views[bus] = rosterFailed(ov.GeneratedAt + 300)
	if r, want := mustScan(t, s)[key], heldRun(tick1[key]); !reflect.DeepEqual(r, want) {
		t.Errorf("held = %+v\nwant %+v", r, want)
	}
}

// A hold lasts at most crewStaleAfter of crew's own time since the rows were
// listed; after that the crew reads as the view says and the dispatcher's
// notice still carries the error.
func TestScanReleasesAHoldPastCrewStaleAfter(t *testing.T) {
	s, views, bus := joinedC1(t, overviewOf(nil, viewWorker("feat/a", "working", "", testViewGen-60)))
	key := "crew/" + bus + "/feat/a"
	s.now = func() time.Time { return time.Unix(testViewGen, 0) }
	if _, ok := mustScan(t, s)[key]; !ok {
		t.Fatal("tick 1 does not list feat/a")
	}

	views.views[bus] = rosterFailed(testViewGen + int64(crewStaleAfter/time.Second))
	if r, ok := mustScan(t, s)[key]; !ok || !r.Stale {
		t.Fatalf("at +%v: %+v listed=%v, want held stale", crewStaleAfter, r, ok)
	}

	views.views[bus] = rosterFailed(testViewGen + int64(crewStaleAfter/time.Second) + 1)
	got := mustScan(t, s)
	if r, ok := got[key]; ok {
		t.Errorf("past crewStaleAfter: %+v still listed, want the hold released", r)
	}
	// Crew's report is where the dispatcher's pane comes from: once the held
	// rows are released nothing names it, so the layer goes with them.
	if d, ok := got["%1"]; ok {
		t.Errorf("dispatcher layer %+v listed, want it released with the held rows", d)
	}
}

// An error about something else (a peer) leaves the view's workers in use.
func TestScanUsesAViewReportingOnlyAPeerError(t *testing.T) {
	v := goldenView(t)
	v.Errors = []string{"peer mbp: unreachable"}
	s, _, bus := joinedC1(t, v)
	got := mustScan(t, s)
	if len(got) != 13 {
		t.Errorf("keys = %v, want the 12 workers and the dispatcher", sortedKeys(got))
	}
	if j := got["crew/"+bus+"/feat/j"]; j.State != StateRunning {
		t.Errorf("feat/j = %+v", j)
	}
	if d := got["%1"]; d.Crew == nil || d.Crew.ViewNotice != "peer mbp: unreachable" {
		t.Errorf("dispatcher crew = %+v, want the peer error as its notice", d.Crew)
	}
}

func TestViewNotice(t *testing.T) {
	long := strings.Repeat("é", 400)
	for _, tc := range []struct {
		name, status string
		errs         []string
		crew, want   string
	}{
		{"none", "", nil, "c1", ""},
		{"status only", "crew view unavailable: exit 1", nil, "c1", "crew view unavailable: exit 1"},
		{"bus-wide and own crew", "", []string{"roster: x", "crew c1: workers: t", "bus: y"}, "c1", "roster: x; crew c1: workers: t; bus: y"},
		{"another crew's error left out", "", []string{"crew c2: workers: t", "peer mbp: down", "host halo: gone"}, "c1", "peer mbp: down; host halo: gone"},
		{"status and errors", "s", []string{"roster: x"}, "c1", "s; roster: x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := viewNotice(tc.status, tc.errs, tc.crew); got != tc.want {
				t.Errorf("viewNotice = %q, want %q", got, tc.want)
			}
		})
	}
	got := viewNotice("", []string{"roster: " + long}, "c1")
	if len(got) > 300 || !utf8.ValidString(got) || !strings.HasPrefix(got, "roster: é") {
		t.Errorf("long notice = %d bytes valid=%v, want at most 300 valid UTF-8 bytes", len(got), utf8.ValidString(got))
	}
}

// A remote worker's question is addressed to its local dispatcher, so it is
// routed like a local worker's: hidden while the dispatcher is live and has had
// less than crewDispatcherSilence, then the human's.
func TestScanRoutesARemoteWorkersQuestion(t *testing.T) {
	w := viewWorker("feat/r", "blocked", "need the db password", testViewGen-60)
	w.Origin, w.Host = crewview.OriginRemote, "halo"
	it := viewItem("blocked", "feat/r", "need the db password")
	it.Origin = crewview.OriginRemote
	s, _, _ := joinedC1(t, overviewOf([]crewview.Item{it}, w))
	key := CrewRemoteKey("c1", "feat/r")

	s.now = func() time.Time { return time.Unix(testViewGen, 0) }
	if r := mustScan(t, s)[key]; r.State != StateRunning || r.Question != nil || r.Crew == nil || r.Crew.Detail != "need the db password" {
		t.Errorf("after 1 min: %+v, want running with the question kept in the detail", r)
	}
	s.now = func() time.Time { return time.Unix(testViewGen+20*60, 0) }
	if r := mustScan(t, s)[key]; r.State != StateBlocked || r.Question == nil {
		t.Errorf("after 21 min: %+v, want needs-you", r)
	}
}

// A peer worker's question is the owning host's to surface: here it reads
// running even with no dispatcher to answer it.
func TestScanNeverAsksAboutAPeerWorker(t *testing.T) {
	w := viewWorker("feat/p", "blocked", "", testViewGen-3600)
	w.Origin, w.Host = crewview.OriginPeer, "mbp"
	it := viewItem("blocked", "feat/p", "blocked")
	it.Origin = crewview.OriginPeer
	s, _, _ := joinedC1(t, overviewOf([]crewview.Item{it}, w))
	s.procs = fakeProcs{}
	s.now = func() time.Time { return time.Unix(testViewGen, 0) }
	r := mustScan(t, s)[CrewRemoteKey("c1", "feat/p")]
	if r.State != StateRunning || r.Question != nil || r.Crew == nil || r.Crew.Detail != "" {
		t.Errorf("peer row = %+v, want running, no question, no detail", r)
	}
}

func TestScanDispatcherStandbyCountsUnfinishedWorkers(t *testing.T) {
	remote := viewWorker("feat/r", "working", "", 1)
	remote.Origin = crewview.OriginRemote
	remote.Host = "mbp"
	other := viewWorker("feat/o", "working", "", 1)
	other.Crew = "c2"
	const staleT0 = int64(1_000_000_000_000)
	cases := []struct {
		name    string
		workers []crewview.Worker
		setup   func(t *testing.T, s *CrewSource, views *fakeViews, bus string)
		want    int
	}{
		{"one working worker", []crewview.Worker{viewWorker("feat/a", "working", "", 1)}, nil, 1},
		{"finished workers do not count", []crewview.Worker{
			viewWorker("feat/a", "done", "", 1),
			viewWorker("feat/b", "failed", "", 1),
			viewWorker("feat/c", "pr_open", "", 1),
		}, nil, 0},
		{"a blocked worker still counts", []crewview.Worker{viewWorker("feat/a", "blocked", "q", 1)}, nil, 1},
		{"a remote_worker row counts", []crewview.Worker{remote}, nil, 1},
		{"another crew's worker does not count", []crewview.Worker{other}, nil, 0},
		{"an abandoned windowless worker does not count", []crewview.Worker{viewWorker("feat/a", "working", "", (staleT0+1000)/1000)},
			func(t *testing.T, s *CrewSource, _ *fakeViews, bus string) {
				writeEvents(t, bus, statusRow(staleT0, "feat/a", "working")+dispatchRow(staleT0+1000, "feat/a"))
				s.now = func() time.Time { return time.UnixMilli(staleT0 + 1000).Add(crewStaleAfter + time.Minute) }
			}, 0},
		{"a roster-held worker still counts", []crewview.Worker{viewWorker("feat/a", "working", "", testViewGen-60)},
			func(t *testing.T, s *CrewSource, views *fakeViews, bus string) {
				s.now = func() time.Time { return time.Unix(testViewGen, 0) }
				if _, ok := mustScan(t, s)["crew/"+bus+"/feat/a"]; !ok {
					t.Fatal("tick 1 does not list feat/a")
				}
				views.views[bus] = rosterFailed(testViewGen + 300)
				s.now = func() time.Time { return time.Unix(testViewGen+300, 0) }
			}, 1},
		{"mixed", []crewview.Worker{
			viewWorker("feat/a", "working", "", 1),
			viewWorker("feat/b", "done", "", 1),
			remote,
			other,
		}, nil, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, views, bus := joinedC1(t, overviewOf(nil, tc.workers...))
			if tc.setup != nil {
				tc.setup(t, s, views, bus)
			}
			d := mustScan(t, s)["%1"]
			if d.Crew == nil || d.Crew.LiveWorkers != tc.want {
				t.Fatalf("dispatcher layer = %+v, want LiveWorkers %d", d.Crew, tc.want)
			}
		})
	}
}

func TestScanDispatcherStandbyComposesAttention(t *testing.T) {
	cases := []struct {
		name    string
		workers []crewview.Worker
		hooks   State
		want    Attention
	}{
		{"idle with a working worker", []crewview.Worker{viewWorker("feat/a", "working", "", 1)}, StateIdle, AttentionStandby},
		{"idle with only finished workers", []crewview.Worker{viewWorker("feat/a", "done", "", 1)}, StateIdle, AttentionNone},
		{"blocked with a working worker", []crewview.Worker{viewWorker("feat/a", "working", "", 1)}, StateBlocked, AttentionNeedsYou},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := joinedC1(t, overviewOf(nil, tc.workers...))
			reg := NewRegistry(DefaultOrder)
			for key, run := range mustScan(t, s) {
				reg.Apply(Delta{Source: "crew", Key: key, Run: run})
			}
			wins := []tmux.WindowOptions{{Session: "h", Window: 2, CrewName: "dispatcher", GitRoot: "/wt/a"}}
			panes := []tmux.PaneOptions{dispatcherPane("%1", "h:2")}
			for _, td := range deltasFromTmux(wins, panes, func(string) string { return "houston" }) {
				reg.Apply(td)
			}
			reg.Apply(Delta{Source: "hooks", Key: "%1", Run: Run{Agent: "claude", State: tc.hooks}})

			var got *Run
			for _, r := range reg.Snapshot() {
				if r.Role == RoleDispatcher {
					got = &r
				}
			}
			if got == nil {
				t.Fatalf("no dispatcher run in %+v", reg.Snapshot())
			}
			if got.Attention != tc.want {
				t.Errorf("Attention = %q, want %q", got.Attention, tc.want)
			}
		})
	}
}

// crossRepo is a dispatcher joined on bus A (project "dispatcher") whose
// worker reports on bus B (project "houston"): crew's view of B omits the
// crew, which has no live dispatcher on that bus.
type crossRepo struct {
	busA, busB string
	wins       []tmux.WindowOptions
	panes      []tmux.PaneOptions
	views      *fakeViews
}

func newCrossRepo(t *testing.T, busBEvents string) crossRepo {
	t.Helper()
	root := t.TempDir()
	busA := filepath.Join(root, "dispatcher", ".git", "crew")
	busB := filepath.Join(root, "houston", ".git", "crew")
	for _, bus := range []string{busA, busB} {
		if err := os.MkdirAll(bus, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeEvents(t, busB, busBEvents)
	return crossRepo{
		busA: busA, busB: busB,
		wins: []tmux.WindowOptions{
			{Session: "h", Window: 2, CrewName: dispatcherCrewName, GitRoot: "/rootA"},
			{Session: "h", Window: 3, Branch: "feat/x", GitRoot: "/rootB"},
		},
		panes: []tmux.PaneOptions{dispatcherPane("%1", "h:2"), agentPane("%2", "h:3")},
		views: dispatcherOn(&fakeViews{views: map[string]crewview.Overview{busA: overviewOf(nil), busB: overviewOf(nil)}}, busA, "c1", "%1", 0),
	}
}

func (c crossRepo) scan(t *testing.T) map[string]Run {
	t.Helper()
	return c.scanAt(t, busFixtureNow)
}

func (c crossRepo) scanAt(t *testing.T, nowMS int64) map[string]Run {
	t.Helper()
	s := crewScanner(map[string]string{"/rootA": c.busA, "/rootB": c.busB}, c.views, c.wins, c.panes)
	s.now = func() time.Time { return time.UnixMilli(nowMS) }
	s.procStart = startAt(1)
	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	// The anchor row only carries the dispatcher's registration (dispatcherOn).
	for k := range got {
		if strings.HasSuffix(k, "/feat/anchor") {
			delete(got, k)
		}
	}
	return got
}

const crossRepoDispatch = `{"ts":1000,"crew_id":"c1","kind":"dispatch","branch":"feat/x","name":"onyx","tmux":"colour12","title":"Nest it","tier":"standard","engine":"claude","model":"sonnet"}` + "\n"

func TestScanIdleDispatcherWithOnlyACrossRepoWorkerIsStandby(t *testing.T) {
	c := newCrossRepo(t, crossRepoDispatch+statusRow(1100, "feat/x", "working"))
	got := c.scan(t)

	d, ok := got["%1"]
	if !ok || d.Crew == nil || d.Crew.LiveWorkers != 1 {
		t.Fatalf("dispatcher layer = %+v, want LiveWorkers 1", d.Crew)
	}

	reg := NewRegistry(DefaultOrder)
	for key, run := range got {
		reg.Apply(Delta{Source: "crew", Key: key, Run: run})
	}
	reg.Apply(Delta{Source: "hooks", Key: "%1", Run: Run{Agent: "claude", State: StateIdle}})
	var disp *Run
	for _, r := range reg.Snapshot() {
		if r.Role == RoleDispatcher {
			disp = &r
		}
	}
	if disp == nil {
		t.Fatalf("no dispatcher run in %+v", reg.Snapshot())
	}
	if disp.Attention != AttentionStandby {
		t.Errorf("Attention = %q, want %q", disp.Attention, AttentionStandby)
	}
}

func TestScanFinishedCrossRepoWorkerReleasesItsDispatcher(t *testing.T) {
	c := newCrossRepo(t, crossRepoDispatch+statusRow(1100, "feat/x", "done"))
	d, ok := c.scan(t)["%1"]
	if !ok || d.Crew == nil || d.Crew.LiveWorkers != 0 {
		t.Fatalf("dispatcher layer = %+v, want LiveWorkers 0", d.Crew)
	}
}

func TestScanNestsACrossRepoWorkerUnderItsDispatcher(t *testing.T) {
	c := newCrossRepo(t, crossRepoDispatch+statusRow(1100, "feat/x", "working"))
	got := c.scan(t)

	r, ok := got["%2"]
	if !ok {
		t.Fatalf("no run under the worker pane: %v", keysOf(got))
	}
	if r.Crew == nil {
		t.Fatalf("worker run has no crew layer: %+v", r)
	}
	if r.Crew.Name != "c1" || r.Crew.Title != "Nest it" || r.Crew.Tier != "standard" || r.Crew.Codename != "onyx" {
		t.Errorf("Crew = %+v, want c1 / Nest it / standard / onyx", r.Crew)
	}
	if r.Role != RoleWorker || r.Project != "houston" || r.State != StateRunning {
		t.Errorf("role=%q project=%q state=%q, want worker / houston / running", r.Role, r.Project, r.State)
	}
	if r.Crew.Home != "dispatcher" {
		t.Errorf("Crew.Home = %q, want the dispatcher's bus project", r.Crew.Home)
	}
}

func TestScanCrossRepoGuards(t *testing.T) {
	working := crossRepoDispatch + statusRow(1100, "feat/x", "working")
	blocked := crossRepoDispatch + statusRow(1100, "feat/x", "blocked")
	reply := `{"ts":1200,"crew_id":"c1","from":"dispatcher:c1","to":"worker:feat/x#s1","kind":"msg","body":"go on"}` + "\n"
	silent := int64(1100) + crewDispatcherSilence.Milliseconds() + 1000

	t.Run("no dispatcher anywhere lists nothing", func(t *testing.T) {
		c := newCrossRepo(t, working)
		c.panes = c.panes[1:]
		if got := c.scan(t); len(got) != 0 {
			t.Errorf("scan listed %v, want nothing — the crew has no live dispatcher on any bus", keysOf(got))
		}
	})

	t.Run("a crew the view lists is not duplicated", func(t *testing.T) {
		c := newCrossRepo(t, working)
		v := workingView("feat/x")
		v.Workers[0].State, v.Workers[0].Detail = "pr_open", optional("from the view")
		c.views.views[c.busB] = v
		got := c.scan(t)
		if len(got) != 2 || got["%2"].Crew == nil || got["%2"].Crew.Name != "c1" {
			t.Fatalf("scan = %v, want the dispatcher and one worker run", keysOf(got))
		}
		if d := got["%2"].Crew.Detail; d != "from the view" {
			t.Errorf("Crew.Detail = %q, want the view's row to win over the log's", d)
		}
	})

	t.Run("a held roster does not hide a synthesized worker", func(t *testing.T) {
		c := newCrossRepo(t, working)
		b := c.views.views[c.busB]
		b.Errors = []string{"roster: timeout"}
		c.views.views[c.busB] = b
		r, ok := c.scan(t)["%2"]
		if !ok || r.Crew == nil || r.Crew.Name != "c1" {
			t.Errorf("worker run = %+v (ok=%v), want it listed and nested", r, ok)
		}
	})

	t.Run("a dispatch-only branch is not listed", func(t *testing.T) {
		c := newCrossRepo(t, crossRepoDispatch)
		if got := c.scan(t); len(got) != 1 {
			t.Errorf("scan = %v, want only the dispatcher — crew lists a worker from its first status", keysOf(got))
		}
	})

	t.Run("a finished worker evicts", func(t *testing.T) {
		c := newCrossRepo(t, crossRepoDispatch+statusRow(1100, "feat/x", "done"))
		c.panes[1] = agentPaneAt("%2", "h:3", 5)
		got := c.scan(t)
		if got["%2"].State != StateDone {
			t.Fatalf("State = %q, want done", got["%2"].State)
		}
		late := time.Unix(1, 0).Add(crewEvictionGrace + time.Minute)
		deltas, _ := tickCrewDeltas(got, map[string]bool{}, late)
		var found bool
		for _, d := range deltas {
			if d.Key != "%2" {
				continue
			}
			found = true
			if d.Run.State != "" || d.Run.Crew == nil || d.Run.Crew.Name != "c1" {
				t.Errorf("evicted run = %+v, want identity only", d.Run)
			}
		}
		if !found {
			t.Errorf("deltas = %+v, want one for %%2", deltas)
		}
	})

	t.Run("a reaped worker is not listed", func(t *testing.T) {
		reaped := newCrossRepo(t, crossRepoDispatch+statusRow(1100, "feat/x", "done")+`{"ts":1300,"kind":"reap","branch":"feat/x"}`+"\n")
		reaped.panes[1] = agentPaneAt("%2", "h:3", 5)
		if _, ok := reaped.scan(t)["%2"]; ok {
			t.Errorf("reaped worker listed, want it dropped as crew's overview does")
		}
	})

	t.Run("a released finished worker stays done", func(t *testing.T) {
		c := newCrossRepo(t, crossRepoDispatch+statusRow(1100, "feat/x", "done")+`{"ts":1300,"kind":"release","branch":"feat/x"}`+"\n")
		c.panes[1] = agentPaneAt("%2", "h:3", 5)
		if st := c.scan(t)["%2"].State; st != StateDone {
			t.Errorf("State = %q, want done", st)
		}
	})

	t.Run("a blocked worker is the human's only after the dispatcher stays silent", func(t *testing.T) {
		c := newCrossRepo(t, blocked)
		if r := c.scan(t)["%2"]; r.State != StateRunning || r.Question != nil {
			t.Errorf("fresh: state=%q question=%+v, want running with no question", r.State, r.Question)
		}
		if r := c.scanAt(t, silent)["%2"]; r.State != StateBlocked || r.Question == nil {
			t.Errorf("silent: state=%q question=%+v, want blocked with a question", r.State, r.Question)
		}
		answered := newCrossRepo(t, blocked+reply)
		if r := answered.scanAt(t, silent)["%2"]; r.State == StateBlocked || r.Question != nil {
			t.Errorf("answered: state=%q question=%+v, want it never needs-you", r.State, r.Question)
		}
	})

	t.Run("a windowless row silent past the stale bound is dropped", func(t *testing.T) {
		c := newCrossRepo(t, working)
		c.wins[1].Branch, c.panes = "", c.panes[:1]
		key := "crew/" + c.busB + "/feat/x"
		if _, ok := c.scan(t)[key]; !ok {
			t.Fatalf("fresh windowless row not listed: %v", keysOf(c.scan(t)))
		}
		if _, ok := c.scanAt(t, 1100+crewStaleAfter.Milliseconds()+60_000)[key]; ok {
			t.Errorf("row silent past crewStaleAfter still listed")
		}
	})

	t.Run("watchdog items", func(t *testing.T) {
		prompt := newCrossRepo(t, working+watchdogRow(1200, "feat/x", "prompt: dialog"))
		if r := prompt.scan(t)["%2"]; r.State != StateBlocked || r.Question == nil || r.Question.Via != "pane" {
			t.Errorf("prompt: state=%q question=%+v, want blocked with a pane question", r.State, r.Question)
		}
		quiet := newCrossRepo(t, working+watchdogRow(1200, "feat/x", "quiet: no output"))
		if r := quiet.scan(t)["%2"]; r.Attention != AttentionStuck || r.AttentionNote != crewWatchdogQuietNote {
			t.Errorf("quiet: attention=%q note=%q, want stuck with the quiet note", r.Attention, r.AttentionNote)
		}
	})
}

// A finished worker's pane is re-stamped long after its `done` row by an idle
// compaction. That is non-prompt hook activity, so the pane still joins; a real
// prompt after the row is a follow-up turn and still does not.
func TestResolvePaneTerminalPostDoneStamp(t *testing.T) {
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	const done, gap = 100, 3300
	panes := []tmux.PaneOptions{{PaneID: "%307", Target: "h:1", ClaudeStatus: fmt.Sprintf("processing %d ", done+gap)}}
	run := func(promptFree promptFreeFunc) (string, int) {
		return resolvePaneWith(testBus, "fix/412", StateDone, done, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60), true, promptFree)
	}

	t.Run("compaction joins", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "s1", TmuxPane: "%307", Source: "compact", LastPromptAt: done - 10}}
		pf := panePromptFree(snap, map[string]string{"%307": "s1"})
		if pane, n := run(pf); n != 1 || pane != "%307" {
			t.Errorf("got (%q, %d), want (%%307, 1)", pane, n)
		}
	})
	t.Run("legacy compact state file joins", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "s1", TmuxPane: "%307", Source: "compact"}}
		pf := panePromptFree(snap, map[string]string{"%307": "s1"})
		if pane, n := run(pf); n != 1 || pane != "%307" {
			t.Errorf("got (%q, %d), want (%%307, 1)", pane, n)
		}
	})
	t.Run("real prompt after done does not join", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "s1", TmuxPane: "%307", Source: "compact", LastPromptAt: done + 200}}
		pf := panePromptFree(snap, map[string]string{"%307": "s1"})
		if pane, n := run(pf); n != 0 || pane != "" {
			t.Errorf("got (%q, %d), want (\"\", 0)", pane, n)
		}
	})
	t.Run("prompt just after done does not join", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "s1", TmuxPane: "%307", LastPromptAt: done + 10}}
		pf := panePromptFree(snap, map[string]string{"%307": "s1"})
		if pane, n := run(pf); n != 0 || pane != "" {
			t.Errorf("got (%q, %d), want (\"\", 0)", pane, n)
		}
	})
	t.Run("unknown session does not join", func(t *testing.T) {
		if pane, n := run(nil); n != 0 || pane != "" {
			t.Errorf("got (%q, %d), want (\"\", 0)", pane, n)
		}
	})
}

func TestResolvePaneHookSessionFallback(t *testing.T) {
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a"}
	bare := []tmux.PaneOptions{{PaneID: "%307", Target: "h:1"}}
	hv := func(state hook.State, updated int64) map[string]hub.SessionView {
		return map[string]hub.SessionView{"%307": {SessionID: "sid-1", State: state, UpdatedAt: updated}}
	}
	run := func(state State, hooks map[string]hub.SessionView, engineSession string, start int64) bool {
		pane, n := resolvePane(testBus, "fix/412", state, 100, 50, engineSession, hooks, []tmux.WindowOptions{win}, bare, testBusOf, startAt(start))
		return n == 1 && pane == "%307"
	}
	if !run(StateRunning, hv(hook.StateThinking, 90), "", 0) {
		t.Error("active worker with a hook session did not join")
	}
	if pane, n := resolvePane(testBus, "fix/412", StateRunning, 0, 0, "", nil, []tmux.WindowOptions{win}, bare, testBusOf, noProbe(t)); n != 0 || pane != "" {
		t.Errorf("bare pane without hook session joined: %q %d", pane, n)
	}
	for _, st := range []State{StateDone, StateFailed} {
		if !run(st, hv(hook.StateWaiting, 105), "sid-1", 60) {
			t.Errorf("%s: finished hook session did not join", st)
		}
		if run(st, hv(hook.StateThinking, 105), "", 60) {
			t.Errorf("%s: working hook session joined", st)
		}
		if run(st, hv(hook.StateWaiting, 0), "", 60) {
			t.Errorf("%s: hook session without activity epoch joined", st)
		}
		if run(st, hv(hook.StateWaiting, 105), "sid-2", 60) {
			t.Errorf("%s: mismatched engine session joined", st)
		}
	}
}

func TestPaneHookViewsRejectsEndedAndForeign(t *testing.T) {
	ps := paneSet{live: map[string]bool{"%1": true, "%2": true}}
	snap := []hub.SessionView{
		{SessionID: "a", TmuxPane: "%1", State: hook.StateEnded},
		{SessionID: "b", TmuxPane: "%2", State: hook.StateWaiting},
	}
	got := paneHookViews(snap, ps)
	if _, ok := got["%1"]; ok {
		t.Error("ended session kept")
	}
	if got["%2"].SessionID != "b" {
		t.Errorf("live session missing: %v", got)
	}
}

// The super pane is no worker's pane even when it shares the worker's window:
// it must neither make the join ambiguous nor become the worker's pane.
func TestResolvePaneSkipsTheSuperPane(t *testing.T) {
	win := tmux.WindowOptions{Session: "h", Window: 1, Branch: "fix/412", GitRoot: "/wt/a", CrewName: "bronze"}
	worker := tmux.PaneOptions{PaneID: "%1", Target: "h:1", ClaudeStatus: "processing 1 "}
	super := tmux.PaneOptions{PaneID: "%9", Target: "h:1", ClaudeStatus: "idle 1 ", CrewRole: tmux.CrewRoleSuper}
	resolve := func(panes ...tmux.PaneOptions) (string, int) {
		return resolvePane(testBus, "fix/412", StateRunning, 100, 50, "", nil, []tmux.WindowOptions{win}, panes, testBusOf, startAt(60))
	}
	if pane, n := resolve(worker, super); n != 1 || pane != "%1" {
		t.Errorf("with the worker's pane: got (%q, %d), want (%%1, 1)", pane, n)
	}
	if pane, n := resolve(super); n != 0 || pane != "" {
		t.Errorf("super pane alone: got (%q, %d), want no candidate", pane, n)
	}
}

// TestCrewSourceAnnouncesReadinessOnlyAfterAScanListed pins the readiness delta:
// a failed first scan announces nothing, and the first successful one announces
// once, after the deltas it listed.
func TestCrewSourceAnnouncesReadinessOnlyAfterAScanListed(t *testing.T) {
	lister := &fakeLister{steps: []fakeStep{{err: errors.New("tmux down")}, {}, {}}}
	s := NewCrewSource(lister, nil, nil, nil, time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan Delta, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Run(ctx, out)
	}()

	select {
	case d := <-out:
		if !d.Ready || d.Source != "crew" {
			t.Fatalf("first delta = %+v, want crew Ready", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no readiness delta after a successful scan")
	}
	// Later scans announce nothing more.
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	for len(out) > 0 {
		if d := <-out; d.Ready {
			t.Fatalf("a second readiness delta: %+v", d)
		}
	}
}
