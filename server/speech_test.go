package server

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/noamsto/houston/chat"
	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/speech"
)

const speechKey = "fake-gemini-key-0123456789"

// speechUpstream stands in for the speech endpoint: it counts calls, records
// the text it was asked to speak, and answers with a canned WAV.
type speechUpstream struct {
	mu    sync.Mutex
	calls int
	texts []string
}

func (u *speechUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"input"`
	}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &req)
	u.mu.Lock()
	u.calls++
	if len(req.Input) > 0 && len(req.Input[0].Content) > 0 {
		u.texts = append(u.texts, req.Input[0].Content[0].Text)
	}
	u.mu.Unlock()
	wav := append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 32)...)
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"steps":[{"type":"model_output","content":[{"type":"audio","mime_type":"audio/wav","data":"`+
		base64.StdEncoding.EncodeToString(wav)+`"}]}]}`)
}

func (u *speechUpstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls
}

func (u *speechUpstream) lastText() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.texts) == 0 {
		return ""
	}
	return u.texts[len(u.texts)-1]
}

func newSpeechServer(t *testing.T, upstream http.Handler, src chatSource, session string) *Server {
	t.Helper()
	return newSpeechServerTimeout(t, upstream, src, session, time.Second)
}

func newSpeechServerTimeout(t *testing.T, upstream http.Handler, src chatSource, session string, timeout time.Duration) *Server {
	t.Helper()
	fake := httptest.NewServer(upstream)
	t.Cleanup(fake.Close)
	s := newChatServer(t, src, session)
	cache := speech.NewCache(t.TempDir(), 1<<20, timeout)
	s.speech = speech.NewNarrator(speech.NewGemini(fake.URL, speechKey, timeout), cache, "m", "v")
	t.Cleanup(s.speech.Close)
	return s
}

// addChunk appends one update to the fake chat and returns its seq.
func addChunk(f *fakeChat, kind, messageID, text string) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.total++
	u := chat.Update{ID: "u", Seq: f.total, SessionUpdate: kind}
	if text != "" {
		u.Content = []chat.Content{{Type: "content", Content: &chat.ContentBlock{Type: "text", Text: text}}}
	}
	if messageID != "" {
		u.Meta = map[string]any{"messageId": messageID}
	}
	f.ups = append(f.ups, u)
	return f.total
}

func speechPath(t *testing.T, s *Server, query string) string {
	t.Helper()
	return chatRunPath(t, s) + "/speech?" + query
}

func TestSpeechInfo(t *testing.T) {
	for _, m := range []mode.Mode{mode.Dispatcher, mode.Tmux} {
		s := newSpeechServer(t, &speechUpstream{}, newFakeChat(0), chatSID)
		s.mode = m
		rec := doChat(t, s, "/api/speech")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":true,"voice_gender":""}` {
			t.Errorf("%s: got %d %q", m, rec.Code, rec.Body.String())
		}
		s.voiceGender = "f"
		rec = doChat(t, s, "/api/speech")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":true,"voice_gender":"f"}` {
			t.Errorf("%s with a feminine voice: got %d %q", m, rec.Code, rec.Body.String())
		}
		s.speech = nil
		rec = doChat(t, s, "/api/speech")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":false,"voice_gender":""}` {
			t.Errorf("%s without narrator: got %d %q", m, rec.Code, rec.Body.String())
		}

		rec = httptest.NewRecorder()
		req := replyRequest("GET", "/api/speech", "")
		req.Header.Del("Cookie")
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without token: got %d, want 401", m, rec.Code)
		}
	}
}

func TestFoldMatchesFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/chat_fold.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Updates  []chat.Update `json:"updates"`
		Messages []struct {
			Seq  uint64 `json:"seq"`
			Text string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	want := map[uint64]string{}
	for _, m := range fx.Messages {
		want[m.Seq] = m.Text
	}
	// One past the last update must not match either.
	for seq := uint64(1); seq <= uint64(len(fx.Updates))+1; seq++ {
		got, ok := foldAssistantMessage(fx.Updates, seq)
		text, listed := want[seq]
		if ok != listed || got != text {
			t.Errorf("seq %d: got (%q, %v), want (%q, %v)", seq, got, ok, text, listed)
		}
	}
}

const speechText = "The build finished and all checks passed."

// speechFixture seeds a user message (seq 1), a tool call (seq 2) and an
// assistant message (seq 3).
func speechFixture(t *testing.T, upstream http.Handler) (*Server, *fakeChat) {
	t.Helper()
	f := newFakeChat(0)
	addChunk(f, chat.SessionUpdateUserMessageChunk, "", "Did it pass?")
	addChunk(f, chat.SessionUpdateToolCall, "", "")
	addChunk(f, chat.SessionUpdateAgentMessageChunk, "m1", speechText)
	return newSpeechServer(t, upstream, f, chatSID), f
}

// newSuperSpeechServer serves the super crew's chain — the older transcript on disk
// plus the live session in the fake hub — with narration wired to upstream. speech is
// set before the listener starts, so no request can race the field.
func newSuperSpeechServer(t *testing.T, upstream http.Handler, fx *superChatFixture, src chatSource) *Server {
	t.Helper()
	fake := httptest.NewServer(upstream)
	t.Cleanup(fake.Close)
	s, _, _ := newSuperChatServer(t, fx, src, func(s *Server) {
		cache := speech.NewCache(t.TempDir(), 1<<20, time.Second)
		s.speech = speech.NewNarrator(speech.NewGemini(fake.URL, speechKey, time.Second), cache, "m", "v")
		t.Cleanup(s.speech.Close)
	})
	return s
}

func doSpeech(t *testing.T, s *Server, query string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := replyRequest("GET", speechPath(t, s, query), "")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestSpeechRouteRequiresToken(t *testing.T) {
	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	rec := httptest.NewRecorder()
	req := replyRequest("GET", speechPath(t, s, "epoch="+chatEpoch+"&seq=3"), "")
	req.Header.Del("Cookie")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || up.count() != 0 {
		t.Fatalf("got %d with %d upstream calls, want 401 and none", rec.Code, up.count())
	}
}

func TestSpeechUnconfigured(t *testing.T) {
	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	s.speech = nil
	if rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3"); rec.Code != http.StatusNotFound || up.count() != 0 {
		t.Fatalf("got %d with %d upstream calls, want 404 and none", rec.Code, up.count())
	}
}

func TestSpeechServesClip(t *testing.T) {
	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %q, want 200", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	for k, want := range map[string]string{
		"Content-Type":               "audio/wav",
		"X-Houston-Speech-Parts":     "1",
		"X-Houston-Speech-Truncated": "0",
		"Cache-Control":              "private, no-cache",
		"X-Content-Type-Options":     "nosniff",
	} {
		if got := h.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if got, want := h.Get("Content-Length"), strconv.Itoa(rec.Body.Len()); got != want {
		t.Errorf("Content-Length = %q, want %q", got, want)
	}
	if h.Get("ETag") == "" {
		t.Error("no ETag")
	}
	if !strings.HasPrefix(rec.Body.String(), "RIFF") {
		t.Errorf("body does not start with RIFF: %q", rec.Body.String())
	}
	if up.lastText() != speechText {
		t.Errorf("upstream asked to speak %q, want %q", up.lastText(), speechText)
	}
}

func TestSpeechCacheHit(t *testing.T) {
	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	for range 2 {
		if rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3"); rec.Code != http.StatusOK {
			t.Fatalf("got %d, want 200", rec.Code)
		}
	}
	if up.count() != 1 {
		t.Fatalf("upstream called %d times, want 1", up.count())
	}
}

func TestSpeechNotModified(t *testing.T) {
	var buf lockedBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	etag := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3").Header().Get("ETag")
	before := buf.String()
	rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3", "If-None-Match", etag)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("got %d with %d body bytes, want 304 and none", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("ETag") != etag {
		t.Errorf("304 ETag = %q, want %q", rec.Header().Get("ETag"), etag)
	}
	if up.count() != 1 {
		t.Fatalf("upstream called %d times, want 1", up.count())
	}

	lines := narrationLines(before, buf.String())
	if len(lines) != 1 {
		t.Fatalf("got %d narration clip lines for one 304, want 1: %q", len(lines), buf.String())
	}
	for k, want := range map[string]string{"status": "304", "cache": "not-modified"} {
		if got := lines[0][k]; got != want {
			t.Errorf("304 line %s = %q, want %q: %q", k, got, want, buf.String())
		}
	}
}

func TestSpeechGrowsWithMessage(t *testing.T) {
	up := &speechUpstream{}
	s, f := speechFixture(t, up)
	first := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3").Header().Get("ETag")
	addChunk(f, chat.SessionUpdateAgentMessageChunk, "m1", "Nothing else needs doing.")
	rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3", "If-None-Match", first)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", rec.Code)
	}
	if rec.Header().Get("ETag") == first {
		t.Error("ETag did not change as the message grew")
	}
	if want := speechText + " Nothing else needs doing."; up.lastText() != want {
		t.Errorf("upstream asked to speak %q, want %q", up.lastText(), want)
	}
}

func TestSpeechRefusesContinuationChunk(t *testing.T) {
	up := &speechUpstream{}
	s, f := speechFixture(t, up)
	addChunk(f, chat.SessionUpdatePlan, "", "")
	cont := addChunk(f, chat.SessionUpdateAgentMessageChunk, "m1", "More of the same message.")
	for range speechWindow + 1 {
		addChunk(f, chat.SessionUpdateUserMessageChunk, "", "Later.")
	}

	wantRefusal(t, doSpeech(t, s, "epoch="+chatEpoch+"&seq="+strconv.FormatUint(cont, 10)), http.StatusNotFound, "no such message")
	if up.count() != 0 {
		t.Errorf("upstream called %d times, want 0", up.count())
	}
	if rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3"); rec.Code != http.StatusOK {
		t.Fatalf("message start: got %d, want 200", rec.Code)
	}
	if got := up.lastText(); !strings.HasPrefix(got, speechText) || !strings.HasSuffix(got, "More of the same message.") {
		t.Errorf("upstream asked to speak %q, want both chunks", got)
	}
}

func TestSpeechEpochDrift(t *testing.T) {
	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	rec := doSpeech(t, s, "epoch=other&seq=3")
	wantRefusal(t, rec, http.StatusConflict, "chat restarted")
	if up.count() != 0 {
		t.Errorf("upstream called %d times, want 0", up.count())
	}
}

func TestSpeechEpochChangesBetweenPages(t *testing.T) {
	up := &speechUpstream{}
	s, f := speechFixture(t, up)
	calls := 0
	f.onPage = func() {
		calls++
		if calls == 2 {
			f.setEpoch("other")
		}
	}
	wantRefusal(t, doSpeech(t, s, "epoch="+chatEpoch+"&seq=3"), http.StatusConflict, "chat restarted")
	if up.count() != 0 {
		t.Errorf("upstream called %d times, want 0", up.count())
	}
}

// TestSpeechReadsAnEarlierSessionInTheChain pins narration over the super crew's
// thread: a message written in the session this one replaced is spoken by its global
// seq under the thread's epoch, a later chunk of it is not a message start, and a
// stale epoch is the restart the page already asserts.
func TestSpeechReadsAnEarlierSessionInTheChain(t *testing.T) {
	fx := newSuperChatFixture(t, superChatPane)
	const (
		opening = "The build finished and all checks passed."
		closing = "Nothing else needs doing."
	)
	// The replaced session's reply arrives in two chunks of one message id — the
	// shape the fold tells apart — followed by its tool call and that call's
	// result, the boundary the fold stops at.
	writeTranscript(t, fx.oldPath,
		claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(superChatCrew)),
		claudeAssistantLine("2026-12-01T09:00:05Z", opening),
		claudeAssistantLine("2026-12-01T09:00:06Z", closing),
		claudeToolLine("2026-12-01T09:00:07Z", superChatCall, "Read", `{"file_path":"/tmp/plan.md"}`),
		claudeResultLine("2026-12-01T09:00:08Z", superChatCall, "the plan is in /tmp/plan.md"),
	)

	up := &speechUpstream{}
	s := newSuperSpeechServer(t, up, fx, fx.src)
	th := superChatThread(t, fx.src, fx)

	// The older segment's seqs are its reader's own, offset by the chain's
	// prefix: nothing before it, so local order is global order.
	reader := chat.For("claude")
	if reader == nil {
		t.Fatal("chat.For(claude) = nil")
	}
	oldUps, _, _, err := reader.Read(fx.oldPath, chat.Cursor{})
	if err != nil {
		t.Fatalf("read the older transcript: %v", err)
	}
	start := -1
	for i, u := range oldUps {
		if u.SessionUpdate == chat.SessionUpdateAgentMessageChunk && chunkText(u) == opening {
			start = i + 1 // global seq: the older segment's prefix is 0
			break
		}
	}
	if start < 0 {
		t.Fatalf("the older transcript holds no chunk %q", opening)
	}
	if want := uint64(len(oldUps)); th.total != want+uint64(len(fx.liveIDs))+1 {
		t.Fatalf("thread total = %d, want %d: older %d, marker, live %d", th.total, want+uint64(len(fx.liveIDs))+1, len(oldUps), len(fx.liveIDs))
	}
	if th.epoch == chatEpoch {
		t.Fatalf("thread epoch = %q, want the thread's own and not the hub's", th.epoch)
	}

	// The message's first chunk: the whole message is spoken.
	rec := doSpeech(t, s, "epoch="+th.epoch+"&seq="+itoa(uint64(start))) //nolint:gosec // start >= 1
	if rec.Code != http.StatusOK {
		t.Fatalf("older segment message: got %d %q, want 200", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "audio/wav" {
		t.Errorf("Content-Type = %q, want audio/wav", ct)
	}
	if !strings.HasPrefix(rec.Body.String(), "RIFF") {
		t.Errorf("body does not start with RIFF: %q", rec.Body.String())
	}
	// Speakable text folds the chunk separator into a paragraph space, as the
	// hub case above pins.
	if want := opening + " " + closing; up.lastText() != want {
		t.Errorf("upstream asked to speak %q, want %q", up.lastText(), want)
	}
	if up.count() != 1 {
		t.Fatalf("upstream called %d times, want 1", up.count())
	}

	// A later chunk of the same message is not a message start.
	wantRefusal(t, doSpeech(t, s, "epoch="+th.epoch+"&seq="+itoa(uint64(start+1))), //nolint:gosec // start >= 1
		http.StatusNotFound, "no such message")

	// An epoch from another chain: the thread restarted, so nothing is spoken.
	wantRefusal(t, doSpeech(t, s, "epoch=0123456789ab&seq="+itoa(uint64(start))), //nolint:gosec // start >= 1
		http.StatusConflict, "chat restarted")
	if up.count() != 1 {
		t.Errorf("upstream called %d times, want 1", up.count())
	}
}

func TestSpeechNoSuchMessage(t *testing.T) {
	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	for _, seq := range []string{"1", "2", "40"} {
		wantRefusal(t, doSpeech(t, s, "epoch="+chatEpoch+"&seq="+seq), http.StatusNotFound, "no such message")
	}
	if up.count() != 0 {
		t.Errorf("upstream called %d times, want 0", up.count())
	}
}

func TestSpeechBadParams(t *testing.T) {
	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	for _, q := range []string{
		"epoch=" + chatEpoch,
		"epoch=" + chatEpoch + "&seq=0",
		"epoch=" + chatEpoch + "&seq=x",
		"epoch=" + chatEpoch + "&seq=-1",
		"epoch=" + chatEpoch + "&seq=18446744073709551615",
		"epoch=" + chatEpoch + "&seq=3&part=-1",
		"epoch=" + chatEpoch + "&seq=3&part=x",
		"epoch=" + chatEpoch + "&seq=3&part=1",
	} {
		if rec := doSpeech(t, s, q); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", q, rec.Code)
		}
	}
	if up.count() != 0 {
		t.Errorf("upstream called %d times, want 0", up.count())
	}
}

func TestSpeechNothingToSay(t *testing.T) {
	up := &speechUpstream{}
	s, f := speechFixture(t, up)
	seq := addChunk(f, chat.SessionUpdateAgentMessageChunk, "m2", "***")
	rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq="+itoa(seq))
	if rec.Code != http.StatusNotFound || up.count() != 0 {
		t.Fatalf("got %d with %d upstream calls, want 404 and none", rec.Code, up.count())
	}
}

func TestSpeechPeerRefused(t *testing.T) {
	up := &speechUpstream{}
	s, _ := speechFixture(t, up)
	rec := doChat(t, s, "/api/runs/peer-x.y/chat/speech?epoch="+chatEpoch+"&seq=3")
	if rec.Code != http.StatusForbidden || up.count() != 0 {
		t.Fatalf("got %d with %d upstream calls, want 403 and none", rec.Code, up.count())
	}
}

func TestSpeechUpstreamFailure(t *testing.T) {
	failing := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"rejected key `+speechKey+`"}}`)
	})
	s, _ := speechFixture(t, failing)
	rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3")
	body := rec.Body.String()
	if rec.Code != http.StatusBadGateway || !strings.Contains(body, "HTTP 500") ||
		!strings.Contains(body, "[redacted]") || strings.Contains(body, speechKey) {
		t.Fatalf("got %d %q, want 502 naming HTTP 500 and [redacted] without the key", rec.Code, body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q, want text/plain", ct)
	}

	release := make(chan struct{})
	blocking := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	f := newFakeChat(0)
	addChunk(f, chat.SessionUpdateAgentMessageChunk, "m1", speechText)
	slow := newSpeechServerTimeout(t, blocking, f, chatSID, 50*time.Millisecond)
	t.Cleanup(func() { close(release) })
	if rec := doSpeech(t, slow, "epoch="+chatEpoch+"&seq=1"); rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("got %d %q, want 504", rec.Code, rec.Body.String())
	}
}

// narrationLines returns the "narration clip" lines logged after the first
// len(before) bytes of out, each as its key/value pairs.
func narrationLines(before, out string) []map[string]string {
	since, ok := strings.CutPrefix(out, before)
	if !ok {
		return nil
	}
	var lines []map[string]string
	for line := range strings.SplitSeq(since, "\n") {
		if !strings.Contains(line, `msg="narration clip"`) {
			continue
		}
		fields := map[string]string{}
		for tok := range strings.FieldsSeq(line) {
			k, v, ok := strings.Cut(tok, "=")
			if ok {
				fields[k] = strings.Trim(v, `"`)
			}
		}
		lines = append(lines, fields)
	}
	return lines
}

func TestSpeechLogsNoTextOrKey(t *testing.T) {
	var buf lockedBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	s, _ := speechFixture(t, &speechUpstream{})
	before := buf.String()
	rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", rec.Code)
	}

	lines := narrationLines(before, buf.String())
	if len(lines) != 1 {
		t.Fatalf("got %d narration clip lines for one 200, want 1: %q", len(lines), buf.String())
	}
	line := lines[0]
	for _, key := range []string{
		"run", "part", "parts", "truncated", "runes", "bytes", "cache", "split", "wait",
		"model", "decode", "store", "evict", "total", "status",
	} {
		if v, ok := line[key]; !ok || v == "" {
			t.Errorf("200 line has no %s: %q", key, buf.String())
		}
	}
	for k, want := range map[string]string{
		"status":    "200",
		"part":      "0",
		"parts":     "1",
		"truncated": "false",
		"runes":     strconv.Itoa(utf8.RuneCountInString(speechText)),
		"bytes":     strconv.Itoa(rec.Body.Len()),
		"cache":     "miss",
	} {
		if got := line[k]; got != want {
			t.Errorf("200 line %s = %q, want %q", k, got, want)
		}
	}
	if d, err := time.ParseDuration(line["split"]); err != nil || d <= 0 {
		t.Errorf("200 line split = %q, want a non-zero duration", line["split"])
	}
	for _, stage := range []string{"store", "evict"} {
		if d, err := time.ParseDuration(line[stage]); err != nil || d <= 0 {
			t.Errorf("200 line %s = %q, want a non-zero duration", stage, line[stage])
		}
	}

	before = buf.String()
	rec = doSpeech(t, s, "epoch="+chatEpoch+"&seq=3")
	if rec.Code != http.StatusOK {
		t.Fatalf("second request: got %d, want 200", rec.Code)
	}
	hits := narrationLines(before, buf.String())
	if len(hits) != 1 {
		t.Fatalf("got %d narration clip lines for the cached request, want 1: %q", len(hits), buf.String())
	}
	for k, want := range map[string]string{"cache": "hit", "model": "0s", "decode": "0s", "store": "0s", "evict": "0s"} {
		if got := hits[0][k]; got != want {
			t.Errorf("cache-hit line %s = %q, want %q", k, got, want)
		}
	}

	failing := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"rejected key `+speechKey+` for `+speechText+`"}}`)
	})
	s, _ = speechFixture(t, failing)
	before = buf.String()
	if rec := doSpeech(t, s, "epoch="+chatEpoch+"&seq=3"); rec.Code != http.StatusBadGateway {
		t.Fatalf("got %d, want 502", rec.Code)
	}
	failed := narrationLines(before, buf.String())
	if len(failed) != 1 {
		t.Fatalf("got %d narration clip lines for one 502, want 1: %q", len(failed), buf.String())
	}
	if got := failed[0]["status"]; got != "502" {
		t.Errorf("502 line status = %q, want 502", got)
	}
	if got := failed[0]["cache"]; got != "none" {
		t.Errorf("502 line cache = %q, want none (no clip was read or made)", got)
	}

	out := buf.String()
	if !strings.Contains(out, "narration failed") {
		t.Fatalf("failure was not logged: %q", out)
	}
	for _, secret := range []string{speechText, speechKey, "rejected"} {
		if strings.Contains(out, secret) {
			t.Errorf("log contains %q: %s", secret, out)
		}
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

func TestSpeechTextHeader(t *testing.T) {
	spoken := "Hi there, שלום."
	f := newFakeChat(0)
	seq := addChunk(f, "agent_message_chunk", "m1", spoken)
	s := newSpeechServer(t, &speechUpstream{}, f, chatSID)
	query := "epoch=" + chatEpoch + "&seq=" + strconv.FormatUint(seq, 10)

	rec := doSpeech(t, s, query)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %q, want 200", rec.Code, rec.Body.String())
	}
	cached := doSpeech(t, s, query, "If-None-Match", rec.Header().Get("ETag"))
	for name, r := range map[string]*httptest.ResponseRecorder{"200": rec, "304": cached} {
		got, err := url.PathUnescape(r.Header().Get("X-Houston-Speech-Text"))
		if err != nil || got != spoken {
			t.Errorf("%s text = %q (%v), want %q", name, got, err, spoken)
		}
	}
}
