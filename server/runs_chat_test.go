package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/noamsto/houston/chat"
	"github.com/noamsto/houston/hook"
	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/runs"
)

const (
	chatSID   = "s1"
	chatEpoch = "ep1"
	chatKey   = "claude/s1"
)

// fakeChat is an in-memory chatSource for one session, with the hub's
// servability rules: ChatSince is ok only for the current epoch and a cursor
// within [first-1, total].
type fakeChat struct {
	mu    sync.Mutex
	epoch string
	ups   []chat.Update // seq-ascending, contiguous
	total uint64
	tools map[string]*chat.Update
	err   error
	subs  map[chan struct{}]struct{}
	// onPage, when set, runs at the start of every ChatPage call.
	onPage func()
	// path is what ChatPath answers for chatSID; empty is an error, as a
	// hub session without a transcript is.
	path string
}

func newFakeChat(n int) *fakeChat {
	f := &fakeChat{epoch: chatEpoch, tools: map[string]*chat.Update{}, subs: map[chan struct{}]struct{}{}}
	f.appendN(n)
	return f
}

// dropOldest evicts the oldest n updates, as the hub's ring does.
func (f *fakeChat) dropOldest(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ups = f.ups[n:]
}

func (f *fakeChat) appendN(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for range n {
		f.total++
		f.ups = append(f.ups, chat.Update{
			ID:            "u" + strconv.FormatUint(f.total, 10),
			Seq:           f.total,
			SessionUpdate: chat.SessionUpdateAgentMessageChunk,
		})
	}
	for ch := range f.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (f *fakeChat) setEpoch(e string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.epoch = e
}

func (f *fakeChat) closeSubs() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for ch := range f.subs {
		delete(f.subs, ch)
		close(ch)
	}
}

func (f *fakeChat) subCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

func (f *fakeChat) check(sid string) error {
	if f.err != nil {
		return f.err
	}
	if sid != chatSID {
		return hub.ErrNoChat
	}
	return nil
}

func (f *fakeChat) first() uint64 {
	if len(f.ups) == 0 {
		return f.total + 1
	}
	return f.ups[0].Seq
}

func (f *fakeChat) slice(from, to uint64) []chat.Update {
	fst := f.first()
	return append([]chat.Update{}, f.ups[from-fst:to-fst]...)
}

func (f *fakeChat) ChatPage(sid string, before uint64, limit int) (hub.ChatPage, error) {
	if f.onPage != nil {
		f.onPage()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.check(sid); err != nil {
		return hub.ChatPage{}, err
	}
	if limit == 0 {
		limit = 50
	}
	if before == 0 || before > f.total+1 {
		before = f.total + 1
	}
	from := max(f.first(), 1)
	if before > uint64(limit) {
		from = max(from, before-uint64(limit))
	}
	return hub.ChatPage{Epoch: f.epoch, Updates: f.slice(from, before), More: from > 1}, nil
}

func (f *fakeChat) ChatSince(sid, epoch string, after uint64) ([]chat.Update, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.check(sid); err != nil {
		return nil, false, err
	}
	if epoch != f.epoch || after > f.total || after+1 < f.first() {
		return nil, false, nil
	}
	return f.slice(after+1, f.total+1), true, nil
}

func (f *fakeChat) ChatEpoch(sid string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.check(sid); err != nil {
		return "", err
	}
	return f.epoch, nil
}

func (f *fakeChat) ChatSubscribe(sid string) (<-chan struct{}, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.check(sid); err != nil {
		return nil, nil, err
	}
	ch := make(chan struct{}, 1)
	f.subs[ch] = struct{}{}
	return ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.subs[ch]; ok {
			delete(f.subs, ch)
			close(ch)
		}
	}, nil
}

func (f *fakeChat) ChatPath(sid string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.check(sid); err != nil {
		return "", err
	}
	if f.path == "" {
		return "", errors.New("fake chat: no transcript")
	}
	return f.path, nil
}

func (f *fakeChat) ChatTool(sid, callID string) (*chat.Update, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.check(sid); err != nil {
		return nil, err
	}
	u, ok := f.tools[callID]
	if !ok {
		return nil, chat.ErrToolNotFound
	}
	return u, nil
}

func chatDelta(session string) runs.Delta {
	return runs.Delta{Source: "hooks", Key: chatKey, Run: runs.Run{Agent: "claude", State: runs.StateRunning, Session: session}}
}

func newChatServer(t *testing.T, src chatSource, session string) *Server {
	t.Helper()
	s := newReplyServer(t, nil, chatDelta(session))
	s.chat = src
	return s
}

func chatRunPath(t *testing.T, s *Server) string {
	t.Helper()
	snap := s.runs.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("registry holds %d listed runs, want 1", len(snap))
	}
	return "/api/runs/" + snap[0].ID + "/chat"
}

func doChat(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, replyRequest("GET", path, ""))
	return rec
}

func wantRefusal(t *testing.T, rec *httptest.ResponseRecorder, code int, body string) {
	t.Helper()
	if rec.Code != code || strings.TrimSpace(rec.Body.String()) != body {
		t.Fatalf("got %d %q, want %d %q", rec.Code, rec.Body.String(), code, body)
	}
}

func TestRunChatWithoutRegistryIs503(t *testing.T) {
	s := &Server{}
	for _, path := range []string{"/api/runs/x/chat", "/api/runs/x/chat/stream", "/api/runs/x/chat/tool/y"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		req.SetPathValue("id", "x")
		req.SetPathValue("callId", "y")
		switch {
		case strings.HasSuffix(path, "/stream"):
			s.handleRunChatStream(rec, req)
		case strings.Contains(path, "/tool/"):
			s.handleRunChatTool(rec, req)
		default:
			s.handleRunChat(rec, req)
		}
		wantRefusal(t, rec, http.StatusServiceUnavailable, "run registry not started")
	}
}

func TestRunChatLadder(t *testing.T) {
	cases := []struct {
		name    string
		session string
		src     func() chatSource
		path    func(base string) string
		code    int
		body    string
	}{
		{"unknown run", chatSID, func() chatSource { return newFakeChat(1) }, func(string) string { return "/api/runs/nope/chat" }, 404, "no such run"},
		{"unknown run stream", chatSID, func() chatSource { return newFakeChat(1) }, func(string) string { return "/api/runs/nope/chat/stream" }, 404, "no such run"},
		{"unknown run tool", chatSID, func() chatSource { return newFakeChat(1) }, func(string) string { return "/api/runs/nope/chat/tool/t" }, 404, "no such run"},
		{"no session", "", func() chatSource { return newFakeChat(1) }, func(b string) string { return b }, 404, "no chat"},
		{"no session stream", "", func() chatSource { return newFakeChat(1) }, func(b string) string { return b + "/stream" }, 404, "no chat"},
		{"no session tool", "", func() chatSource { return newFakeChat(1) }, func(b string) string { return b + "/tool/t" }, 404, "no chat"},
		{"no source", chatSID, func() chatSource { return nil }, func(b string) string { return b }, 404, "no chat"},
		{"source has no chat", "other", func() chatSource { return newFakeChat(1) }, func(b string) string { return b }, 404, "no chat"},
		{"source has no chat stream", "other", func() chatSource { return newFakeChat(1) }, func(b string) string { return b + "/stream" }, 404, "no chat"},
		{"source has no chat tool", "other", func() chatSource { return newFakeChat(1) }, func(b string) string { return b + "/tool/t" }, 404, "no chat"},
		{"source error", chatSID, func() chatSource { f := newFakeChat(1); f.err = errors.New("disk on fire"); return f }, func(b string) string { return b }, 500, "chat unavailable"},
		{"bad before", chatSID, func() chatSource { return newFakeChat(1) }, func(b string) string { return b + "?before=x" }, 400, "bad before"},
		{"negative before", chatSID, func() chatSource { return newFakeChat(1) }, func(b string) string { return b + "?before=-1" }, 400, "bad before"},
		{"bad limit", chatSID, func() chatSource { return newFakeChat(1) }, func(b string) string { return b + "?limit=ten" }, 400, "bad limit"},
		{"unknown tool", chatSID, func() chatSource { return newFakeChat(1) }, func(b string) string { return b + "/tool/missing" }, 404, "no such tool call"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newChatServer(t, tc.src(), tc.session)
			wantRefusal(t, doChat(t, s, tc.path(chatRunPath(t, s))), tc.code, tc.body)
		})
	}
}

func TestRunChatPageShape(t *testing.T) {
	s := newChatServer(t, newFakeChat(7), chatSID)
	rec := doChat(t, s, chatRunPath(t, s)+"?before=6&limit=3")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v; body=%s", err, rec.Body)
	}
	for _, k := range []string{"epoch", "updates", "more"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("page lacks %q: %s", k, rec.Body)
		}
	}
	var page hub.ChatPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if page.Epoch != chatEpoch || !page.More || seqsOf(page.Updates) != "3,4,5" {
		t.Fatalf("page = %+v (seqs %s), want epoch %s, more, seqs 3,4,5", page, seqsOf(page.Updates), chatEpoch)
	}
}

func seqsOf(ups []chat.Update) string {
	parts := make([]string, len(ups))
	for i, u := range ups {
		parts[i] = strconv.FormatUint(u.Seq, 10)
	}
	return strings.Join(parts, ",")
}

// --- SSE ---

type sseFrame struct {
	id, event, data string
	comment         bool
}

type sseConn struct {
	resp   *http.Response
	frames <-chan sseFrame // closed at EOF
	cancel context.CancelFunc
}

func openChatStream(t *testing.T, ts *httptest.Server, path string, lastEventID string) *sseConn {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "GET", ts.URL+path, nil)
	if err != nil {
		cancel()
		t.Fatalf("request: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: authCookie, Value: replyToken})
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := ts.Client().Do(req) //nolint:bodyclose // body is closed by the reader goroutine below
	if err != nil {
		cancel()
		t.Fatalf("GET %s: %v", path, err)
	}
	frames := make(chan sseFrame, 64)
	go func() {
		defer close(frames)
		br := bufio.NewReader(resp.Body)
		var f sseFrame
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\n")
			switch {
			case line == "":
				frames <- f
				f = sseFrame{}
			case strings.HasPrefix(line, ":"):
				f.comment = true
			case strings.HasPrefix(line, "id: "):
				f.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				f.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				f.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	c := &sseConn{resp: resp, frames: frames, cancel: cancel}
	t.Cleanup(c.close)
	return c
}

func (c *sseConn) close() {
	c.cancel()
	_ = c.resp.Body.Close()
}

// next returns the next frame that is neither a comment nor a ping.
func (c *sseConn) next(t *testing.T) sseFrame {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case f, ok := <-c.frames:
			if !ok {
				t.Fatal("stream ended, want a frame")
			}
			if f.comment || f.event == "ping" {
				continue
			}
			return f
		case <-deadline:
			t.Fatal("no frame within 3s")
		}
	}
}

func (c *sseConn) wantEOF(t *testing.T) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case f, ok := <-c.frames:
			if !ok {
				return
			}
			if !f.comment && f.event != "ping" {
				t.Fatalf("frame %+v after the end, want EOF", f)
			}
		case <-deadline:
			t.Fatal("stream still open after 3s, want EOF")
		}
	}
}

func (c *sseConn) wantReset(t *testing.T) {
	t.Helper()
	if f := c.next(t); f.event != "reset" || f.data != "{}" {
		t.Fatalf("frame %+v, want event: reset", f)
	}
	c.wantEOF(t)
}

// frameSeqs decodes an updates frame served by the hub, whose epoch is the
// fake's fixed one.
func frameSeqs(t *testing.T, f sseFrame) []uint64 {
	t.Helper()
	return frameSeqsUnder(t, f, chatEpoch)
}

// frameSeqsUnder decodes an updates frame and checks its id names the frame's
// last seq under epoch. A super crew's thread has an epoch of its own, so its
// cases pass it in.
func frameSeqsUnder(t *testing.T, f sseFrame, epoch string) []uint64 {
	t.Helper()
	if f.event != "updates" {
		t.Fatalf("frame %+v, want event: updates", f)
	}
	var ups []chat.Update
	if err := json.Unmarshal([]byte(f.data), &ups); err != nil {
		t.Fatalf("decode frame data: %v; %q", err, f.data)
	}
	if len(ups) == 0 {
		t.Fatalf("frame %+v holds no updates", f)
	}
	out := make([]uint64, len(ups))
	for i, u := range ups {
		out[i] = u.Seq
	}
	if want := fmt.Sprintf("%s.%d", epoch, out[len(out)-1]); f.id != want {
		t.Fatalf("frame id %q, want %q", f.id, want)
	}
	return out
}

func wantSeqs(t *testing.T, got []uint64, from, to uint64) {
	t.Helper()
	var want []uint64
	for s := from; s <= to; s++ {
		want = append(want, s)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("seqs %v, want %v", got, want)
	}
}

// newChatStreamServer serves s over a real listener, so SSE frames flush.
// tune runs before the listener starts, keeping field writes race-free.
func newChatStreamServer(t *testing.T, f chatSource, tune ...func(*Server)) (*Server, *httptest.Server, string) {
	t.Helper()
	s := newChatServer(t, f, chatSID)
	for _, fn := range tune {
		fn(s)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, ts, chatRunPath(t, s) + "/stream"
}

func TestRunChatStreamResumesAfterCursorAndFollowsAppends(t *testing.T) {
	f := newFakeChat(5)
	_, ts, path := newChatStreamServer(t, f)

	c := openChatStream(t, ts, path+"?after="+chatEpoch+".2", "")
	if c.resp.StatusCode != 200 {
		t.Fatalf("status %d", c.resp.StatusCode)
	}
	for k, v := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no"} {
		if got := c.resp.Header.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	wantSeqs(t, frameSeqs(t, c.next(t)), 3, 5)

	f.appendN(2)
	wantSeqs(t, frameSeqs(t, c.next(t)), 6, 7)
}

func TestRunChatStreamSendsAnEmptyFirstEventWhenCaughtUp(t *testing.T) {
	f := newFakeChat(3)
	_, ts, path := newChatStreamServer(t, f)

	c := openChatStream(t, ts, path+"?after="+chatEpoch+".3", "")
	first := c.next(t)
	if first.event != "updates" || first.data != "[]" || first.id != chatEpoch+".3" {
		t.Fatalf("first frame %+v, want an empty updates event at the cursor", first)
	}

	f.appendN(1)
	wantSeqs(t, frameSeqs(t, c.next(t)), 4, 4)
}

func TestRunChatStreamReconnectHasNoGapOrDuplicate(t *testing.T) {
	f := newFakeChat(3)
	_, ts, path := newChatStreamServer(t, f)

	var seen []uint64
	c := openChatStream(t, ts, path+"?after="+chatEpoch+".0", "")
	seen = append(seen, frameSeqs(t, c.next(t))...)
	f.appendN(2)
	last := c.next(t)
	seen = append(seen, frameSeqs(t, last)...)
	c.close()

	f.appendN(3) // lands while disconnected

	// Last-Event-ID wins over the stale after= the page URL still carries.
	c2 := openChatStream(t, ts, path+"?after="+chatEpoch+".0", last.id)
	seen = append(seen, frameSeqs(t, c2.next(t))...)
	f.appendN(1)
	seen = append(seen, frameSeqs(t, c2.next(t))...)

	wantSeqs(t, seen, 1, 9)
}

func TestRunChatStreamWithoutCursorSendsTheWholeRing(t *testing.T) {
	f := newFakeChat(4)
	_, ts, path := newChatStreamServer(t, f)
	c := openChatStream(t, ts, path, "")
	wantSeqs(t, frameSeqs(t, c.next(t)), 1, 4)
}

func TestRunChatStreamWithoutCursorOnATrimmedRingStartsAtItsNewestPage(t *testing.T) {
	f := newFakeChat(8)
	f.dropOldest(4)
	_, ts, path := newChatStreamServer(t, f)
	c := openChatStream(t, ts, path, "")
	wantSeqs(t, frameSeqs(t, c.next(t)), 5, 8)
}

func TestRunChatStreamResets(t *testing.T) {
	cases := []struct {
		name   string
		cursor string
		setup  func(*fakeChat)
	}{
		{"epoch mismatch", "old.2", nil},
		{"cursor older than the ring", chatEpoch + ".1", func(f *fakeChat) { f.dropOldest(3) }},
		{"cursor newer than the newest", chatEpoch + ".99", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeChat(5)
			if tc.setup != nil {
				tc.setup(f)
			}
			_, ts, path := newChatStreamServer(t, f)
			openChatStream(t, ts, path+"?after="+tc.cursor, "").wantReset(t)
		})
	}
}

func TestRunChatStreamMalformedCursorIs400(t *testing.T) {
	f := newFakeChat(2)
	s, _, path := newChatStreamServer(t, f)
	for _, cursor := range []string{"nodot", ".3", "ep.", "ep.x", "ep.-1"} {
		rec := doChat(t, s, path+"?after="+cursor)
		if rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Type") == "text/event-stream" {
			t.Errorf("after=%q: %d %q (%s), want 400 before SSE", cursor, rec.Code, rec.Body, rec.Header().Get("Content-Type"))
		}
		req := replyRequest("GET", path, "")
		req.Header.Set("Last-Event-ID", cursor)
		rec = httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("Last-Event-ID %q: %d, want 400", cursor, rec.Code)
		}
	}
	if n := f.subCount(); n != 0 {
		t.Errorf("%d subscriptions left open", n)
	}
}

func TestRunChatStreamEpochChangeWhileOpenResets(t *testing.T) {
	f := newFakeChat(2)
	_, ts, path := newChatStreamServer(t, f, func(s *Server) { s.chatCheck = 20 * time.Millisecond })
	c := openChatStream(t, ts, path, "")
	frameSeqs(t, c.next(t))
	f.setEpoch("ep2") // no notify: only the check ticker can see it
	c.wantReset(t)
}

func TestRunChatStreamSessionFlipResets(t *testing.T) {
	f := newFakeChat(2)
	s, ts, path := newChatStreamServer(t, f, func(s *Server) { s.chatCheck = 50 * time.Millisecond })
	c := openChatStream(t, ts, path, "")
	frameSeqs(t, c.next(t))

	s.runs.Apply(chatDelta("s2"))
	c.wantReset(t)
}

func TestRunChatStreamClosedNotifyResetsAndReturns(t *testing.T) {
	f := newFakeChat(2)
	_, ts, path := newChatStreamServer(t, f)
	c := openChatStream(t, ts, path, "")
	frameSeqs(t, c.next(t))
	f.closeSubs()

	if fr := c.next(t); fr.event != "reset" {
		t.Fatalf("frame %+v, want reset", fr)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range c.frames {
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not end the stream within 1s of the notify channel closing")
	}
}

func TestRunChatStreamUnsubscribesOnDisconnect(t *testing.T) {
	f := newFakeChat(1)
	_, ts, path := newChatStreamServer(t, f)
	c := openChatStream(t, ts, path, "")
	frameSeqs(t, c.next(t))
	if n := f.subCount(); n != 1 {
		t.Fatalf("%d subscriptions while open, want 1", n)
	}
	c.close()
	deadline := time.Now().Add(3 * time.Second)
	for f.subCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("subscription still held after the client left")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunChatStreamPings(t *testing.T) {
	f := newFakeChat(1)
	_, ts, path := newChatStreamServer(t, f, func(s *Server) { s.chatPing = 20 * time.Millisecond })
	c := openChatStream(t, ts, path, "")
	frameSeqs(t, c.next(t))
	deadline := time.After(3 * time.Second)
	for {
		select {
		case fr, ok := <-c.frames:
			if !ok {
				t.Fatal("stream ended before a ping")
			}
			if fr.event == "ping" {
				return
			}
		case <-deadline:
			t.Fatal("no ping within 3s")
		}
	}
}

// --- tool detail ---

func TestRunChatToolShape(t *testing.T) {
	f := newFakeChat(1)
	f.tools["toolu_1"] = &chat.Update{
		SessionUpdate: chat.SessionUpdateToolCallUpdate,
		ToolCallID:    "toolu_1",
		Title:         "main.go",
		Kind:          chat.KindEdit,
		Status:        chat.StatusCompleted,
		RawInput:      json.RawMessage(`{"file_path":"/w/main.go"}`),
		Meta:          map[string]any{"tool": "Edit"},
		Content: []chat.Content{
			{Type: "content", Content: &chat.ContentBlock{Type: "text", Text: "line one"}},
			{Type: "content", Content: &chat.ContentBlock{Type: "text", Text: "line two"}},
			{Type: "diff", Path: "/w/main.go", OldText: "a", NewText: "b"},
		},
	}
	s := newChatServer(t, f, chatSID)
	rec := doChat(t, s, chatRunPath(t, s)+"/tool/toolu_1")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	want := `{"toolCallId":"toolu_1","name":"Edit","title":"main.go","kind":"edit","status":"completed",` +
		`"input":{"file_path":"/w/main.go"},"output":"line one\nline two","truncated":false,` +
		`"diff":{"path":"/w/main.go","oldText":"a","newText":"b"}}`
	var got, exp any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	_ = json.Unmarshal([]byte(want), &exp)
	if fmt.Sprint(got) != fmt.Sprint(exp) {
		t.Fatalf("body = %s\nwant %s", rec.Body, want)
	}
}

func TestRunChatToolOmitsEmptyInputAndDiff(t *testing.T) {
	f := newFakeChat(1)
	f.tools["t"] = &chat.Update{ToolCallID: "t", Status: chat.StatusInProgress, Meta: map[string]any{"tool": "Bash"}}
	s := newChatServer(t, f, chatSID)
	rec := doChat(t, s, chatRunPath(t, s)+"/tool/t")
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v; %s", err, rec.Body)
	}
	for _, k := range []string{"input", "diff"} {
		if _, ok := got[k]; ok {
			t.Errorf("%q present: %s", k, rec.Body)
		}
	}
	if got["name"] != "Bash" || got["output"] != "" {
		t.Errorf("body = %s", rec.Body)
	}
}

func TestRunChatToolCapsTextOnARuneBoundary(t *testing.T) {
	big := strings.Repeat("é", maxChatToolText) // 2 bytes each: twice the cap
	f := newFakeChat(1)
	f.tools["t"] = &chat.Update{
		ToolCallID: "t",
		Meta:       map[string]any{"tool": "Write"},
		Content: []chat.Content{
			{Type: "content", Content: &chat.ContentBlock{Type: "text", Text: "x" + big}},
			{Type: "diff", Path: "/p", OldText: "x" + big, NewText: big},
		},
	}
	s := newChatServer(t, f, chatSID)
	rec := doChat(t, s, chatRunPath(t, s)+"/tool/t")
	var got struct {
		Output    string `json:"output"`
		Truncated bool   `json:"truncated"`
		Diff      struct {
			OldText string `json:"oldText"`
			NewText string `json:"newText"`
		} `json:"diff"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !got.Truncated {
		t.Error("truncated = false")
	}
	// A leading "x" puts every rune boundary on an odd offset, so a cut at
	// exactly the cap would split an "é".
	for name, v := range map[string]string{"output": got.Output, "oldText": got.Diff.OldText, "newText": got.Diff.NewText} {
		if len(v) > maxChatToolText || len(v) < maxChatToolText-utf8.UTFMax {
			t.Errorf("%s: %d bytes, want just under %d", name, len(v), maxChatToolText)
		}
		if !utf8.ValidString(v) || strings.ContainsRune(v, utf8.RuneError) {
			t.Errorf("%s: invalid UTF-8 after the cut", name)
		}
	}
}

func TestRunChatToolUnderTheCapIsNotTruncated(t *testing.T) {
	f := newFakeChat(1)
	f.tools["t"] = &chat.Update{ToolCallID: "t", Content: []chat.Content{
		{Type: "content", Content: &chat.ContentBlock{Type: "text", Text: strings.Repeat("a", maxChatToolText)}},
	}}
	s := newChatServer(t, f, chatSID)
	rec := doChat(t, s, chatRunPath(t, s)+"/tool/t")
	if strings.Contains(rec.Body.String(), `"truncated":true`) {
		t.Fatalf("exactly-at-cap output marked truncated")
	}
}

func TestRunChatToolFlagsAreIndependent(t *testing.T) {
	oversized, _ := json.Marshal(strings.Repeat("a", 64<<10))
	long := strings.Repeat("b", maxChatToolText+1)
	f := newFakeChat(1)
	f.tools["inputOnly"] = &chat.Update{ToolCallID: "inputOnly", Meta: map[string]any{"tool": "Write"},
		RawInput: json.RawMessage(`{"file_path":"/p","content":` + string(oversized) + `}`),
		Content:  []chat.Content{{Type: "content", Content: &chat.ContentBlock{Type: "text", Text: "ok"}}}}
	f.tools["outputOnly"] = &chat.Update{ToolCallID: "outputOnly", Meta: map[string]any{"tool": "Write"},
		RawInput: json.RawMessage(`{"file_path":"/p","content":"x"}`),
		Content:  []chat.Content{{Type: "content", Content: &chat.ContentBlock{Type: "text", Text: long}}}}
	f.tools["both"] = &chat.Update{ToolCallID: "both", Meta: map[string]any{"tool": "Write"},
		RawInput: json.RawMessage(`{"file_path":"/p","content":` + string(oversized) + `}`),
		Content:  []chat.Content{{Type: "content", Content: &chat.ContentBlock{Type: "text", Text: long}}}}
	s := newChatServer(t, f, chatSID)

	for _, tc := range []struct {
		id               string
		wantInput        bool
		wantTruncated    bool
		wantInputOmitted bool
	}{
		{"inputOnly", false, false, true},
		{"outputOnly", true, true, false},
		{"both", false, true, true},
	} {
		rec := doChat(t, s, chatRunPath(t, s)+"/tool/"+tc.id)
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: decode: %v", tc.id, err)
		}
		if _, ok := got["input"]; ok != tc.wantInput {
			t.Errorf("%s: input present = %v, want %v (%d bytes)", tc.id, ok, tc.wantInput, rec.Body.Len())
		}
		// truncated has no omitempty (always present); inputOmitted does,
		// so its key is absent when the input was kept.
		if got["truncated"] != tc.wantTruncated {
			t.Errorf("%s: truncated = %v, want %v", tc.id, got["truncated"], tc.wantTruncated)
		}
		if _, ok := got["inputOmitted"]; ok != tc.wantInputOmitted {
			t.Errorf("%s: inputOmitted present = %v, want %v", tc.id, ok, tc.wantInputOmitted)
		}
	}
}

// --- auth ---

func TestRunChatRoutesAreBehindTheAuthGate(t *testing.T) {
	s := newFullServer(t, Config{StatusDir: t.TempDir(), AuthEnabled: true, Mode: mode.Dispatcher})
	for _, path := range []string{"/api/runs/x/chat", "/api/runs/x/chat/stream", "/api/runs/x/chat/tool/y"} {
		req := httptest.NewRequest("GET", "http://127.0.0.1"+path, nil)
		req.Host = "127.0.0.1"
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s: %d, want 401", path, rec.Code)
		}
	}
}

// --- real hub pipeline ---

// startHubPipeline runs the real hub and hook source over stateDir and
// returns a server wired to both, as New wires them.
func startHubPipeline(t *testing.T, stateDir string) *Server {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := hub.NewWithOptions(stateDir, hub.Options{ClaudeProjectsDir: "-"}, discard)

	ctx, cancel := context.WithCancel(context.Background())
	hubDone := make(chan struct{})
	go func() {
		defer close(hubDone)
		_ = h.Run(ctx)
	}()

	reg := runs.NewRegistry(runs.DefaultOrder)
	deltas := make(chan runs.Delta, 16)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for d := range deltas {
			reg.Apply(d)
		}
	}()

	src := runs.NewHookSource(h, nil)
	srcDone := make(chan struct{})
	go func() {
		defer close(srcDone)
		_ = src.Run(ctx, deltas)
	}()

	t.Cleanup(func() {
		cancel()
		waitClosed := func(what string, ch <-chan struct{}) {
			select {
			case <-ch:
			case <-time.After(5 * time.Second):
				t.Errorf("%s did not stop after cancel", what)
			}
		}
		waitClosed("hub", hubDone)
		waitClosed("hook source", srcDone)
		close(deltas)
		waitClosed("delta pump", pumpDone)
	})

	return &Server{runs: reg, chat: h}
}

// pollChat GETs the single run's chat page until want(code) holds or 5s pass.
func pollChat(t *testing.T, s *Server, want func(int, []byte) bool) (int, []byte) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var code int
	var body []byte
	for time.Now().Before(deadline) {
		if snap := s.runs.Snapshot(); len(snap) == 1 {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/api/runs/"+snap[0].ID+"/chat", nil)
			req.SetPathValue("id", snap[0].ID)
			s.handleRunChat(rec, req)
			code, body = rec.Code, rec.Body.Bytes()
			if want(code, body) {
				return code, body
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return code, body
}

func TestRunChatForACodexRunIsNoChat(t *testing.T) {
	t.Setenv("TMUX_PANE", "")
	t.Setenv("TMUX", "")

	transcript := filepath.Join(t.TempDir(), "codex.jsonl")
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	payload, err := json.Marshal(map[string]any{
		"engine":          "codex",
		"canonical_event": "session_start",
		"native_event":    "SessionStart",
		"session_id":      "codex-s1",
		"cwd":             "/w",
		"native": map[string]any{
			"cwd":             "/w",
			"hook_event_name": "SessionStart",
			"session_id":      "codex-s1",
			"transcript_path": transcript,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Dispatch("", stateDir, bytes.NewReader(payload)); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}

	// The 404 below must come from the missing reader, not a missing Session.
	st, err := hook.Read(hook.Path(stateDir, "codex-s1"))
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if st.Agent != "codex" || st.TranscriptPath != transcript {
		t.Fatalf("state agent=%q transcript_path=%q, want codex and %q", st.Agent, st.TranscriptPath, transcript)
	}

	s := startHubPipeline(t, stateDir)
	code, body := pollChat(t, s, func(code int, _ []byte) bool { return code != http.StatusServiceUnavailable })
	if code != http.StatusNotFound || strings.TrimSpace(string(body)) != "no chat" {
		t.Fatalf("got %d %q, want 404 no chat", code, body)
	}
}

func TestRunChatForANativeClaudeRunServesItsTranscript(t *testing.T) {
	t.Setenv("TMUX_PANE", "")
	t.Setenv("TMUX", "")

	transcript := filepath.Join(t.TempDir(), "claude-s1.jsonl")
	lines := strings.Join([]string{
		`{"type":"user","uuid":"u1","timestamp":"2024-01-01T00:00:00.000Z","origin":{"kind":"human"},"message":{"role":"user","content":"fix the bug"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2024-01-01T00:00:01.000Z","message":{"id":"msg_1","role":"assistant","content":[{"type":"text","text":"Reading the file"}]}}`,
		`{"type":"assistant","uuid":"a2","timestamp":"2024-01-01T00:00:02.000Z","message":{"id":"msg_1","role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"/w/main.go"}}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	payload, err := json.Marshal(map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "claude-s1",
		"cwd":             "/w",
		"transcript_path": transcript,
		"source":          "startup",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Dispatch("", stateDir, bytes.NewReader(payload)); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}

	s := startHubPipeline(t, stateDir)
	code, body := pollChat(t, s, func(code int, body []byte) bool {
		var p hub.ChatPage
		return code == 200 && json.Unmarshal(body, &p) == nil && len(p.Updates) == 3
	})
	if code != 200 {
		t.Fatalf("got %d %q, want 200", code, body)
	}
	var page hub.ChatPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("decode: %v; %s", err, body)
	}
	if seqsOf(page.Updates) != "1,2,3" || page.Epoch == "" || page.More {
		t.Fatalf("page = %s, want 3 updates seqs 1..3", body)
	}
	kinds := []string{page.Updates[0].SessionUpdate, page.Updates[1].SessionUpdate, page.Updates[2].SessionUpdate}
	if fmt.Sprint(kinds) != fmt.Sprint([]string{chat.SessionUpdateUserMessageChunk, chat.SessionUpdateAgentMessageChunk, chat.SessionUpdateToolCall}) {
		t.Fatalf("kinds = %v", kinds)
	}
}

func TestRunChatForAPiRunServesItsTranscript(t *testing.T) {
	t.Setenv("TMUX_PANE", "")
	t.Setenv("TMUX", "")

	transcript := filepath.Join(t.TempDir(), "pi-s1.jsonl")
	lines := strings.Join([]string{
		`{"type":"session","version":3,"id":"pi-s1","timestamp":"2025-01-01T00:00:00.000Z","cwd":"/w"}`,
		`{"type":"message","id":"e1","parentId":null,"timestamp":"2025-01-01T00:00:01.000Z","message":{"role":"user","content":"read main.go","timestamp":1735689601000}}`,
		`{"type":"message","id":"e2","parentId":"e1","timestamp":"2025-01-01T00:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"Reading it"},{"type":"toolCall","id":"call_1","name":"read","arguments":{"path":"/w/main.go"}}],"timestamp":1735689602000}}`,
		`{"type":"message","id":"e3","parentId":"e2","timestamp":"2025-01-01T00:00:03.000Z","message":{"role":"toolResult","toolCallId":"call_1","toolName":"read","content":[{"type":"text","text":"package main"}],"isError":false,"timestamp":1735689603000}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	payload, err := json.Marshal(map[string]any{
		"engine":          "pi",
		"canonical_event": "session_start",
		"native_event":    "session_start",
		"session_id":      "pi-s1",
		"cwd":             "/w",
		"native": map[string]any{
			"session_file": transcript,
			"reason":       "startup",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Dispatch("", stateDir, bytes.NewReader(payload)); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}

	s := startHubPipeline(t, stateDir)
	code, body := pollChat(t, s, func(code int, body []byte) bool {
		var p hub.ChatPage
		return code == 200 && json.Unmarshal(body, &p) == nil && len(p.Updates) == 4
	})
	if code != 200 {
		t.Fatalf("got %d %q, want 200", code, body)
	}
	var page hub.ChatPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("decode: %v; %s", err, body)
	}
	var kinds []string
	for _, u := range page.Updates {
		kinds = append(kinds, u.SessionUpdate)
	}
	wantKinds := []string{chat.SessionUpdateUserMessageChunk, chat.SessionUpdateAgentMessageChunk, chat.SessionUpdateToolCall, chat.SessionUpdateToolCallUpdate}
	if fmt.Sprint(kinds) != fmt.Sprint(wantKinds) {
		t.Fatalf("kinds = %v, want %v", kinds, wantKinds)
	}

	snap := s.runs.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("registry holds %d listed runs, want 1", len(snap))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", chatRunPath(t, s)+"/tool/call_1", nil)
	req.SetPathValue("id", snap[0].ID)
	req.SetPathValue("callId", "call_1")
	s.handleRunChatTool(rec, req)
	if rec.Code != 200 {
		t.Fatalf("tool: status %d: %s", rec.Code, rec.Body)
	}
	var tool struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tool); err != nil || tool.Name != "read" {
		t.Fatalf("tool body = %s (err %v), want name read", rec.Body, err)
	}
}

// --- the super crew's chain ---
//
// A super run is one run over several engine sessions: every handoff opens a fresh
// transcript, and these cases pin the chat routes against a chain of two hand-written
// transcripts — the live session's, served by the fake hub, and one older one on disk
// — composed from the run's three layers over one pane key.

const (
	// superChatPane is the correlation key the super run's layers ride, so they
	// compose into a single run, pane-42.
	superChatPane = "%42"
	// superChatCrew is the crew id the handoff prompt names and the chain is
	// matched on.
	superChatCrew = "c-1"
	// superChatCall is a tool call only the older transcript holds.
	superChatCall = "toolu_old"
)

// superChatDeltas is a super run in its three layers: its tmux pane, the crew
// layer's super record (the crew id the chain matches) and the hooks session
// naming the live transcript.
func superChatDeltas(pane, session string) []runs.Delta {
	return []runs.Delta{
		{Source: "tmux", Key: pane, Run: runs.Run{
			Agent: "claude", Role: runs.RoleDispatcher,
			Tmux: &runs.TmuxRef{Session: "s", Window: 0, PaneID: pane},
		}},
		{Source: "crew", Key: pane, Run: runs.Run{
			Role:    runs.RoleDispatcher,
			Crew:    &runs.CrewRef{Name: superChatCrew, Super: true},
			CrewBus: "crew-super:" + superChatCrew,
		}},
		{Source: "hooks", Key: pane, Run: runs.Run{
			Agent: "claude", State: runs.StateRunning, Session: session,
		}},
	}
}

// claudeResultLine is a tool_result turn, so the older transcript's call has an
// output to serve.
func claudeResultLine(ts, callID, text string) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":%q}]}}`, ts, callID, text)
}

// superChatDeltasForAgent is superChatDeltas over another engine, so a case can pin
// the super run whose engine has no chat reader at all. The crew layer stays silent
// about the agent, exactly as a real crew record does.
func superChatDeltasForAgent(pane, session, agent string) []runs.Delta {
	deltas := superChatDeltas(pane, session)
	for i := range deltas {
		if deltas[i].Source != "crew" {
			deltas[i].Run.Agent = agent
		}
	}
	return deltas
}

// superChatFixture is a super crew's chain on disk plus the fake hub holding the
// live session's ring. Both transcripts are hand-written in a fresh t.TempDir(), and
// their ids and counts come from the files' own reader, never hardcoded offsets.
type superChatFixture struct {
	pane     string
	session  string
	dir      string
	livePath string
	oldPath  string
	src      *fakeChat
	oldIDs   []string // the older file's reader ids, in local order
	liveIDs  []string // the live file's reader ids, in local order
}

func newSuperChatFixture(t *testing.T, pane string) *superChatFixture {
	t.Helper()
	dir := t.TempDir()
	livePath := filepath.Join(dir, "s-live.jsonl")
	oldPath := filepath.Join(dir, "s-old.jsonl")

	// The session this one replaced: the handoff prompt, a reply, and a tool call
	// with its result — a call no other transcript holds.
	writeTranscript(t, oldPath,
		claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(superChatCrew)),
		claudeAssistantLine("2026-12-01T09:00:05Z", "reading the plan"),
		claudeToolLine("2026-12-01T09:00:06Z", superChatCall, "Read", `{"file_path":"/tmp/plan.md"}`),
		claudeResultLine("2026-12-01T09:00:07Z", superChatCall, "the plan is in /tmp/plan.md"),
	)
	// The live session: its own handoff prompt and a reply.
	writeTranscript(t, livePath,
		claudeUserLine("2026-12-02T09:00:00Z", claudeHandoff(superChatCrew)),
		claudeAssistantLine("2026-12-02T09:00:05Z", "carrying on"),
	)

	reader := chat.For("claude")
	if reader == nil {
		t.Fatal("chat.For(claude) = nil")
	}
	oldUps, _, _, err := reader.Read(oldPath, chat.Cursor{})
	if err != nil {
		t.Fatalf("read the older transcript: %v", err)
	}
	liveUps, _, _, err := reader.Read(livePath, chat.Cursor{})
	if err != nil {
		t.Fatalf("read the live transcript: %v", err)
	}
	if len(oldUps) != 4 || len(liveUps) != 2 {
		t.Fatalf("older transcript decodes to %d updates and live to %d, want 4 and 2", len(oldUps), len(liveUps))
	}

	// The hub's ring, as it would hold the live session's own updates.
	src := newFakeChat(0)
	src.path = livePath
	src.mu.Lock()
	src.ups = make([]chat.Update, 0, len(liveUps))
	for i, u := range liveUps {
		u.Seq = uint64(i + 1) //nolint:gosec // two updates
		src.ups = append(src.ups, u)
	}
	src.total = uint64(len(liveUps)) //nolint:gosec // two updates
	src.mu.Unlock()

	return &superChatFixture{
		pane: pane, session: chatSID, dir: dir, livePath: livePath, oldPath: oldPath,
		src: src, oldIDs: updateIDs(oldUps), liveIDs: updateIDs(liveUps),
	}
}

// newSuperChatServer serves the fixture's run from src over a real listener, so
// SSE frames flush. tune runs before the listener starts, keeping field writes
// race-free.
func newSuperChatServer(t *testing.T, fx *superChatFixture, src chatSource, tune ...func(*Server)) (*Server, *httptest.Server, string) {
	t.Helper()
	return newSuperChatServerForAgent(t, fx, "claude", src, tune...)
}

// newSuperChatServerForAgent is newSuperChatServer over another engine, so a case
// can pin a run whose engine has no chat reader.
func newSuperChatServerForAgent(t *testing.T, fx *superChatFixture, agent string, src chatSource, tune ...func(*Server)) (*Server, *httptest.Server, string) {
	t.Helper()
	s := newReplyServer(t, nil, superChatDeltasForAgent(fx.pane, fx.session, agent)...)
	s.chat = src
	for _, fn := range tune {
		fn(s)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, ts, chatRunPath(t, s)
}

// superChatThread is the thread the routes build for src, so the cases can name
// its epoch and its counts instead of restating the hash.
func superChatThread(t *testing.T, src chatSource, fx *superChatFixture) *chatThread {
	t.Helper()
	th, _, err := buildThread(src, fx.session, superChatCrew, "claude")
	if err != nil {
		t.Fatalf("buildThread: %v", err)
	}
	if th == nil {
		t.Fatal("buildThread returned no thread for a two-transcript chain")
	}
	return th
}

func getChatPage(t *testing.T, s *Server, path string) hub.ChatPage {
	t.Helper()
	rec := doChat(t, s, path)
	if rec.Code != 200 {
		t.Fatalf("GET %s: %d %q, want 200", path, rec.Code, rec.Body)
	}
	var page hub.ChatPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode %s: %v; %s", path, err, rec.Body)
	}
	return page
}

// seqRange is the contiguous run from..to, for comparing a frame's seqs whole.
func seqRange(from, to uint64) []uint64 {
	out := make([]uint64, 0, to-from+1)
	for seq := from; seq <= to; seq++ {
		out = append(out, seq)
	}
	return out
}

func TestRunChatSuperCrewServesTheWholeChain(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	s, _, base := newSuperChatServer(t, fx, fx.src)
	th := superChatThread(t, fx.src, fx)
	oldN, liveN := uint64(len(fx.oldIDs)), uint64(len(fx.liveIDs))
	marker := oldN + 1

	// The composed run is still the pane's: chat is a read, and the composer and
	// /input keep targeting the live pane.
	snap := s.runs.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("registry holds %d listed runs, want 1", len(snap))
	}
	run := snap[0]
	if run.ID != "pane-42" || run.Tmux == nil || run.Tmux.PaneID != superChatPane {
		t.Fatalf("composed run = id %q tmux %+v, want pane-42 on %s", run.ID, run.Tmux, superChatPane)
	}
	if !run.Caps.Terminal {
		t.Errorf("composed run caps = %+v, want a terminal", run.Caps)
	}
	if run.Crew == nil || !run.Crew.Super || run.Crew.Name != superChatCrew {
		t.Errorf("composed run crew = %+v, want the super crew %s", run.Crew, superChatCrew)
	}

	page := getChatPage(t, s, base+"?limit=50")
	if got, want := seqsOf(page.Updates), wantRangeSeqs(1, th.total); got != want {
		t.Fatalf("page seqs = %s, want %s (older %d, marker, live %d)", got, want, oldN, liveN)
	}
	if page.Epoch != th.epoch || page.Epoch == chatEpoch {
		t.Fatalf("page epoch = %q, want the thread's %q and not the hub's %q", page.Epoch, th.epoch, chatEpoch)
	}
	if page.More {
		t.Error("page more = true, want the newest page")
	}
	// The older segment's updates first, ids namespaced by its own key.
	oldKey, liveKey := wantSegmentKey(fx.oldPath), wantSegmentKey(fx.livePath)
	for i, id := range fx.oldIDs {
		if want := oldKey + ":" + id; page.Updates[i].ID != want {
			t.Errorf("update %d id = %q, want %q", i+1, page.Updates[i].ID, want)
		}
	}
	// A boundary marker between the two segments.
	m := page.Updates[oldN]
	if m.Seq != marker || m.ID != "session-start:"+liveKey {
		t.Errorf("marker = seq %d id %q, want seq %d id %q", m.Seq, m.ID, marker, "session-start:"+liveKey)
	}
	if got := m.Meta["origin"]; got != "session-start" {
		t.Errorf("marker _meta.origin = %v, want session-start", got)
	}
	if want := tsMillis(t, "2026-12-02T09:00:00Z"); m.TS != want {
		t.Errorf("marker ts = %d, want the live session's start %d", m.TS, want)
	}
	// Then the live segment.
	for i, id := range fx.liveIDs {
		at := int(marker) + i
		if want := liveKey + ":" + id; page.Updates[at].ID != want {
			t.Errorf("live update %d id = %q, want %q", i+1, page.Updates[at].ID, want)
		}
	}

	// The before page reaches the replaced session alone.
	older := getChatPage(t, s, base+"?before="+strconv.FormatUint(marker, 10)+"&limit=50")
	if got, want := seqsOf(older.Updates), wantRangeSeqs(1, oldN); got != want {
		t.Fatalf("before=%d page seqs = %s, want %s", marker, got, want)
	}
	if older.More {
		t.Error("the older page reports more, want none behind the first segment")
	}
	if want := oldKey + ":" + fx.oldIDs[len(fx.oldIDs)-1]; older.Updates[len(older.Updates)-1].ID != want {
		t.Errorf("older page's last id = %q, want %q", older.Updates[len(older.Updates)-1].ID, want)
	}
}

func TestRunChatSuperCrewStreamStartsAtTheMarkerAndCatchesUp(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	_, ts, base := newSuperChatServer(t, fx, fx.src)
	th := superChatThread(t, fx.src, fx)
	marker := uint64(len(fx.oldIDs)) + 1

	// Cursorless: one frame holding the marker and every live update, under the
	// thread's own epoch — never a reset, and never the older segment replay.
	c := openChatStream(t, ts, base+"/stream", "")
	if ct := c.resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	first := frameSeqsUnder(t, c.next(t), th.epoch)
	wantSeqs(t, first, marker, th.total)

	// Cursor at the marker: the live updates alone.
	after := fmt.Sprintf("%s.%d", th.epoch, marker)
	c2 := openChatStream(t, ts, base+"/stream?after="+after, "")
	wantSeqs(t, frameSeqsUnder(t, c2.next(t), th.epoch), marker+1, th.total)
}

func TestRunChatSuperCrewStreamOnATrimmedRingStartsAtTheMarker(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	// A live ring of 600 updates whose oldest 101 are gone: more than a page, so
	// the catch-up is the ring's held range and not a page end below the marker.
	f := newFakeChat(600)
	f.path = fx.livePath
	f.dropOldest(101)
	_, ts, base := newSuperChatServer(t, fx, f)
	th := superChatThread(t, f, fx)
	marker := uint64(len(fx.oldIDs)) + 1

	c := openChatStream(t, ts, base+"/stream", "")
	got := frameSeqsUnder(t, c.next(t), th.epoch)
	if len(got) == 0 || got[0] != marker {
		t.Fatalf("first frame seqs = %v, want the marker %d first", got, marker)
	}
	// The ring's newest local seq (600) lands at global marker+600, the thread's
	// newest seq.
	if want := marker + f.total; th.total != want {
		t.Fatalf("thread total = %d, want %d (marker plus the ring's 600)", th.total, want)
	}
	want := append([]uint64{marker}, seqRange(f.first()+marker, th.total)...)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("first frame seqs = %v, want the marker then the held range %v", got, want)
	}
}

// TestRunChatSuperCrewStreamResetsWhenTheChainMoves pins the check tick's reset for a
// shared thread: a thread's ChatEpoch is frozen at build time, so the tick must ask
// the thread itself whether the chain moved. An older transcript rewritten under a
// live stream invalidates the cursor even though the run's session never changes.
func TestRunChatSuperCrewStreamResetsWhenTheChainMoves(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	_, ts, base := newSuperChatServer(t, fx, fx.src, func(s *Server) { s.chatCheck = 20 * time.Millisecond })
	th := superChatThread(t, fx.src, fx)
	marker := uint64(len(fx.oldIDs)) + 1

	c := openChatStream(t, ts, base+"/stream", "")
	wantSeqs(t, frameSeqsUnder(t, c.next(t), th.epoch), marker, th.total)

	// A turn lands in the replaced session: no hub notify, no new session on the
	// run, so only the chain check can see it.
	appendTranscript(t, fx.oldPath, claudeAssistantLine("2026-12-01T09:00:08Z", "and another"))
	c.wantReset(t)
}

// TestRunChatSuperCrewStreamResetsWhenTheThreadAppears pins the check tick's reset for
// the source a stream was pinned to. Right after a handoff the new live transcript
// holds only bookkeeping lines, so the chat resolves to the hub while the run's Session
// is already the new one and the hub's epoch is the one the client may hold: neither
// check fires, and only a re-resolved source sees the prompt land.
func TestRunChatSuperCrewStreamResetsWhenTheThreadAppears(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	// The live transcript's bookkeeping lines only: the handoff prompt has not
	// landed, so buildThread declines and the chat is the hub's.
	writeTranscript(t, fx.livePath,
		claudeSystemLine("2026-12-02T09:00:00Z"),
		claudePermissionModeLine("2026-12-02T09:00:00Z"),
	)
	_, ts, base := newSuperChatServer(t, fx, fx.src, func(s *Server) { s.chatCheck = 20 * time.Millisecond })

	c := openChatStream(t, ts, base+"/stream", "")
	// The hub's own ring under the hub's own epoch: the source is not a thread.
	liveN := uint64(len(fx.liveIDs))
	wantSeqs(t, frameSeqs(t, c.next(t)), 1, liveN)

	// The handoff prompt lands: the chain is composable now, under an epoch of
	// its own, so the cursor this stream holds is no longer servable.
	appendTranscript(t, fx.livePath, claudeUserLine("2026-12-02T09:00:00Z", claudeHandoff(superChatCrew)))
	c.wantReset(t)
}

func TestRunChatSuperCrewToolFromAnEarlierSession(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	s, _, base := newSuperChatServer(t, fx, fx.src)
	rec := doChat(t, s, base+"/tool/"+superChatCall)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var tool struct {
		Name   string `json:"name"`
		Output string `json:"output"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tool); err != nil {
		t.Fatalf("decode: %v; %s", err, rec.Body)
	}
	if tool.Name != "Read" || !strings.Contains(tool.Output, "the plan is in /tmp/plan.md") {
		t.Fatalf("tool = %+v from %s, want the older session's Read and its output", tool, rec.Body)
	}
}

// TestRunChatSuperCrewChainDegradesToTheHub pins today's behavior when the chain has
// nothing to compose — one segment, a sibling that does not parse, a directory that is
// gone, an engine houston cannot read — and the counts-only line that makes that drift
// visible once per run id.
func TestRunChatSuperCrewChainDegradesToTheHub(t *testing.T) {
	cases := []struct {
		name string
		pane string
		// agent is the engine the run's layers name; empty is claude, the engine
		// every hand-written fixture here speaks.
		agent  string
		detach func(t *testing.T, fx *superChatFixture)
		// line is what the degradation line must carry beyond the run id and the crew
		// id: the chain's length as resolved, and the reason a directory that could not
		// be listed gave up on it ("" when nothing is wrong, as for a missing dir).
		line []string
	}{
		{"a chain with one segment", "%43", "", func(t *testing.T, fx *superChatFixture) {
			// The sibling transcript still exists, but its first turn is not a
			// handoff for this crew, so it is not part of the chain.
			writeTranscript(t, fx.oldPath,
				claudeUserLine("2026-12-01T09:00:00Z", "fix the bug"),
				claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
			)
		}, []string{"segments=1", "matched=0", `err=""`}},
		{"a sibling transcript that does not parse", "%44", "", func(t *testing.T, fx *superChatFixture) {
			writeTranscript(t, fx.oldPath, "not json at all")
		}, []string{"segments=1", "matched=0", `err=""`}},
		{"a transcript directory that is gone", "%45", "", func(t *testing.T, fx *superChatFixture) {
			if err := os.RemoveAll(fx.dir); err != nil {
				t.Fatalf("remove %s: %v", fx.dir, err)
			}
			// Nothing can be scanned at all — not even the live session — so the line
			// counts nothing rather than one segment: 0 is the shape of a scan that
			// never ran, and a real no-chain reads as 1.
		}, []string{"segments=0", "matched=0", `err=""`}},
		{"a transcript path that is not a directory", "%47", "", func(t *testing.T, fx *superChatFixture) {
			// A missing directory is benign; a path that exists but cannot be
			// listed is drift, and the line has to say so.
			if err := os.RemoveAll(fx.dir); err != nil {
				t.Fatalf("remove %s: %v", fx.dir, err)
			}
			if err := os.WriteFile(fx.dir, []byte("not a directory"), 0o600); err != nil {
				t.Fatalf("write %s: %v", fx.dir, err)
			}
		}, []string{"segments=0", "matched=0", "not a directory"}},
		{"an engine with no chat reader", "%50", "amp", nil, []string{"segments=0", "matched=0", `err=""`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newSuperChatFixture(t, tc.pane)
			if tc.detach != nil {
				tc.detach(t, fx)
			}
			agent := tc.agent
			if agent == "" {
				agent = "claude"
			}
			logs := captureServerLogs(t)
			s, ts, base := newSuperChatServerForAgent(t, fx, agent, fx.src)

			// The hub's own page, twice, exactly as today.
			liveN := uint64(len(fx.liveIDs))
			for range 2 {
				page := getChatPage(t, s, base+"?limit=50")
				if page.Epoch != chatEpoch {
					t.Fatalf("page epoch = %q, want the hub's %q", page.Epoch, chatEpoch)
				}
				if got, want := seqsOf(page.Updates), wantRangeSeqs(1, liveN); got != want {
					t.Fatalf("page seqs = %s, want the hub's %s", got, want)
				}
				if page.More {
					t.Error("page more = true, want the hub's newest page")
				}
			}
			// And the hub's own stream: the whole ring, under the hub's epoch.
			c := openChatStream(t, ts, base+"/stream", "")
			wantSeqs(t, frameSeqs(t, c.next(t)), 1, liveN)

			got := logs.String()
			if n := strings.Count(got, "super chat chain"); n != 1 {
				t.Fatalf("super chat chain logged %d times, want once per run id: %q", n, got)
			}
			for _, want := range append([]string{"run=" + runs.PaneRunID(tc.pane), "crew=" + superChatCrew}, tc.line...) {
				if !strings.Contains(got, want) {
					t.Errorf("the degradation line lacks %q: %q", want, got)
				}
			}
			if strings.Contains(got, "Handoff") || strings.Contains(got, "fresh dispatcher session") {
				t.Errorf("the degradation line carried prompt text: %q", got)
			}
		})
	}

	// A transient decline is not a degradation and must not spend the once-per-run
	// guard: the chain is a chain, only the live transcript's handoff prompt has not
	// landed, and the next request builds the thread.
	t.Run("a pending live prompt logs nothing", func(t *testing.T) {
		const pane = "%48"
		fx := newSuperChatFixture(t, pane)
		// The live transcript's bookkeeping lines only: the handoff prompt is not
		// in the file, so there is no live turn to place the last marker at.
		writeTranscript(t, fx.livePath,
			claudeSystemLine("2026-12-02T09:00:00Z"),
			claudePermissionModeLine("2026-12-02T09:00:00Z"),
		)
		logs := captureServerLogs(t)
		s, _, base := newSuperChatServer(t, fx, fx.src)
		if page := getChatPage(t, s, base+"?limit=50"); page.Epoch != chatEpoch {
			t.Fatalf("page epoch = %q, want the hub's %q while the prompt is pending", page.Epoch, chatEpoch)
		}
		if got := logs.String(); strings.Contains(got, "super chat chain") {
			t.Fatalf("a pending live prompt logged a degradation: %q", got)
		}

		// The chain then loses its older segment, and the prompt is still missing:
		// still the transient window — a handoff whose live transcript has not been
		// written yet — so still nothing logged, and the guard is intact.
		writeTranscript(t, fx.oldPath,
			claudeUserLine("2026-12-01T09:00:00Z", "fix the bug"),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		for range 2 {
			if page := getChatPage(t, s, base+"?limit=50"); page.Epoch != chatEpoch {
				t.Fatalf("page epoch = %q, want the hub's %q for a chain with no older segment", page.Epoch, chatEpoch)
			}
		}
		if got := logs.String(); strings.Contains(got, "super chat chain") {
			t.Fatalf("a chain whose live prompt has not landed logged a degradation: %q", got)
		}

		// The prompt lands: the scan can see a live turn, and with no older segment
		// it found a chain of one — a real degradation, logged once with the counts
		// the scan found.
		appendTranscript(t, fx.livePath, claudeUserLine("2026-12-02T09:00:00Z", claudeHandoff(superChatCrew)))
		for range 2 {
			if page := getChatPage(t, s, base+"?limit=50"); page.Epoch != chatEpoch {
				t.Fatalf("page epoch = %q, want the hub's %q for a chain with no older segment", page.Epoch, chatEpoch)
			}
		}
		got := logs.String()
		if n := strings.Count(got, "super chat chain"); n != 1 {
			t.Fatalf("super chat chain logged %d times, want once for the real no-chain: %q", n, got)
		}
		for _, want := range []string{"run=" + runs.PaneRunID(pane), "crew=" + superChatCrew, "segments=1", "matched=0", `err=""`} {
			if !strings.Contains(got, want) {
				t.Errorf("the degradation line lacks %q: %q", want, got)
			}
		}
	})

	// A crew's FIRST handoff has no older segment yet, so the transient window is
	// the only shape there is: it must stay silent instead of logging a phantom
	// one-segment chain and burning the once-per-run guard.
	t.Run("a first handoff with no prompt logs nothing", func(t *testing.T) {
		const pane = "%51"
		fx := newSuperChatFixture(t, pane)
		// No older segment: the sibling is this crew's first session, not a segment
		// of a chain.
		writeTranscript(t, fx.oldPath,
			claudeUserLine("2026-12-01T09:00:00Z", "fix the bug"),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		// And the live transcript holds only what the engine writes as it opens.
		writeTranscript(t, fx.livePath,
			claudeSystemLine("2026-12-02T09:00:00Z"),
			claudePermissionModeLine("2026-12-02T09:00:00Z"),
		)
		logs := captureServerLogs(t)
		s, _, base := newSuperChatServer(t, fx, fx.src)
		for range 2 {
			if page := getChatPage(t, s, base+"?limit=50"); page.Epoch != chatEpoch {
				t.Fatalf("page epoch = %q, want the hub's %q while the prompt is pending", page.Epoch, chatEpoch)
			}
		}
		if got := logs.String(); strings.Contains(got, "super chat chain") {
			t.Fatalf("a first handoff with no prompt logged a degradation: %q", got)
		}

		// The prompt lands, and the scan now sees a chain of one live session: the
		// degradation is real and is logged once, because the guard was never spent.
		appendTranscript(t, fx.livePath, claudeUserLine("2026-12-02T09:00:00Z", claudeHandoff(superChatCrew)))
		for range 2 {
			if page := getChatPage(t, s, base+"?limit=50"); page.Epoch != chatEpoch {
				t.Fatalf("page epoch = %q, want the hub's %q for a chain with no older segment", page.Epoch, chatEpoch)
			}
		}
		got := logs.String()
		if n := strings.Count(got, "super chat chain"); n != 1 {
			t.Fatalf("super chat chain logged %d times, want once the prompt landed: %q", n, got)
		}
		for _, want := range []string{"run=" + runs.PaneRunID(pane), "segments=1", "matched=0", `err=""`} {
			if !strings.Contains(got, want) {
				t.Errorf("the degradation line lacks %q: %q", want, got)
			}
		}
	})

	// A live transcript houston cannot read at all is not the transient window: the
	// prompt will never land, so silence would hide the drift forever while every
	// request re-decodes the file. It reaches the line as an error.
	t.Run("an unreadable live transcript logs the error", func(t *testing.T) {
		const pane = "%52"
		fx := newSuperChatFixture(t, pane)
		// A dangling symlink: the live path is still named by the run's hooks layer,
		// but there is no file behind it for the reader to open.
		if err := os.Remove(fx.livePath); err != nil {
			t.Fatalf("remove %s: %v", fx.livePath, err)
		}
		if err := os.Symlink(filepath.Join(fx.dir, "gone.jsonl"), fx.livePath); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		logs := captureServerLogs(t)
		s, _, base := newSuperChatServer(t, fx, fx.src)
		for range 2 {
			// The owner's chat still works: the run degrades to the hub, as every
			// unbuildable chain does.
			page := getChatPage(t, s, base+"?limit=50")
			if page.Epoch != chatEpoch {
				t.Fatalf("page epoch = %q, want the hub's %q", page.Epoch, chatEpoch)
			}
		}
		got := logs.String()
		if n := strings.Count(got, "super chat chain"); n != 1 {
			t.Fatalf("super chat chain logged %d times, want once per run id: %q", n, got)
		}
		if !strings.Contains(got, "run="+runs.PaneRunID(pane)) {
			t.Errorf("the degradation line lacks the run id: %q", got)
		}
		if strings.Contains(got, `err=""`) {
			t.Errorf("the degradation line carries no error for an unreadable live transcript: %q", got)
		}
	})

	// A two-segment chain is a thread: nothing to degrade, nothing to log.
	t.Run("a two-segment chain logs nothing", func(t *testing.T) {
		fx := newSuperChatFixture(t, "%49")
		logs := captureServerLogs(t)
		s, _, base := newSuperChatServer(t, fx, fx.src)
		th := superChatThread(t, fx.src, fx)
		if page := getChatPage(t, s, base+"?limit=50"); page.Epoch != th.epoch {
			t.Fatalf("page epoch = %q, want the thread's %q", page.Epoch, th.epoch)
		}
		if got := logs.String(); strings.Contains(got, "super chat chain") {
			t.Fatalf("a composed chain logged a degradation: %q", got)
		}
	})
}

func TestRunChatSuperCrewWithoutAHubSessionIsNoChat(t *testing.T) {
	fx := newSuperChatFixture(t, "%46")
	deltas := superChatDeltas(fx.pane, "unknown-session")
	s := newReplyServer(t, nil, deltas...)
	s.chat = fx.src
	logs := captureServerLogs(t)

	for _, suffix := range []string{"", "/stream", "/tool/" + superChatCall} {
		wantRefusal(t, doChat(t, s, chatRunPath(t, s)+suffix), http.StatusNotFound, "no chat")
	}
	if n := strings.Count(logs.String(), "super chat chain"); n != 1 {
		t.Fatalf("super chat chain logged %d times, want once per run id: %q", n, logs.String())
	}
}

// The crew layer's record lags a handoff by up to superRecheck; the new session must
// not read as a plain run for that long. A super pane's own handoff prompt names the
// crew, so the chain still stitches with no crew record.
func TestRunChatSuperPaneStitchesBeforeTheCrewRecordIsBack(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	deltas := superChatDeltas(fx.pane, fx.session)
	deltas = append(deltas[:1], deltas[2:]...) // no crew layer
	deltas[0].Run.SuperPane = true

	s := newReplyServer(t, nil, deltas...)
	s.chat = fx.src
	base := chatRunPath(t, s)
	snap := s.runs.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("registry holds %d listed runs, want 1", len(snap))
	}
	if snap[0].Crew != nil {
		t.Fatalf("composed run crew = %+v, want none", snap[0].Crew)
	}

	th := superChatThread(t, fx.src, fx)
	page := getChatPage(t, s, base+"?limit=50")
	if got, want := seqsOf(page.Updates), wantRangeSeqs(1, th.total); got != want {
		t.Fatalf("page seqs = %s, want the whole chain %s", got, want)
	}
	if page.Epoch != th.epoch {
		t.Fatalf("page epoch = %q, want the thread's %q", page.Epoch, th.epoch)
	}
}

// A plain run is never read for a handoff prompt, however its first turn opens.
func TestRunChatPlainRunIgnoresAHandoffPrompt(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	deltas := superChatDeltas(fx.pane, fx.session)
	deltas = append(deltas[:1], deltas[2:]...)

	s := newReplyServer(t, nil, deltas...)
	s.chat = fx.src
	page := getChatPage(t, s, chatRunPath(t, s)+"?limit=50")
	if page.Epoch != chatEpoch {
		t.Fatalf("page epoch = %q, want the hub's %q", page.Epoch, chatEpoch)
	}
}

// A successor session on a pane not tagged super stitches too: it replaced another on
// its pane, which is what the hooks layer reports.
func TestRunChatSuccessorSessionStitchesWithoutSuperPane(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	deltas := superChatDeltas(fx.pane, fx.session)
	deltas = append(deltas[:1], deltas[2:]...)
	deltas[1].Run.ContinuedFrom = "sess-old"

	s := newReplyServer(t, nil, deltas...)
	s.chat = fx.src
	snap := s.runs.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("registry holds %d listed runs, want 1", len(snap))
	}
	if run := snap[0]; run.SuperPane || run.ContinuedFrom == "" {
		t.Fatalf("composed run = super_pane %v continued_from %q, want a successor on a plain pane", run.SuperPane, run.ContinuedFrom)
	}
	th := superChatThread(t, fx.src, fx)
	page := getChatPage(t, s, chatRunPath(t, s)+"?limit=50")
	if got, want := seqsOf(page.Updates), wantRangeSeqs(1, th.total); got != want {
		t.Fatalf("page seqs = %s, want the whole chain %s", got, want)
	}
}
