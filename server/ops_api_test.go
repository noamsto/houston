package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/runs"
)

// opsFake answers the crew reads handleOps makes and records every argv.
type opsFake struct {
	mu    sync.Mutex
	calls [][]string
	fail  map[string]bool          // first arg after "dash --json --view", or the subcommand
	block map[string]chan struct{} // same keys; the call waits until the channel closes
}

func (f *opsFake) run(_ context.Context, dir string, args ...string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string{dir}, args...))
	f.mu.Unlock()
	if len(args) == 0 {
		return nil, errors.New("crew: no subcommand")
	}
	key := args[0]
	if key == "dash" {
		key = args[len(args)-1]
	}
	if ch := f.block[key]; ch != nil {
		<-ch
	}
	if f.fail[key] {
		return nil, errors.New("crew " + key + ": exit status 1: /home/someone/secret/path")
	}
	switch key {
	case "budget":
		return []byte(`{"schema_version":1,"report":{"fetched_epoch":5,"engines":{"claude":{"windows":[{"key":"5h","used_pct":40,"resets_at":99,"ahead_pts":12}]}}},"enabled":{"claude":true}}`), nil
	case "fleet":
		return []byte(`{"schema_version":1,"capacity":{"budget":16,"weight":3,"free":13,"load1":1,"cores":8},"hosts":[{"name":"mbp","reach":{"online":true}}]}`), nil
	case "settings":
		return []byte(`{"schema_version":1,"rows":[{"path":["dispatcherAgent"],"value":"claude"}]}`), nil
	case "queue":
		return []byte(`[{"id":"q1","task":{"ref":"#5","title":"next"},"after":[]}]`), nil
	case "hold":
		return []byte(`[]`), nil
	case "policy":
		return []byte(`[{"kind":"text","name":"night","text":"merge on green","tty":"/dev/pts/3"}]`), nil
	}
	return nil, errors.New("unexpected crew call")
}

func (f *opsFake) argvs() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func newOpsServer(t *testing.T, f *opsFake, deltas ...runs.Delta) *Server {
	t.Helper()
	s := newReplyServer(t, nil, deltas...)
	s.mode = mode.Dispatcher
	s.crewCLI = f.run
	return s
}

func dispatcherDeltas(key, crew, worktree, project string, inferred bool) []runs.Delta {
	return []runs.Delta{
		{Source: "tmux", Key: key, Run: runs.Run{
			Agent: "claude", State: runs.StateIdle, Role: runs.RoleDispatcher, Worktree: worktree, Project: project,
			Tmux: &runs.TmuxRef{Session: "s", PaneID: key, Server: "100"},
		}},
		{Source: "crew", Key: key, Run: runs.Run{
			Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: crew, Inferred: inferred},
		}},
	}
}

func getSection(t *testing.T, s *Server, section string) (int, opsResponse) {
	t.Helper()
	rec := doReply(t, s, replyRequest("GET", "/api/ops/"+section, ""))
	var body opsResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v: %s", err, rec.Body)
		}
	}
	return rec.Code, body
}

// getOps reads every section and merges them into one response.
func getOps(t *testing.T, s *Server) (int, opsResponse) {
	t.Helper()
	var all opsResponse
	for _, section := range opsSections {
		code, b := getSection(t, s, section)
		if code != http.StatusOK {
			return code, opsResponse{}
		}
		switch section {
		case "usage":
			all.Usage, all.UsageError = b.Usage, b.UsageError
		case "capacity":
			all.Capacity, all.Hosts, all.CapacityError = b.Capacity, b.Hosts, b.CapacityError
		case "settings":
			all.Settings, all.SettingsError = b.Settings, b.SettingsError
		case "crews":
			all.Crews = b.Crews
		case "policies":
			all.Policies = b.Policies
		}
	}
	return http.StatusOK, all
}

func TestOpsServesEverySection(t *testing.T) {
	f := &opsFake{}
	deltas := dispatcherDeltas("%1", "17-1", "/repo/houston", "houston", false)
	deltas = append(deltas, dispatcherDeltas("%2", "18-2", "/repo/other", "other", true)...)
	s := newOpsServer(t, f, deltas...)

	code, body := getOps(t, s)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if body.Usage == nil || len(body.Usage.Engines) != 1 || *body.Usage.Engines[0].Windows[0].AheadPts != 12 {
		t.Errorf("usage %+v", body.Usage)
	}
	if body.Capacity == nil || body.Capacity.SlotFree != 13 || len(body.Hosts) != 1 {
		t.Errorf("capacity %+v hosts %+v", body.Capacity, body.Hosts)
	}
	if body.Settings == nil || body.Settings.DispatcherAgent != "claude" {
		t.Errorf("settings %+v", body.Settings)
	}
	if len(body.Crews) != 1 || body.Crews[0].Crew != "17-1" || len(body.Crews[0].Queue) != 1 {
		t.Errorf("crews %+v, want only the registry-named crew (an inferred one is never passed to crew)", body.Crews)
	}
	if len(body.Policies) != 1 || body.Policies[0].Project != "houston" || body.Policies[0].Policies[0].Text != "merge on green" {
		t.Errorf("policies %+v", body.Policies)
	}

	var sawPolicyDir bool
	for _, argv := range f.argvs() {
		if slices.Contains(argv, "18-2") {
			t.Errorf("inferred crew reached crew's argv: %v", argv)
		}
		if argv[1] == "policy" {
			sawPolicyDir = argv[0] == "/repo/houston"
		}
		for _, a := range argv[1:] {
			if a == "add" || a == "set" || a == "release" || a == "drop" || a == "--refresh" {
				t.Errorf("ops ran a writing crew command: %v", argv)
			}
		}
	}
	if !sawPolicyDir {
		t.Error("policy list did not run in the dispatcher's worktree")
	}
}

func TestOpsCachesOneRead(t *testing.T) {
	f := &opsFake{}
	s := newOpsServer(t, f)
	getOps(t, s)
	n := len(f.argvs())
	getOps(t, s)
	if got := len(f.argvs()); got != n {
		t.Errorf("second request ran crew again: %d calls, want %d", got, n)
	}
}

func TestOpsSlowSectionDoesNotDelayAFastOne(t *testing.T) {
	release := make(chan struct{})
	f := &opsFake{block: map[string]chan struct{}{"budget": release}}
	s := newOpsServer(t, f, dispatcherDeltas("%1", "17-1", "/repo/houston", "houston", false)...)

	slow := make(chan struct{})
	go func() {
		getSection(t, s, "usage")
		close(slow)
	}()
	_, body := getSection(t, s, "crews")
	if len(body.Crews) != 1 || len(body.Crews[0].Queue) != 1 {
		t.Errorf("crews %+v", body.Crews)
	}
	select {
	case <-slow:
		t.Fatal("usage answered while its crew read was still blocked")
	default:
	}
	close(release)
	<-slow
}

func TestOpsStaleSectionAnswersAtOnceAndRefreshes(t *testing.T) {
	f := &opsFake{}
	s := newOpsServer(t, f)
	getSection(t, s, "usage")

	release := make(chan struct{})
	f.mu.Lock()
	f.block = map[string]chan struct{}{"budget": release}
	f.mu.Unlock()
	s.ops.mu.Lock()
	e, ok := s.ops.sections["usage"]
	if !ok || e == nil {
		s.ops.mu.Unlock()
		t.Fatal("usage section not cached after its first read")
	}
	e.at = time.Now().Add(-2 * opsTTL)
	s.ops.mu.Unlock()

	done := make(chan opsResponse)
	go func() {
		_, b := getSection(t, s, "usage")
		done <- b
	}()
	select {
	case b := <-done:
		if b.Usage == nil {
			t.Error("stale request did not carry the cached usage")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale request waited for the refresh")
	}
	close(release)
	backdated := time.Now().Add(-opsTTL)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.ops.mu.Lock()
		e, ok := s.ops.sections["usage"]
		refreshed := ok && e != nil && e.loading == nil && e.at.After(backdated)
		s.ops.mu.Unlock()
		if refreshed {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("background refresh did not finish and replace the stale read")
}

func TestOpsUnknownSection(t *testing.T) {
	s := newOpsServer(t, &opsFake{})
	if code, _ := getSection(t, s, "nope"); code != http.StatusNotFound {
		t.Errorf("status %d, want 404", code)
	}
}

func TestOpsSectionErrorsStayLocal(t *testing.T) {
	f := &opsFake{fail: map[string]bool{"budget": true, "policy": true}}
	s := newOpsServer(t, f, dispatcherDeltas("%1", "17-1", "/repo/houston", "houston", false)...)

	code, body := getOps(t, s)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if body.Usage != nil || body.UsageError != "budget unavailable" {
		t.Errorf("usage %+v error %q", body.Usage, body.UsageError)
	}
	if body.Capacity == nil || body.Settings == nil || len(body.Crews) != 1 {
		t.Error("a failing budget read blanked the other sections")
	}
	if len(body.Policies) != 1 || body.Policies[0].Error != "policy unavailable" {
		t.Errorf("policies %+v", body.Policies)
	}
	raw, _ := json.Marshal(body)
	if strings.Contains(string(raw), "/home/someone") {
		t.Errorf("crew's stderr reached the client: %s", raw)
	}
}

func TestOpsHoldsFailureKeepsTheQueue(t *testing.T) {
	f := &opsFake{fail: map[string]bool{"hold": true}}
	s := newOpsServer(t, f, dispatcherDeltas("%1", "17-1", "/repo/houston", "houston", false)...)

	_, body := getOps(t, s)
	if len(body.Crews) != 1 {
		t.Fatalf("crews %+v", body.Crews)
	}
	c := body.Crews[0]
	if len(c.Queue) != 1 || c.QueueError != "" || c.HoldsError != "holds unavailable" {
		t.Errorf("crew %+v, want the queue kept and only the holds marked unavailable", c)
	}
}

func TestOpsPoliciesPerRepoNotPerName(t *testing.T) {
	f := &opsFake{}
	deltas := dispatcherDeltas("%1", "17-1", "/org-a/api", "api", false)
	deltas = append(deltas, dispatcherDeltas("%2", "18-1", "/org-b/api", "api", false)...)
	s := newOpsServer(t, f, deltas...)

	_, body := getOps(t, s)
	var dirs []string
	for _, argv := range f.argvs() {
		if len(argv) > 1 && argv[1] == "policy" {
			dirs = append(dirs, argv[0])
		}
	}
	slices.Sort(dirs)
	if !slices.Equal(dirs, []string{"/org-a/api", "/org-b/api"}) || len(body.Policies) != 2 {
		t.Errorf("policy reads in %v (%d groups), want one per repo even when the names match", dirs, len(body.Policies))
	}
}

func TestOpsNeedsCrew(t *testing.T) {
	s := newOpsServer(t, &opsFake{})
	s.crewCLI = nil
	if code, _ := getOps(t, s); code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", code)
	}
}

func TestOpsIsDispatcherOnly(t *testing.T) {
	f := &opsFake{}
	s := newOpsServer(t, f)
	s.mode = mode.Tmux
	if code, _ := getOps(t, s); code != http.StatusNotFound {
		t.Errorf("tmux mode status %d, want 404", code)
	}
	if len(f.argvs()) != 0 {
		t.Error("tmux mode ran crew")
	}
}

func TestOpsDispatchersSkipsPeersAndHistory(t *testing.T) {
	snap := []runs.Run{
		{Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: "b-1"}, Worktree: "/b"},
		{Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: "a-1"}, Worktree: "/a"},
		{Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: "a-1"}, Worktree: "/a2"},
		{Role: runs.RoleDispatcher, Host: "peer", Crew: &runs.CrewRef{Name: "p-1"}},
		{Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: "h-1", History: true}},
		{Role: runs.RoleWorker, Crew: &runs.CrewRef{Name: "w-1"}},
		{Role: runs.RoleDispatcher},
	}
	got := opsDispatchers(snap)
	var crews []string
	for _, d := range got {
		crews = append(crews, d.crew)
	}
	if !slices.Equal(crews, []string{"a-1", "b-1"}) {
		t.Errorf("crews %v, want local registry dispatchers once each, sorted", crews)
	}
}

func TestRemovedWorkspaceRoute(t *testing.T) {
	s := newOpsServer(t, &opsFake{})
	if code := doReply(t, s, replyRequest("GET", "/api/workspace", "")).Code; code != http.StatusNotFound {
		t.Errorf("GET /api/workspace status %d, want 404", code)
	}
}
