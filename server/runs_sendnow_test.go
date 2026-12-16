package server

import (
	"net/http"
	"testing"

	"github.com/noamsto/houston/runs"
)

func TestRunSendNow(t *testing.T) {
	tests := []struct {
		name   string
		agent  string
		state  runs.State
		frame  string
		status int
		want   []string
	}{
		{"queued", "claude", runs.StateRunning, "pending/claude-queued", http.StatusNoContent, []string{"C-x", "C-s"}},
		{"nothing queued", "claude", runs.StateRunning, "pending/claude-busy", http.StatusConflict, nil},
		{"idle", "claude", "", "pending/claude-empty", http.StatusConflict, nil},
		{"hint only in scrollback", "claude", runs.StateRunning, "pending/queued-only-scrollback", http.StatusConflict, nil},
		{"not claude", "pi", runs.StateRunning, "pending/claude-queued", http.StatusConflict, nil},
		{"blocked", "claude", runs.StateBlocked, "pending/claude-queued", http.StatusConflict, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			panes := &fakeRunPanes{}
			screen(t, panes, tt.frame)
			s := newPendingServer(t, panes, tt.agent, tt.state)
			req := replyRequest("POST", "/api/runs/"+termRunID+"/send-now", "")
			if got := doReply(t, s, req).Code; got != tt.status {
				t.Fatalf("status %d, want %d", got, tt.status)
			}
			wantKeys(t, panes, tt.want...)
		})
	}
}

// A draft the owner typed in the terminal is theirs: the chord is not sent.
func TestRunSendNowRefusesUnsentText(t *testing.T) {
	panes := &fakeRunPanes{}
	screen(t, panes, "pending/claude-queued-draft")
	s := newPendingServer(t, panes, "claude", runs.StateRunning)
	req := replyRequest("POST", "/api/runs/"+termRunID+"/send-now", "")
	if got := doReply(t, s, req).Code; got != http.StatusConflict {
		t.Fatalf("status %d, want 409", got)
	}
	wantKeys(t, panes)
}
