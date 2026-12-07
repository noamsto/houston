package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/noamsto/houston/answer"
	"github.com/noamsto/houston/runs"
	"github.com/noamsto/houston/tmux"

	"github.com/noamsto/hookyard/pkg/envelope"
)

// supportsPendingInput reports whether the engine draws an input box
// answer.PendingInput can read.
func supportsPendingInput(agent string) bool {
	if isClaudeAgent(agent) {
		return true
	}
	e, _ := envelope.EngineForProcess(agent)
	return e == envelope.Pi || agent == string(envelope.Pi)
}

// capturePending reads the unsent text of a run's input box.
// busy reports claude's busy footer above the box.
func (s *Server) capturePending(pane tmux.Pane) (text string, box, busy bool, err error) {
	capture, width, err := s.runPanes.CapturePaneWidth(pane, answerCaptureLines)
	if err != nil {
		return "", false, false, err
	}
	text, box = answer.PendingInput(capture, width)
	return text, box, answer.Busy(capture, width), nil
}

// handleRunPendingInput returns the text typed in the run's terminal prompt
// but not yet sent; "" when there is none or the engine is unsupported. The
// text is never logged.
//
//	GET /api/runs/{id}/pending-input → 200 {"text":"..."}
func (s *Server) handleRunPendingInput(w http.ResponseWriter, r *http.Request) {
	run, pane, ok := s.runPane(w, r)
	if !ok {
		return
	}
	text := ""
	if supportsPendingInput(run.Agent) {
		var err error
		text, _, _, err = s.capturePending(pane)
		if err != nil {
			slog.Warn("run pending input: capture failed", "id", run.ID, "pane", pane.Target(), "err", err) //nolint:gosec // run id, pane target and error only
			http.Error(w, "tmux unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	slog.Debug("run pending input", "id", run.ID, "pane", pane.Target(), "text_len", len(text)) //nolint:gosec // run id, pane target and length only
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Text string `json:"text"`
	}{text})
}

// pendingClearPolls bounds the wait (about a second) for C-c to take effect.
const pendingClearPolls = 10

// clearPendingInput empties the run's terminal prompt before a send: C-c, but
// only while text is pending, because C-c on an empty Claude prompt arms its
// exit. It refuses (a status and detail) when C-c could do harm.
func (s *Server) clearPendingInput(run runs.Run, pane tmux.Pane) (int, string) {
	if !supportsPendingInput(run.Agent) {
		return http.StatusConflict, "clear_first needs a Claude or pi run"
	}
	if run.State == runs.StateBlocked {
		return http.StatusConflict, "run is waiting on a dialog"
	}
	if run.State == runs.StateThinking || run.State == runs.StateRunning || run.State == runs.StateCompacting {
		return http.StatusConflict, "run is working"
	}
	inMode, err := s.runPanes.PaneInMode(pane)
	if err != nil {
		return http.StatusServiceUnavailable, "tmux unavailable"
	}
	if inMode {
		return http.StatusConflict, "pane is in copy mode"
	}
	text, box, busy, err := s.capturePending(pane)
	if err != nil {
		return http.StatusServiceUnavailable, "tmux unavailable"
	}
	if busy {
		return http.StatusConflict, "run is working"
	}
	if !box {
		return http.StatusConflict, "prompt changed"
	}
	if text == "" {
		return 0, ""
	}
	if err := s.runPanes.SendSpecialKey(pane, "C-c"); err != nil {
		return http.StatusInternalServerError, "failed to clear: " + err.Error()
	}
	for range pendingClearPolls {
		time.Sleep(orDefault(s.answerPoll, answerPollInterval))
		text, box, _, err = s.capturePending(pane)
		if err != nil {
			return http.StatusServiceUnavailable, "tmux unavailable"
		}
		if box && text == "" {
			return 0, ""
		}
	}
	return http.StatusConflict, "prompt did not clear"
}
