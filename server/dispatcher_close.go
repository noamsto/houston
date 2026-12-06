package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/noamsto/houston/runs"
	"github.com/noamsto/houston/tmux"
)

type closeRequest struct {
	Force bool `json:"force"`
}

// closeResponse always carries live_workers; the handler refuses a dispatcher
// without a crew, so the count is never merely unknown.
type closeResponse struct {
	Error       string `json:"error,omitempty"`
	Busy        bool   `json:"busy,omitempty"`
	Closed      bool   `json:"closed,omitempty"`
	Crew        string `json:"crew,omitempty"`
	LiveWorkers int    `json:"live_workers"`
}

const closeBusyMsg = "the dispatcher is in the middle of a turn — close with force to interrupt it"

// handleRunClose ends a dispatcher run's engine session for good. Workers keep
// running, unwatched until a dispatcher is relaunched.
//
//	POST /api/runs/{id}/close {"force"?}
//
// Only a dispatcher with a live local pane is closable; the pane comes from
// server state, never the body.
func (s *Server) handleRunClose(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	reqID := r.PathValue("id")
	var (
		id      string // the registry's own id, set once the run is found: never the raw path value
		status  int
		crew    string
		pane    string
		force   bool
		workers int
	)
	reply := func(code int, body closeResponse) {
		status = code
		body.Crew, body.LiveWorkers = crew, workers
		writeDispatchJSON(w, code, body)
	}
	defer func() {
		slog.Info("dispatcher close", "id", id, "status", status, "crew", crew, "pane", pane,
			"force", force, "live_workers", workers, "duration", time.Since(start))
	}()

	if s.runs == nil {
		reply(http.StatusServiceUnavailable, closeResponse{Error: "run registry not started"})
		return
	}
	run, ok := s.findRun(reqID)
	if !ok {
		reply(http.StatusNotFound, closeResponse{Error: "no such run"})
		return
	}
	id = run.ID
	if run.Role != runs.RoleDispatcher {
		reply(http.StatusNotFound, closeResponse{Error: "run is not a dispatcher"})
		return
	}
	if run.SuperPane || (run.Crew != nil && run.Crew.Super) {
		reply(http.StatusConflict, closeResponse{Error: "the super agent is managed on its host"})
		return
	}
	if run.Crew == nil || run.Crew.Name == "" {
		reply(http.StatusNotFound, closeResponse{Error: "dispatcher has no crew"})
		return
	}
	if run.Crew.Inferred {
		reply(http.StatusNotFound, closeResponse{Error: "dispatcher crew is not registered"})
		return
	}
	crew, workers = run.Crew.Name, run.Crew.LiveWorkers

	r.Body = http.MaxBytesReader(w, r.Body, maxDispatchBody)
	var req closeRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		code, msg := http.StatusBadRequest, "malformed request body"
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			code, msg = http.StatusRequestEntityTooLarge, "request body too large"
		}
		reply(code, closeResponse{Error: msg})
		return
	}
	force = req.Force

	if !run.Caps.Terminal || run.Tmux == nil || run.Tmux.PaneID == "" {
		reply(http.StatusConflict, closeResponse{Error: "run has no terminal"})
		return
	}
	paneID := run.Tmux.PaneID
	pane = paneID
	// A pane already gone is success, so a retry after a dropped response (the
	// run lingers in the registry until the next tick) does not read as a failure.
	p, err := s.runPanes.ResolvePane(paneID)
	if errors.Is(err, tmux.ErrPaneNotFound) {
		reply(http.StatusOK, closeResponse{Closed: true})
		return
	}
	if err != nil {
		slog.Warn("dispatcher pane end: resolve failed", "id", id, "pane", paneID, "error", err)
		reply(http.StatusServiceUnavailable, closeResponse{Error: "tmux unavailable"})
		return
	}
	if tmux.ServerMismatch(run.Tmux.Server, p.Server) {
		reply(http.StatusConflict, closeResponse{Error: "terminal pane belongs to a different tmux server"})
		return
	}
	runServer := p.Server
	if runServer == "" {
		runServer = run.Tmux.Server
	}

	if !force {
		inUse, err := s.dispatcherInUse(run, p)
		if err != nil {
			slog.Warn("dispatcher close: capture failed", "id", id, "pane", paneID, "error", err)
			reply(http.StatusServiceUnavailable, closeResponse{Error: "tmux unavailable"})
			return
		}
		if inUse {
			reply(http.StatusConflict, closeResponse{Error: closeBusyMsg, Busy: true})
			return
		}
	}

	// Detached from the request: a dropped phone connection must not leave the
	// kill half-decided.
	ctx := context.WithoutCancel(r.Context())
	if abort := s.endDispatcherPane(ctx, id, paneID, runServer, force, dispatcherResponse{Error: closeBusyMsg, Busy: true}); abort != nil {
		reply(abort.code, closeResponse{Error: abort.body.Error, Busy: abort.body.Busy})
		return
	}
	reply(http.StatusOK, closeResponse{Closed: true})
}

// endDispatcherPane is the point-of-use half of a close: re-check busy and the
// pane's tmux server, then kill-pane by id. A pane already gone is success.
// Restart's old-pane step shares it.
func (s *Server) endDispatcherPane(ctx context.Context, id, paneID, server string, force bool, busy dispatcherResponse) *restartAbort {
	if !force {
		// A run missing from the registry is no evidence its pane is gone.
		if cur, ok := s.findRun(id); ok && restartBusy(cur) {
			return &restartAbort{http.StatusConflict, busy}
		}
	}
	p, err := s.runPanes.ResolvePane(paneID)
	if errors.Is(err, tmux.ErrPaneNotFound) {
		return nil
	}
	if err != nil {
		slog.Warn("dispatcher pane end: resolve failed", "pane", paneID, "error", err)
		return &restartAbort{http.StatusServiceUnavailable, dispatcherResponse{Error: "tmux unavailable"}}
	}
	if tmux.ServerMismatch(server, p.Server) {
		return &restartAbort{http.StatusConflict, dispatcherResponse{Error: "terminal pane belongs to a different tmux server"}}
	}
	if _, err := s.tmuxRun(ctx, []string{"kill-pane", "-t", paneID}); err != nil && !tmux.IsGoneMessage(err.Error()) {
		return &restartAbort{http.StatusBadGateway, dispatcherResponse{Error: "could not end the dispatcher session: " + err.Error()}}
	}
	return nil
}
