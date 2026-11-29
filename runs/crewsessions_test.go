package runs

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noamsto/houston/hook"
	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/tmux"
)

// attrDispatch is a dispatch row for branch under crew naming engine session
// sid ("" names none), with the identity a worker card shows.
func attrDispatch(crew, branch, sid string) string {
	session := ""
	if sid != "" {
		session = fmt.Sprintf(`,"engine_session":%q`, sid)
	}
	return fmt.Sprintf(`{"ts":1000,"crew_id":%q,"kind":"dispatch","branch":%q,"engine":"claude","name":"rose","tmux":"colour25","title":"T %s","tier":"standard","model":"opus"%s}`+"\n", crew, branch, crew, session)
}

func idsOf(rows ...string) map[string]crewIdentity {
	return identityFromCrewLog(strings.NewReader(strings.Join(rows, "")))
}

// layoutBus makes <tmp>/<org>/<repo>/.git/crew and returns the bus path.
func layoutBus(t *testing.T, tmp, org, repo string) string {
	t.Helper()
	bus := filepath.Join(tmp, org, repo, ".git", "crew")
	if err := os.MkdirAll(bus, 0o755); err != nil {
		t.Fatal(err)
	}
	return bus
}

// fixedCheckout is a checkoutResolver whose git answers commonDir and branch
// for every cwd.
func fixedCheckout(commonDir, branch string) *checkoutResolver {
	c := newCheckoutResolver()
	c.run = func(string) (string, string, error) { return commonDir, branch, nil }
	c.beginTick(nil)
	return c
}

func noStat(string) (bool, error) { return false, errors.New("exists must not be called") }

func historyRunFor(bus, branch, crew string, id crewIdentity, home string) Run {
	return Run{
		Role: RoleWorker, Branch: branch, Project: ProjectFromCommonDir(filepath.Dir(bus)), CrewBus: bus,
		Crew: &CrewRef{Name: crew, Codename: id.codename, Color: id.color, Title: id.title, Tier: id.tier, Model: id.model, Home: home, History: true},
	}
}

func TestAttributeOlderEngineSessionTakesItsRowsCrew(t *testing.T) {
	bus := "/src/org/repo/.git/crew"
	ids := idsOf(attrDispatch("c1", "feat/a", "S1"), attrDispatch("c2", "feat/a", "S2"))
	snap := []hub.SessionView{
		{SessionID: "S1", Agent: hook.AgentClaude, State: hook.StateEnded},
		{SessionID: "S2", Agent: hook.AgentClaude, State: hook.StateEnded},
	}

	got := attributeSessions(snap, nil, map[string]map[string]crewIdentity{bus: ids}, map[string]string{"c1": "repo", "c2": "repo"}, nil, noStat)

	older := historyRunFor(bus, "feat/a", "c1", crewIdentity{}, "repo")
	want := map[string]Run{
		"claude/S1": older,
		"claude/S2": historyRunFor(bus, "feat/a", "c2", ids["feat/a"], "repo"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if c := got["claude/S2"].Crew; c.Codename != "rose" || c.Color == "" || c.Model != "opus" || c.Title != "T c2" {
		t.Errorf("current crew's identity not carried: %+v", c)
	}
}

func TestAttributeSkipsAmbiguousEngineSession(t *testing.T) {
	a, b := "/a/org/repo/.git/crew", "/b/org/other/.git/crew"
	idsByBus := map[string]map[string]crewIdentity{
		a: idsOf(attrDispatch("c1", "feat/a", "S1")),
		b: idsOf(attrDispatch("c2", "feat/b", "S1")),
	}
	snap := []hub.SessionView{{SessionID: "S1", CWD: "/wt/org/repo/feat-a"}}
	gone := func(string) (bool, error) { return false, nil }
	if got := attributeSessions(snap, nil, idsByBus, nil, nil, gone); len(got) != 0 {
		t.Fatalf("got %v, want nothing for a sid two branches recorded", keysOf(got))
	}
}

func TestAttributeByLiveCheckout(t *testing.T) {
	tmp := t.TempDir()
	bus := layoutBus(t, tmp, "org", "repo")
	wt := filepath.Join(tmp, "wt", "org", "repo", "feat-a")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	ids := idsOf(attrDispatch("c1", "feat/a", ""), attrDispatch("c1", "feat/b", ""))
	idsByBus := map[string]map[string]crewIdentity{bus: ids}
	common := filepath.Dir(bus)

	tests := []struct {
		name       string
		gitBranch  string // the session's own
		resolved   string // git's
		commonDir  string
		wantBranch string // "" wants nothing
	}{
		{name: "git branch", resolved: "feat/a", commonDir: common, wantBranch: "feat/a"},
		{name: "session branch wins", gitBranch: "feat/b", resolved: "feat/a", commonDir: common, wantBranch: "feat/b"},
		{name: "detached head", resolved: "", commonDir: common},
		{name: "branch without crew", resolved: "feat/c", commonDir: common},
		{name: "same branch in another repo", resolved: "feat/a", commonDir: filepath.Join(tmp, "elsewhere", "repo", ".git")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			snap := []hub.SessionView{{SessionID: "P1", Agent: "pi", CWD: wt, GitBranch: tc.gitBranch}}
			got := attributeSessions(snap, nil, idsByBus, nil, fixedCheckout(tc.commonDir, tc.resolved), pathExists)
			if tc.wantBranch == "" {
				if len(got) != 0 {
					t.Fatalf("got %+v, want nothing", got)
				}
				return
			}
			want := map[string]Run{"claude/P1": historyRunFor(bus, tc.wantBranch, "c1", ids[tc.wantBranch], "")}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestAttributeByReapedLayout(t *testing.T) {
	tmp := t.TempDir()
	bus := layoutBus(t, tmp, "org", "repo")
	ids := idsOf(attrDispatch("c1", "feat/a", ""))
	gone := func(string) (bool, error) { return false, nil }

	t.Run("matching layout", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "S", CWD: filepath.Join(tmp, "wt", "org", "repo", "feat-a")}}
		got := attributeSessions(snap, nil, map[string]map[string]crewIdentity{bus: ids}, nil, nil, gone)
		want := map[string]Run{"claude/S": historyRunFor(bus, "feat/a", "c1", ids["feat/a"], "")}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v\nwant %+v", got, want)
		}
	})
	t.Run("other org/repo", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "S", CWD: filepath.Join(tmp, "wt", "acme", "repo", "feat-a")}}
		if got := attributeSessions(snap, nil, map[string]map[string]crewIdentity{bus: ids}, nil, nil, gone); len(got) != 0 {
			t.Fatalf("got %v, want nothing", keysOf(got))
		}
	})
	t.Run("ambiguous across buses", func(t *testing.T) {
		twin := layoutBus(t, filepath.Join(tmp, "mirror"), "org", "repo")
		idsByBus := map[string]map[string]crewIdentity{bus: ids, twin: idsOf(attrDispatch("c2", "feat/a", ""))}
		snap := []hub.SessionView{{SessionID: "S", CWD: filepath.Join(tmp, "wt", "org", "repo", "feat-a")}}
		if got := attributeSessions(snap, nil, idsByBus, nil, nil, gone); len(got) != 0 {
			t.Fatalf("got %v, want nothing", keysOf(got))
		}
	})
}

func TestAttributeSkipsTrustedPaneAndUnprovableCwd(t *testing.T) {
	tmp := t.TempDir()
	bus := layoutBus(t, tmp, "org", "repo")
	idsByBus := map[string]map[string]crewIdentity{bus: idsOf(attrDispatch("c1", "feat/a", "S1"))}

	t.Run("trusted pane", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "S1", TmuxPane: "%1"}}
		if got := attributeSessions(snap, map[string]string{"%1": "S1"}, idsByBus, nil, nil, noStat); len(got) != 0 {
			t.Fatalf("got %v, want nothing for the pane's own session", keysOf(got))
		}
	})
	t.Run("older session on a trusted pane", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "S1", TmuxPane: "%1"}}
		if got := attributeSessions(snap, map[string]string{"%1": "S2"}, idsByBus, nil, nil, noStat); len(got) != 1 {
			t.Fatalf("got %v, want claude/S1", keysOf(got))
		}
	})
	t.Run("stat error", func(t *testing.T) {
		snap := []hub.SessionView{{SessionID: "X", CWD: filepath.Join(tmp, "wt", "org", "repo", "feat-a")}}
		denied := func(string) (bool, error) { return false, syscall.EACCES }
		got := attributeSessions(snap, nil, idsByBus, nil, fixedCheckout(filepath.Dir(bus), "feat/a"), denied)
		if len(got) != 0 {
			t.Fatalf("got %v, want nothing when stat proves nothing", keysOf(got))
		}
	})
	t.Run("no session id or cwd", func(t *testing.T) {
		snap := []hub.SessionView{{CWD: filepath.Join(tmp, "wt", "org", "repo", "feat-a")}, {SessionID: "Y"}}
		if got := attributeSessions(snap, nil, idsByBus, nil, nil, noStat); len(got) != 0 {
			t.Fatalf("got %v, want nothing", keysOf(got))
		}
	})
}

func TestCheckoutResolverCachesRetriesAndBudgets(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	calls := map[string]int{}
	fail := map[string]bool{}
	c := newCheckoutResolver()
	c.now = func() time.Time { return clock }
	c.run = func(cwd string) (string, string, error) {
		calls[cwd]++
		if fail[cwd] {
			return "", "", errors.New("not a repo")
		}
		return "/r/.git", "main", nil
	}
	all := map[string]bool{"/ok": true, "/bad": true}
	c.beginTick(all)

	for range 2 {
		if dir, br, ok := c.resolve("/ok"); !ok || dir != "/r/.git" || br != "main" {
			t.Fatalf("resolve(/ok) = %q %q %v", dir, br, ok)
		}
	}
	if calls["/ok"] != 1 {
		t.Errorf("success resolved %d times, want cached after 1", calls["/ok"])
	}

	fail["/bad"] = true
	c.resolve("/bad")
	clock = clock.Add(projectRetryAfter - time.Second)
	if _, _, ok := c.resolve("/bad"); ok || calls["/bad"] != 1 {
		t.Fatalf("failure retried inside the window: ok %v calls %d", ok, calls["/bad"])
	}
	fail["/bad"] = false
	clock = clock.Add(2 * time.Second)
	if _, _, ok := c.resolve("/bad"); !ok || calls["/bad"] != 2 {
		t.Fatalf("failure not retried after the window: ok %v calls %d", ok, calls["/bad"])
	}

	c.beginTick(map[string]bool{"/bad": true})
	c.resolve("/ok")
	if calls["/ok"] != 2 {
		t.Errorf("a cwd absent from the snapshot stayed cached: %d calls", calls["/ok"])
	}

	many := map[string]bool{}
	for i := range checkoutResolveBudget + 1 {
		many[fmt.Sprintf("/n%d", i)] = true
	}
	c.beginTick(many)
	for i := range checkoutResolveBudget {
		if _, _, ok := c.resolve(fmt.Sprintf("/n%d", i)); !ok {
			t.Fatalf("/n%d not resolved within budget", i)
		}
	}
	last := fmt.Sprintf("/n%d", checkoutResolveBudget)
	if _, _, ok := c.resolve(last); ok || calls[last] != 0 {
		t.Fatalf("resolution past the budget ran: ok %v calls %d", ok, calls[last])
	}
	c.beginTick(many)
	if _, _, ok := c.resolve(last); !ok {
		t.Fatal("a deferred cwd was recorded as a failure")
	}
}

// gitRepo makes a main checkout with one commit on branch main, git reading
// no user or system config.
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestGitCheckoutMatchesMainCheckoutBus(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "org", "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRepo(t, root)

	s := &CrewSource{crewDirs: map[string]string{}}
	bus := s.crewDir(root)
	if bus != filepath.Join(root, ".git", "crew") {
		t.Fatalf("crewDir = %q", bus)
	}
	idsByBus := map[string]map[string]crewIdentity{bus: idsOf(attrDispatch("c1", "main", ""))}
	snap := []hub.SessionView{{SessionID: "M", CWD: root}}
	c := newCheckoutResolver()
	c.beginTick(map[string]bool{root: true})
	got := attributeSessions(snap, nil, idsByBus, nil, c, pathExists)
	if r, ok := got["claude/M"]; !ok || r.CrewBus != bus || r.Branch != "main" {
		t.Fatalf("got %+v, want the main checkout attributed to %s", got, bus)
	}

	if out, err := exec.Command("git", "-C", root, "checkout", "-q", "--detach").CombinedOutput(); err != nil {
		t.Fatalf("detach: %v\n%s", err, out)
	}
	if dir, branch, err := gitCheckout(root); err != nil || dir != filepath.Join(root, ".git") || branch != "" {
		t.Fatalf("detached gitCheckout = %q %q %v, want common dir and no branch", dir, branch, err)
	}
}

// TestScanAttributesFromTheLogWithoutAView drives scan: a bus whose view is
// unavailable still attributes a reaped worker's session from its log.
func TestScanAttributesFromTheLogWithoutAView(t *testing.T) {
	tmp := t.TempDir()
	bus := layoutBus(t, tmp, "org", "repo")
	writeEvents(t, bus, attrDispatch("c1", "feat/a", "S1"))
	sessions := fakeHookSessions{views: []hub.SessionView{{SessionID: "S1", Agent: hook.AgentClaude, State: hook.StateEnded, CWD: filepath.Join(tmp, "gone")}}}
	s := crewScanner(
		map[string]string{"/wt/a": bus},
		&fakeViews{},
		[]tmux.WindowOptions{{Session: "h", Window: 1, Branch: "feat/a", GitRoot: "/wt/a"}},
		nil,
		sessions,
	)

	got, ok := s.scan()
	if !ok {
		t.Fatal("scan reported failure")
	}
	r, found := got["claude/S1"]
	if !found || r.Crew == nil || !r.Crew.History || r.Crew.Name != "c1" || r.Branch != "feat/a" || r.CrewBus != bus {
		t.Fatalf("claude/S1 = %+v (found %v), keys %v", r, found, keysOf(got))
	}
}

// TestScanRoleSessionNestsOnceItsPaneIsGone: a live role pane's session gets
// at most an inert layer (the hooks layer skips it, so nothing lists); once it
// ended and its pane is gone it composes as a worker of the crew.
func TestScanRoleSessionNestsOnceItsPaneIsGone(t *testing.T) {
	tmp := t.TempDir()
	bus := layoutBus(t, tmp, "org", "repo")
	wt := filepath.Join(tmp, "wt", "org", "repo", "feat-a")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	writeEvents(t, bus, attrDispatch("c1", "feat/a", "W1"))
	wins := []tmux.WindowOptions{{Session: "h", Window: 1, Branch: "feat/a", GitRoot: "/wt/a"}}
	role := hub.SessionView{SessionID: "R1", Agent: hook.AgentClaude, State: hook.StateThinking, CWD: wt, TmuxSession: "h", TmuxWindow: "1", TmuxPane: "%5", UpdatedAt: 1}

	scanWith := func(panes []tmux.PaneOptions, v hub.SessionView) map[string]Run {
		s := crewScanner(map[string]string{"/wt/a": bus}, &fakeViews{}, wins, panes, fakeHookSessions{views: []hub.SessionView{v}})
		s.checkouts = fixedCheckout(filepath.Dir(bus), "feat/a")
		got, ok := s.scan()
		if !ok {
			t.Fatal("scan reported failure")
		}
		return got
	}

	live := scanWith([]tmux.PaneOptions{rolePane("%5", "h:1", "critic")}, role)
	r := NewRegistry(DefaultOrder)
	for key, run := range live {
		r.Apply(Delta{Source: "crew", Key: key, Run: run})
	}
	if snap := r.Snapshot(); len(snap) != 0 {
		t.Fatalf("live role session listed: %+v", snap)
	}

	ended := role
	ended.State = hook.StateEnded
	ended.TmuxSession, ended.TmuxWindow, ended.TmuxPane = "", "", ""
	crew, ok := scanWith(nil, ended)["claude/R1"]
	if !ok {
		t.Fatal("ended role session not attributed")
	}
	hooksKey, hooksRun := runFromSessionView(ended, "repo")
	r = NewRegistry(DefaultOrder)
	r.Apply(Delta{Source: "hooks", Key: hooksKey, Run: endRun(hooksRun)})
	r.Apply(Delta{Source: "crew", Key: "claude/R1", Run: crew})
	got := firstRun(t, r)
	if got.Role != RoleWorker || got.Crew == nil || got.Crew.Name != "c1" || !got.Crew.History || got.Branch != "feat/a" {
		t.Fatalf("role %q crew %+v branch %q, want a history worker of c1", got.Role, got.Crew, got.Branch)
	}
}

func TestInertHistoryLayerOnTrustedPaneListsNothing(t *testing.T) {
	bus := "/src/org/repo/.git/crew"
	idsByBus := map[string]map[string]crewIdentity{bus: idsOf(attrDispatch("c1", "feat/a", "OLD"))}
	newer := hub.SessionView{SessionID: "NEW", Agent: hook.AgentClaude, State: hook.StateThinking, TmuxPane: "%1", TmuxWindow: "1", UpdatedAt: 20}
	older := hub.SessionView{SessionID: "OLD", Agent: hook.AgentClaude, State: hook.StateIdle, TmuxPane: "%1", TmuxWindow: "1", UpdatedAt: 10}
	snap := []hub.SessionView{newer, older}
	paneSessions := paneHookSessions(snap, paneSetFrom([]tmux.PaneOptions{agentPane("%1", "h:1")}, time.Now()))

	attributed := attributeSessions(snap, paneSessions, idsByBus, nil, nil, noStat)
	if _, ok := attributed["claude/OLD"]; !ok || len(attributed) != 1 {
		t.Fatalf("attributed %v, want only claude/OLD", keysOf(attributed))
	}

	r := NewRegistry(DefaultOrder)
	hooksKey, hooksRun := runFromSessionView(newer, "repo")
	r.Apply(Delta{Source: "hooks", Key: hooksKey, Run: hooksRun})
	for key, run := range attributed {
		r.Apply(Delta{Source: "crew", Key: key, Run: run})
	}
	snapRuns := r.Snapshot()
	if len(snapRuns) != 1 || snapRuns[0].ID != idFor("%1") {
		t.Fatalf("Snapshot = %+v, want only the pane's run", snapRuns)
	}
}
