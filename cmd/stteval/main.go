//go:build tools

// Command stteval lists Gemini models, generates a Hebrew+English developer
// dictation audio corpus, and benchmarks Gemini and OpenAI-compatible STT backends.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/noamsto/houston/internal/stteval"
	"github.com/noamsto/houston/server"
	"github.com/noamsto/houston/speech"
)

const defaultOpenAIURL = "http://127.0.0.1:13305/api/v1/audio/transcriptions"

func main() {
	if len(os.Args) < 2 {
		printUsage(os.Stderr)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch os.Args[1] {
	case "list-models":
		err = runListModels(ctx, os.Args[2:])
	case "generate":
		err = runGenerate(ctx, os.Args[2:])
	case "eval":
		err = runEval(ctx, os.Args[2:])
	case "report":
		err = runReport(os.Args[2:])
	default:
		printUsage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "stteval %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: stteval <subcommand> [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "subcommands:")
	fmt.Fprintln(w, "  list-models  list Gemini models supporting generateContent or bidiGenerateContent")
	fmt.Fprintln(w, "  generate     synthesize a Hebrew dictation evaluation corpus")
	fmt.Fprintln(w, "  eval         benchmark STT backends against a generated corpus")
	fmt.Fprintln(w, "  report       render the round-3 noise report and per-clip files from eval JSON")
}

func runListModels(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("list-models", flag.ExitOnError)
	fs.SetOutput(os.Stderr)
	geminiKeyFile := fs.String("gemini-key-file", "", "file holding the Gemini API key (wins over $HOUSTON_GEMINI_KEY)")
	modelsURL := fs.String("models-url", stteval.DefaultGeminiModelsBaseURL, "base URL for Gemini models endpoint")
	timeout := fs.Duration("timeout", 30*time.Second, "request timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	if *timeout <= 0 {
		return errors.New("-timeout must be positive")
	}

	geminiKey, err := loadRequiredGeminiKey(*geminiKeyFile)
	if err != nil {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	models, err := stteval.ListGeminiModels(reqCtx, *modelsURL, geminiKey)
	if err != nil {
		return err
	}
	for _, m := range models {
		if slices.Contains(m.SupportedGenerationMethods, "generateContent") ||
			slices.Contains(m.SupportedGenerationMethods, "bidiGenerateContent") {
			fmt.Printf("%s\t%s\t%s\n", m.Name, m.DisplayName, strings.Join(m.SupportedGenerationMethods, ","))
		}
	}
	return nil
}

func runGenerate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("generate", flag.ExitOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", "", "corpus output directory (required)")
	geminiKeyFile := fs.String("gemini-key-file", "", "file holding the Gemini API key (wins over $HOUSTON_GEMINI_KEY)")
	geminiURL := fs.String("gemini-url", speech.DefaultURL, "Gemini Interactions endpoint URL")
	ttsModel := fs.String("tts-model", "gemini-3.8-flash-lite-tts", "Gemini TTS model")
	ttsVoice := fs.String("tts-voice", "Sulafat", "Gemini TTS voice")
	snr := fs.Float64("snr", 10.0, "signal-to-noise ratio in dB for noisy clips")
	hebrew := fs.Bool("hebrew", false, "append the round-4 Hebrew-jargon clips to the manifest.json already in -dir")
	matrix := fs.Bool("matrix", false, "write the noise matrix (clean + car/babble/wind at 10/5/0 dB for every prompt); ignores -snr")
	timeout := fs.Duration("timeout", speech.DefaultTimeout, "per-request timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	if *dir == "" {
		return errors.New("-dir is required")
	}
	if *timeout <= 0 {
		return errors.New("-timeout must be positive")
	}
	if err := speech.ValidateURL(*geminiURL); err != nil {
		return err
	}

	geminiKey, err := loadRequiredGeminiKey(*geminiKeyFile)
	if err != nil {
		return err
	}

	g := speech.NewGemini(*geminiURL, geminiKey, *timeout)
	var m *stteval.Manifest
	switch {
	case *hebrew:
		m, err = stteval.AppendHebrewClips(ctx, *dir, g, *ttsModel, *ttsVoice, *snr)
	case *matrix:
		m, err = stteval.GenerateNoiseMatrix(ctx, *dir, g, *ttsModel, *ttsVoice)
	default:
		m, err = stteval.GenerateCorpus(ctx, *dir, g, *ttsModel, *ttsVoice, *snr)
	}
	if err != nil {
		return err
	}

	manifestPath := filepath.Join(*dir, "manifest.json")
	fmt.Printf("%d clips written to %s\n", len(m.Clips), manifestPath)
	return nil
}

func runReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", "", "corpus directory containing manifest.json (required)")
	summaryPath := fs.String("summary", "", "eval -json-out file (required)")
	noiseOut := fs.String("noise-out", "", "path for the noise report Markdown (required)")
	clipsOut := fs.String("clips-out", "", "path for the per-clip Markdown (required)")
	jsonOut := fs.String("json-out", "", "optional path to write the rescored summary JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *summaryPath == "" || *noiseOut == "" || *clipsOut == "" {
		return errors.New("-dir, -summary, -noise-out and -clips-out are required")
	}

	manifest, err := stteval.LoadManifest(filepath.Join(*dir, "manifest.json"))
	if err != nil {
		return err
	}
	data, err := os.ReadFile(*summaryPath) //nolint:gosec // G304: CLI input path supplied directly by the operator
	if err != nil {
		return fmt.Errorf("read summary: %w", err)
	}
	var summaries []stteval.BackendSummary
	if err := json.Unmarshal(data, &summaries); err != nil {
		return fmt.Errorf("decode summary %s: %w", *summaryPath, err)
	}

	if err := stteval.Rescore(manifest, summaries); err != nil {
		return err
	}
	if *jsonOut != "" {
		out, err := json.MarshalIndent(summaries, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal summaries: %w", err)
		}
		if err := os.WriteFile(*jsonOut, append(out, '\n'), 0o600); err != nil { //nolint:gosec // G703: CLI output path supplied directly by the operator
			return err
		}
	}

	if err := os.WriteFile(*noiseOut, []byte(stteval.FormatNoiseReport(summaries)), 0o600); err != nil { //nolint:gosec // G703: CLI output path supplied directly by the operator
		return err
	}
	return os.WriteFile(*clipsOut, []byte(stteval.FormatClipsReport(manifest, summaries)), 0o600) //nolint:gosec // G703: CLI output path supplied directly by the operator
}

type stringSliceFlag []string

func (f *stringSliceFlag) String() string {
	return strings.Join(*f, ",")
}

func (f *stringSliceFlag) Set(value string) error {
	if value == "" {
		return errors.New("backend must not be empty")
	}
	*f = append(*f, value)
	return nil
}

type backendSpec struct {
	provider string
	model    string
	thinking string
}

func parseBackendSpec(raw string) (backendSpec, error) {
	provider, rest, ok := strings.Cut(raw, ":")
	if !ok || rest == "" {
		return backendSpec{}, fmt.Errorf("invalid -backend %q: want gemini:<model>[:<thinking>], live:<model>, or openai:<model>", raw)
	}

	switch provider {
	case "gemini":
		model, thinking, hasThinking := strings.Cut(rest, ":")
		if model == "" {
			return backendSpec{}, fmt.Errorf("invalid -backend %q: missing gemini model", raw)
		}
		if hasThinking && strings.Contains(thinking, ":") {
			return backendSpec{}, fmt.Errorf("invalid -backend %q: unexpected extra ':'", raw)
		}
		if err := server.CheckTranscribeThinking(thinking); err != nil {
			return backendSpec{}, fmt.Errorf("invalid -backend %q: %w", raw, err)
		}
		return backendSpec{provider: "gemini", model: model, thinking: thinking}, nil
	case "live":
		if strings.Contains(rest, ":") {
			return backendSpec{}, fmt.Errorf("invalid -backend %q: unexpected extra ':'", raw)
		}
		return backendSpec{provider: "live", model: rest}, nil
	case "openai":
		return backendSpec{provider: "openai", model: rest}, nil
	default:
		return backendSpec{}, fmt.Errorf("invalid -backend %q: unsupported provider %q (want gemini, live, or openai)", raw, provider)
	}
}

func runEval(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("eval", flag.ExitOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", "", "corpus directory containing manifest.json (required)")
	geminiKeyFile := fs.String("gemini-key-file", "", "file holding the Gemini API key (required for gemini: and live: backends; wins over $HOUSTON_GEMINI_KEY)")
	geminiURL := fs.String("gemini-url", speech.DefaultURL, "Gemini Interactions endpoint URL")
	geminiLiveURL := fs.String("gemini-live-url", stteval.DefaultGeminiLiveURL, "Gemini Live WebSocket endpoint URL")
	openAIURL := fs.String("openai-url", defaultOpenAIURL, "OpenAI-compatible transcription endpoint URL")
	openAIKeyFile := fs.String("openai-key-file", "", "file holding the OpenAI-compatible bearer key (optional; wins over $HOUSTON_TRANSCRIBE_KEY)")
	vocab := fs.String("vocab", stteval.DefaultVocabPrompt, "vocabulary prompt passed to STT backends")
	hebrewPrompt := fs.Bool("hebrew-prompt", false, "use the Hebrew-aware round-4 prompt (overrides -vocab)")
	var rawBackends stringSliceFlag
	fs.Var(&rawBackends, "backend", "backend to evaluate: gemini:<model>, gemini:<model>:<thinking>, live:<model>, or openai:<model> (repeatable, required)")
	warmup := fs.Int("warmup", 1, "number of warmup transcriptions per backend before timing")
	timeout := fs.Duration("timeout", speech.DefaultTimeout, "per-request timeout")
	jsonOut := fs.String("json-out", "", "optional path to write JSON-encoded summaries")
	verbose := fs.Bool("verbose", false, "print per-clip evaluation details")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	if *dir == "" {
		return errors.New("-dir is required")
	}
	if len(rawBackends) == 0 {
		return errors.New("at least one -backend is required")
	}
	if *warmup < 0 {
		return errors.New("-warmup must be >= 0")
	}
	if *timeout <= 0 {
		return errors.New("-timeout must be positive")
	}

	specs := make([]backendSpec, 0, len(rawBackends))
	var hasGemini, hasOpenAI bool
	for _, raw := range rawBackends {
		spec, err := parseBackendSpec(raw)
		if err != nil {
			return err
		}
		specs = append(specs, spec)
		switch spec.provider {
		case "gemini", "live":
			hasGemini = true
		case "openai":
			hasOpenAI = true
		}
	}

	var geminiKey string
	if hasGemini {
		var err error
		geminiKey, err = loadRequiredGeminiKey(*geminiKeyFile)
		if err != nil {
			return err
		}
	}

	var openAIKey string
	if hasOpenAI {
		var err error
		openAIKey, err = server.LoadTranscribeKey(*openAIKeyFile, os.Getenv("HOUSTON_TRANSCRIBE_KEY"))
		if err != nil {
			return err
		}
	}

	if *hebrewPrompt {
		*vocab = stteval.HebrewVocabPrompt
	}
	backends := make([]stteval.Backend, 0, len(specs))
	for _, spec := range specs {
		switch spec.provider {
		case "gemini":
			b, err := stteval.NewGeminiBackend(*geminiURL, geminiKey, spec.model, spec.thinking, *vocab, *timeout)
			if err != nil {
				return err
			}
			backends = append(backends, b)
		case "live":
			b, err := stteval.NewLiveBackend(*geminiLiveURL, geminiKey, spec.model, *vocab, *timeout)
			if err != nil {
				return err
			}
			backends = append(backends, b)
		case "openai":
			b, err := stteval.NewOpenAIBackend(*openAIURL, spec.model, openAIKey, *vocab, *timeout)
			if err != nil {
				return err
			}
			backends = append(backends, b)
		}
	}

	manifest, err := stteval.LoadManifest(filepath.Join(*dir, "manifest.json"))
	if err != nil {
		return err
	}

	summaries, err := stteval.Evaluate(ctx, *dir, manifest, backends, *warmup)
	if err != nil {
		return err
	}

	if *jsonOut != "" {
		data, err := json.MarshalIndent(summaries, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal summaries: %w", err)
		}
		data = append(data, '\n')
		if err := os.WriteFile(*jsonOut, data, 0o600); err != nil { //nolint:gosec // G703: CLI output path supplied directly by the operator
			return fmt.Errorf("write json-out %s: %w", *jsonOut, err)
		}
	}

	fmt.Print(stteval.FormatMarkdown(summaries))
	if *verbose {
		printVerboseResults(summaries)
	} else {
		for _, s := range summaries {
			if s.Errors > 0 {
				fmt.Fprintf(os.Stderr, "warning: %s had %d/%d failed clips (rerun with -verbose for details)\n", s.Name, s.Errors, s.TotalClips)
			}
		}
	}
	if len(summaries) > 0 && !slices.ContainsFunc(summaries, func(s stteval.BackendSummary) bool {
		return s.Succeeded > 0
	}) {
		return errors.New("all backends failed every clip")
	}
	return nil
}

func loadRequiredGeminiKey(path string) (string, error) {
	key, err := server.LoadGeminiKey(path, os.Getenv("HOUSTON_GEMINI_KEY"))
	if err != nil {
		return "", err
	}
	if key == "" {
		return "", errors.New("gemini key is required (-gemini-key-file or $HOUSTON_GEMINI_KEY)")
	}
	return key, nil
}

func printVerboseResults(summaries []stteval.BackendSummary) {
	for _, s := range summaries {
		fmt.Printf("\n### %s\n", s.Name)
		if s.NoThinkingLatched {
			fmt.Println("note: thinking_level disabled after HTTP 400 fallback")
		}
		for _, r := range s.Results {
			if r.Err != "" {
				fmt.Printf("  %s noisy=%t err=%s\n", r.ID, r.Noisy, r.Err)
				continue
			}
			missed := "-"
			if len(r.TechMissed) > 0 {
				missed = strings.Join(r.TechMissed, ",")
			}
			timing := fmt.Sprintf("lat=%s", r.Latency.Round(time.Millisecond))
			if r.Setup > 0 || r.AfterStop > 0 {
				timing = fmt.Sprintf("%s setup=%s after_stop=%s",
					timing,
					r.Setup.Round(time.Millisecond),
					r.AfterStop.Round(time.Millisecond),
				)
			}
			fmt.Printf("  %s noisy=%t %s cer=%.1f%% wer=%.1f%% missed=[%s] hyp=%q\n",
				r.ID,
				r.Noisy,
				timing,
				r.CER*100,
				r.WER*100,
				missed,
				r.Hyp,
			)
		}
	}
}
