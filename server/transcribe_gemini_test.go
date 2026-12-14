package server

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noamsto/houston/runs"
	"github.com/noamsto/houston/speech"
)

const geminiTestKey = "fake-gemini-key-0123456789"

// geminiUpstream stands in for the Interactions endpoint on the dictation
// path: it records every request and answers with text.
type geminiUpstream struct {
	mu     sync.Mutex
	bodies []map[string]any
	reply  string
}

func (u *geminiUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	u.mu.Lock()
	u.bodies = append(u.bodies, body)
	u.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	out, _ := json.Marshal(map[string]any{"steps": []any{map[string]any{
		"type":    "model_output",
		"content": []any{map[string]any{"type": "text", "text": u.reply}},
	}}})
	_, _ = w.Write(out)
}

func (u *geminiUpstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.bodies)
}

func (u *geminiUpstream) last(t *testing.T) map[string]any {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.bodies) == 0 {
		t.Fatal("upstream was never called")
	}
	return u.bodies[len(u.bodies)-1]
}

func newGeminiTranscribeServer(t *testing.T, url string, timeout time.Duration, deltas ...runs.Delta) *Server {
	t.Helper()
	s := newReplyServer(t, nil, deltas...)
	s.auth.token = transcribeToken
	s.superName = "Nova"
	s.transcribe = &geminiTranscriber{g: speech.NewGemini(url, geminiTestKey, timeout), model: "gemini-test"}
	return s
}

func TestGeminiTranscribe(t *testing.T) {
	up := &geminiUpstream{reply: " hello houston \n"}
	srv := httptest.NewServer(up)
	defer srv.Close()
	delta := crewDelta(func(r *runs.Run) {
		r.Project = "vocab-proj"
		r.Crew.Codename = transcribeCode
	})
	s := newGeminiTranscribeServer(t, srv.URL, time.Second, delta)

	clip := "RIFFfakeaudiobytes\x00\x01"
	rec := serve(s, transcribeRequest("POST", "audio/webm;codecs=opus", clip))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"text":"hello houston"}` {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}

	body := up.last(t)
	if body["model"] != "gemini-test" {
		t.Errorf("model %v", body["model"])
	}
	if sys, _ := body["system_instruction"].(string); !strings.Contains(sys, "transcript") {
		t.Errorf("system_instruction %q lacks transcript", sys)
	}
	input, _ := body["input"].([]any)
	if len(input) != 2 {
		t.Fatalf("input has %d parts: %v", len(input), input)
	}
	text, _ := input[0].(map[string]any)["text"].(string)
	for _, want := range []string{"Generate a transcript of the speech.", "Vocabulary: Nova, ", transcribeCode, "vocab-proj"} {
		if !strings.Contains(text, want) {
			t.Errorf("text part %q lacks %q", text, want)
		}
	}
	audio, _ := input[1].(map[string]any)
	if audio["mime_type"] != "audio/webm" {
		t.Errorf("mime_type %v", audio["mime_type"])
	}
	if audio["data"] != base64.StdEncoding.EncodeToString([]byte(clip)) {
		t.Errorf("audio data %v is not the clip", audio["data"])
	}
}

func TestGeminiTranscribeOmitsTitles(t *testing.T) {
	up := &geminiUpstream{reply: "ok"}
	srv := httptest.NewServer(up)
	defer srv.Close()
	delta := crewDelta(func(r *runs.Run) {
		r.Crew.Codename = transcribeCode
		r.Crew.Title = "Seeded crew title"
	})
	s := newGeminiTranscribeServer(t, srv.URL, time.Second, delta)

	if rec := serve(s, transcribeRequest("POST", "audio/webm", "abc")); rec.Code != http.StatusOK {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
	input, _ := up.last(t)["input"].([]any)
	text, _ := input[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, transcribeCode) {
		t.Errorf("text part %q lacks the codename", text)
	}
	if strings.Contains(text, "Seeded crew title") {
		t.Errorf("text part %q carries a task title", text)
	}
}

func TestGeminiTranscribeMIME(t *testing.T) {
	up := &geminiUpstream{reply: "ok"}
	srv := httptest.NewServer(up)
	defer srv.Close()
	s := newGeminiTranscribeServer(t, srv.URL, time.Second)

	for in, want := range map[string]string{
		"audio/mp4":   "audio/m4a",
		"audio/x-m4a": "audio/m4a",
		"audio/x-wav": "audio/wav",
		"audio/ogg":   "audio/ogg",
	} {
		before := up.count()
		rec := serve(s, transcribeRequest("POST", in, "abc"))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d: %s", in, rec.Code, rec.Body)
			continue
		}
		if up.count() != before+1 {
			t.Errorf("%s: upstream not called once", in)
			continue
		}
		input, _ := up.last(t)["input"].([]any)
		got, _ := input[1].(map[string]any)["mime_type"].(string)
		if got != want {
			t.Errorf("%s sent as %q, want %q", in, got, want)
		}
	}

	before := up.count()
	rec := serve(s, transcribeRequest("POST", "audio/amr", "abc"))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("audio/amr: status %d, want 415", rec.Code)
	}
	if up.count() != before {
		t.Error("upstream called for an unsupported type")
	}
}

func TestGeminiTranscribeTooLarge(t *testing.T) {
	up := &geminiUpstream{reply: "ok"}
	srv := httptest.NewServer(up)
	defer srv.Close()
	s := newGeminiTranscribeServer(t, srv.URL, time.Second)

	rec := serve(s, transcribeRequest("POST", "audio/webm", strings.Repeat("a", 12<<20+1)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if up.count() != 0 {
		t.Error("upstream called for an oversize clip")
	}
}

func TestGeminiTranscribeUpstreamError(t *testing.T) {
	t.Run("500 echoing the key", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"bad key `+geminiTestKey+` here"}}`)
		}))
		defer srv.Close()
		s := newGeminiTranscribeServer(t, srv.URL, time.Second)
		rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
		body := rec.Body.String()
		if rec.Code != http.StatusBadGateway || !strings.Contains(body, "[redacted]") || strings.Contains(body, geminiTestKey) {
			t.Fatalf("status %d body %q", rec.Code, body)
		}
		if !strings.HasPrefix(body, "transcription endpoint returned HTTP 500") {
			t.Errorf("body %q does not name the transcription endpoint", body)
		}
	})
	t.Run("interaction did not complete", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"status":"failed","steps":[]}`)
		}))
		defer srv.Close()
		s := newGeminiTranscribeServer(t, srv.URL, time.Second)
		rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "transcription endpoint did not complete the request") {
			t.Fatalf("status %d body %q", rec.Code, rec.Body)
		}
	})
	t.Run("blocked upstream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		defer srv.Close()
		s := newGeminiTranscribeServer(t, srv.URL, 50*time.Millisecond)
		rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
		if rec.Code != http.StatusGatewayTimeout || !strings.Contains(rec.Body.String(), "transcription endpoint timed out") {
			t.Fatalf("status %d body %q", rec.Code, rec.Body)
		}
	})
}

func TestGeminiTranscribeEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"completed","steps":[]}`)
	}))
	defer srv.Close()
	s := newGeminiTranscribeServer(t, srv.URL, time.Second)
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"text":""}` {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
}

func TestGeminiLoadKey(t *testing.T) {
	file := func(content string) string {
		p := filepath.Join(t.TempDir(), "key")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	got, err := LoadGeminiKey(file("  from-file\n"), "from-env")
	if err != nil || got != "from-file" {
		t.Errorf("file should win: got %q, %v", got, err)
	}
	got, err = LoadGeminiKey("", " from-env \n")
	if err != nil || got != "from-env" {
		t.Errorf("env: got %q, %v", got, err)
	}

	for name, tc := range map[string]struct{ path, env, want string }{
		"unreadable": {filepath.Join(t.TempDir(), "missing"), "secret-env", "gemini key file unreadable"},
		"empty":      {file(" \n"), "secret-env", "gemini key file empty"},
		"oversize":   {file(strings.Repeat("k", 5<<10)), "", "gemini key file larger than 4 KiB"},
		"file space": {file("sec ret"), "", "gemini key contains whitespace or control characters"},
		"env space":  {"", "sec ret", "gemini key contains whitespace or control characters"},
	} {
		got, err := LoadGeminiKey(tc.path, tc.env)
		if err == nil {
			t.Errorf("%s: accepted %q", name, got)
			continue
		}
		if err.Error() != tc.want {
			t.Errorf("%s: error %q, want %q", name, err, tc.want)
		}
		for _, leak := range []string{"secret", "sec ret", "kkkk"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: error leaks the key: %v", name, err)
			}
		}
	}
}

func TestVoiceBackends(t *testing.T) {
	const (
		openai = "https://stt.example/v1/audio/transcriptions"
		gemini = "https://gemini.example/v1beta/interactions"
	)
	tests := []struct {
		name         string
		cfg          Config
		wantBackend  string // "", "openai" or "gemini"
		wantNarrator bool
		wantErr      bool
	}{
		{"openai url with key", Config{TranscribeURL: openai, GeminiKey: geminiTestKey, GeminiURL: gemini, GeminiTranscribeModel: "m"}, "openai", true, false},
		{"key only", Config{GeminiKey: geminiTestKey, GeminiURL: gemini, GeminiTranscribeModel: "m"}, "gemini", true, false},
		{"key, empty transcribe model", Config{GeminiKey: geminiTestKey, GeminiURL: gemini}, "", true, false},
		{"nothing set", Config{}, "", false, false},
		{"bad gemini url", Config{GeminiKey: geminiTestKey, GeminiURL: "http://example.com/x"}, "", false, true},
		{"bad transcribe url", Config{TranscribeURL: "http://example.com/x", GeminiKey: geminiTestKey, GeminiURL: gemini}, "", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.cfg.StatusDir = t.TempDir()
			backend, narrator, err := voiceBackends(tc.cfg)
			if narrator != nil {
				t.Cleanup(narrator.Close)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("error %v, want error %v", err, tc.wantErr)
			}
			if tc.wantErr && (backend != nil || narrator != nil) {
				t.Errorf("error with results: %v, %v", backend, narrator)
			}
			if (narrator != nil) != tc.wantNarrator {
				t.Errorf("narrator %v, want %v", narrator != nil, tc.wantNarrator)
			}
			var got string
			switch backend.(type) {
			case nil:
			case *transcriber:
				got = "openai"
			case *geminiTranscriber:
				got = "gemini"
			default:
				got = "unknown"
			}
			if got != tc.wantBackend {
				t.Errorf("backend %q, want %q", got, tc.wantBackend)
			}
		})
	}
}

func TestVoiceBackendsBadPronunciationsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pronunciations")
	if err := os.WriteFile(path, []byte("\nnot a pair\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{geminiTestKey, ""} {
		backend, narrator, err := voiceBackends(Config{
			PronunciationsFile: path,
			GeminiKey:          key,
			GeminiURL:          "https://gemini.example/v1beta/interactions",
			StatusDir:          t.TempDir(),
		})
		if narrator != nil {
			t.Cleanup(narrator.Close)
		}
		if err == nil {
			t.Fatal("expected an error")
		}
		if !strings.Contains(err.Error(), ":2:") {
			t.Fatalf("error %q, want line :2:", err)
		}
		if backend != nil || narrator != nil {
			t.Fatalf("error returned results: %v, %v", backend, narrator)
		}
	}
}

func TestVoiceBackendsEmptyStatusDirKeepsNoFiles(t *testing.T) {
	wd := t.TempDir()
	t.Chdir(wd)
	_, narrator, err := voiceBackends(Config{GeminiKey: geminiTestKey, GeminiURL: "https://gemini.example/v1beta/interactions"})
	if err != nil || narrator == nil {
		t.Fatalf("narrator %v, err %v", narrator, err)
	}
	t.Cleanup(narrator.Close)
	entries, err := os.ReadDir(wd)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("working directory holds %d entries after voiceBackends with no status dir", len(entries))
	}
}

// thinkingUpstream answers 200 with text unless reject says to answer 400 for
// the request body; it records every body.
type thinkingUpstream struct {
	mu     sync.Mutex
	bodies []string
	reject func(body string) bool
	// delay is slept before every answer; status, when set, replaces 400.
	delay  time.Duration
	status int
}

func (u *thinkingUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.bodies = append(u.bodies, string(raw))
	u.mu.Unlock()
	time.Sleep(u.delay)
	w.Header().Set("Content-Type", "application/json")
	if u.reject(string(raw)) {
		status := http.StatusBadRequest
		if u.status != 0 {
			status = u.status
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid argument"}}`))
		return
	}
	_, _ = w.Write([]byte(`{"steps":[{"type":"model_output","content":[{"type":"text","text":"hello"}]}]}`))
}

func (u *thinkingUpstream) hasThinking(i int) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return strings.Contains(u.bodies[i], `"thinking_level":"low"`)
}

func (u *thinkingUpstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.bodies)
}

func newThinkingBackend(t *testing.T, url, thinking string) transcribeBackend {
	t.Helper()
	backend, narrator, err := voiceBackends(Config{
		GeminiKey: geminiTestKey, GeminiURL: url,
		GeminiTranscribeModel: "m", GeminiTranscribeThinking: thinking,
	})
	if err != nil {
		t.Fatal(err)
	}
	if backend == nil {
		t.Fatal("voiceBackends returned no transcribe backend")
	}
	if narrator == nil {
		t.Fatal("voiceBackends returned no narrator")
	}
	t.Cleanup(narrator.Close)
	return backend
}

func transcribeOnce(t *testing.T, b transcribeBackend, tm *transcribeTiming) (string, int) {
	t.Helper()
	text, status, _ := b.transcribe(t.Context(), []byte("clip"), "audio/webm", "", tm)
	return text, status
}

func TestGeminiTranscribeThinkingLevel(t *testing.T) {
	for _, level := range []string{"low", ""} {
		up := &thinkingUpstream{reject: func(string) bool { return false }}
		srv := httptest.NewServer(up)
		defer srv.Close()
		b := newThinkingBackend(t, srv.URL, level)
		if text, status := transcribeOnce(t, b, nil); status != http.StatusOK || text != "hello" {
			t.Fatalf("level %q: status %d text %q", level, status, text)
		}
		if got := up.hasThinking(0); got != (level != "") {
			t.Errorf("level %q: body carries thinking_level = %v", level, got)
		}
		if level == "" && strings.Contains(up.bodies[0], "generation_config") {
			t.Errorf("empty level sent generation_config: %s", up.bodies[0])
		}
	}
}

func TestGeminiTranscribeThinkingRejectedFallsBack(t *testing.T) {
	const delay = 20 * time.Millisecond
	up := &thinkingUpstream{reject: func(b string) bool { return strings.Contains(b, "thinking_level") }, delay: delay}
	srv := httptest.NewServer(up)
	defer srv.Close()
	b := newThinkingBackend(t, srv.URL, "low")
	logs := captureSlog(t)

	var tm transcribeTiming
	if text, status := transcribeOnce(t, b, &tm); status != http.StatusOK || text != "hello" {
		t.Fatalf("first: status %d text %q", status, text)
	}
	if !tm.Retried || tm.Upstream < 2*delay || tm.Encode <= 0 {
		t.Errorf("retried timing %+v, want Retried and Upstream >= %v", tm, 2*delay)
	}
	if up.count() != 2 || !up.hasThinking(0) || up.hasThinking(1) {
		t.Fatalf("first dictation sent %d requests (thinking %v, %v)", up.count(), up.hasThinking(0), up.hasThinking(1))
	}
	var tm2 transcribeTiming
	if text, status := transcribeOnce(t, b, &tm2); status != http.StatusOK || text != "hello" {
		t.Fatalf("second: status %d text %q", status, text)
	}
	if up.count() != 3 || up.hasThinking(2) {
		t.Fatalf("second dictation: %d requests in total, thinking %v", up.count(), up.hasThinking(2))
	}
	if tm2.Retried || tm2.Upstream < delay {
		t.Errorf("unretried timing %+v", tm2)
	}
	if got := strings.Count(logs.String(), "gemini rejected thinking_level"); got != 1 {
		t.Errorf("warning logged %d times, want 1: %s", got, logs.String())
	}
	if strings.Contains(logs.String(), "invalid argument") {
		t.Errorf("warning leaked the upstream message: %s", logs.String())
	}
}

// captureSlog routes slog's default logger into a buffer for the test.
func captureSlog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestGeminiTranscribeThinkingServerErrorNoRetry(t *testing.T) {
	up := &thinkingUpstream{reject: func(string) bool { return true }, status: http.StatusInternalServerError}
	srv := httptest.NewServer(up)
	defer srv.Close()
	b := newThinkingBackend(t, srv.URL, "low")

	var tm transcribeTiming
	if _, status := transcribeOnce(t, b, &tm); status != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", status)
	}
	if up.count() != 1 || tm.Retried {
		t.Fatalf("%d upstream requests, retried %v; want 1, false", up.count(), tm.Retried)
	}
	transcribeOnce(t, b, nil)
	if !up.hasThinking(1) {
		t.Errorf("next request dropped thinking_level after a 500")
	}
}

func TestCheckTranscribeThinking(t *testing.T) {
	for _, ok := range []string{"", "minimal", "low", "medium", "high"} {
		if err := CheckTranscribeThinking(ok); err != nil {
			t.Errorf("CheckTranscribeThinking(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"LOW", "none", " low", "extreme"} {
		if err := CheckTranscribeThinking(bad); err == nil {
			t.Errorf("CheckTranscribeThinking(%q) = nil; want an error", bad)
		}
	}
}

func TestGeminiTranscribeThinkingNotLatchedByJunkClip(t *testing.T) {
	up := &thinkingUpstream{reject: func(string) bool { return true }}
	srv := httptest.NewServer(up)
	defer srv.Close()
	b := newThinkingBackend(t, srv.URL, "low")

	if _, status := transcribeOnce(t, b, nil); status != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", status)
	}
	if up.count() != 2 {
		t.Fatalf("%d upstream requests, want 2", up.count())
	}
	transcribeOnce(t, b, nil)
	if !up.hasThinking(2) {
		t.Errorf("next request dropped thinking_level after a failed retry")
	}
}
