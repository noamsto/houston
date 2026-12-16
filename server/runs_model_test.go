package server

import (
	"net/http"
	"testing"

	"github.com/noamsto/houston/runs"
)

func TestRunModel(t *testing.T) {
	post := func(s *Server, body string) int {
		return doReply(t, s, replyRequest("POST", "/api/runs/"+termRunID+"/model", body)).Code
	}
	tests := []struct {
		name   string
		agent  string
		state  runs.State
		frame  string
		body   string
		status int
		want   []string
	}{
		{"model", "claude", "", "pending/claude-empty", `{"model":"opus"}`, http.StatusNoContent, []string{"text+enter:/model opus"}},
		{"effort", "claude", "", "pending/claude-empty", `{"effort":"high"}`, http.StatusNoContent, []string{"text+enter:/effort high"}},
		{"unknown model", "claude", "", "pending/claude-empty", `{"model":"opus; rm -rf"}`, http.StatusBadRequest, nil},
		{"unknown effort", "claude", "", "pending/claude-empty", `{"effort":"ultra"}`, http.StatusBadRequest, nil},
		{"both fields", "claude", "", "pending/claude-empty", `{"model":"opus","effort":"low"}`, http.StatusBadRequest, nil},
		{"not claude", "pi", "", "pending/pi-empty", `{"model":"opus"}`, http.StatusConflict, nil},
		{"working", "claude", runs.StateRunning, "pending/claude-empty", `{"effort":"low"}`, http.StatusConflict, nil},
		{"blocked", "claude", runs.StateBlocked, "pending/claude-empty", `{"effort":"low"}`, http.StatusConflict, nil},
		{"unsent text", "claude", "", "pending/claude-single", `{"effort":"low"}`, http.StatusConflict, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			panes := &fakeRunPanes{}
			screen(t, panes, tt.frame)
			s := newPendingServer(t, panes, tt.agent, tt.state)
			if got := post(s, tt.body); got != tt.status {
				t.Fatalf("status %d, want %d", got, tt.status)
			}
			wantKeys(t, panes, tt.want...)
		})
	}
}
