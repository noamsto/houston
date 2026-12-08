package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/noamsto/houston/runs"
)

func newPendingServer(t *testing.T, panes *fakeRunPanes, agent string, state runs.State) *Server {
	t.Helper()
	d := answerDeltas(agent)
	d[0].Run.State = state
	return newRunTerminalServer(t, panes, d...)
}

func TestRunPendingInput(t *testing.T) {
	get := func(s *Server) *httptest.ResponseRecorder {
		return doReply(t, s, replyRequest("GET", "/api/runs/"+termRunID+"/pending-input", ""))
	}
	tests := []struct {
		name, frame, agent, want string
	}{
		{"claude text", "pending/claude-multi", "claude", `{"text":"first line\nsecond line\n\nfourth line"}`},
		{"pi text", "pending/pi-single", "pi", `{"text":"fix the flaky test"}`},
		{"empty", "pending/claude-empty", "claude", `{"text":""}`},
		{"claude suggestion", "pending/claude-suggestion", "claude", `{"text":""}`},
		{"claude typed styled", "pending/claude-typed-styled", "claude", `{"text":"fix the flaky test"}`},
		{"other engine", "pending/claude-single", "codex", `{"text":""}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			panes := &fakeRunPanes{}
			screen(t, panes, tt.frame)
			s := newPendingServer(t, panes, tt.agent, "")
			res := get(s)
			if res.Code != http.StatusOK || res.Body.String() != tt.want+"\n" {
				t.Fatalf("got %d %q, want 200 %q", res.Code, res.Body.String(), tt.want)
			}
			if _, sent := panes.calls(); len(sent) != 0 {
				t.Errorf("sent %+v on a read", sent)
			}
		})
	}
}

func TestRunInputClearFirst(t *testing.T) {
	post := func(s *Server, body string) *httptest.ResponseRecorder {
		return doReply(t, s, replyRequest("POST", "/api/runs/"+termRunID+"/input", body))
	}
	const body = `{"type":"text","text":"new","clear_first":true}`

	t.Run("clears pending text", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-single",
			[3]string{"pending/claude-single", "C-c", "pending/claude-empty"})
		s := newPendingServer(t, panes, "claude", runs.StateReview)
		s.answerPoll = time.Millisecond
		if res := post(s, body); res.Code != http.StatusNoContent {
			t.Fatalf("status %d", res.Code)
		}
		wantKeys(t, panes, "C-c", "text+enter:new")
	})
	t.Run("image clears too", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/pi-single",
			[3]string{"pending/pi-single", "C-c", "pending/pi-empty"})
		s := newPendingServer(t, panes, "pi", "")
		s.answerPoll = time.Millisecond
		img := `{"type":"image","text":"new","clear_first":true,"images":[{"name":"a.png","data":"iVBORw0KGgo="}]}`
		if res := post(s, img); res.Code != http.StatusNoContent {
			t.Fatalf("status %d", res.Code)
		}
		_, sent := panes.calls()
		if len(sent) != 2 || sent[0].keys != "C-c" || !sent[1].enter ||
			!strings.HasSuffix(sent[1].keys, " new") || !strings.Contains(sent[1].keys, "/") {
			t.Fatalf("sent %+v, want C-c then image paths and text", sent)
		}
	})
	t.Run("skips C-c on an empty prompt", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-empty")
		s := newPendingServer(t, panes, "claude", "")
		if res := post(s, body); res.Code != http.StatusNoContent {
			t.Fatalf("status %d", res.Code)
		}
		wantKeys(t, panes, "text+enter:new")
	})
	t.Run("suggestion skips C-c", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-suggestion")
		s := newPendingServer(t, panes, "claude", "")
		if res := post(s, body); res.Code != http.StatusNoContent {
			t.Fatalf("status %d", res.Code)
		}
		wantKeys(t, panes, "text+enter:new")
	})
	t.Run("no clear_first never captures a clear", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-single")
		s := newPendingServer(t, panes, "claude", "")
		post(s, `{"type":"text","text":"new"}`)
		wantKeys(t, panes, "text+enter:new")
	})
	t.Run("working run", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-single")
		s := newPendingServer(t, panes, "claude", runs.StateRunning)
		res := post(s, body)
		if res.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409", res.Code)
		}
		if got := strings.TrimSpace(res.Body.String()); got != "run is working" {
			t.Fatalf("detail %q, want %q", got, "run is working")
		}
		wantKeys(t, panes)
	})
	t.Run("blocked run", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-single")
		s := newPendingServer(t, panes, "claude", runs.StateBlocked)
		res := post(s, body)
		if res.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409", res.Code)
		}
		if got := strings.TrimSpace(res.Body.String()); got != "run is waiting on a dialog" {
			t.Fatalf("detail %q, want %q", got, "run is waiting on a dialog")
		}
		wantKeys(t, panes)
	})
	t.Run("busy footer despite idle state", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-busy")
		s := newPendingServer(t, panes, "claude", runs.StateReview)
		res := post(s, body)
		if res.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409", res.Code)
		}
		if got := strings.TrimSpace(res.Body.String()); got != "run is working" {
			t.Fatalf("detail %q, want %q", got, "run is working")
		}
		wantKeys(t, panes)
	})
	t.Run("no box recognised", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/scrollback")
		s := newPendingServer(t, panes, "claude", runs.StateReview)
		res := post(s, body)
		if res.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409", res.Code)
		}
		if got := strings.TrimSpace(res.Body.String()); got != "prompt changed" {
			t.Fatalf("detail %q, want %q", got, "prompt changed")
		}
		wantKeys(t, panes)
	})
	t.Run("prompt never clears", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-single")
		s := newPendingServer(t, panes, "claude", runs.StateReview)
		s.answerPoll = time.Millisecond
		res := post(s, body)
		if res.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409", res.Code)
		}
		if got := strings.TrimSpace(res.Body.String()); got != "prompt did not clear" {
			t.Fatalf("detail %q, want %q", got, "prompt did not clear")
		}
		wantKeys(t, panes, "C-c")
	})
	t.Run("copy mode", func(t *testing.T) {
		panes := &fakeRunPanes{inMode: true}
		screen(t, panes, "pending/claude-single")
		s := newPendingServer(t, panes, "claude", "")
		res := post(s, body)
		if res.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409", res.Code)
		}
		if got := strings.TrimSpace(res.Body.String()); got != "pane is in copy mode" {
			t.Fatalf("detail %q, want %q", got, "pane is in copy mode")
		}
		wantKeys(t, panes)
	})
	t.Run("other engine", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "pending/claude-single")
		s := newPendingServer(t, panes, "codex", "")
		res := post(s, body)
		if res.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409", res.Code)
		}
		if got := strings.TrimSpace(res.Body.String()); got != "clear_first needs a Claude or pi run" {
			t.Fatalf("detail %q, want %q", got, "clear_first needs a Claude or pi run")
		}
		wantKeys(t, panes)
	})
	t.Run("clear failure sends nothing more", func(t *testing.T) {
		panes := &fakeRunPanes{sendErr: http.ErrAbortHandler}
		screen(t, panes, "pending/claude-single")
		s := newPendingServer(t, panes, "claude", "")
		s.answerPoll = time.Millisecond
		if res := post(s, body); res.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500", res.Code)
		}
		if _, sent := panes.calls(); len(sent) != 1 {
			t.Errorf("sent %+v, want only the C-c attempt", sent)
		}
	})
}
