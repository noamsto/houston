package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/noamsto/houston/runs"
	"github.com/noamsto/houston/tmux"
)

// maxInputBody matches the legacy send-with-images limit, which is what an
// image upload needs.
const maxInputBody = 50 << 20

// maxInputText is the cap on literal text handed to SendKeys (32 chunks).
const maxInputText = 256 << 10

// runPaneOps is what the run-addressed terminal routes need from tmux.
type runPaneOps interface {
	ResolvePane(paneID string) (tmux.Pane, error)
	SendKeys(ctx context.Context, p tmux.Pane, keys string, enter bool) error
	SendPasted(ctx context.Context, p tmux.Pane, text string, enter bool) error
	SendSpecialKey(p tmux.Pane, key string) error
	CapturePaneWidth(p tmux.Pane, lines int) (string, int, error)
	PaneInMode(p tmux.Pane) (bool, error)
}

// terminalKeys mirrors MobileInputBar's quick actions plus the choice ordinals
// a tap sends. It bounds the POST input route's "key" type only: the WebSocket
// "input" message carries raw keystrokes by design.
var terminalKeys = map[string]bool{
	"Escape": true, "C-c": true, "Enter": true, "Tab": true, "BTab": true,
	"Up": true, "Down": true, "M-p": true, "C-o": true, "C-z": true,
	"y": true, "n": true,
	"1": true, "2": true, "3": true, "4": true, "5": true,
	"6": true, "7": true, "8": true, "9": true,
}

type runInput struct {
	Type   string        `json:"type"`
	Text   string        `json:"text"`
	Key    string        `json:"key"`
	Images []imageUpload `json:"images"`
	// ClearFirst empties the terminal prompt before a text or image send.
	ClearFirst bool `json:"clear_first"`
}

// runPane resolves a run to the live tmux pane it runs in, writing the refusal
// itself when there is none. The pane id is re-resolved against tmux on every
// request because the registry's view is only as fresh as its last poll.
func (s *Server) runPane(w http.ResponseWriter, r *http.Request) (runs.Run, tmux.Pane, bool) {
	id := r.PathValue("id")
	if s.runs == nil {
		terminalRefusal(w, id, http.StatusServiceUnavailable, "run registry not started")
		return runs.Run{}, tmux.Pane{}, false
	}

	run, ok := s.findRun(id)
	if !ok {
		terminalRefusal(w, id, http.StatusNotFound, "no such run")
		return runs.Run{}, tmux.Pane{}, false
	}
	pane, code, detail := s.resolveRunPane(run)
	if code != 0 {
		terminalRefusal(w, id, code, detail)
		return runs.Run{}, tmux.Pane{}, false
	}
	return run, pane, true
}

// resolveRunPane is runPane's resolution ladder without writing a response, so
// a JSON route can reuse it. It returns the pane with code 0, or the HTTP
// status and detail to refuse with.
func (s *Server) resolveRunPane(run runs.Run) (tmux.Pane, int, string) {
	if !run.Caps.Terminal || run.Tmux == nil || run.Tmux.PaneID == "" {
		return tmux.Pane{}, http.StatusConflict, "run has no terminal"
	}

	pane, err := s.runPanes.ResolvePane(run.Tmux.PaneID)
	if err != nil {
		if errors.Is(err, tmux.ErrPaneNotFound) {
			slog.Debug("resolve run pane failed", "id", run.ID, "pane_id", run.Tmux.PaneID, "error", err)
			return tmux.Pane{}, http.StatusConflict, "terminal pane is gone"
		}
		slog.Warn("resolve run pane failed", "id", run.ID, "pane_id", run.Tmux.PaneID, "error", err)
		return tmux.Pane{}, http.StatusServiceUnavailable, "tmux unavailable"
	}
	if tmux.ServerMismatch(run.Tmux.Server, pane.Server) {
		slog.Info("resolve run pane refused: server mismatch", "id", run.ID, "pane_id", run.Tmux.PaneID, "run_server", run.Tmux.Server, "pane_server", pane.Server)
		return tmux.Pane{}, http.StatusConflict, "terminal pane belongs to a different tmux server"
	}
	return pane, 0, ""
}

func terminalRefusal(w http.ResponseWriter, id string, code int, detail string) {
	slog.Info("run terminal refused", "id", id, "status", code, "outcome", detail)
	http.Error(w, detail, code)
}

// handleRunTerminal streams a run's pane over a WebSocket.
//
//	GET /api/runs/{id}/terminal  (upgrade)
//
// Resolution failures are plain HTTP errors, returned before the upgrade.
func (s *Server) handleRunTerminal(w http.ResponseWriter, r *http.Request) {
	_, pane, ok := s.runPane(w, r)
	if !ok {
		return
	}

	up := s.wsUpgrader()
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("websocket upgrade failed", "error", err)
		return
	}

	servePane(conn, s.tmux, controlManagerAdapter{mgr: s.controlMgr}, s.registry, pane, metaPollInterval)
}

// handleRunInput sends one piece of input to a run's pane.
//
//	POST /api/runs/{id}/input
//	  {"type":"text","text":"..."}                     literal text, then Enter
//	  {"type":"key","key":"<terminalKeys>"}            one key, no Enter
//	  {"type":"image","text":"...","images":[{...}]}   temp-file paths + text, then Enter
//	  text and image take "clear_first":true: C-c the prompt's unsent text first
//	  (409 while the run works, in copy mode, or not Claude/pi)
//	→ 204
func (s *Server) handleRunInput(w http.ResponseWriter, r *http.Request) {
	run, pane, ok := s.runPane(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")

	r.Body = http.MaxBytesReader(w, r.Body, maxInputBody)
	var in runInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			inputOutcome(w, id, pane, in, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		inputOutcome(w, id, pane, in, http.StatusBadRequest, "malformed request body")
		return
	}

	var err error
	switch in.Type {
	case "text":
		if len(in.Text) > maxInputText {
			inputOutcome(w, id, pane, in, http.StatusRequestEntityTooLarge, "text too long")
			return
		}
		if strings.TrimSpace(in.Text) == "" {
			inputOutcome(w, id, pane, in, http.StatusBadRequest, "empty text")
			return
		}
		if !s.clearFirst(w, id, run, pane, in) {
			return
		}
		err = s.runPanes.SendPasted(r.Context(), pane, in.Text, true)
	case "key":
		if !terminalKeys[in.Key] {
			inputOutcome(w, id, pane, in, http.StatusBadRequest, "key not allowed")
			return
		}
		err = s.runPanes.SendSpecialKey(pane, in.Key)
	case "image":
		if len(in.Text) > maxInputText {
			inputOutcome(w, id, pane, in, http.StatusRequestEntityTooLarge, "text too long")
			return
		}
		if len(in.Images) == 0 {
			inputOutcome(w, id, pane, in, http.StatusBadRequest, "no images provided")
			return
		}
		if !s.clearFirst(w, id, run, pane, in) {
			return
		}
		paths, status, saveErr := saveImages(in.Images)
		if saveErr != nil {
			inputOutcome(w, id, pane, in, status, saveErr.Error())
			return
		}
		message := strings.Join(paths, " ")
		if in.Text != "" {
			message += " " + in.Text
		}
		err = s.runPanes.SendPasted(r.Context(), pane, message, true)
	default:
		inputOutcome(w, id, pane, in, http.StatusBadRequest, "unknown input type")
		return
	}

	if err != nil {
		var partial *tmux.DeliveryPartialError
		if errors.As(err, &partial) {
			// inputOutcome writes text/plain through http.Error; a partial
			// delivery is JSON so the client can tell it from a total failure.
			slog.Info("run input", inputLogAttrs(id, pane, in, http.StatusBadGateway, "partial send")...)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("{\"partial\":true}\n"))
			return
		}
		inputOutcome(w, id, pane, in, http.StatusInternalServerError, "failed to send: "+err.Error())
		return
	}
	inputOutcome(w, id, pane, in, http.StatusNoContent, "delivered")
	// Only a message arms the reply push. A key is a keystroke, not a question
	// (an Esc, a Ctrl+C, or the Enter an empty composer sends), so it must not
	// make the run's next settled turn look like an answer to the owner.
	if in.Type == "text" || in.Type == "image" {
		s.stampOwnerAsked(id)
	}
}

// stampOwnerAsked records that the owner sent this run its own input, which is
// what earns the reply push (trigger (a) in notify.go). The notifier is nil when
// push is unavailable — no sender — and the handler tests build a Server without
// one, so the three owner-input handlers share this guard.
func (s *Server) stampOwnerAsked(id string) {
	if s.notifier == nil {
		return
	}
	s.notifier.ownerAsked(id)
}

// clearFirst honours in.ClearFirst, writing the refusal itself; false means
// nothing was sent.
func (s *Server) clearFirst(w http.ResponseWriter, id string, run runs.Run, pane tmux.Pane, in runInput) bool {
	if !in.ClearFirst {
		return true
	}
	if code, detail := s.clearPendingInput(run, pane); code != 0 {
		inputOutcome(w, id, pane, in, code, detail)
		return false
	}
	return true
}

// inputOutcome logs the attempt and writes its result. It never logs a client
// string verbatim: only text length, and the type and key names once they are
// known to be ours.
func inputOutcome(w http.ResponseWriter, id string, pane tmux.Pane, in runInput, code int, detail string) {
	slog.Info("run input", inputLogAttrs(id, pane, in, code, detail)...)
	if code == http.StatusNoContent {
		w.WriteHeader(code)
		return
	}
	http.Error(w, detail, code)
}

func inputLogAttrs(id string, pane tmux.Pane, in runInput, code int, detail string) []any {
	attrs := []any{"id", id, "pane", pane.Target(), "status", code, "outcome", detail}
	switch in.Type {
	case "text":
		attrs = append(attrs, "type", in.Type, "text_len", len(in.Text))
	case "key":
		attrs = append(attrs, "type", in.Type)
		if terminalKeys[in.Key] {
			attrs = append(attrs, "key", in.Key)
		}
	case "image":
		attrs = append(attrs, "type", in.Type, "text_len", len(in.Text), "images", len(in.Images))
	}
	return attrs
}
