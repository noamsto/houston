package runs

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/tmux"
)

// fakeProject stands in for the resolver so deltasFromTmux tests never shell
// out to git.
func fakeProject(root string) string { return "proj-" + filepath.Base(root) }

func TestDeltasFromTmuxJoinsPanesToWindows(t *testing.T) {
	wins := []tmux.WindowOptions{{
		Session: "lazytmux", Window: 2, Branch: "feat/320",
		IssueID: "#320", PRNumber: "565", PRState: "open", PRCheckState: "passing",
		CrewName: "mauve", CrewColor: "colour168", GitRoot: "/home/n/git/lazytmux",
	}}
	panes := []tmux.PaneOptions{{
		PaneID: "%459", Target: "lazytmux:2", ClaudeStatus: "processing 1788 ", ServerPID: "1966",
	}}

	got := deltasFromTmux(wins, panes, fakeProject)
	if len(got) != 1 {
		t.Fatalf("%d deltas, want 1", len(got))
	}
	d := got[0]
	if d.Key != "%459" {
		t.Fatalf("Key = %q, want the pane id", d.Key)
	}
	if d.Run.Tmux == nil || d.Run.Tmux.Server != "1966" {
		t.Errorf("Tmux.Server = %+v, want 1966 to flow through from p.ServerPID", d.Run.Tmux)
	}
	if d.Run.State != StateRunning {
		t.Errorf("State = %q, want running (from @claude_status)", d.Run.State)
	}
	if d.Run.Branch != "feat/320" {
		t.Errorf("Branch = %q — the pane must inherit its window's enrichment", d.Run.Branch)
	}
	if d.Run.Issue == nil || d.Run.Issue.ID != "#320" {
		t.Errorf("Issue = %+v, want #320", d.Run.Issue)
	}
	if d.Run.PR == nil || d.Run.PR.Number != "565" || d.Run.PR.CheckState != "passing" {
		t.Errorf("PR = %+v", d.Run.PR)
	}
	if d.Run.Crew == nil || d.Run.Crew.Codename != "mauve" || d.Run.Crew.Name != "" || d.Run.Crew.Color != "#d75f87" {
		t.Errorf("Crew = %+v", d.Run.Crew)
	}
	if d.Run.Repo != "lazytmux" {
		t.Errorf("Repo = %q, want the git root's base name", d.Run.Repo)
	}
	if d.Run.Agent != "claude" {
		t.Errorf("Agent = %q, want claude — a non-empty @claude_status makes this an agent run", d.Run.Agent)
	}
	if d.Run.UpdatedAt != 1788 {
		t.Errorf("UpdatedAt = %d, want 1788 — the second field of @claude_status is the epoch", d.Run.UpdatedAt)
	}
}

func TestDeltasFromTmuxOmitsAbsentEnrichment(t *testing.T) {
	got := deltasFromTmux(
		[]tmux.WindowOptions{{Session: "houston", Window: 1, Branch: "main"}},
		[]tmux.PaneOptions{{PaneID: "%1", Target: "houston:1"}},
		fakeProject,
	)
	d := got[0].Run
	if d.Issue != nil || d.PR != nil || d.Crew != nil {
		t.Fatalf("absent options must stay nil, got issue=%+v pr=%+v crew=%+v", d.Issue, d.PR, d.Crew)
	}
	if d.Branch != "main" {
		t.Errorf("Branch = %q, want main", d.Branch)
	}
}

func TestDeltasFromTmuxSkipsRolePanes(t *testing.T) {
	// A role-grid pane (spec-critic, plan-critic, …) parks on the crew bus
	// under role:<branch>:<role>, not worker:<branch> — it must never surface
	// as its own "needs you" card, only the lead's pane should.
	got := deltasFromTmux(
		[]tmux.WindowOptions{{Session: "houston", Window: 1, Branch: "fix/412", CrewName: "ash"}},
		[]tmux.PaneOptions{
			{PaneID: "%40", Target: "houston:1", ClaudeStatus: "processing 1"},
			{PaneID: "%41", Target: "houston:1", ClaudeStatus: "waiting", CrewRole: "spec-critic"},
			{PaneID: "%42", Target: "houston:1", ClaudeStatus: "waiting", CrewRole: "plan-critic"},
		},
		fakeProject,
	)
	if len(got) != 1 {
		t.Fatalf("%d deltas, want 1 (role panes must not become listed runs)", len(got))
	}
	if got[0].Key != "%40" {
		t.Errorf("Key = %q, want the lead pane %%40", got[0].Key)
	}
}

func TestDeltasFromTmuxSuperPane(t *testing.T) {
	wins := []tmux.WindowOptions{{Session: "super", Window: 0, CrewName: "dispatcher"}}
	panes := []tmux.PaneOptions{
		{PaneID: "%9", Target: "super:0", ClaudeStatus: "waiting", CrewRole: tmux.CrewRoleSuper},
		{PaneID: "%10", Target: "super:0", ClaudeStatus: "waiting", CrewRole: "plan-critic"},
	}
	got := deltasFromTmux(wins, panes, fakeProject)
	if len(got) != 1 {
		t.Fatalf("%d deltas, want 1 (the role pane stays skipped)", len(got))
	}
	if r := got[0].Run; got[0].Key != "%9" || r.Role != RoleDispatcher || r.Crew == nil || r.Crew.Super || !r.SuperPane {
		t.Errorf("delta = %+v, want the super pane as a SuperPane dispatcher without Crew.Super (the pin comes from the crew layer)", got[0])
	}

	got = deltasFromTmux(tmux.WithoutCrew(wins), tmux.WithoutSuper(panes), fakeProject)
	if len(got) != 1 || got[0].Key != "%9" || got[0].Run.Crew != nil {
		t.Errorf("tmux mode: %+v, want the super pane listed plain with no Crew", got)
	}
}

func TestDeltasFromTmuxKeepsTheGridLeadPane(t *testing.T) {
	// The dispatcher stamps @crew_role=lead on the worker's own pane in a role
	// grid; it is the worker, so it stays a listed run while the critics don't.
	got := deltasFromTmux(
		[]tmux.WindowOptions{{Session: "houston", Window: 1, Branch: "fix/412", CrewName: "ash"}},
		[]tmux.PaneOptions{
			{PaneID: "%40", Target: "houston:1", ClaudeStatus: "processing 1", CrewRole: "lead"},
			{PaneID: "%41", Target: "houston:1", ClaudeStatus: "waiting", CrewRole: "plan-critic"},
		},
		fakeProject,
	)
	if len(got) != 1 {
		t.Fatalf("%d deltas, want 1 (the lead only)", len(got))
	}
	if got[0].Key != "%40" {
		t.Errorf("Key = %q, want the lead pane %%40", got[0].Key)
	}
}

func TestDeltasFromTmuxSkipsPanesWithNoWindow(t *testing.T) {
	got := deltasFromTmux(nil, []tmux.PaneOptions{{PaneID: "%9", Target: "ghost:1"}}, fakeProject)
	if len(got) != 0 {
		t.Fatalf("%d deltas for a pane whose window was not listed, want 0", len(got))
	}
}

func TestDeltasFromTmuxLeavesAgentEmptyWithNoClaudeStatus(t *testing.T) {
	// A shell, a build, htop — the enrichment (branch, worktree) still reaches
	// the layer harmlessly, but it must not turn into a listed run.
	got := deltasFromTmux(
		[]tmux.WindowOptions{{Session: "houston", Window: 1, Branch: "main"}},
		[]tmux.PaneOptions{{PaneID: "%1", Target: "houston:1"}},
		fakeProject,
	)
	if got[0].Run.Agent != "" {
		t.Fatalf("Agent = %q, want empty — no @claude_status means no agent", got[0].Run.Agent)
	}
	if got[0].Run.Branch != "main" {
		t.Fatalf("Branch = %q, enrichment must still reach a plain pane's layer", got[0].Run.Branch)
	}
}

// fakeLister drives TmuxSource.Run in tests without shelling out to tmux. It
// replays one step per call, repeating the last step once steps run out.
type fakeLister struct {
	steps []fakeStep
	calls int
}

type fakeStep struct {
	wins  []tmux.WindowOptions
	panes []tmux.PaneOptions
	err   error
}

func (f *fakeLister) step() fakeStep {
	i := f.calls
	if i >= len(f.steps) {
		i = len(f.steps) - 1
	}
	f.calls++
	return f.steps[i]
}

func (f *fakeLister) ListWindowOptions() ([]tmux.WindowOptions, error) {
	s := f.step()
	return s.wins, s.err
}

func (f *fakeLister) ListPaneOptions() ([]tmux.PaneOptions, error) {
	// step() must only be called once per tick; ListWindowOptions already
	// advanced the cursor for this tick, so replay the same step here.
	i := max(f.calls-1, 0)
	if i >= len(f.steps) {
		i = len(f.steps) - 1
	}
	return f.steps[i].panes, f.steps[i].err
}

func TestTmuxSourceRun(t *testing.T) {
	claudePane := tmux.PaneOptions{PaneID: "%1", Target: "houston:1", ClaudeStatus: "processing 1 "}
	claudeWin := tmux.WindowOptions{Session: "houston", Window: 1, Branch: "main"}

	f := &fakeLister{steps: []fakeStep{
		{wins: []tmux.WindowOptions{claudeWin}, panes: []tmux.PaneOptions{claudePane}}, // tick 1: pane present
		{err: errors.New("tmux boom")}, // tick 2: transient error
		{wins: []tmux.WindowOptions{claudeWin}, panes: []tmux.PaneOptions{claudePane}}, // tick 3: still present — proves tick 2 retired nothing
		{wins: nil, panes: nil}, // tick 4: pane genuinely gone
	}}

	src := NewTmuxSource(f, 5*time.Millisecond, mode.Dispatcher)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan Delta, 16)
	done := make(chan error, 1)
	go func() { done <- src.Run(ctx, out) }()

	recv := func(t *testing.T) Delta {
		t.Helper()
		select {
		case d := <-out:
			return d
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for a delta")
			return Delta{}
		}
	}

	// Tick 1: the pane is listed, agent set from its claude_status.
	d := recv(t)
	if d.Gone || d.Key != "%1" || d.Run.Agent != "claude" {
		t.Fatalf("tick 1: got %+v, want a live claude-agent delta for %%1", d)
	}

	// Tick 2 (the error tick) must emit nothing, and this second receive is
	// the only place that shows it: a regression emitting Gone on error yields
	// update, Gone, update, Gone, whose tail is identical to the correct
	// sequence. Assert !d.Gone here, not merely that a Gone arrives later.
	d = recv(t)
	if d.Gone || d.Key != "%1" {
		t.Fatalf("got %+v, want tick 3's live update for %%1 — the error tick must not have retired it", d)
	}

	// Tick 4: the pane is genuinely gone.
	d = recv(t)
	if !d.Gone || d.Key != "%1" {
		t.Fatalf("got %+v, want tick 4's Gone for %%1", d)
	}

	select {
	case extra := <-out:
		t.Fatalf("unexpected extra delta %+v", extra)
	case <-time.After(50 * time.Millisecond):
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run returned %v, want context.Canceled", err)
	}
}

func TestTmuxSourceModeCrewEnrichment(t *testing.T) {
	tests := []struct {
		name     string
		mode     mode.Mode
		wantCrew bool
	}{
		{"dispatcher", mode.Dispatcher, true},
		{"tmux", mode.Tmux, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeLister{steps: []fakeStep{{
				wins: []tmux.WindowOptions{{Session: "s", Window: 1, CrewName: "dispatcher", CrewColor: "colour99"}},
				panes: []tmux.PaneOptions{
					{PaneID: "%1", Target: "s:1", ClaudeStatus: "processing 1 ", CrewRole: "lead"},
					{PaneID: "%2", Target: "s:1", ClaudeStatus: "processing 1 ", CrewRole: "spec-critic"},
				},
			}}}
			// A long interval keeps the run to one tick, so the channel holds
			// everything the tick emitted by the time Run blocks on the ticker.
			src := NewTmuxSource(f, time.Hour, tt.mode)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			out := make(chan Delta, 16)
			done := make(chan error, 1)
			go func() { done <- src.Run(ctx, out) }()

			var d Delta
			select {
			case d = <-out:
			case <-time.After(time.Second):
				t.Fatal("timed out waiting for a delta")
			}
			if d.Key != "%1" {
				t.Fatalf("Key = %q, want the lead pane %%1", d.Key)
			}
			select {
			case extra := <-out:
				t.Fatalf("unexpected extra delta %+v — the role pane must stay skipped", extra)
			case <-time.After(50 * time.Millisecond):
			}

			if tt.wantCrew {
				if d.Run.Role != RoleDispatcher || d.Run.Crew == nil || d.Run.Crew.Codename != "dispatcher" {
					t.Errorf("Role = %q, Crew = %+v, want dispatcher role and crew", d.Run.Role, d.Run.Crew)
				}
			} else if d.Run.Role != "" || d.Run.Crew != nil {
				t.Errorf("Role = %q, Crew = %+v, want neither in tmux mode", d.Run.Role, d.Run.Crew)
			}

			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("Run returned %v, want context.Canceled", err)
			}
		})
	}
}

func TestDeltasFromTmuxDropsNoneSentinel(t *testing.T) {
	wins := []tmux.WindowOptions{{
		Session: "s", Window: 1, IssueID: "none", PRNumber: "7",
		PRState: "none", PRCheckState: "none", PRMergeable: "none",
	}}
	panes := []tmux.PaneOptions{{PaneID: "%1", Target: "s:1", ClaudeStatus: "idle 1 "}}

	r := deltasFromTmux(wins, panes, fakeProject)[0].Run
	if r.Issue != nil {
		t.Errorf("Issue = %+v, want nil", r.Issue)
	}
	if r.PR == nil || r.PR.Number != "7" || r.PR.State != "" || r.PR.CheckState != "" || r.PR.Mergeable != "" {
		t.Errorf("PR = %+v, want number only", r.PR)
	}
}

func TestDeltasFromTmuxProjectAndRole(t *testing.T) {
	tests := []struct {
		name        string
		win         tmux.WindowOptions
		wantProject string
		wantRole    string
	}{
		{"dispatcher", tmux.WindowOptions{CrewName: "dispatcher", GitRoot: "/g/houston"}, "proj-houston", RoleDispatcher},
		{"worker", tmux.WindowOptions{CrewName: "mauve", GitRoot: "/g/houston"}, "proj-houston", RoleWorker},
		{"solo", tmux.WindowOptions{GitRoot: "/g/houston"}, "proj-houston", ""},
		{"no git root", tmux.WindowOptions{CrewName: "mauve"}, "", RoleWorker},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.win.Session, tt.win.Window = "s", 1
			got := deltasFromTmux(
				[]tmux.WindowOptions{tt.win},
				[]tmux.PaneOptions{{PaneID: "%1", Target: "s:1", ClaudeStatus: "idle 1 "}},
				fakeProject,
			)
			r := got[0].Run
			if r.Project != tt.wantProject {
				t.Errorf("Project = %q, want %q", r.Project, tt.wantProject)
			}
			if r.Role != tt.wantRole {
				t.Errorf("Role = %q, want %q", r.Role, tt.wantRole)
			}
		})
	}
}

func TestDeltasFromTmuxSuperPaneInAnyWindow(t *testing.T) {
	for name, crewName := range map[string]string{"no crew name": "", "worker codename": "bronze"} {
		t.Run(name, func(t *testing.T) {
			wins := []tmux.WindowOptions{{Session: "s", Window: 1, CrewName: crewName, CrewColor: "colour99", Branch: "feat/x", GitRoot: "/wt/x", PRNumber: "7"}}
			panes := []tmux.PaneOptions{{PaneID: "%9", Target: "s:1", ClaudeStatus: "idle", CrewRole: tmux.CrewRoleSuper}}
			got := deltasFromTmux(wins, panes, fakeProject)
			if len(got) != 1 {
				t.Fatalf("%d deltas, want 1", len(got))
			}
			if r := got[0].Run; r.Role != RoleDispatcher || !r.SuperPane {
				t.Errorf("run = role %q SuperPane %v, want a SuperPane dispatcher", r.Role, r.SuperPane)
			}
			if r := got[0].Run; r.Branch != "" || r.PR != nil || r.Worktree != "" || r.Crew == nil || r.Crew.Color != "" {
				t.Errorf("run = %+v, want none of the window's branch, PR, worktree or colour", r)
			}
		})
	}

	t.Run("plain pane in an unnamed window is no dispatcher", func(t *testing.T) {
		wins := []tmux.WindowOptions{{Session: "s", Window: 1}}
		panes := []tmux.PaneOptions{{PaneID: "%9", Target: "s:1", ClaudeStatus: "idle"}}
		for _, d := range deltasFromTmux(wins, panes, fakeProject) {
			if d.Run.Role == RoleDispatcher || d.Run.SuperPane {
				t.Errorf("run = %+v, want no dispatcher", d.Run)
			}
		}
	})
}

// Tmux mode has no dispatcher: a super pane must come out as a plain run.
func TestTmuxSourceModeIgnoresSuperPane(t *testing.T) {
	f := &fakeLister{steps: []fakeStep{{
		wins:  []tmux.WindowOptions{{Session: "s", Window: 1}},
		panes: []tmux.PaneOptions{{PaneID: "%9", Target: "s:1", ClaudeStatus: "idle 1 ", CrewRole: tmux.CrewRoleSuper}},
	}}}
	src := NewTmuxSource(f, time.Hour, mode.Tmux)
	out := make(chan Delta, 16)
	go func() { _ = src.Run(t.Context(), out) }()
	select {
	case d := <-out:
		if d.Run.Role != "" || d.Run.SuperPane || d.Run.Crew != nil {
			t.Errorf("run = %+v, want a plain run in tmux mode", d.Run)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for a delta")
	}
}

func TestDeltasFromTmuxSuperPaneInDispatcherWindowKeepsNoRepoData(t *testing.T) {
	wins := []tmux.WindowOptions{{Session: "super", Window: 0, CrewName: dispatcherCrewName, GitRoot: "/r/tmux-og", Branch: "feat/x", PRNumber: "541", IssueID: "541"}}
	panes := []tmux.PaneOptions{{PaneID: "%9", Target: "super:0", ClaudeStatus: "waiting", CrewRole: tmux.CrewRoleSuper}}
	got := deltasFromTmux(wins, panes, func(root string) string { return filepath.Base(root) })
	if len(got) != 1 {
		t.Fatalf("deltas = %d, want 1", len(got))
	}
	r := got[0].Run
	if r.Project != "" || r.Repo != "" || r.Worktree != "" || r.Branch != "" || r.PR != nil || r.Issue != nil {
		t.Errorf("super run = %+v, want no repo, project, branch, issue or PR from its window", r)
	}
	if r.Role != RoleDispatcher || r.Crew == nil || r.Crew.Codename != dispatcherCrewName {
		t.Errorf("super run = role %q crew %+v, want a dispatcher", r.Role, r.Crew)
	}
}
