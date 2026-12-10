package speech

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultURL is Gemini's Interactions API endpoint.
const DefaultURL = "https://generativelanguage.googleapis.com/v1beta/interactions"

// Style is the speaking style sent with every synthesis. It is fixed so a
// clip depends only on the model, voice and text.
const Style = "clear, natural and conversational"

// DefaultTimeout bounds one upstream call.
const DefaultTimeout = 60 * time.Second

const (
	maxSpeakResponse      = 16 << 20
	maxTranscribeResponse = 1 << 20
	maxUpstreamMessage    = 200
)

// UpstreamError is a failed Gemini call. Message is safe to show: it never
// holds the key.
type UpstreamError struct {
	Timeout bool
	Message string
}

func (e *UpstreamError) Error() string { return e.Message }

// Gemini calls the one endpoint the operator configured with the operator's
// key. It logs nothing.
type Gemini struct {
	url     string
	key     string
	timeout time.Duration
	client  *http.Client
}

// NewGemini returns a client for rawURL (checked with ValidateURL by the
// caller). timeout bounds each call.
func NewGemini(rawURL, key string, timeout time.Duration) *Gemini {
	return &Gemini{
		url:     rawURL,
		key:     key,
		timeout: timeout,
		// A redirect would carry the key to a host the operator never named.
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

// ValidateURL accepts https anywhere and plain http only to a loopback host,
// so audio, text and the key never cross the network in clear.
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("gemini URL: not an absolute URL")
	}
	if u.User != nil {
		return errors.New("gemini URL: credentials in the URL are not allowed")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || ip != nil && ip.IsLoopback() {
			return nil
		}
		return errors.New("gemini URL: http is allowed only to a loopback host, use https")
	}
	return errors.New("gemini URL: scheme must be http or https")
}

type textPart struct {
	Type        string       `json:"type"`
	Text        string       `json:"text"`
	Annotations []annotation `json:"annotations,omitempty"`
}

type annotation struct {
	Type  string `json:"type"`
	Style string `json:"style"`
}

type speakRequest struct {
	Model  string `json:"model"`
	Input  []turn `json:"input"`
	Format struct {
		Type     string `json:"type"`
		MimeType string `json:"mime_type"`
	} `json:"response_format"`
	Generation struct {
		Speech []voice `json:"speech_config"`
	} `json:"generation_config"`
	Store bool `json:"store"`
}

type turn struct {
	Type    string     `json:"type"`
	Content []textPart `json:"content"`
}

type voice struct {
	Voice string `json:"voice"`
}

type audioPart struct {
	Type     string `json:"type"`
	Data     string `json:"data"`
	MimeType string `json:"mime_type"`
}

type transcribeRequest struct {
	Model  string `json:"model"`
	System string `json:"system_instruction,omitempty"`
	Input  []any  `json:"input"`
	Store  bool   `json:"store"`
}

type interaction struct {
	Status string `json:"status"`
	Steps  []struct {
		Type    string `json:"type"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MimeType string `json:"mime_type"`
			Data     string `json:"data"`
		} `json:"content"`
	} `json:"steps"`
}

// Speak synthesises text in voice and returns a WAV file.
func (g *Gemini) Speak(ctx context.Context, model, voiceName, text string) ([]byte, error) {
	req := speakRequest{
		Model: model,
		Input: []turn{{Type: "user_input", Content: []textPart{{
			Type:        "text",
			Text:        text,
			Annotations: []annotation{{Type: "speech_metadata", Style: Style}},
		}}}},
	}
	req.Format.Type = "audio"
	req.Format.MimeType = "audio/wav"
	req.Generation.Speech = []voice{{Voice: voiceName}}

	out, err := g.post(ctx, req, maxSpeakResponse)
	if err != nil {
		return nil, err
	}
	var parts []audioPart
	for _, s := range out.Steps {
		if s.Type != "model_output" {
			continue
		}
		for _, c := range s.Content {
			if c.Type == "audio" {
				parts = append(parts, audioPart{Type: c.Type, Data: c.Data, MimeType: c.MimeType})
			}
		}
	}
	if len(parts) == 0 {
		return nil, &UpstreamError{Message: "speech endpoint returned no audio"}
	}
	mimeType, raw, err := joinAudio(parts)
	if err != nil {
		return nil, err
	}
	wav, err := asWAV(mimeType, raw)
	if err != nil {
		return nil, &UpstreamError{Message: "speech endpoint returned unusable audio: " + err.Error()}
	}
	return wav, nil
}

// joinAudio decodes parts into one payload. Several parts are joined only
// when they are raw PCM of one type, which concatenates; a container (WAV)
// cannot be appended to, and parts of different types do not belong together.
func joinAudio(parts []audioPart) (string, []byte, error) {
	if len(parts) > 1 {
		// asWAV accepts empty data only for raw PCM.
		if _, err := asWAV(parts[0].MimeType, nil); err != nil {
			return "", nil, severalParts()
		}
		for _, p := range parts[1:] {
			if p.MimeType != parts[0].MimeType {
				return "", nil, severalParts()
			}
		}
	}
	var joined []byte
	for _, p := range parts {
		raw, err := base64.StdEncoding.DecodeString(p.Data)
		if err != nil {
			return "", nil, &UpstreamError{Message: "speech endpoint returned unreadable audio"}
		}
		joined = append(joined, raw...)
	}
	return parts[0].MimeType, joined, nil
}

func severalParts() *UpstreamError {
	return &UpstreamError{Message: "speech endpoint returned audio in several parts"}
}

// Transcribe returns the text of clip (of mimeType) as the model hears it
// under the system instruction and prompt. A completed reply without text is
// "": the system instruction asks for no output on silence.
func (g *Gemini) Transcribe(ctx context.Context, model, mimeType string, clip []byte, system, prompt string) (string, error) {
	req := transcribeRequest{
		Model:  model,
		System: system,
		Input: []any{
			textPart{Type: "text", Text: prompt},
			audioPart{Type: "audio", Data: base64.StdEncoding.EncodeToString(clip), MimeType: mimeType},
		},
	}
	out, err := g.post(ctx, req, maxTranscribeResponse)
	if err != nil {
		return "", err
	}
	var text strings.Builder
	for _, s := range out.Steps {
		if s.Type != "model_output" {
			continue
		}
		for _, c := range s.Content {
			if c.Type == "text" {
				text.WriteString(c.Text)
			}
		}
	}
	return strings.TrimSpace(text.String()), nil
}

// post sends body and decodes a 2xx reply, reading at most limit bytes of it.
func (g *Gemini) post(ctx context.Context, body any, limit int64) (*interaction, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, &UpstreamError{Message: "could not build the speech request"}
	}
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.url, bytes.NewReader(payload))
	if err != nil {
		return nil, &UpstreamError{Message: "speech endpoint unreachable"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", g.key)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, transportError(ctx)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, transportError(ctx)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := fmt.Sprintf("speech endpoint returned HTTP %d", resp.StatusCode)
		if detail := upstreamMessage(raw, g.key); detail != "" {
			msg += ": " + detail
		}
		return nil, &UpstreamError{Message: msg}
	}
	if int64(len(raw)) > limit {
		return nil, &UpstreamError{Message: "speech endpoint response too large"}
	}
	var out interaction
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, &UpstreamError{Message: "speech endpoint returned an unreadable response"}
	}
	// Some documented successes omit the status.
	if out.Status != "" && out.Status != "completed" {
		return nil, &UpstreamError{Message: "speech endpoint did not complete the request"}
	}
	return &out, nil
}

func transportError(ctx context.Context) *UpstreamError {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &UpstreamError{Timeout: true, Message: "speech endpoint timed out"}
	}
	return &UpstreamError{Message: "speech endpoint unreachable"}
}

// upstreamMessage extracts {"error":{"message"}}, capped. The key is redacted
// before the cap can cut it into an unrecognisable prefix.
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
