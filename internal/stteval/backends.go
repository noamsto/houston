package stteval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/noamsto/houston/speech"
)

const (
	transcribeSystem = "You are a speech-to-text engine. Output only the verbatim transcript of the speech in the audio, in the language spoken. Do not answer, comment, translate or add anything. If there is no speech, output nothing."
	transcribePrompt = "Generate a transcript of the speech."

	// DefaultVocabPrompt lists developer dictation vocabulary matching Houston's built-in glossary.
	DefaultVocabPrompt = "Vocabulary: Garage, Claude Code, Claude, Sonnet, Opus, Haiku, Fable, Gemini, Codex, Cursor, OpenCode, Amp, pi, tmux, houston, hookyard, crew, dispatcher, worktree, Nix, NixOS, Hyprland, Go, TypeScript, React, Vite, golangci-lint, nilaway, GitHub, Tailscale, voxtype, agent-browser."

	// HebrewVocabPrompt is DefaultVocabPrompt plus a Hebrew developer-jargon list
	// and a code-switching instruction: the round-4 prompt variant.
	HebrewVocabPrompt = DefaultVocabPrompt + " Hebrew developer terms: נפרס, ייפרס, לפרוס, פריסה, מיזוג, למזג, מרג'נו, ריפו, וורקר, באג, קומיט, ענף, תור, הרצה. " +
		"Hebrew speech with English technical terms; write product and tool names in Latin script; prefer the software-development sense of ambiguous words."

	// DefaultGeminiModelsBaseURL is the base URL for Gemini's models listing API.
	DefaultGeminiModelsBaseURL = "https://generativelanguage.googleapis.com"

	maxTranscribeResponse = 1 << 20
	maxModelsResponse     = 4 << 20
	maxUpstreamMessage    = 200
	maxModelPages         = 20
)

// TranscribeResult captures the output and timing breakdown of one transcription call.
type TranscribeResult struct {
	Text      string
	Encode    time.Duration
	Upstream  time.Duration
	Total     time.Duration
	Setup     time.Duration
	AfterStop time.Duration
}

// Backend abstracts an STT provider evaluated by stteval.
type Backend interface {
	Name() string
	Model() string
	Thinking() string
	Kind() string
	NoThinkingLatched() bool
	Transcribe(ctx context.Context, clip []byte, mediaType string) (TranscribeResult, error)
}

// GeminiBackend transcribes audio clips via Gemini's Interactions API.
type GeminiBackend struct {
	g          *speech.Gemini
	model      string
	thinking   string
	vocab      string
	noThinking atomic.Bool
}

// NewGeminiBackend constructs a GeminiBackend after validating rawURL.
func NewGeminiBackend(rawURL, key, model, thinking, vocab string, timeout time.Duration) (*GeminiBackend, error) {
	if err := speech.ValidateURL(rawURL); err != nil {
		return nil, err
	}
	if model == "" {
		return nil, errors.New("stteval: gemini model is required")
	}
	if timeout <= 0 {
		timeout = speech.DefaultTimeout
	}
	return &GeminiBackend{
		g:        speech.NewGemini(rawURL, key, timeout),
		model:    model,
		thinking: thinking,
		vocab:    vocab,
	}, nil
}

func (b *GeminiBackend) Name() string {
	if b.thinking != "" {
		return "gemini:" + b.model + ":" + b.thinking
	}
	return "gemini:" + b.model
}

func (b *GeminiBackend) Model() string { return b.model }

func (b *GeminiBackend) Thinking() string { return b.thinking }

func (b *GeminiBackend) Kind() string { return "batch" }

func (b *GeminiBackend) NoThinkingLatched() bool { return b.noThinking.Load() }

// Transcribe sends clip to Gemini and retries once without thinking_level on HTTP 400.
func (b *GeminiBackend) Transcribe(ctx context.Context, clip []byte, mediaType string) (TranscribeResult, error) {
	start := time.Now()
	if mediaType == "" {
		mediaType = "audio/wav"
	}
	prompt := transcribePrompt
	if b.vocab != "" {
		prompt += "\n" + b.vocab
	}
	thinking := b.thinking
	if b.noThinking.Load() {
		thinking = ""
	}

	text, encode, upstream, err := b.g.TranscribeTimed(ctx, b.model, mediaType, clip, transcribeSystem, prompt, thinking)
	var up *speech.UpstreamError
	if thinking != "" && errors.As(err, &up) && up.Status == http.StatusBadRequest {
		var encode2, upstream2 time.Duration
		text, encode2, upstream2, err = b.g.TranscribeTimed(ctx, b.model, mediaType, clip, transcribeSystem, prompt, "")
		encode += encode2
		upstream += upstream2
		if err == nil {
			b.noThinking.Store(true)
		}
	}
	if err != nil {
		return TranscribeResult{}, err
	}
	return TranscribeResult{
		Text:     text,
		Encode:   encode,
		Upstream: upstream,
		Total:    time.Since(start),
	}, nil
}

// OpenAIBackend transcribes audio clips via an OpenAI-compatible multipart endpoint.
type OpenAIBackend struct {
	url     string
	model   string
	key     string
	vocab   string
	timeout time.Duration
	client  *http.Client
}

// NewOpenAIBackend constructs an OpenAIBackend after validating rawURL.
func NewOpenAIBackend(rawURL, model, key, vocab string, timeout time.Duration) (*OpenAIBackend, error) {
	if err := validateOpenAIURL(rawURL); err != nil {
		return nil, err
	}
	if model == "" {
		return nil, errors.New("stteval: openai model is required")
	}
	if timeout <= 0 {
		timeout = speech.DefaultTimeout
	}
	return &OpenAIBackend{
		url:     rawURL,
		model:   model,
		key:     key,
		vocab:   vocab,
		timeout: timeout,
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

func validateOpenAIURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("transcribe URL: not an absolute URL")
	}
	if u.User != nil {
		return errors.New("transcribe URL: credentials in the URL are not allowed")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil
		}
		return errors.New("transcribe URL: http is allowed only to a loopback host, use https")
	default:
		return errors.New("transcribe URL: scheme must be http or https")
	}
}

func (b *OpenAIBackend) Name() string { return "openai:" + b.model }

func (b *OpenAIBackend) Model() string { return b.model }

func (b *OpenAIBackend) Thinking() string { return "" }

func (b *OpenAIBackend) Kind() string { return "batch" }

func (b *OpenAIBackend) NoThinkingLatched() bool { return false }

// Transcribe uploads clip as multipart form data and parses the JSON text response.
func (b *OpenAIBackend) Transcribe(ctx context.Context, clip []byte, _ string) (TranscribeResult, error) {
	totalStart := time.Now()
	encodeStart := time.Now()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("model", b.model); err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: write model field: %w", err)
	}
	if err := mw.WriteField("prompt", b.vocab); err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: write prompt field: %w", err)
	}
	part, err := mw.CreateFormFile("file", "clip.wav")
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: create file part: %w", err)
	}
	if _, err := part.Write(clip); err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: write clip: %w", err)
	}
	if err := mw.Close(); err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: close multipart writer: %w", err)
	}
	encode := time.Since(encodeStart)

	reqCtx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, b.url, &body) //nolint:gosec // G704: URL validated by NewOpenAIBackend
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: build request: %s", redactKey(err.Error(), b.key))
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if b.key != "" {
		req.Header.Set("Authorization", "Bearer "+b.key)
	}

	upstreamStart := time.Now()
	resp, err := b.client.Do(req) //nolint:gosec // G704: URL validated by NewOpenAIBackend
	upstream := time.Since(upstreamStart)
	if err != nil {
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return TranscribeResult{}, errors.New("stteval: transcription endpoint timed out")
		}
		return TranscribeResult{}, fmt.Errorf("stteval: transcription endpoint unreachable: %s", redactKey(err.Error(), b.key))
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTranscribeResponse+1))
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: read transcription response: %s", redactKey(err.Error(), b.key))
	}
	if int64(len(raw)) > maxTranscribeResponse {
		return TranscribeResult{}, errors.New("stteval: transcription response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := fmt.Sprintf("stteval: transcription endpoint returned HTTP %d", resp.StatusCode)
		if detail := upstreamErrorMessage(raw, b.key); detail != "" {
			msg += ": " + detail
		}
		return TranscribeResult{}, errors.New(redactKey(msg, b.key))
	}

	var out struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: decode transcription response: %s", redactKey(err.Error(), b.key))
	}
	if out.Text == nil {
		return TranscribeResult{}, errors.New("stteval: transcription endpoint returned no text field")
	}

	return TranscribeResult{
		Text:     *out.Text,
		Encode:   encode,
		Upstream: upstream,
		Total:    time.Since(totalStart),
	}, nil
}

func redactKey(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}

func upstreamErrorMessage(raw []byte, key string) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	detail := strings.Join(strings.Fields(e.Error.Message), " ")
	detail = redactKey(detail, key)
	msg := []rune(detail)
	if len(msg) > maxUpstreamMessage {
		msg = msg[:maxUpstreamMessage]
	}
	return string(msg)
}

// GeminiModel describes a model entry returned by Gemini's models endpoint.
type GeminiModel struct {
	Name                       string   `json:"name"`
	DisplayName                string   `json:"displayName"`
	SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
}

// ListGeminiModels fetches all paginated model entries from baseURL/v1beta/models.
func ListGeminiModels(ctx context.Context, baseURL, key string) ([]GeminiModel, error) {
	if err := speech.ValidateURL(baseURL); err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: speech.DefaultTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/v1beta/models"
	var models []GeminiModel
	pageToken := ""

	for range maxModelPages {
		page, nextToken, err := fetchGeminiModelsPage(ctx, client, endpoint, key, pageToken)
		if err != nil {
			return nil, err
		}
		models = append(models, page...)
		if nextToken == "" {
			return models, nil
		}
		pageToken = nextToken
	}

	return nil, fmt.Errorf("stteval: list gemini models exceeded %d pages", maxModelPages)
}

func fetchGeminiModelsPage(ctx context.Context, client *http.Client, endpoint, key, pageToken string) ([]GeminiModel, string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, "", fmt.Errorf("stteval: parse models URL: %s", redactKey(err.Error(), key))
	}
	q := u.Query()
	q.Set("pageSize", "1000")
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil) //nolint:gosec // G704: URL validated via speech.ValidateURL
	if err != nil {
		return nil, "", fmt.Errorf("stteval: build models request: %s", redactKey(err.Error(), key))
	}
	req.Header.Set("x-goog-api-key", key)

	resp, err := client.Do(req) //nolint:gosec // G704: URL validated via speech.ValidateURL
	if err != nil {
		return nil, "", fmt.Errorf("stteval: list models request failed: %s", redactKey(err.Error(), key))
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxModelsResponse+1))
	if err != nil {
		return nil, "", fmt.Errorf("stteval: read models response: %s", redactKey(err.Error(), key))
	}
	if int64(len(raw)) > maxModelsResponse {
		return nil, "", errors.New("stteval: list models response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := fmt.Sprintf("stteval: models endpoint returned HTTP %d", resp.StatusCode)
		if detail := upstreamErrorMessage(raw, key); detail != "" {
			msg += ": " + detail
		}
		return nil, "", errors.New(redactKey(msg, key))
	}

	var out struct {
		Models        []GeminiModel `json:"models"`
		NextPageToken string        `json:"nextPageToken"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, "", fmt.Errorf("stteval: decode models response: %s", redactKey(err.Error(), key))
	}
	return out.Models, out.NextPageToken, nil
}

// GenerateCorpus synthesizes the default prompts into dir, adds noisy variants, and writes manifest.json.
func GenerateCorpus(ctx context.Context, dir string, g *speech.Gemini, ttsModel, ttsVoice string, snrDB float64) (*Manifest, error) {
	if g == nil {
		return nil, errors.New("stteval: nil gemini client")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301: corpus directory uses standard 0755 permissions
		return nil, fmt.Errorf("stteval: create corpus dir %s: %w", dir, err)
	}

	prompts := DefaultPrompts()
	noisySet := make(map[int]bool, len(NoisyVariantIndices))
	for _, idx := range NoisyVariantIndices {
		noisySet[idx] = true
	}

	var cleanClips []Clip
	var noisyClips []Clip
	sampleRate := 24000

	for idx, spec := range prompts {
		cleanFile := spec.ID + ".wav"
		cleanPath := filepath.Join(dir, cleanFile)

		var cleanWAV []byte
		_, statErr := os.Stat(cleanPath)
		switch {
		case statErr == nil:
		case errors.Is(statErr, os.ErrNotExist):
			wav, err := g.Speak(ctx, ttsModel, ttsVoice, spec.Text)
			if err != nil {
				return nil, fmt.Errorf("stteval: synthesize %s: %w", spec.ID, err)
			}
			if err := os.WriteFile(cleanPath, wav, 0o600); err != nil {
				return nil, fmt.Errorf("stteval: write %s: %w", cleanPath, err)
			}
			cleanWAV = wav
		default:
			return nil, fmt.Errorf("stteval: stat %s: %w", cleanPath, statErr)
		}

		if cleanWAV != nil {
			if layout, err := parsePCM16MonoWAV(cleanWAV); err == nil && layout.sampleRate > 0 {
				sampleRate = layout.sampleRate
			}
		}

		cleanClips = append(cleanClips, Clip{
			ID:        spec.ID,
			File:      cleanFile,
			Text:      spec.Text,
			TechWords: slices.Clone(spec.TechWords),
			Noisy:     false,
		})

		if !noisySet[idx] {
			continue
		}

		noisyFile := spec.ID + "-noisy.wav"
		noisyPath := filepath.Join(dir, noisyFile)
		_, noisyStatErr := os.Stat(noisyPath)
		switch {
		case noisyStatErr == nil:
		case errors.Is(noisyStatErr, os.ErrNotExist):
			if cleanWAV == nil {
				data, err := os.ReadFile(cleanPath) //nolint:gosec // G304: caller-supplied corpus dir
				if err != nil {
					return nil, fmt.Errorf("stteval: read clean clip %s: %w", cleanPath, err)
				}
				cleanWAV = data
			}
			noisyWAV, err := MixCarNoise(cleanWAV, snrDB, int64(idx+1))
			if err != nil {
				return nil, fmt.Errorf("stteval: mix car noise for %s: %w", spec.ID, err)
			}
			if err := os.WriteFile(noisyPath, noisyWAV, 0o600); err != nil { //nolint:gosec // G703: caller-supplied corpus directory with fixed prompt IDs
				return nil, fmt.Errorf("stteval: write %s: %w", noisyPath, err)
			}
		default:
			return nil, fmt.Errorf("stteval: stat %s: %w", noisyPath, noisyStatErr)
		}

		noisyClips = append(noisyClips, Clip{
			ID:        spec.ID + "-noisy",
			File:      noisyFile,
			Text:      spec.Text,
			TechWords: slices.Clone(spec.TechWords),
			Noisy:     true,
			SourceID:  spec.ID,
		})
	}

	m := &Manifest{
		Version:    1,
		TTSModel:   ttsModel,
		TTSVoice:   ttsVoice,
		SampleRate: sampleRate,
		Clips:      append(cleanClips, noisyClips...),
	}
	if err := SaveManifest(filepath.Join(dir, "manifest.json"), m); err != nil {
		return nil, err
	}
	return m, nil
}

// Evaluate benchmarks each backend sequentially across all clips in m.
func Evaluate(ctx context.Context, dir string, m *Manifest, backends []Backend, warmup int) ([]BackendSummary, error) {
	if m == nil {
		return nil, errors.New("stteval: nil manifest")
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("stteval: open corpus dir %s: %w", dir, err)
	}
	defer root.Close()

	summaries := make([]BackendSummary, 0, len(backends))
	for _, b := range backends {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		summary := BackendSummary{
			Name:       b.Name(),
			Model:      b.Model(),
			Thinking:   b.Thinking(),
			Kind:       b.Kind(),
			TotalClips: len(m.Clips),
			Results:    make([]ClipResult, 0, len(m.Clips)),
		}

		if warmup > 0 && len(m.Clips) > 0 {
			warmupData, err := root.ReadFile(m.Clips[0].File)
			if err != nil {
				return nil, fmt.Errorf("stteval: read warmup clip %s: %w", m.Clips[0].File, err)
			}
			for range warmup {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if _, err := b.Transcribe(ctx, warmupData, "audio/wav"); err != nil {
					if ctxErr := ctx.Err(); ctxErr != nil {
						return nil, ctxErr
					}
					summary.WarmupErrors++
				}
			}
		}

		var (
			latencies                  []time.Duration
			afterStops                 []time.Duration
			setups                     []time.Duration
			totalCEREdits, totalCERLen int
			cleanCEREdits, cleanCERLen int
			noisyCEREdits, noisyCERLen int
			totalWEREdits, totalWERLen int
		)

		for _, clip := range m.Clips {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			clipData, err := root.ReadFile(clip.File)
			if err != nil {
				summary.Errors++
				summary.Results = append(summary.Results, ClipResult{
					ID:        clip.ID,
					Noisy:     clip.Noisy,
					Noise:     clip.Noise,
					SNRdB:     clip.SNRdB,
					Ref:       clip.Text,
					TechTotal: len(clip.TechWords),
					Err:       err.Error(),
				})
				continue
			}

			if err := ctx.Err(); err != nil {
				return nil, err
			}
			res, err := b.Transcribe(ctx, clipData, "audio/wav")
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, ctxErr
				}
				summary.Errors++
				summary.Results = append(summary.Results, ClipResult{
					ID:        clip.ID,
					Noisy:     clip.Noisy,
					Noise:     clip.Noise,
					SNRdB:     clip.SNRdB,
					Ref:       clip.Text,
					TechTotal: len(clip.TechWords),
					Err:       err.Error(),
				})
				continue
			}

			summary.Succeeded++
			latencies = append(latencies, res.Total)
			if b.Kind() == "live" {
				afterStops = append(afterStops, res.AfterStop)
				setups = append(setups, res.Setup)
			}

			cEdits, cLen := CER(clip.Text, res.Text)
			wEdits, wLen := WER(clip.Text, res.Text)
			hits, missed := MatchTechWords(res.Text, clip.TechWords)
			tolEdits, tolLen := CERTolerant(clip.Text, res.Text)
			tolHits, _ := MatchTechWords(TolerantNormalize(res.Text), clip.TechWords)

			totalCEREdits += cEdits
			totalCERLen += cLen
			if clip.Noisy {
				summary.NoisySucceeded++
				noisyCEREdits += cEdits
				noisyCERLen += cLen
			} else {
				summary.CleanSucceeded++
				cleanCEREdits += cEdits
				cleanCERLen += cLen
			}
			totalWEREdits += wEdits
			totalWERLen += wLen

			hebHits, _ := MatchTechWords(res.Text, clip.HebrewTerms)
			summary.TechHits += hits
			summary.TechTotal += len(clip.TechWords)
			summary.HebrewHits += hebHits
			summary.HebrewTotal += len(clip.HebrewTerms)

			summary.Results = append(summary.Results, ClipResult{
				ID:          clip.ID,
				Noisy:       clip.Noisy,
				Ref:         clip.Text,
				Hyp:         res.Text,
				NormHyp:     NormalizeHebrew(res.Text),
				Latency:     res.Total,
				Encode:      res.Encode,
				Upstream:    res.Upstream,
				Setup:       res.Setup,
				AfterStop:   res.AfterStop,
				CER:         safeRatio(cEdits, cLen),
				CERTol:      safeRatio(tolEdits, tolLen),
				Noise:       clip.Noise,
				SNRdB:       clip.SNRdB,
				TechHitsTol: tolHits,
				WER:         safeRatio(wEdits, wLen),
				TechHits:    hits,
				TechTotal:   len(clip.TechWords),
				TechMissed:  missed,
				HebrewHits:  hebHits,
				HebrewTotal: len(clip.HebrewTerms),
			})
		}

		summary.NoThinkingLatched = b.NoThinkingLatched()
		summary.P50 = Percentile(latencies, 50)
		summary.P90 = Percentile(latencies, 90)
		if b.Kind() == "live" {
			summary.AfterStopP50 = Percentile(afterStops, 50)
			summary.AfterStopP90 = Percentile(afterStops, 90)
			summary.SetupP50 = Percentile(setups, 50)
		}
		summary.CER = safeRatio(totalCEREdits, totalCERLen)
		summary.CleanCER = safeRatio(cleanCEREdits, cleanCERLen)
		summary.NoisyCER = safeRatio(noisyCEREdits, noisyCERLen)
		summary.WER = safeRatio(totalWEREdits, totalWERLen)

		summaries = append(summaries, summary)
	}

	return summaries, nil
}

func safeRatio(num, den int) float64 {
	if den <= 0 {
		return 0
	}
	return float64(num) / float64(den)
}
