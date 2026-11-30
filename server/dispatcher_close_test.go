package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/noamsto/houston/runs"
	"github.com/noamsto/houston/tmux"
)

func (f *restartFixture) closeRun(t *testing.T, id, body string) (*httptest.ResponseRecorder, closeResponse) {
	t.Helper()
	rec, _ := f.postPath(t, id, "close", body)
	var resp closeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal %q: %v", rec.Body.String(), err)
	}
	return rec, resp
}

func (f *restartFixture) setLiveWorkers(n int) {
	f.s.runs.Apply(runs.Delta{Source: "crew", Key: "%5", Run: runs.Run{
		Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: f.crew, LiveWorkers: n}, CrewBus: f.repo.commonDir + "/crew",
	}})
}

// markInferred re-layers the fixture dispatcher's crew as inferred, keeping its
// valid crew id and CrewBus so only the explicit check can refuse it.
func (f *restartFixture) markInferred() {
	f.s.runs.Apply(runs.Delta{Source: "crew", Key: "%5", Run: runs.Run{
		Role: runs.RoleDispatcher, Crew: &runs.CrewRef{Name: f.crew, Inferred: true}, CrewBus: f.repo.commonDir + "/crew",
	}})
}

func (f *restartFixture) noNewWindow(t *testing.T) {
	t.Helper()
	for _, cmd := range []string{"new-window", "new-session", "kill-window"} {
		if f.index(cmd) >= 0 {
			t.Errorf("tmux %s was called: %v", cmd, f.tmux.all())
		}
	}
}

func TestCloseKillsPaneAndReportsWorkers(t *testing.T) {
	f := newRestartFixture(t)
	f.setLiveWorkers(2)
	rec, resp := f.closeRun(t, f.runID, "{}")
	if rec.Code != http.StatusOK || !resp.Closed || resp.LiveWorkers != 2 || resp.Crew != f.crew {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if kp := f.tmux.find("kill-pane"); !slices.Equal(kp, []string{"kill-pane", "-t", "%5"}) {
		t.Errorf("kill-pane: %v", kp)
	}
	f.noNewWindow(t)
}

func TestCloseNoSuchRun(t *testing.T) {
	f := newRestartFixture(t)
	rec, resp := f.closeRun(t, "pane-99", "{}")
	if rec.Code != http.StatusNotFound || resp.Closed {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called")
	}
}

func TestCloseWorkerRunRefused(t *testing.T) {
	f := newRestartFixture(t)
	f.s.runs.Apply(runs.Delta{Source: "tmux", Key: "%6", Run: runs.Run{
		Agent: "claude", State: runs.StateIdle, Role: runs.RoleWorker,
		Tmux: &runs.TmuxRef{Session: "proj", PaneID: "%6", Server: "100"},
	}})
	rec, resp := f.closeRun(t, runs.PaneRunID("%6"), "{}")
	if rec.Code != http.StatusNotFound || resp.Error != "run is not a dispatcher" {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called")
	}
}

func TestCloseRejectsBadBody(t *testing.T) {
	f := newRestartFixture(t)
	rec, _ := f.closeRun(t, f.runID, `{"nope":1}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", rec.Code)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called")
	}
}

func TestCloseRefusesBusyUnlessForced(t *testing.T) {
	f := newRestartFixture(t)
	f.setState(t, runs.StateRunning)
	rec, resp := f.closeRun(t, f.runID, "{}")
	if rec.Code != http.StatusConflict || !resp.Busy || resp.Error != closeBusyMsg {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called while busy")
	}
	rec, resp = f.closeRun(t, f.runID, `{"force":true}`)
	if rec.Code != http.StatusOK || !resp.Closed {
		t.Fatalf("forced: got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") < 0 {
		t.Errorf("forced close did not kill the pane")
	}
}

func TestCloseRefusesOpenPermissionDialog(t *testing.T) {
	f := newRestartFixture(t)
	f.panes.capture = permissionDialogCapture(t)
	rec, resp := f.closeRun(t, f.runID, "{}")
	if rec.Code != http.StatusConflict || !resp.Busy {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called")
	}
}

func TestCloseServerMismatchAtKillRefused(t *testing.T) {
	f := newRestartFixture(t)
	f.panes.resolve = func(n int) (tmux.Pane, error) {
		if n >= 2 {
			return tmux.Pane{ID: "%5", Server: "200"}, nil
		}
		return tmux.Pane{ID: "%5", Server: "100"}, nil
	}
	rec, resp := f.closeRun(t, f.runID, "{}")
	if rec.Code != http.StatusConflict || resp.Closed {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called on a different server")
	}
}

func TestCloseServerMismatchUpFrontRefused(t *testing.T) {
	f := newRestartFixture(t)
	f.panes.resolve = func(int) (tmux.Pane, error) { return tmux.Pane{ID: "%5", Server: "200"}, nil }
	rec, _ := f.closeRun(t, f.runID, "{}")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409", rec.Code)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called")
	}
}

func TestCloseGonePaneUpFrontIsSuccess(t *testing.T) {
	f := newRestartFixture(t)
	f.panes.resolve = func(int) (tmux.Pane, error) { return tmux.Pane{}, tmux.ErrPaneNotFound }
	rec, resp := f.closeRun(t, f.runID, "{}")
	if rec.Code != http.StatusOK || !resp.Closed {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called for a gone pane")
	}
}

func TestCloseDispatcherWithoutCrewRefused(t *testing.T) {
	f := newRestartFixture(t)
	f.addRun(t, "%7", runs.StateIdle, false)
	rec, resp := f.closeRun(t, runs.PaneRunID("%7"), "{}")
	if rec.Code != http.StatusNotFound || resp.Error != "dispatcher has no crew" {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called")
	}
}

func TestCloseInferredCrewRefused(t *testing.T) {
	f := newRestartFixture(t)
	f.markInferred()
	rec, resp := f.closeRun(t, f.runID, `{"force":true}`)
	if rec.Code != http.StatusNotFound || resp.Error != "dispatcher crew is not registered" {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	f.noNewWindow(t)
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called: %v", f.tmux.all())
	}
}

func TestCloseGonePaneIsSuccess(t *testing.T) {
	f := newRestartFixture(t)
	f.panes.resolve = func(n int) (tmux.Pane, error) {
		if n >= 2 {
			return tmux.Pane{}, tmux.ErrPaneNotFound
		}
		return tmux.Pane{ID: "%5", Server: "100"}, nil
	}
	rec, resp := f.closeRun(t, f.runID, "{}")
	if rec.Code != http.StatusOK || !resp.Closed {
		t.Fatalf("got %d %+v", rec.Code, resp)
	}
	if f.index("kill-pane") >= 0 {
		t.Errorf("kill-pane called for a gone pane")
	}
}
