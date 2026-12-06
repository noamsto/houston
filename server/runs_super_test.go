package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/noamsto/houston/runs"
)

const (
	superCrew = "1796000000-1"
	superPane = "%9"
)

// superDeltas is the super agent's run as the registry composes it: the tmux
// layer (so Caps.Terminal is derived) plus the crew layer naming its crew.
func superDeltas() []runs.Delta {
	return []runs.Delta{
		{Source: "tmux", Key: superPane, Run: runs.Run{
			Agent: "claude", Role: runs.RoleDispatcher,
			Tmux: &runs.TmuxRef{PaneID: superPane},
		}},
		{Source: "crew", Key: superPane, Run: runs.Run{
			Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: superCrew, Super: true}, CrewBus: "crew-super:" + superCrew,
		}},
	}
}

func TestOwnerMessageToSuperGoesOnlyToItsPane(t *testing.T) {
	panes := &fakeRunPanes{}
	reply := &stubRunner{}
	s := newRunTerminalServer(t, panes, superDeltas()...)
	s.replyRunner = reply.run
	crewRuns := 0
	s.crewRunner = func(context.Context, string, crewExec) crewResult {
		crewRuns++
		return crewResult{}
	}
	cli := installFakeCrew(s)
	id := runs.PaneRunID(superPane)

	rec := doReply(t, s, replyRequest("POST", "/api/runs/"+id+"/input", `{"type":"text","text":"ship it"}`))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("input: got %d %q", rec.Code, rec.Body.String())
	}
	_, sent := panes.calls()
	if len(sent) != 1 || sent[0].pane.ID != superPane || sent[0].keys != "ship it" || !sent[0].enter {
		t.Fatalf("sent = %+v, want one %q to %s with enter", sent, "ship it", superPane)
	}

	rec = doReply(t, s, replyRequest("POST", "/api/runs/"+id+"/reply", `{"text":"x"}`))
	if rec.Code != http.StatusBadRequest || rec.Body.String() != "run is a dispatcher\n" {
		t.Fatalf("reply: got %d %q, want 400 run is a dispatcher", rec.Code, rec.Body.String())
	}
	if reply.count() != 0 || crewRuns != 0 || len(cli.calls) != 0 {
		t.Errorf("a crew command ran: reply %d, crew %d, cli %v", reply.count(), crewRuns, cli.calls)
	}
}

func TestReplyRefusesADispatcherRun(t *testing.T) {
	stub := &stubRunner{}
	s := newReplyServer(t, stub.run, crewDelta(func(r *runs.Run) { r.Role = runs.RoleDispatcher }))
	rec := doReply(t, s, replyRequest("POST", replyPath(t, s), replyBody(t, "x")))
	if rec.Code != http.StatusBadRequest || rec.Body.String() != "run is a dispatcher\n" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if stub.count() != 0 {
		t.Errorf("runner called %d times", stub.count())
	}
}

// superPaneDeltas is the super pane while discovery fails: a repo bus keys it
// as an ordinary dispatcher, and only the tmux layer's @crew_role marks it.
func superPaneDeltas() []runs.Delta {
	return []runs.Delta{
		{Source: "tmux", Key: superPane, Run: runs.Run{
			Agent: "claude", Role: runs.RoleDispatcher, SuperPane: true,
			Tmux: &runs.TmuxRef{PaneID: superPane},
		}},
		{Source: "crew", Key: superPane, Run: runs.Run{
			Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: superCrew}, CrewBus: "/w/repo/.git/crew",
		}},
	}
}

func TestRestartAndCloseRefuseTheSuperAgent(t *testing.T) {
	for name, deltas := range map[string][]runs.Delta{"super crew": superDeltas(), "super pane, ordinary crew": superPaneDeltas()} {
		t.Run(name, func(t *testing.T) { testRestartAndCloseRefuse(t, deltas) })
	}
}

func testRestartAndCloseRefuse(t *testing.T, deltas []runs.Delta) {
	f := newRestartFixture(t)
	for _, d := range deltas {
		f.s.runs.Apply(d)
	}
	crewRuns := 0
	f.s.crewRunner = func(context.Context, string, crewExec) crewResult {
		crewRuns++
		return crewResult{}
	}
	fake := f.fake(t)
	before := len(fake.calls)
	id := runs.PaneRunID(superPane)

	rec, resp := f.postPath(t, id, "restart", "{}")
	if rec.Code != http.StatusConflict || resp.Error != "the super agent is managed on its host" {
		t.Fatalf("restart: got %d %+v", rec.Code, resp)
	}
	rec, cresp := f.closeRun(t, id, `{"force":true}`)
	if rec.Code != http.StatusConflict || cresp.Error != "the super agent is managed on its host" {
		t.Fatalf("close: got %d %+v", rec.Code, cresp)
	}
	if crewRuns != 0 || len(fake.calls) != before {
		t.Errorf("crew ran: runner %d, cli %v", crewRuns, fake.calls[before:])
	}
	f.noWindowOrKill(t)
	if f.panes.resolves != 0 {
		t.Errorf("ResolvePane called %d times", f.panes.resolves)
	}
}
