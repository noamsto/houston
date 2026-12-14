package speech

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "test-key-123-abcdefghij"

type recorded struct {
	method  string
	path    string
	headers http.Header
	body    map[string]any
}

// fakeUpstream answers every request with status and body and records the
// last request it saw.
type fakeUpstream struct {
	srv *httptest.Server
	mu  sync.Mutex
	req *recorded
	n   int
}

func newFakeUpstream(t *testing.T, status int, body string) *fakeUpstream {
	t.Helper()
	f := &fakeUpstream{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		f.mu.Lock()
		f.req = &recorded{method: r.Method, path: r.URL.Path, headers: r.Header.Clone(), body: decoded}
		f.n++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeUpstream) last(t *testing.T) *recorded {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.req == nil {
		t.Fatal("upstream received no request")
	}
	return f.req
}

func (f *fakeUpstream) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func (f *fakeUpstream) url() string { return f.srv.URL + "/v1beta/interactions" }

func riffClip() []byte {
	return append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 32)...)
}

func audioResponse(blocks ...string) string {
	return `{"steps":[{"type":"thought"},{"type":"model_output","content":[{"type":"text","text":"x"},` +
		strings.Join(blocks, ",") + `]}]}`
}

func audioBlock(mimeType string, data []byte) string {
	return `{"type":"audio","mime_type":"` + mimeType + `","data":"` + base64.StdEncoding.EncodeToString(data) + `"}`
}

func asJSONMap(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad expected JSON: %v", err)
	}
	return m
}

func upstreamErr(t *testing.T, err error) *UpstreamError {
	t.Helper()
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %v (%T), want *UpstreamError", err, err)
	}
	if ue.Error() != ue.Message {
		t.Fatalf("Error() = %q, Message = %q", ue.Error(), ue.Message)
	}
	return ue
}

func TestSpeakRequestShape(t *testing.T) {
	up := newFakeUpstream(t, http.StatusOK, audioResponse(audioBlock("audio/wav", riffClip())))
	g := NewGemini(up.url(), testKey, DefaultTimeout)
	if _, err := g.Speak(context.Background(), "tts-model", "Sulafat", "Hello there."); err != nil {
		t.Fatal(err)
	}
	req := up.last(t)
	if req.method != http.MethodPost {
		t.Errorf("method = %s", req.method)
	}
	if req.path != "/v1beta/interactions" {
		t.Errorf("path = %s", req.path)
	}
	if got := req.headers.Get("x-goog-api-key"); got != testKey {
		t.Errorf("x-goog-api-key header not the key")
	}
	if req.headers.Get("Authorization") != "" {
		t.Errorf("Authorization header sent")
	}
	if ct := req.headers.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	want := asJSONMap(t, `{"model":"tts-model","input":[{"type":"user_input","content":[{"type":"text","text":"Hello there.","annotations":[{"type":"speech_metadata","style":"`+Style+`"}]}]}],"response_format":{"type":"audio","mime_type":"audio/wav"},"generation_config":{"speech_config":[{"voice":"Sulafat"}]},"store":false}`)
	if !reflect.DeepEqual(req.body, want) {
		t.Errorf("body = %v\nwant  %v", req.body, want)
	}
}

func TestSpeakReadsAudio(t *testing.T) {
	clip := riffClip()
	t.Run("audio block", func(t *testing.T) {
		up := newFakeUpstream(t, http.StatusOK, audioResponse(audioBlock("audio/wav", clip)))
		got, err := NewGemini(up.url(), testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, clip) {
			t.Fatalf("got %d bytes, want the RIFF clip", len(got))
		}
	})
}

func TestSpeakWrapsL16(t *testing.T) {
	pcm := make([]byte, 480)
	up := newFakeUpstream(t, http.StatusOK, audioResponse(audioBlock("audio/l16", pcm)))
	got, err := NewGemini(up.url(), testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte("RIFF")) || len(got) != 44+len(pcm) {
		t.Fatalf("got %d bytes without a WAV header", len(got))
	}
}

func TestSpeakJoinsPCMParts(t *testing.T) {
	a, b := bytes.Repeat([]byte{1}, 480), bytes.Repeat([]byte{2}, 240)
	up := newFakeUpstream(t, http.StatusOK, audioResponse(audioBlock("audio/l16;rate=24000", a), audioBlock("audio/l16;rate=24000", b)))
	got, err := NewGemini(up.url(), testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte("RIFF")) || len(got) != 44+len(a)+len(b) {
		t.Fatalf("got %d bytes, want one WAV of %d", len(got), 44+len(a)+len(b))
	}
	if !bytes.Equal(got[44:], append(append([]byte{}, a...), b...)) {
		t.Fatal("parts not joined in order")
	}
	if n := binary.LittleEndian.Uint32(got[40:]); int(n) != len(a)+len(b) {
		t.Fatalf("data length = %d, want %d", n, len(a)+len(b))
	}
}

func TestSpeakRefusesSeveralParts(t *testing.T) {
	for name, body := range map[string]string{
		"two WAV files":   audioResponse(audioBlock("audio/wav", riffClip()), audioBlock("audio/wav", riffClip())),
		"mixed types":     audioResponse(audioBlock("audio/l16", make([]byte, 4)), audioBlock("audio/wav", riffClip())),
		"different rates": audioResponse(audioBlock("audio/l16;rate=24000", make([]byte, 4)), audioBlock("audio/l16;rate=16000", make([]byte, 4))),
	} {
		t.Run(name, func(t *testing.T) {
			up := newFakeUpstream(t, http.StatusOK, body)
			wav, err := NewGemini(up.url(), testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
			if wav != nil {
				t.Fatalf("got %d bytes, want none", len(wav))
			}
			if ue := upstreamErr(t, err); ue.Message != "speech endpoint returned audio in several parts" {
				t.Fatalf("err = %+v", ue)
			}
		})
	}
}

func TestIncompleteInteraction(t *testing.T) {
	for _, status := range []string{"failed", "incomplete", "cancelled", "requires_action"} {
		body := `{"status":"` + status + `","steps":[{"type":"model_output","content":[{"type":"text","text":"partial"},` +
			audioBlock("audio/wav", riffClip()) + `]}]}`
		up := newFakeUpstream(t, http.StatusOK, body)
		g := NewGemini(up.url(), testKey, DefaultTimeout)
		wav, err := g.Speak(context.Background(), "m", "v", "t")
		if wav != nil || upstreamErr(t, err).Message != "speech endpoint did not complete the request" {
			t.Errorf("%s Speak: got %d bytes, err %v", status, len(wav), err)
		}
		text, err := g.Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", "")
		if text != "" || upstreamErr(t, err).Message != "speech endpoint did not complete the request" {
			t.Errorf("%s Transcribe: got %q, err %v", status, text, err)
		}
	}
}

func TestCompletedInteraction(t *testing.T) {
	up := newFakeUpstream(t, http.StatusOK, `{"status":"completed","steps":[{"type":"model_output","content":[]}]}`)
	got, err := NewGemini(up.url(), testKey, DefaultTimeout).Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", "")
	if err != nil || got != "" {
		t.Fatalf("got (%q, %v), want (\"\", nil)", got, err)
	}
	up = newFakeUpstream(t, http.StatusOK, `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"x"}]}]}`)
	_, err = NewGemini(up.url(), testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
	if ue := upstreamErr(t, err); ue.Message != "speech endpoint returned no audio" {
		t.Fatalf("err = %+v", ue)
	}
}

func TestSpeakNoAudio(t *testing.T) {
	up := newFakeUpstream(t, http.StatusOK, `{"steps":[{"type":"model_output","content":[{"type":"text","text":"x"}]}]}`)
	wav, err := NewGemini(up.url(), testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
	if wav != nil {
		t.Fatalf("got %d bytes, want none", len(wav))
	}
	ue := upstreamErr(t, err)
	if ue.Message != "speech endpoint returned no audio" || ue.Timeout {
		t.Fatalf("err = %+v", ue)
	}
}

func TestSpeakBadResponses(t *testing.T) {
	for name, body := range map[string]string{
		"empty":         ``,
		"malformed":     `{"steps":[`,
		"bad base64":    audioResponse(`{"type":"audio","mime_type":"audio/wav","data":"!!!"}`),
		"not a wav":     audioResponse(audioBlock("audio/wav", []byte("nope"))),
		"unknown audio": audioResponse(audioBlock("audio/mpeg", []byte("ID3"))),
	} {
		t.Run(name, func(t *testing.T) {
			up := newFakeUpstream(t, http.StatusOK, body)
			wav, err := NewGemini(up.url(), testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
			if wav != nil {
				t.Fatalf("got %d bytes, want none", len(wav))
			}
			if ue := upstreamErr(t, err); ue.Timeout {
				t.Fatalf("err = %+v", ue)
			}
		})
	}
}

func TestSpeakOversizedResponse(t *testing.T) {
	big := audioResponse(audioBlock("audio/wav", append(riffClip(), make([]byte, 13<<20)...)))
	up := newFakeUpstream(t, http.StatusOK, big)
	wav, err := NewGemini(up.url(), testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
	if wav != nil {
		t.Fatalf("got %d bytes, want none", len(wav))
	}
	if ue := upstreamErr(t, err); ue.Message != "speech endpoint response too large" {
		t.Fatalf("err = %+v", ue)
	}
}

func TestUpstreamErrorRedactsKey(t *testing.T) {
	// The key starts at rune 188 and ends past rune 200: capping before
	// redacting would leave a long prefix of it in the message.
	filler := strings.Repeat("é", 180)
	msg := "API key " + filler + testKey + " is invalid " + strings.Repeat("z", 100)
	body, _ := json.Marshal(map[string]any{"error": map[string]any{"message": msg}})
	up := newFakeUpstream(t, http.StatusBadRequest, string(body))
	g := NewGemini(up.url(), testKey, DefaultTimeout)

	_, err := g.Speak(context.Background(), "m", "v", "t")
	text := upstreamErr(t, err).Message
	if !strings.Contains(text, "HTTP 400") {
		t.Errorf("message lacks HTTP 400: %q", text)
	}
	if !strings.Contains(text, "[redacted]") {
		t.Errorf("message lacks [redacted]: %q", text)
	}
	for n := 6; n <= len(testKey); n++ {
		if strings.Contains(text, testKey[:n]) {
			t.Fatalf("message holds a %d-byte prefix of the key", n)
		}
	}

	t.Run("non-JSON body", func(t *testing.T) {
		up := newFakeUpstream(t, http.StatusBadRequest, "<html>bad "+testKey+"</html>")
		_, err := NewGemini(up.url(), testKey, DefaultTimeout).Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", "")
		if got := upstreamErr(t, err).Message; got != "speech endpoint returned HTTP 400" {
			t.Fatalf("message = %q", got)
		}
	})
}

func TestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	g := NewGemini(srv.URL, testKey, 50*time.Millisecond)
	_, err := g.Speak(context.Background(), "m", "v", "t")
	ue := upstreamErr(t, err)
	if !ue.Timeout || ue.Message != "speech endpoint timed out" {
		t.Fatalf("err = %+v", ue)
	}

	t.Run("cancelled is not a timeout", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := NewGemini(srv.URL, testKey, DefaultTimeout).Transcribe(ctx, "m", "audio/webm", []byte("clip"), "s", "p", "")
		ue := upstreamErr(t, err)
		if ue.Timeout || ue.Message != "speech endpoint unreachable" {
			t.Fatalf("err = %+v", ue)
		}
	})
}

func TestNoRedirect(t *testing.T) {
	second := newFakeUpstream(t, http.StatusOK, audioResponse(audioBlock("audio/wav", riffClip())))
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.url(), http.StatusFound)
	}))
	t.Cleanup(first.Close)

	_, err := NewGemini(first.URL, testKey, DefaultTimeout).Speak(context.Background(), "m", "v", "t")
	if got := upstreamErr(t, err).Message; !strings.Contains(got, "HTTP 302") {
		t.Fatalf("message = %q", got)
	}
	if second.count() != 0 {
		t.Fatal("redirect target received a request")
	}
}

func TestTranscribeRequestShape(t *testing.T) {
	clip := []byte("\x1aE\xdf\xa3webm-clip")
	up := newFakeUpstream(t, http.StatusOK, `{"steps":[{"type":"thought","content":[{"type":"text","text":"ignored"}]},`+
		`{"type":"model_output","content":[{"type":"text","text":"  hello "},{"type":"text","text":"world  "}]}]}`)
	got, err := NewGemini(up.url(), testKey, DefaultTimeout).Transcribe(context.Background(), "hydrogen", "audio/webm", clip, "only the transcript", "Generate a transcript of the speech.", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello world" {
		t.Errorf("text = %q", got)
	}
	req := up.last(t)
	if req.method != http.MethodPost {
		t.Errorf("method = %s", req.method)
	}
	if req.headers.Get("x-goog-api-key") != testKey {
		t.Errorf("x-goog-api-key header not the key")
	}
	if req.headers.Get("Authorization") != "" {
		t.Errorf("Authorization header sent")
	}
	want := asJSONMap(t, `{"model":"hydrogen","system_instruction":"only the transcript","input":[{"type":"text","text":"Generate a transcript of the speech."},{"type":"audio","data":"`+base64.StdEncoding.EncodeToString(clip)+`","mime_type":"audio/webm"}],"store":false}`)
	if !reflect.DeepEqual(req.body, want) {
		t.Errorf("body = %v\nwant  %v", req.body, want)
	}
}

func TestTranscribeThinkingLevel(t *testing.T) {
	const ok = `{"steps":[{"type":"model_output","content":[{"type":"text","text":"hi"}]}]}`
	t.Run("carried", func(t *testing.T) {
		up := newFakeUpstream(t, http.StatusOK, ok)
		if _, err := NewGemini(up.url(), testKey, DefaultTimeout).Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", "low"); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"thinking_level": "low"}
		if got := up.last(t).body["generation_config"]; !reflect.DeepEqual(got, want) {
			t.Errorf("generation_config = %v, want %v", got, want)
		}
	})
	t.Run("omitted", func(t *testing.T) {
		up := newFakeUpstream(t, http.StatusOK, ok)
		if _, err := NewGemini(up.url(), testKey, DefaultTimeout).Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", ""); err != nil {
			t.Fatal(err)
		}
		if _, has := up.last(t).body["generation_config"]; has {
			t.Errorf("generation_config sent: %v", up.last(t).body)
		}
	})
}

func TestUpstreamErrorStatus(t *testing.T) {
	up := newFakeUpstream(t, http.StatusBadRequest, `{"error":{"message":"bad field"}}`)
	_, err := NewGemini(up.url(), testKey, DefaultTimeout).Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", "low")
	if ue := upstreamErr(t, err); ue.Status != http.StatusBadRequest {
		t.Fatalf("Status = %d", ue.Status)
	}
}

func TestTranscribeNoText(t *testing.T) {
	up := newFakeUpstream(t, http.StatusOK, `{"steps":[{"type":"model_output","content":[]}]}`)
	got, err := NewGemini(up.url(), testKey, DefaultTimeout).Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("text = %q", got)
	}
}

func TestTranscribeMalformed(t *testing.T) {
	up := newFakeUpstream(t, http.StatusOK, `not json`)
	_, err := NewGemini(up.url(), testKey, DefaultTimeout).Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", "")
	if ue := upstreamErr(t, err); ue.Message != "speech endpoint returned an unreadable response" {
		t.Fatalf("err = %+v", ue)
	}
}

func TestValidateURL(t *testing.T) {
	for _, ok := range []string{
		DefaultURL,
		"http://127.0.0.1:1/x",
		"http://localhost/x",
		"http://[::1]:8080/x",
	} {
		if err := ValidateURL(ok); err != nil {
			t.Errorf("ValidateURL(%q) = %v, want ok", ok, err)
		}
	}
	for _, bad := range []string{
		"http://example.com",
		"https://u:p@host/",
		"/v1beta/interactions",
		"ftp://host/x",
		"",
	} {
		if err := ValidateURL(bad); err == nil {
			t.Errorf("ValidateURL(%q) = nil, want an error", bad)
		}
	}
}

func TestKeyNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	body, _ := json.Marshal(map[string]any{"error": map[string]any{"message": "bad key " + testKey}})
	up := newFakeUpstream(t, http.StatusUnauthorized, string(body))
	g := NewGemini(up.url(), testKey, DefaultTimeout)
	if _, err := g.Speak(context.Background(), "m", "v", "t"); err == nil {
		t.Fatal("Speak: want an error")
	}
	if _, err := g.Transcribe(context.Background(), "m", "audio/webm", []byte("clip"), "s", "p", ""); err == nil {
		t.Fatal("Transcribe: want an error")
	}
	if strings.Contains(buf.String(), testKey) {
		t.Fatal("the key reached the log")
	}
}
