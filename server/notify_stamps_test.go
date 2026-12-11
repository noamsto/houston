package server

import (
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/noamsto/houston/runs"
	"github.com/noamsto/houston/tmux"
)

// stampFix attaches a notifier to a handler fixture and reads back what the
// handlers stamped into it. It has no runs source, no sender and a frozen clock,
// so the only entries its stamps map can hold are the ones a handler wrote.
type stampFix struct {
	t *testing.T
	n *notifier
}

func attachStamper(t *testing.T, s *Server) *stampFix {
	t.Helper()
	n := newNotifier(nil, nil, nil, "")
	frozen := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	n.now = func() time.Time { return frozen }
	s.notifier = n
	return &stampFix{t: t, n: n}
}

// stamped reports whether the notifier holds an owner-input stamp for id.
func (f *stampFix) stamped(id string) bool {
	f.n.mu.Lock()
	defer f.n.mu.Unlock()
	_, ok := f.n.stamps[id]
	return ok
}

func (f *stampFix) wantStamped(id string, want bool) {
	f.t.Helper()
	if got := f.stamped(id); got != want {
		f.t.Fatalf("stamp for %q = %v, want %v", id, got, want)
	}
}

// TestNotifyStampsInput proves /input arms trigger (a) for a message only: a
// text or image body that reached the pane stamps, and a keystroke or any
// refusal stamps nothing.
func TestNotifyStampsInput(t *testing.T) {
	post := func(t *testing.T, panes *fakeRunPanes, body string) (*Server, *stampFix, int) {
		t.Helper()
		s := newRunTerminalServer(t, panes, termDelta())
		fix := attachStamper(t, s)
		rec := doReply(t, s, replyRequest("POST", "/api/runs/"+termRunID+"/input", body))
		return s, fix, rec.Code
	}

	t.Run("text stamps", func(t *testing.T) {
		body := inputBody(t, map[string]string{"type": "text", "text": "check the failing test"})
		_, fix, code := post(t, &fakeRunPanes{}, body)
		if code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
		fix.wantStamped(termRunID, true)
	})

	t.Run("image stamps", func(t *testing.T) {
		body := inputBody(t, map[string]any{
			"type": "image",
			"text": "caption",
			"images": []map[string]string{{
				"name": "shot.png",
				"type": "image/png",
				"data": base64.StdEncoding.EncodeToString([]byte("\x89PNG not really")),
			}},
		})
		panes := &fakeRunPanes{}
		_, fix, code := post(t, panes, body)
		if code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
		// saveImages writes the temp file the pane message names; keep the
		// test from leaving it behind.
		if _, sent := panes.calls(); len(sent) == 1 {
			path, _, _ := strings.Cut(sent[0].keys, " ")
			t.Cleanup(func() { _ = os.Remove(path) })
		}
		fix.wantStamped(termRunID, true)
	})

	t.Run("key does not stamp", func(t *testing.T) {
		body := inputBody(t, map[string]string{"type": "key", "key": "Escape"})
		_, fix, code := post(t, &fakeRunPanes{}, body)
		if code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("empty-field Enter does not stamp", func(t *testing.T) {
		body := inputBody(t, map[string]string{"type": "key", "key": "Enter"})
		_, fix, code := post(t, &fakeRunPanes{}, body)
		if code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("disallowed key does not stamp", func(t *testing.T) {
		body := inputBody(t, map[string]string{"type": "key", "key": "C-b"})
		_, fix, code := post(t, &fakeRunPanes{}, body)
		if code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("empty text does not stamp", func(t *testing.T) {
		_, fix, code := post(t, &fakeRunPanes{}, `{"type":"text","text":"  \n"}`)
		if code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("unknown type does not stamp", func(t *testing.T) {
		_, fix, code := post(t, &fakeRunPanes{}, `{"type":"send-keys","text":"x"}`)
		if code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("send failure does not stamp", func(t *testing.T) {
		panes := &fakeRunPanes{sendErr: errors.New("no server running")}
		_, fix, code := post(t, panes, `{"type":"text","text":"x"}`)
		if code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("partial send does not stamp", func(t *testing.T) {
		panes := &fakeRunPanes{sendErr: &tmux.DeliveryPartialError{Err: errors.New("boom")}}
		_, fix, code := post(t, panes, `{"type":"text","text":"x"}`)
		if code != http.StatusBadGateway {
			t.Fatalf("status %d, want 502 partial", code)
		}
		fix.wantStamped(termRunID, false)
	})
}

// TestNotifyStampsAnswer proves /answer arms trigger (a) only for an answer the
// pane took: a submit or a delivered choice stamps, a state read, a tabbed
// landing and every refusal do not.
func TestNotifyStampsAnswer(t *testing.T) {
	post := func(t *testing.T, panes *fakeRunPanes, body string) (*stampFix, int) {
		t.Helper()
		s, _ := newAnswerServer(t, panes, "claude")
		fix := attachStamper(t, s)
		rec := postAnswer(t, s, body)
		return fix, rec.Code
	}

	t.Run("state does not stamp", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "2.1.310/m3-q1")
		fix, code := post(t, panes, stateBody(m3Call))
		if code != http.StatusOK {
			t.Fatalf("status %d, want 200", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("submit stamps", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "2.1.310/m3-review", [3]string{"2.1.310/m3-review", "1", "plain-done"})
		fix, code := post(t, panes, submitBody(m3Call, m3Review))
		if code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
		fix.wantStamped(termRunID, true)
	})

	t.Run("plain step that submits stamps", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "2.1.310/plain-q", [3]string{"2.1.310/plain-q", "2", "plain-done"})
		fix, code := post(t, panes, stepBody(plainCall, 0, answerEntry{Options: []int{1}}))
		if code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
		fix.wantStamped(termRunID, true)
	})

	t.Run("choice stamps", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "perm-bash")
		fix, code := post(t, panes, choiceBody(2, promptFrameOf(t, "perm-bash")))
		if code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
		fix.wantStamped(termRunID, true)
	})

	t.Run("tabbed step that lands on the review does not stamp", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "2.1.310/m3-q1", [3]string{"2.1.310/m3-q1", "2", "2.1.310/m3-q2-after-blue"})
		fix, code := post(t, panes, stepBody(m3Call, 0, answerEntry{Options: []int{1}}))
		if code != http.StatusOK {
			t.Fatalf("status %d, want 200", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("back does not stamp", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "2.1.310/m3-q2-after-blue",
			[3]string{"2.1.310/m3-q2-after-blue", "Left", "2.1.310/m3-q1-back-left"},
		)
		fix, code := post(t, panes, backBody(m3Call, 1))
		if code != http.StatusOK {
			t.Fatalf("status %d, want 200", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("stale review does not stamp", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "2.1.310/m3-review", [3]string{"2.1.310/m3-review", "1", "plain-done"})
		fix, code := post(t, panes, submitBody(m3Call, []string{"Blue", m3Review[1], m3Review[2]}))
		if code != http.StatusConflict {
			t.Fatalf("status %d, want 409", code)
		}
		fix.wantStamped(termRunID, false)
	})

	t.Run("stale choice frame does not stamp", func(t *testing.T) {
		panes := &fakeRunPanes{}
		screen(t, panes, "perm-bash")
		fix, code := post(t, panes, choiceBody(1, promptFrameOf(t, "perm-bash-cmd2")))
		if code != http.StatusConflict {
			t.Fatalf("status %d, want 409", code)
		}
		fix.wantStamped(termRunID, false)
	})
}

// TestNotifyStampsReply proves /reply stamps on delivery only: crew's refusal and
// a precondition refusal stamp nothing.
func TestNotifyStampsReply(t *testing.T) {
	post := func(t *testing.T, runner *stubRunner, deltas ...runs.Delta) (*Server, *stampFix, int) {
		t.Helper()
		s := newReplyServer(t, runner.run, deltas...)
		fix := attachStamper(t, s)
		rec := doReply(t, s, replyRequest("POST", replyPath(t, s), replyBody(t, "yes")))
		return s, fix, rec.Code
	}

	// runID is the seeded run's id, read back from the registry so the test
	// never reimplements id derivation.
	runID := func(t *testing.T, s *Server) string {
		t.Helper()
		snap := s.runs.Snapshot()
		if len(snap) != 1 {
			t.Fatalf("registry holds %d listed runs, want 1", len(snap))
		}
		return snap[0].ID
	}

	t.Run("delivered stamps", func(t *testing.T) {
		s, fix, code := post(t, &stubRunner{}, crewDelta(nil))
		if code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", code)
		}
		fix.wantStamped(runID(t, s), true)
	})

	t.Run("crew refused does not stamp", func(t *testing.T) {
		stub := &stubRunner{result: replyResult{ExitCode: 1, Stderr: "crew: stopped session"}}
		s, fix, code := post(t, stub, crewDelta(nil))
		if code != http.StatusConflict {
			t.Fatalf("status %d, want 409", code)
		}
		fix.wantStamped(runID(t, s), false)
	})

	t.Run("not asking anything does not stamp", func(t *testing.T) {
		stub := &stubRunner{}
		s, fix, code := post(t, stub, crewDelta(func(r *runs.Run) { r.Question = nil }))
		if code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", code)
		}
		if n := stub.count(); n != 0 {
			t.Fatalf("runner called %d times for a refused reply", n)
		}
		fix.wantStamped(runID(t, s), false)
	})

	t.Run("empty answer does not stamp", func(t *testing.T) {
		stub := &stubRunner{}
		s := newReplyServer(t, stub.run, crewDelta(nil))
		fix := attachStamper(t, s)
		rec := doReply(t, s, replyRequest("POST", replyPath(t, s), replyBody(t, "  ")))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", rec.Code)
		}
		fix.wantStamped(runID(t, s), false)
	})
}
