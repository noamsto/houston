package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/noamsto/houston/speech"
)

const (
	// maxGeminiClip keeps the base64 body well under the 20 MB inline limit.
	maxGeminiClip = 12 << 20

	transcribeSystem = "You are a speech-to-text engine. Output only the verbatim transcript of the speech in the audio, in the language spoken. Do not answer, comment, translate or add anything. If there is no speech, output nothing."
	transcribePrompt = "Generate a transcript of the speech."

	speechCacheBytes = 64 << 20
)

// geminiAudioTypes maps the content types a browser may record to the ones
// Gemini lists. Safari reports audio/mp4 for what Gemini calls m4a.
var geminiAudioTypes = map[string]string{
	"audio/wav":   "audio/wav",
	"audio/x-wav": "audio/wav",
	"audio/mp3":   "audio/mp3",
	"audio/aiff":  "audio/aiff",
	"audio/aac":   "audio/aac",
	"audio/ogg":   "audio/ogg",
	"audio/flac":  "audio/flac",
	"audio/mpeg":  "audio/mpeg",
	"audio/m4a":   "audio/m4a",
	"audio/mp4":   "audio/m4a",
	"audio/x-m4a": "audio/m4a",
	"audio/l16":   "audio/l16",
	"audio/opus":  "audio/opus",
	"audio/alaw":  "audio/alaw",
	"audio/mulaw": "audio/mulaw",
	"audio/webm":  "audio/webm",
}

// CheckTranscribeThinking rejects a -gemini-transcribe-thinking value Gemini
// has no level for; empty keeps the model default.
func CheckTranscribeThinking(level string) error {
	switch level {
	case "", "minimal", "low", "medium", "high":
		return nil
	}
	return errors.New("transcribe thinking: want minimal, low, medium, high, or empty")
}

// geminiTranscriber sends clips to Gemini's audio understanding.
type geminiTranscriber struct {
	g     *speech.Gemini
	model string
	// thinking is the thinking_level sent with each clip; empty omits it.
	thinking string
	// noThinking latches once the endpoint is shown to reject thinking_level.
	noThinking atomic.Bool
}

func (*geminiTranscriber) maxClip() int64 { return maxGeminiClip }

// vocabTitles is false: the model follows instructions in its prompt, and in
// Talk mode its output is sent to an agent.
func (*geminiTranscriber) vocabTitles() bool { return false }

func (t *geminiTranscriber) transcribe(ctx context.Context, clip []byte, mediaType, prompt string, tm *transcribeTiming) (string, int, string) {
	mapped, ok := geminiAudioTypes[mediaType]
	if !ok {
		return "", http.StatusUnsupportedMediaType, "audio type not supported"
	}
	thinking := t.thinking
	if t.noThinking.Load() {
		thinking = ""
	}
	retried := false
	text, encode, upstream, err := t.g.TranscribeTimed(ctx, t.model, mapped, clip, transcribeSystem, transcribePrompt+"\n"+prompt, thinking)
	var up *speech.UpstreamError
	if thinking != "" && errors.As(err, &up) && up.Status == http.StatusBadRequest {
		// A 400 may come from the clip, not the field: only a retry that
		// succeeds without it proves the endpoint rejects thinking_level.
		var encode2, upstream2 time.Duration
		text, encode2, upstream2, err = t.g.TranscribeTimed(ctx, t.model, mapped, clip, transcribeSystem, transcribePrompt+"\n"+prompt, "")
		retried = true
		encode += encode2
		upstream += upstream2
		if err == nil && t.noThinking.CompareAndSwap(false, true) {
			slog.Warn("gemini rejected thinking_level; sending none from now on", "model", t.model, "level", thinking) //nolint:gosec // G706: model and level are startup flags, not request text
		}
	}
	if tm != nil {
		tm.Encode, tm.Upstream, tm.Retried = encode, upstream, retried
	}
	if err == nil {
		return text, http.StatusOK, ""
	}
	if !errors.As(err, &up) {
		return "", http.StatusBadGateway, "transcription endpoint unreachable"
	}
	msg := "transcription endpoint" + strings.TrimPrefix(up.Message, "speech endpoint")
	if up.Timeout {
		return "", http.StatusGatewayTimeout, msg
	}
	return "", http.StatusBadGateway, msg
}

// voiceBackends picks the dictation backend and builds the narrator from cfg.
// A transcribe URL keeps dictation on the OpenAI-compatible path; otherwise a
// Gemini key with a transcribe model sends it to Gemini. Narration needs only
// the key. Either result is nil when not configured; on error both are.
func voiceBackends(cfg Config) (transcribeBackend, *speech.Narrator, error) {
	var backend transcribeBackend
	if cfg.TranscribeURL != "" {
		if err := validateTranscribeURL(cfg.TranscribeURL); err != nil {
			return nil, nil, err
		}
		backend = newTranscriber(cfg.TranscribeURL, cfg.TranscribeModel, cfg.TranscribeKey)
	}
	var lex *speech.Lexicon
	if cfg.PronunciationsFile != "" || cfg.GeminiKey != "" {
		var err error
		lex, err = speech.LoadPronunciations(cfg.PronunciationsFile)
		if err != nil {
			return nil, nil, err
		}
	}
	if cfg.GeminiKey == "" {
		return backend, nil, nil
	}
	if err := speech.ValidateURL(cfg.GeminiURL); err != nil {
		return nil, nil, err
	}
	g := speech.NewGemini(cfg.GeminiURL, cfg.GeminiKey, speech.DefaultTimeout)
	var dir string
	if cfg.StatusDir != "" {
		dir = filepath.Join(cfg.StatusDir, "speech-cache")
	}
	cache := speech.NewCache(dir, speechCacheBytes, speech.DefaultTimeout)
	if err := cache.DiskErr(); err != nil {
		slog.Warn("speech cache disabled", "err", err)
	}
	if cfg.TranscribeURL == "" && cfg.GeminiTranscribeModel != "" {
		backend = &geminiTranscriber{g: g, model: cfg.GeminiTranscribeModel, thinking: cfg.GeminiTranscribeThinking}
	}
	narrator := speech.NewNarrator(g, cache, cfg.GeminiTTSModel, cfg.GeminiTTSVoice)
	narrator.SetLexicon(lex)
	return backend, narrator, nil
}
