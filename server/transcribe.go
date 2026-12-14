package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// maxTranscribeClip is OpenAI's own upload limit for the endpoint shape
	// houston forwards to.
	maxTranscribeClip = 25 << 20
	transcribeTimeout = 60 * time.Second
	// maxTranscribeResponse bounds what houston reads back from the endpoint,
	// success or error.
	maxTranscribeResponse = 1 << 20
	maxUpstreamMessage    = 200
	maxTranscribeKey      = 4 << 10
)

// transcriber forwards a clip to the one endpoint the operator configured.
// Callers of the route never choose the URL, model or prompt.
type transcriber struct {
	url     string
	model   string
	key     string
	timeout time.Duration
	client  *http.Client
}

func newTranscriber(rawURL, model, key string) *transcriber {
	return &transcriber{
		url:     rawURL,
		model:   model,
		key:     key,
		timeout: transcribeTimeout,
		// A redirect would carry the key to a host the operator never named.
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

// transcribeTiming carries one request's stage durations from the backend to
// the log. A nil pointer is allowed: a backend fills what it can.
type transcribeTiming struct {
	Encode, Upstream time.Duration
	// Retried is set when the backend sent the clip a second time.
	Retried bool
}

// transcribeBackend turns a clip into text for handleTranscribe.
type transcribeBackend interface {
	maxClip() int64
	// vocabTitles reports whether the backend may be sent free-text task
	// titles in the vocabulary prompt.
	vocabTitles() bool
	transcribe(ctx context.Context, clip []byte, mediaType, prompt string, tm *transcribeTiming) (text string, status int, msg string)
}

// The backend labels the timing log carries. They are constants: nothing from
// the request names a backend.
const (
	backendOpenAI = "openai"
	backendGemini = "gemini"
)

// backendName labels the configured backend for the timing log.
func backendName(t transcribeBackend) string {
	if _, ok := t.(*geminiTranscriber); ok {
		return backendGemini
	}
	return backendOpenAI
}

func (*transcriber) maxClip() int64 { return maxTranscribeClip }

// vocabTitles is true: Whisper-style endpoints take the prompt as a spelling
// hint and do not follow instructions in it.
func (*transcriber) vocabTitles() bool { return true }

func (t *transcriber) transcribe(ctx context.Context, clip []byte, mediaType, prompt string, tm *transcribeTiming) (string, int, string) {
	return t.forward(ctx, clip, "clip"+audioExt(mediaType), prompt, tm)
}

// validateTranscribeURL accepts https anywhere and plain http only to a
// loopback host, so a clip and the key never cross the network in clear.
func validateTranscribeURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("transcribe URL: not an absolute URL")
	}
	if u.User != nil {
		return errors.New("transcribe URL: credentials in the URL are not allowed, use -transcribe-key-file")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || ip != nil && ip.IsLoopback() {
			return nil
		}
		return errors.New("transcribe URL: http is allowed only to a loopback host, use https")
	}
	return errors.New("transcribe URL: scheme must be http or https")
}

// LoadTranscribeKey resolves the endpoint's bearer key: the file when one is
// named (and it must be readable), else the environment value. "" means no
// key. Errors never carry the value.
func LoadTranscribeKey(path, env string) (string, error) {
	return loadKey("transcribe", path, env)
}

// LoadGeminiKey resolves the Gemini API key the same way.
func LoadGeminiKey(path, env string) (string, error) {
	return loadKey("gemini", path, env)
}

func loadKey(label, path, env string) (string, error) {
	if path == "" {
		return checkKey(label, strings.TrimSpace(env))
	}
	f, err := os.Open(path) //nolint:gosec // G304: the operator names the key file
	if err != nil {
		return "", errors.New(label + " key file unreadable")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTranscribeKey+1))
	if err != nil {
		return "", errors.New(label + " key file unreadable")
	}
	if len(b) > maxTranscribeKey {
		return "", errors.New(label + " key file larger than 4 KiB")
	}
	key := strings.TrimSpace(string(b))
	if key == "" {
		return "", errors.New(label + " key file empty")
	}
	return checkKey(label, key)
}

// checkKey rejects a key that cannot be a header value, so a stray newline
// fails at startup instead of on every request.
func checkKey(label, key string) (string, error) {
	if strings.IndexFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", errors.New(label + " key contains whitespace or control characters")
	}
	return key, nil
}

// audioExt names the upload after its content type; the endpoint sniffs the
// format from the filename, so an unknown audio type gets a neutral one.
func audioExt(mediaType string) string {
	switch mediaType {
	case "audio/webm":
		return ".webm"
	case "audio/mp4":
		return ".m4a"
	case "audio/ogg":
		return ".ogg"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	}
	return ".audio"
}

// handleTranscribeInfo reports whether dictation through the endpoint is on.
//
//	GET /api/transcribe → {"enabled": bool}
func (s *Server) handleTranscribeInfo(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"enabled": s.transcribe != nil})
}

// handleTranscribe turns a recorded clip into text.
//
//	POST /api/transcribe  body: raw audio, Content-Type: audio/* → {"text": "..."}
//
// Houston adds the model and a vocabulary prompt built from its own run
// registry. Nothing about the clip, prompt, transcript or key is logged.
func (s *Server) handleTranscribe(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	tlog := &transcribeLog{}
	defer tlog.emit(start)

	t := s.transcribe
	if t == nil {
		tlog.status = http.StatusNotFound
		http.NotFound(w, r)
		return
	}
	tlog.backend = backendName(t)
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mediaType, "audio/") {
		tlog.status = http.StatusUnsupportedMediaType
		http.Error(w, "content type must be audio/*", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, t.maxClip())
	recvStart := time.Now()
	clip, err := io.ReadAll(r.Body)
	tlog.recv = time.Since(recvStart)
	tlog.bytes = len(clip)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			tlog.status = http.StatusRequestEntityTooLarge
			http.Error(w, "clip too large", http.StatusRequestEntityTooLarge)
			return
		}
		tlog.status = http.StatusBadRequest
		http.Error(w, "could not read clip", http.StatusBadRequest)
		return
	}
	if len(clip) == 0 {
		tlog.status = http.StatusBadRequest
		http.Error(w, "empty clip", http.StatusBadRequest)
		return
	}

	var prompt string
	if s.runs != nil {
		promptStart := time.Now()
		prompt = buildVocabulary(s.runs.Snapshot(), s.superName, t.vocabTitles())
		tlog.prompt = time.Since(promptStart)
	}
	var tm transcribeTiming
	text, status, msg := t.transcribe(r.Context(), clip, mediaType, prompt, &tm)
	tlog.encode, tlog.upstream, tlog.retried = tm.Encode, tm.Upstream, tm.Retried
	tlog.status = status
	if status != http.StatusOK {
		slog.Warn("transcription failed", "status", status) //nolint:gosec // G706: status is an int the backend chose, not request text
		http.Error(w, msg, status)
		return
	}
	tlog.runes = utf8.RuneCountInString(text)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": text})
}

// transcribeLog accumulates one request's stage durations and outcome for a
// single slog.Info call. It holds no clip, prompt, transcript or key, and the
// backend is a constant label rather than anything the request chose.
type transcribeLog struct {
	backend              string
	bytes, status, runes int
	recv, prompt         time.Duration
	encode, upstream     time.Duration
	retried              bool
}

func (l *transcribeLog) emit(start time.Time) {
	slog.Info("transcribe",
		"backend", l.backend, "bytes", l.bytes, "recv", l.recv, "prompt", l.prompt,
		"encode", l.encode, "upstream", l.upstream, "total", time.Since(start),
		"status", l.status, "runes", l.runes, "retried", l.retried,
	)
}

// forward posts the clip as the multipart form OpenAI-shaped endpoints take.
// On failure it returns the status and message houston answers with.
func (t *transcriber) forward(ctx context.Context, clip []byte, filename, prompt string, tm *transcribeTiming) (text string, status int, msg string) {
	encodeStart := time.Now()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", t.model)
	_ = mw.WriteField("prompt", prompt)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return "", http.StatusBadGateway, "could not build the transcription request"
	}
	_, _ = part.Write(clip)
	_ = mw.Close()
	if tm != nil {
		tm.Encode = time.Since(encodeStart)
	}

	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, &body) //nolint:gosec // G704: the operator names the endpoint
	if err != nil {
		return "", http.StatusBadGateway, "transcription endpoint unreachable"
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if t.key != "" {
		req.Header.Set("Authorization", "Bearer "+t.key)
	}

	upstreamStart := time.Now()
	resp, err := t.client.Do(req) //nolint:gosec // G704: the operator names the endpoint
	if tm != nil {
		tm.Upstream = time.Since(upstreamStart)
	}
	if err != nil {
		return failed(ctx)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTranscribeResponse))
	if err != nil {
		return failed(ctx)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := fmt.Sprintf("transcription endpoint returned HTTP %d", resp.StatusCode)
		if detail := upstreamMessage(raw, t.key); detail != "" {
			msg += ": " + detail
		}
		return "", http.StatusBadGateway, msg
	}
	var out struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", http.StatusBadGateway, "transcription endpoint returned an unreadable response"
	}
	if out.Text == nil {
		return "", http.StatusBadGateway, "transcription endpoint returned no text field"
	}
	return *out.Text, http.StatusOK, ""
}

func failed(ctx context.Context) (string, int, string) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", http.StatusGatewayTimeout, "transcription endpoint timed out"
	}
	return "", http.StatusBadGateway, "transcription endpoint unreachable"
}

// upstreamMessage extracts OpenAI's {"error":{"message"}} text, capped. Some
// endpoints echo the bearer key back, so it is redacted before the cap can cut
// it into an unrecognisable prefix.
func upstreamMessage(raw []byte, key string) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	detail := strings.Join(strings.Fields(e.Error.Message), " ")
	if key != "" {
		detail = strings.ReplaceAll(detail, key, "[redacted]")
	}
	msg := []rune(detail)
	if len(msg) > maxUpstreamMessage {
		msg = msg[:maxUpstreamMessage]
	}
	return string(msg)
}
