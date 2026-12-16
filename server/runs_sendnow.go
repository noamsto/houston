package server

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/noamsto/houston/answer"
	"github.com/noamsto/houston/runs"
)

// queuedPlaceholder is the dim text Claude draws in an empty prompt while
// messages are queued.
const queuedPlaceholder = "Press up to edit queued messages"

// handleRunSendNow delivers the messages queued behind a running Claude turn
// right away by sending Claude Code's own "send now" chord (ctrl+x ctrl+s).
// Claude interrupts the current step and submits the whole queue. It acts only
// while the pane shows the "Queued · ctrl+x ctrl+s to send now" hint.
//
//	POST /api/runs/{id}/send-now
//	→ 204; 409 not Claude, or the pane does not show a queued message
func (s *Server) handleRunSendNow(w http.ResponseWriter, r *http.Request) {
	run, pane, ok := s.runPane(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !isClaudeAgent(run.Agent) {
		terminalRefusal(w, id, http.StatusConflict, "send now needs a Claude run")
		return
	}
	if run.State == runs.StateBlocked {
		terminalRefusal(w, id, http.StatusConflict, "run is waiting on a dialog")
		return
	}
	inMode, err := s.runPanes.PaneInMode(pane)
	if err != nil {
		terminalRefusal(w, id, http.StatusServiceUnavailable, "tmux unavailable")
		return
	}
	if inMode {
		terminalRefusal(w, id, http.StatusConflict, "pane is in copy mode")
		return
	}
	capture, width, err := s.runPanes.CapturePaneWidth(pane, answerCaptureLines)
	if err != nil {
		terminalRefusal(w, id, http.StatusServiceUnavailable, "tmux unavailable")
		return
	}
	text, box := answer.PendingInput(capture, width)
	switch {
	case !box:
		terminalRefusal(w, id, http.StatusConflict, "prompt changed")
		return
	case !answer.QueuedHint(capture, width):
		terminalRefusal(w, id, http.StatusConflict, "no message is queued")
		return
	case text != "" && !strings.HasPrefix(text, queuedPlaceholder):
		terminalRefusal(w, id, http.StatusConflict, "prompt has unsent text")
		return
	}
	for _, key := range []string{"C-x", "C-s"} {
		if err := s.runPanes.SendSpecialKey(pane, key); err != nil {
			slog.Warn("run send now: send failed", "id", id, "pane", pane.Target(), "err", err) //nolint:gosec // run id, pane target and error only
			terminalRefusal(w, id, http.StatusInternalServerError, "failed to send")
			return
		}
	}
	slog.Info("run send now", "id", id, "pane", pane.Target()) //nolint:gosec // run id and pane target only
	w.WriteHeader(http.StatusNoContent)
}
