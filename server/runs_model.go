package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"

	"github.com/noamsto/houston/runs"
	"github.com/noamsto/houston/tmux"
)

// maxModelBody caps the request body.
const maxModelBody = 1 << 10

// Values the model and effort route accepts. They are Claude Code's own
// `/model <alias>` and `/effort <level>` arguments; a client string never
// reaches the pane unless it is one of these.
var (
	modelAliases  = []string{"opus", "sonnet", "fable"}
	effortLevels  = []string{"low", "medium", "high", "xhigh"}
	modelCmdPlain = map[string]string{"model": "/model ", "effort": "/effort "}
)

type runModelRequest struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// command is the slash command for the request, or "" when it names neither
// exactly one allowlisted model nor exactly one allowlisted effort.
func (m runModelRequest) command() string {
	switch {
	case m.Model != "" && m.Effort == "" && slices.Contains(modelAliases, m.Model):
		return modelCmdPlain["model"] + m.Model
	case m.Effort != "" && m.Model == "" && slices.Contains(effortLevels, m.Effort):
		return modelCmdPlain["effort"] + m.Effort
	}
	return ""
}

// idlePrompt refuses (a status and detail) unless a slash command typed now
// would land in an empty, idle prompt box. Unlike clearPendingInput it never
// clears a draft: the owner's unsent text is theirs.
func (s *Server) idlePrompt(run runs.Run, pane tmux.Pane) (int, string) {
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
	switch {
	case busy:
		return http.StatusConflict, "run is working"
	case !box:
		return http.StatusConflict, "prompt changed"
	case text != "":
		return http.StatusConflict, "prompt has unsent text"
	}
	return 0, ""
}

// handleRunModel switches a Claude run's model or effort by typing Claude
// Code's own slash command into an idle prompt.
//
//	POST /api/runs/{id}/model  {"model":"opus"} | {"effort":"high"}
//	→ 204; 400 unknown value; 409 not Claude, or the prompt is not idle
func (s *Server) handleRunModel(w http.ResponseWriter, r *http.Request) {
	run, pane, ok := s.runPane(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")

	r.Body = http.MaxBytesReader(w, r.Body, maxModelBody)
	var req runModelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		terminalRefusal(w, id, http.StatusBadRequest, "malformed request body")
		return
	}
	cmd := req.command()
	if cmd == "" {
		terminalRefusal(w, id, http.StatusBadRequest, "unknown model or effort")
		return
	}
	if !isClaudeAgent(run.Agent) {
		terminalRefusal(w, id, http.StatusConflict, "model switching needs a Claude run")
		return
	}
	if code, detail := s.idlePrompt(run, pane); code != 0 {
		terminalRefusal(w, id, code, detail)
		return
	}
	if err := s.runPanes.SendPasted(r.Context(), pane, cmd, true); err != nil {
		slog.Warn("run model: send failed", "id", id, "pane", pane.Target(), "err", err) //nolint:gosec // run id, pane target and error only
		terminalRefusal(w, id, http.StatusInternalServerError, "failed to send")
		return
	}
	slog.Info("run model", "id", id, "pane", pane.Target(), "command", cmd) //nolint:gosec // the command is one of our allowlisted strings
	w.WriteHeader(http.StatusNoContent)
}
