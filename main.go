package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/noamsto/houston/hook"
	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/peer"
	"github.com/noamsto/houston/server"
	"github.com/noamsto/houston/speech"
	"github.com/noamsto/houston/terminal"
)

func main() {
	// Sub-command dispatch. Anything that isn't a known verb falls through
	// to the server (the default behavior houston has always had).
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hook":
			os.Exit(cmdHook(os.Args[2:]))
		case "hooks":
			os.Exit(cmdHooks(os.Args[2:]))
		case "doctor":
			os.Exit(cmdDoctor(os.Args[2:]))
		case "launch-dispatcher":
			os.Exit(cmdLaunchDispatcher(os.Args[2:]))
		case "-h", "--help", "help":
			printUsage(os.Stderr)
			return
		}
	}
	runServer()
}

func printUsage(w *os.File) {
	fmt.Fprintf(w, `houston — mission control for AI coding agents

Usage:
  houston [flags]              start the web server (default)
  houston hook [<event>]       handle a Claude Code hook payload or a hookyard envelope (stdin)
  houston hooks install        install houston's hooks into ~/.claude/settings.json
  houston hooks check          report which hooks are installed
  houston doctor               full environment check
  houston launch-dispatcher <file>   (internal) exec a dispatcher launch houston prepared

Run "houston -h" for server flags.
`)
}

func resolveStateDir() string {
	if v := os.Getenv("HOUSTON_STATE_DIR"); v != "" {
		return v
	}
	if v := os.Getenv("HOUSTON_STATUS_DIR"); v != "" {
		return v // legacy env var — keep working
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "houston")
}

// ---------- subcommand: hook ----------

func cmdHook(args []string) int {
	event := ""
	if len(args) > 0 {
		event = args[0]
	}
	stateDir := resolveStateDir()
	if err := hook.Dispatch(event, stateDir, os.Stdin); err != nil {
		// Never fail loudly from a hook — Claude Code would surface the error
		// to the user. Log to stderr (captured by Claude Code's debug mode).
		fmt.Fprintf(os.Stderr, "houston hook %s: %v\n", event, err)
		return 0
	}
	return 0
}

// ---------- subcommand: hooks ----------

func cmdHooks(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: houston hooks {install|check} [--dry-run]")
		return 2
	}
	fs := flag.NewFlagSet("hooks", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "print the resulting settings.json to stdout, don't write")
	_ = fs.Parse(args[1:])

	settingsPath, err := hook.SettingsPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	binary, _ := os.Executable()

	switch args[0] {
	case "install":
		out, err := hook.Install(settingsPath, binary, *dryRun)
		if err != nil {
			fmt.Fprintf(os.Stderr, "install: %v\n", err)
			return 1
		}
		if *dryRun {
			_, _ = os.Stdout.Write(out)
			return 0
		}
		fmt.Printf("wrote %s\n", settingsPath)
		return 0

	case "check":
		findings, err := hook.Check(settingsPath, binary)
		if err != nil {
			fmt.Fprintf(os.Stderr, "check: %v\n", err)
			return 1
		}
		missing := 0
		for _, f := range findings {
			mark := "ok"
			if !f.Installed {
				mark = "missing"
				missing++
			}
			fmt.Printf("  %-20s %-7s  %s\n", f.Event, mark, f.Target)
		}
		if missing > 0 {
			fmt.Fprintf(os.Stderr, "\n%d hook(s) not installed. Run: houston hooks install\n", missing)
			return 1
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown hooks subcommand: %q\n", args[0])
		return 2
	}
}

// ---------- subcommand: doctor ----------

func cmdDoctor(_ []string) int {
	rep, err := hook.Doctor(resolveStateDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: %v\n", err)
		return 1
	}
	hook.Print(os.Stdout, rep)
	for _, f := range rep.Findings {
		if !f.Installed {
			return 1
		}
	}
	if !rep.StateDirOK || !rep.LoopbackOK {
		return 1
	}
	return 0
}

// ---------- subcommand: launch-dispatcher ----------

// cmdLaunchDispatcher runs inside the tmux pane houston opened for a new
// dispatcher; on success it never returns.
func cmdLaunchDispatcher(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: houston launch-dispatcher <file>")
		return 1
	}
	err := server.ExecDispatcherLaunch(args[0])
	fmt.Fprintf(os.Stderr, "houston launch-dispatcher: %v\n", err)
	return 1
}

// ---------- default: web server ----------

func runServer() {
	addr := flag.String("addr", "127.0.0.1:9090", "HTTP listen address")
	statusDir := flag.String("status-dir", "", "Directory for hook status files")
	debug := flag.Bool("debug", false, "Enable debug logging")

	// OpenCode integration flags
	openCodeURL := flag.String("opencode-url", "", "OpenCode server URL (skip discovery)")
	noOpenCode := flag.Bool("no-opencode", false, "Disable OpenCode integration")

	noAuth := flag.Bool("no-auth", false, "disable API authentication (NOT recommended)")
	modeFlag := flag.String("mode", "auto", "auto|dispatcher|tmux: dispatcher mode needs dispatch and crew on PATH; auto picks")

	claudeMod := flag.Bool("claude-mod", true, "listen on <status-dir>/claude-mod.sock for the read-only Claude Code mod's records (default on; -claude-mod=false disables)")

	var hostnames stringList
	flag.Var(&hostnames, "hostname", "additional Host value to accept (repeatable; for reverse proxies or custom DNS)")

	var peers, peerTokenFiles stringList
	flag.Var(&peers, "peer", "peer houston to mirror read-only, NAME=URL (repeatable)")
	flag.Var(&peerTokenFiles, "peer-token-file", "token file for a peer, NAME=PATH (repeatable; default <status-dir>/peers/NAME.token)")

	var repoRoots stringList
	flag.Var(&repoRoots, "repo-root", "directory the repo registry and picker are confined to (repeatable; default $HOME/git)")

	transcribeURL := flag.String("transcribe-url", "", "OpenAI-compatible transcription endpoint dictation forwards clips to (https, or http to a loopback host; empty = Gemini dictation when a Gemini key is set and -gemini-transcribe-model is non-empty, else browser Web Speech)")
	transcribeModel := flag.String("transcribe-model", "whisper-1", "model name sent to the transcription endpoint")
	transcribeKeyFile := flag.String("transcribe-key-file", "", "file holding the transcription endpoint's bearer key (wins over $HOUSTON_TRANSCRIBE_KEY)")

	geminiKeyFile := flag.String("gemini-key-file", "", "file holding the Gemini API key (wins over $HOUSTON_GEMINI_KEY; no key = no narration)")
	geminiURL := flag.String("gemini-url", speech.DefaultURL, "Gemini Interactions endpoint (https, or http to a loopback host)")
	geminiTTSModel := flag.String("gemini-tts-model", "gemini-3.8-flash-lite-tts", "Gemini model that speaks replies")
	geminiTTSVoice := flag.String("gemini-tts-voice", "Sulafat", "Gemini prebuilt voice that speaks replies")
	geminiTTSVoiceGender := flag.String("gemini-tts-voice-gender", "", "grammatical gender of the speaking voice, f or m, stamped on Talk messages so the agent can refer to itself correctly (empty = looked up from -gemini-tts-voice, else unknown)")
	geminiTranscribeThinking := flag.String("gemini-transcribe-thinking", "low", "thinking level for Gemini dictation: minimal, low, medium or high; empty = the model default")
	geminiTranscribeModel := flag.String("gemini-transcribe-model", "gemini-4-hydrogen", "Gemini model that transcribes dictation when -transcribe-url is unset (empty = no Gemini dictation)")
	pronunciationsFile := flag.String("pronunciations-file", "", "file of `term = spoken` lines that override narration pronunciations (empty = built-in lexicon only; a malformed line fails startup)")
	superName := flag.String("super-name", "Garage", "the super agent's display name (1-32 characters)")

	flag.Parse()

	transcribeKey, err := server.LoadTranscribeKey(*transcribeKeyFile, os.Getenv("HOUSTON_TRANSCRIBE_KEY"))
	if err != nil {
		log.Fatalf("invalid transcribe key: %v", err)
	}
	geminiKey, err := server.LoadGeminiKey(*geminiKeyFile, os.Getenv("HOUSTON_GEMINI_KEY"))
	if err != nil {
		log.Fatalf("invalid gemini key: %v", err)
	}
	// Before the mode probe and anything else that spawns tmux, dispatch or
	// crew, so no child inherits either key.
	_ = os.Unsetenv("HOUSTON_TRANSCRIBE_KEY")
	_ = os.Unsetenv("HOUSTON_GEMINI_KEY")
	name, err := server.CheckSuperName(*superName)
	if err != nil {
		log.Fatalf("invalid -super-name: %v", err)
	}
	voiceGender, err := server.CheckVoiceGender(*geminiTTSVoiceGender, *geminiTTSVoice)
	if err != nil {
		log.Fatalf("invalid -gemini-tts-voice-gender: %v", err)
	}
	if err := server.CheckTranscribeThinking(*geminiTranscribeThinking); err != nil {
		log.Fatalf("invalid -gemini-transcribe-thinking: %v", err)
	}

	// Configure slog
	logLevel := slog.LevelInfo
	if *debug {
		logLevel = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: logLevel,
	})))
	slog.Info("narration voice", "voice", *geminiTTSVoice, "gender", voiceGender)
	if voiceGender == "" {
		slog.Warn("narration voice gender unknown; set -gemini-tts-voice-gender", "voice", *geminiTTSVoice)
	}

	requested, err := mode.Parse(*modeFlag)
	if err != nil {
		log.Fatalf("invalid -mode: %v", err)
	}
	m, why := mode.Resolve(context.Background(), requested, server.ModeProbe())
	slog.Info("houston mode", "mode", m, "requested", requested, "reason", why)

	if *statusDir == "" {
		*statusDir = resolveStateDir()
	}

	peerConfigs, err := peer.ParseFlags(peers, peerTokenFiles, *statusDir)
	if err != nil {
		log.Fatalf("invalid -peer: %v", err)
	}
	for _, c := range peerConfigs {
		slog.Info("peer", "name", c.Name, "url", c.URL)
	}
	if len(repoRoots) == 0 {
		if home, err := os.UserHomeDir(); err != nil {
			slog.Warn("no default repo root", "error", err)
		} else {
			repoRoots = stringList{filepath.Join(home, "git")}
		}
	}

	// Auto-detect terminal for font size control
	fontCtrl := terminal.NewFontController()
	if fontCtrl.Name() != "" {
		slog.Info("terminal font control", "terminal", fontCtrl.Name())
	}

	// Embed React SPA: strip the ui/dist prefix so the FS root is the dist dir.
	uiSubFS, err := fs.Sub(uiFS, "ui/dist")
	if err != nil {
		log.Fatalf("failed to create UI sub-filesystem: %v", err)
	}

	allowedOrigins := []string{}
	if *debug {
		// The Vite dev server proxies /api here; its Origin is preserved
		// through the proxy, so it has to be allowlisted explicitly.
		allowedOrigins = append(allowedOrigins, "http://localhost:5173")
	}
	if *noAuth {
		slog.Warn("API authentication is DISABLED; any page that can reach this port can drive your tmux panes")
	}

	var claudeModSocket string
	if *claudeMod {
		claudeModSocket = filepath.Join(*statusDir, "claude-mod.sock")
	}

	srv, err := server.New(server.Config{
		StatusDir:       *statusDir,
		FontController:  fontCtrl,
		OpenCodeEnabled: !*noOpenCode,
		OpenCodeURL:     *openCodeURL,
		UIFS:            uiSubFS,
		AuthEnabled:     !*noAuth,
		AllowedOrigins:  allowedOrigins,
		AllowedHosts:    hostnames,
		RepoRoots:       repoRoots,
		Mode:            m,
		Debug:           *debug,
		ClaudeModSocket: claudeModSocket,
		Peers:           peerConfigs,
		TranscribeURL:   *transcribeURL,
		TranscribeModel: *transcribeModel,
		TranscribeKey:   transcribeKey,

		GeminiURL:                *geminiURL,
		GeminiKey:                geminiKey,
		GeminiTTSModel:           *geminiTTSModel,
		GeminiTTSVoice:           *geminiTTSVoice,
		GeminiTTSVoiceGender:     voiceGender,
		GeminiTranscribeModel:    *geminiTranscribeModel,
		GeminiTranscribeThinking: *geminiTranscribeThinking,
		PronunciationsFile:       *pronunciationsFile,
		SuperName:                name,
	})
	if err != nil {
		log.Fatalf("failed to create server: %v", err)
	}

	fmt.Fprintf(os.Stderr, "houston starting on http://%s\n", *addr)
	fmt.Fprintf(os.Stderr, "status directory: %s\n", *statusDir)
	if !*noAuth {
		fmt.Fprintf(os.Stderr, "api token: %s (open the UI once to authorize this browser)\n",
			filepath.Join(*statusDir, "token"))
	}

	httpSrv := &http.Server{Addr: *addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-sigCtx.Done()
		stop() // a second signal kills the process instead of being swallowed
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			// SSE streams and WebSockets never go idle; cut them off.
			_ = httpSrv.Close()
		}
	}()

	err = httpSrv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		<-shutdownDone
	}
	if closeErr := srv.Close(); closeErr != nil {
		slog.Warn("server close", "err", closeErr)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// stringList collects repeated occurrences of a flag into a slice.
type stringList []string

func (l *stringList) String() string {
	return strings.Join(*l, ",")
}

func (l *stringList) Set(v string) error {
	*l = append(*l, v)
	return nil
}
