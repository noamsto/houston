// server/server.go
package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/noamsto/houston/agents"
	"github.com/noamsto/houston/agents/amp"
	"github.com/noamsto/houston/agents/claude"
	"github.com/noamsto/houston/agents/generic"
	"github.com/noamsto/houston/claudemod"
	"github.com/noamsto/houston/crewfeed"
	"github.com/noamsto/houston/crewview"
	"github.com/noamsto/houston/hub"
	"github.com/noamsto/houston/media"
	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/opencode"
	"github.com/noamsto/houston/parser"
	"github.com/noamsto/houston/peer"
	"github.com/noamsto/houston/push"
	"github.com/noamsto/houston/runs"
	"github.com/noamsto/houston/speech"
	"github.com/noamsto/houston/tmux"
)

// getAgentState gets state from the detected agent.
// For Amp: prefer terminal parsing (real-time status) over file-based state.
// For Claude: prefer file-based state, with terminal fallback for choices.
func getAgentState(agent agents.Agent, panePath, terminalOutput string) parser.Result {
	if agent == nil {
		return parser.Result{Type: parser.TypeIdle}
	}

	// For Amp, always use terminal parsing as it shows real-time status
	// (thread files only update when messages complete, not during streaming)
	if agent.Type() == agents.AgentAmp {
		return agent.ParseOutput(terminalOutput).Result
	}

	// For Claude, try file-based state first for richer info
	if panePath != "" {
		state, err := agent.GetStateFromFiles(panePath)
		if err == nil {
			// Check if waiting for permission and use terminal for choices
			if agent.Type() == agents.AgentClaudeCode {
				if state.Result.Type == parser.TypeQuestion {
					terminalResult := parser.Parse(terminalOutput)
					if terminalResult.Type == parser.TypeChoice && len(terminalResult.Choices) > 0 {
						slog.Debug("Using terminal choices for permission", "choices", len(terminalResult.Choices))
						return terminalResult
					}
				}
			}
			return state.Result
		}
		slog.Debug("Agent file state unavailable, using terminal parser", "agent", agent.Type(), "error", err)
	}

	// Fallback: parse terminal output
	return agent.ParseOutput(terminalOutput).Result
}

type Server struct {
	mode       mode.Mode
	tmux       *tmux.Client
	controlMgr *tmux.ControlManager
	registry   *agents.Registry
	font       FontController
	uiFS       fs.FS // embedded React SPA

	// OpenCode integration
	ocDiscovery *opencode.Discovery
	ocManager   *opencode.Manager
	// ocScanDone/ocRefreshDone close once the OpenCode background scan/
	// refresh goroutines have exited. Nil when OpenCode isn't enabled.
	ocScanDone    <-chan struct{}
	ocRefreshDone <-chan struct{}

	// Agent-card hub (new) — aggregates hook state + transcript tails.
	hub *hub.Hub

	// runs composes the hook, tmux and crew sources into one Run per key.
	runs     *runs.Registry
	runPanes runPaneOps
	// answerPoll and answerWait override how often and how long an answer
	// waits for the pane to reach its next step, when non-zero. answerLocks
	// holds one *sync.Mutex per pane target, so two answers never interleave
	// keys in one pane.
	answerPoll  time.Duration
	answerWait  time.Duration
	answerLocks sync.Map

	// chat serves a run's chat transcript; the hub in production. chatPing
	// and chatCheck override the stream's keep-alive and session-check
	// intervals when non-zero; runsPing does the same for the runs stream's
	// keep-alive.
	chat      chatSource
	chatPing  time.Duration
	chatCheck time.Duration
	runsPing  time.Duration

	// crewFeed tails each crew bus for the dispatcher's activity feed. nil in
	// tmux mode, which has no crew bus.
	crewFeed *crewfeed.Store

	// crewFeedPing and crewFeedCheck override the feed stream's keep-alive
	// and re-read intervals when non-zero.
	crewFeedPing  time.Duration
	crewFeedCheck time.Duration

	// replyRunner delivers a crew answer. It exists so a test can observe that
	// no command ran, which no assertion about the response alone can prove.
	replyRunner replyRunner

	// crewPath is the crew binary, resolved once at startup over the tmux
	// server's PATH ahead of houston's, the same search mode resolution used;
	// never logged.
	crewPath string
	// crewCLI runs crew for the reads and writes houston leaves to it (the
	// bus events, `crew init`, `crew crews`); a field so tests fake it. nil in
	// tmux mode.
	crewCLI crewview.Runner

	// crewViews holds crew's current view per bus, the only source of a crew
	// action's argv; nil until wired, which the action route answers 503.
	// crewRunner runs one crew action, a field so a test can observe what ran.
	crewViews crewViewer
	// crewViewManager is crewViews when it is the real manager (dispatcher
	// mode); Close stops its streams.
	crewViewManager *crewview.Manager
	crewRunner      func(ctx context.Context, crewPath string, x crewExec) crewResult
	// ops caches the Crew and Usage tabs' crew reads (handleOps).
	ops opsCache

	// wsTmux lists the raw window/pane options the dispatch repo picker and
	// the dispatcher launcher read. Narrow enough to fake in tests.
	wsTmux workspaceLister

	// dispatchRunner launches a worker via the dispatch CLI. A field, like
	// replyRunner, so a test can observe the resolved argv/env/dir without
	// running a real command.
	dispatchRunner dispatchRunner
	// dispatchRepos computes the known-repo set fresh per request. A field so
	// tests can fake it without a real tmux server or git checkout.
	dispatchRepos func() ([]dispatchRepo, error)
	// repoReg is the persisted half of the known-repo set; dispatchEngines
	// lists the engines the host's dispatch can launch.
	repoReg         *repoRegistry
	dispatchEngines func(ctx context.Context, serverPath string) ([]string, error)
	// dispatchModels reads dispatch's tier map; see dispatchModelSet.
	dispatchModels func(ctx context.Context, serverPath string) (dispatchModelSet, error)
	// dispatchAttach reports whether the host's dispatch supports --attach.
	dispatchAttach func(ctx context.Context, serverPath string) (bool, error)
	// dispatchSlot caps in-flight dispatches at one: dispatch mutates the
	// repo (worktrees, branches, the crew bus, GitHub issues), and running
	// two at once against one repo is not something it is designed for.
	dispatchSlot    chan struct{}
	dispatchTimeout time.Duration

	// tmuxRun and launchCommonDir are the dispatcher launch's outside
	// world, fields so tests run it without tmux or git.
	tmuxRun         tmuxRunner
	launchCommonDir func(root string) (string, error)
	// houstonExe is what tmux runs as the wrapper; launchDir holds the
	// launch files it reads.
	houstonExe string
	launchDir  string
	// attachDir holds each dispatcher launch's uploaded images.
	attachDir string
	// mediaDir is aeye's images dir (<status dir>/images), resolved once at
	// startup: a run's media listing reads <mediaDir>/<key>.jsonl and serves
	// diagram renders from <mediaDir>/diagrams/. "" skips the manifest
	// source, which is what a Server built by hand (a test literal) has.
	mediaDir string
	// mediaCache is the process-lifetime listing cache in front of the media
	// package, so a gallery of N thumbnails parses one transcript once. It lives
	// as long as the Server; a nil cache serves no media at all.
	mediaCache *media.Cache
	// mediaBeforeOpen is nil in production. A test sets it to swap the file
	// between media.Resolve's judgement and the open, proving that the open
	// judges the descriptor it holds — identity included — rather than a path
	// that was judged a moment earlier.
	mediaBeforeOpen func(path string)
	// launchSlot caps in-flight dispatcher launches at one, separately from
	// dispatchSlot so a 120 s worker dispatch doesn't block a launch.
	launchSlot  chan struct{}
	launchCheck time.Duration
	launchPoll  time.Duration
	// launcherArgv reads a running dispatcher's argv and launcherFound looks
	// for the launcher on the tmux server's PATH: a restart's outside world,
	// fields so tests replace it.
	launcherArgv  func(pid int) ([]string, bool)
	launcherFound func(serverPath string) bool
	// pidAlive reports whether a restart's old dispatcher pid still runs.
	pidAlive func(pid int) bool
	// restartSlack is a restart's await past launchCheck after the kill: the
	// old dispatcher dies on its pane's hangup within milliseconds, so this
	// only covers a slow exit.
	restartSlack time.Duration

	auth  *authGate
	hosts *hostGate

	debug bool

	// transcribe forwards dictation clips to the configured endpoint; nil
	// when none is configured.
	transcribe transcribeBackend

	// superName is the super agent's display name; empty when none is set.
	superName string

	// speech narrates assistant messages; nil when none is configured.
	speech *speech.Narrator

	// pushes is the Web Push state — the VAPID pair and the subscription list,
	// both under the status dir. pushSender delivers a push to every
	// subscription that wants the trigger; it reads the store per send, so a
	// subscription added or pruned between sends needs no restart.
	pushes     *push.Store
	pushSender push.Sender

	// presence tracks the houston clients that are visible right now; the
	// notifier holds a push while one is. The tracker is nil-safe, so a
	// Server literal built by a test needs no wiring.
	presence *presenceTracker

	// notifier watches the run registry and pushes (a) a reply after the
	// owner's own message and (b) a needs-you episode. It runs on sourcesWG, so
	// Close waits for it; nil when push is unavailable.
	notifier *notifier

	// voiceGender is the speaking voice's grammatical gender, "f" or "m";
	// empty means unknown.
	voiceGender string
	// Background goroutines started by New run on ctx; Close cancels it and
	// waits for them.
	cancel    context.CancelFunc
	sourcesWG sync.WaitGroup // hub + run sources: the deltas producers
	pumpDone  chan struct{}
	deltas    chan runs.Delta
	closeOnce sync.Once
	closeErr  error

	claudeModStore *claudemod.Store
	claudeMod      *claudemod.Server

	// instance identifies this process on its runs stream, so a peer list
	// that names this houston is recognised as self.
	instance string
	peers    []*peer.Source
	// peerWSPing, peerWSPongWait and peerWSWriteWait override the forwarded
	// terminal's browser-hop keep-alive and deadlines when non-zero.
	peerWSPing      time.Duration
	peerWSPongWait  time.Duration
	peerWSWriteWait time.Duration
}

// closeTimeout bounds how long Close waits for background goroutines that
// are mid-exec (tmux, git) and only notice cancellation when the call returns.
const closeTimeout = 10 * time.Second

// workspaceLister is the tmux window/pane surface dispatch reads — narrow
// enough to fake in tests without shelling out to a real tmux server.
type workspaceLister interface {
	ListWindowOptions() ([]tmux.WindowOptions, error)
	ListPaneOptions() ([]tmux.PaneOptions, error)
}

// FontController controls terminal font size.
type FontController interface {
	Increase() error
	Decrease() error
	Reset() error
	Name() string
}

type Config struct {
	StatusDir      string
	FontController FontController

	// OpenCode configuration
	OpenCodeEnabled bool   // Enable OpenCode integration
	OpenCodeURL     string // Static URL (if set, skip discovery)
	OpenCodePorts   []int  // Ports to scan (default: 4096-4100)

	// UIFS is the embedded React SPA filesystem.
	UIFS fs.FS

	// AuthEnabled gates /api/ behind the state-dir token. Disabled only by
	// an explicit -no-auth.
	AuthEnabled bool
	// AllowedOrigins are extra origins permitted beyond same-origin, e.g. the
	// Vite dev server.
	AllowedOrigins []string
	// AllowedHosts are extra Host values this server answers to, beyond what
	// it can derive about itself (loopback, hostname, Tailscale addresses).
	// For reverse proxies or custom DNS.
	AllowedHosts []string

	// RepoRoots confine which directories the repo registry accepts.
	RepoRoots []string

	// Mode is Dispatcher or Tmux, resolved by the caller; New rejects
	// anything else.
	Mode mode.Mode

	// Debug registers /api/debug/pprof/ behind the auth and host gates.
	Debug bool

	// ClaudeModSocket is the Unix socket the Claude Code mod posts its records
	// to. Empty disables the listener, the store and /api/debug/claude-mod. A
	// listen failure is logged and houston runs on hooks alone.
	ClaudeModSocket string

	// Peers are the houstons whose local runs are mirrored read-only.
	Peers []peer.Config

	// TranscribeURL is the OpenAI-compatible transcription endpoint dictation
	// forwards clips to; empty disables the route and the browser falls back
	// to Web Speech. TranscribeModel is sent as the multipart model field and
	// TranscribeKey, when set, as the bearer token.
	TranscribeURL   string
	TranscribeModel string
	TranscribeKey   string

	// GeminiKey turns on narration, and dictation through Gemini unless
	// TranscribeURL is set or GeminiTranscribeModel is empty. GeminiURL is the
	// Interactions endpoint; GeminiTTSModel and GeminiTTSVoice pick the spoken
	// voice, and GeminiTTSVoiceGender is that voice's grammatical gender ("f"
	// or "m", empty for unknown) which Talk stamps on the messages it sends.
	// Empty GeminiKey disables all of it. SuperName is the super agent's
	// display name.
	GeminiURL             string
	GeminiKey             string
	GeminiTTSModel        string
	GeminiTTSVoice        string
	GeminiTTSVoiceGender  string
	GeminiTranscribeModel string
	// GeminiTranscribeThinking is the thinking_level for Gemini dictation;
	// empty leaves the model default.
	GeminiTranscribeThinking string
	// PronunciationsFile is an optional path of a `term = spoken` file;
	// entries override the built-in lexicon. Empty means built-ins only.
	PronunciationsFile string
	SuperName          string
}

func New(cfg Config) (*Server, error) {
	if cfg.Mode != mode.Dispatcher && cfg.Mode != mode.Tmux {
		return nil, fmt.Errorf("server: mode must be resolved, got %q", cfg.Mode)
	}
	var instance [16]byte
	if _, err := rand.Read(instance[:]); err != nil {
		return nil, fmt.Errorf("instance id: %w", err)
	}

	transcribe, narrator, err := voiceBackends(cfg)
	if err != nil {
		return nil, err
	}

	// Push state is loaded before anything starts: a corrupt vapid.json must
	// fail New with no goroutine to shut down. It is fatal rather than
	// regenerated, because a new VAPID pair invalidates every stored
	// subscription.
	pushes, err := push.Open(cfg.StatusDir)
	if err != nil {
		return nil, err
	}

	registry := agents.NewRegistry(
		claude.New(),
		amp.New(),
		generic.New(), // Must be last (fallback)
	)

	ctx, cancel := context.WithCancel(context.Background())
	tmuxClient := tmux.NewClient()
	repoReg := newRepoRegistry(filepath.Join(cfg.StatusDir, "repos.json"), resolveRepoRoots(cfg.RepoRoots), gitCommonDir)
	launchDir := filepath.Join(cfg.StatusDir, dispatcherLaunchDirName)
	sweepLaunchDir(launchDir)
	attachDir := filepath.Join(cfg.StatusDir, "attachments")
	sweepAttachmentDir(attachDir)
	mediaDir := mediaImagesDir()
	houstonExe, err := os.Executable()
	if err != nil {
		slog.Warn("dispatcher launch unavailable: cannot resolve houston's executable", "error", err)
	}

	var modStore *claudemod.Store
	var modSrv *claudemod.Server
	if cfg.ClaudeModSocket != "" {
		store := claudemod.NewStore()
		srv, err := claudemod.Listen(cfg.ClaudeModSocket, store)
		if err != nil {
			slog.Warn("claude mod socket unavailable, using hooks only", "error", err)
		} else {
			modStore, modSrv = store, srv
		}
	}

	crewPath := "crew"
	var views *crewview.Manager
	if cfg.Mode == mode.Dispatcher {
		pathCtx, pathCancel := context.WithTimeout(ctx, 5*time.Second)
		sp, err := serverGlobalPath(pathCtx, execTmux)
		pathCancel()
		if err != nil {
			sp = ""
		}
		crewPath = resolveCrew(sp)
		views = crewview.NewManager(ctx, crewPath)
	}

	s := &Server{
		instance:        hex.EncodeToString(instance[:]),
		mode:            cfg.Mode,
		cancel:          cancel,
		pumpDone:        make(chan struct{}),
		tmux:            tmuxClient,
		controlMgr:      tmux.NewControlManager(),
		registry:        registry,
		font:            cfg.FontController,
		uiFS:            cfg.UIFS,
		hub:             hub.NewWithOptions(cfg.StatusDir, hub.Options{Mod: modStore}, slog.Default()),
		replyRunner:     crewReplyRunner(crewPath),
		crewPath:        crewPath,
		crewCLI:         crewCLIFor(cfg.Mode, crewPath),
		crewRunner:      runCrew,
		wsTmux:          tmuxClient,
		runPanes:        tmuxClient,
		dispatchRunner:  execDispatch,
		repoReg:         repoReg,
		dispatchEngines: execDispatchEngines,
		dispatchModels:  execDispatchModels,
		dispatchAttach:  execDispatchAttach,
		dispatchSlot:    make(chan struct{}, 1),
		dispatchTimeout: dispatchTimeout,
		tmuxRun:         execTmux,
		launchCommonDir: gitCommonDir,
		houstonExe:      houstonExe,
		launchDir:       launchDir,
		attachDir:       attachDir,
		mediaDir:        mediaDir,
		mediaCache:      media.NewCache(5*time.Second, 32, time.Now),
		launchSlot:      make(chan struct{}, 1),
		launchCheck:     3 * time.Second,
		launchPoll:      200 * time.Millisecond,
		launcherArgv:    readLauncherArgv,
		launcherFound:   func(p string) bool { return mode.OnPath("dispatcher", p) },
		pidAlive:        processAlive,
		restartSlack:    5 * time.Second,
		debug:           cfg.Debug,
		transcribe:      transcribe,
		speech:          narrator,
		superName:       cfg.SuperName,
		voiceGender:     cfg.GeminiTTSVoiceGender,

		claudeModStore: modStore,
		claudeMod:      modSrv,

		pushes:     pushes,
		pushSender: push.NewWebPushSender(pushes),

		presence: newPresenceTracker(),
	}
	s.chat = s.hub
	s.dispatchRepos = func() ([]dispatchRepo, error) {
		return listDispatchRepos(tmuxClient, gitCommonDir, repoReg.ValidPaths(), s.repoCrews)
	}
	if cfg.Mode != mode.Tmux {
		s.crewFeed = crewfeed.NewStore()
	}

	// Run the hub in the background. It watches <status-dir>/claude/ and the
	// transcripts referenced from hook state files.
	s.sourcesWG.Go(func() {
		if err := s.hub.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("agent hub stopped", "err", err)
		}
	})

	reg := runs.NewRegistry(runs.Order(cfg.Mode))
	s.runs = reg

	// The notifier subscribes before it primes, exactly like the runs stream, so
	// a restart cannot replay an episode that was already in progress. It runs
	// on sourcesWG because prune-on-410 writes under the status dir, and Close's
	// contract is that nothing writes there once that WaitGroup is waited.
	if s.pushSender != nil {
		s.notifier = newNotifier(reg, s.pushSender, s.presence, s.superName)
		if cfg.Mode != mode.Tmux {
			s.notifier.awaitSource = "crew"
		}
		s.sourcesWG.Go(func() { s.notifier.run(ctx) })
	}

	deltas := make(chan runs.Delta, 256)
	s.deltas = deltas
	go func() {
		defer close(s.pumpDone)
		for d := range deltas {
			reg.Apply(d)
		}
	}()

	if views != nil {
		s.crewViews = views
		s.crewViewManager = views
	}
	for _, src := range runSources(cfg.Mode, s.hub, tmuxClient, s.controlMgr, s.crewFeed, views, s.crewCLI) {
		s.sourcesWG.Add(1)
		go func(src runs.Source) {
			defer s.sourcesWG.Done()
			if err := src.Run(ctx, deltas); err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("run source stopped", "source", src.Name(), "error", err)
			}
		}(src)
	}

	for _, pc := range cfg.Peers {
		src := peer.New(pc, peer.Options{Self: s.instance, Caps: forwardCaps(cfg.Mode, cfg.AuthEnabled)})
		s.peers = append(s.peers, src)
		s.sourcesWG.Go(func() {
			if err := src.Run(ctx, deltas); err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("run source stopped", "source", src.Name(), "error", err)
			}
		})
	}

	// Initialize OpenCode integration if enabled
	if cfg.OpenCodeEnabled {
		var opts []opencode.DiscoveryOption
		if cfg.OpenCodeURL != "" {
			opts = append(opts, opencode.WithStaticURL(cfg.OpenCodeURL))
		}
		if len(cfg.OpenCodePorts) > 0 {
			opts = append(opts, opencode.WithPorts(cfg.OpenCodePorts))
		}

		s.ocDiscovery = opencode.NewDiscovery(opts...)
		s.ocManager = opencode.NewManager(s.ocDiscovery)

		// Do initial scan synchronously
		if cfg.OpenCodeURL != "" {
			slog.Info("OpenCode scanning", "url", cfg.OpenCodeURL)
		} else {
			slog.Info("OpenCode scanning", "ports", "4096-4100")
		}
		servers := s.ocDiscovery.Scan(ctx)
		if len(servers) > 0 {
			slog.Info("OpenCode servers found", "count", len(servers))
		} else {
			slog.Info("OpenCode no servers found (will keep scanning)")
		}

		// Start background discovery
		s.ocScanDone = s.ocDiscovery.StartBackgroundScan(ctx, 30*time.Second)
		s.ocRefreshDone = s.ocManager.StartBackgroundRefresh(ctx, 10*time.Second)
	}

	gate := &authGate{enabled: cfg.AuthEnabled, allowedOrigins: cfg.AllowedOrigins}
	if cfg.AuthEnabled {
		tok, err := LoadOrCreateToken(cfg.StatusDir)
		if err != nil {
			_ = s.Close()
			return nil, fmt.Errorf("api token: %w", err)
		}
		gate.token = tok
	}
	s.auth = gate
	s.hosts = deriveHosts(cfg.AllowedHosts, cfg.AllowedOrigins)

	return s, nil
}

// runSources lists the run sources for m in the registry's layer order; tmux
// mode has no crew bus. The crew source advances feed on every tick.
func runSources(m mode.Mode, h *hub.Hub, c *tmux.Client, cm *tmux.ControlManager, feed *crewfeed.Store, views *crewview.Manager, crewRun crewview.Runner) []runs.Source {
	srcs := []runs.Source{
		runs.NewHookSource(h, c),
		runs.NewTmuxSource(c, 2*time.Second, m),
	}
	if m != mode.Tmux {
		src := runs.NewCrewSource(c, h, feed, views, 3*time.Second)
		if crewRun != nil {
			src.WithCrew(crewRun)
		}
		srcs = append(srcs, src)
	}
	return append(srcs, runs.NewConnectionSource(cm, c, 2*time.Second))
}

// Close stops every background goroutine New started and waits for them, so
// nothing is still writing under StatusDir once it returns. Safe to call more
// than once.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.cancel()

		if s.speech != nil {
			s.speech.Close()
		}

		var modErr error
		if s.claudeMod != nil {
			modErr = s.claudeMod.Close()
		}

		stopped := make(chan struct{})
		go func() {
			s.sourcesWG.Wait()
			// Every producer has returned, so nothing can send on deltas.
			close(s.deltas)
			<-s.pumpDone

			// No source can Ensure a stream any more.
			if s.crewViewManager != nil {
				s.crewViewManager.Close()
			}

			if s.ocScanDone != nil {
				<-s.ocScanDone
			}
			if s.ocRefreshDone != nil {
				<-s.ocRefreshDone
			}

			// Goroutines have stopped; now close what they depended on.
			s.controlMgr.Close()
			if s.ocManager != nil {
				s.ocManager.Close()
			}

			close(stopped)
		}()

		select {
		case <-stopped:
		case <-time.After(closeTimeout):
			s.closeErr = errors.New("server: background goroutines did not stop in time")
		}
		s.closeErr = errors.Join(s.closeErr, modErr)
	})
	return s.closeErr
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	if s.uiFS != nil {
		mux.Handle("/", SPAHandler(s.uiFS, s.auth))
	}

	// JSON API routes (always available)
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/api/opencode/sessions", s.handleAPIOpenCodeSessions)
	apiMux.HandleFunc("/api/opencode/session/", s.handleAPIOpenCodeSession)
	apiMux.HandleFunc("/api/runs", s.handleRunsSnapshot)
	apiMux.HandleFunc("/api/runs/stream", s.handleRunsStream)
	// A peer run id on a run-addressed route is forwarded to its peer (peerOr).
	apiMux.HandleFunc("GET /api/runs/{id}/terminal", s.peerOr(fwdTerminal, s.handleRunTerminal))
	apiMux.HandleFunc("POST /api/runs/{id}/input", s.peerOr(fwdInput, s.handleRunInput))
	apiMux.HandleFunc("POST /api/runs/{id}/model", s.peerOr(fwdModel, s.handleRunModel))
	apiMux.HandleFunc("POST /api/runs/{id}/send-now", s.peerOr(fwdSendNow, s.handleRunSendNow))
	apiMux.HandleFunc("POST /api/runs/{id}/answer", s.peerOr(fwdAnswer, s.handleRunAnswer))
	apiMux.HandleFunc("GET /api/runs/{id}/prompt", s.peerOr(fwdPrompt, s.handleRunPrompt))
	apiMux.HandleFunc("GET /api/runs/{id}/pending-input", s.peerOr(fwdPendingInput, s.handleRunPendingInput))
	apiMux.HandleFunc("GET /api/runs/{id}/chat", s.peerOr(fwdChat, s.handleRunChat))
	apiMux.HandleFunc("GET /api/runs/{id}/chat/stream", s.peerOr(fwdChatStream, s.handleRunChatStream))
	apiMux.HandleFunc("GET /api/runs/{id}/chat/tool/{callId}", s.peerOr(fwdChatTool, s.handleRunChatTool))
	apiMux.HandleFunc("GET /api/runs/{id}/media", s.peerOr(fwdMedia, s.handleRunMedia))
	apiMux.HandleFunc("GET /api/runs/{id}/media/{mediaId}/{variant}", s.peerOr(fwdMediaFile, s.handleRunMediaFile))
	apiMux.HandleFunc("GET /api/mode", s.handleMode)
	// The running build is this houston's own, so it is never forwarded to a peer.
	apiMux.HandleFunc("GET /api/build", s.handleBuild)
	apiMux.HandleFunc("GET /api/hosts", s.handleHosts)
	apiMux.HandleFunc("GET /api/transcribe", s.handleTranscribeInfo)
	apiMux.HandleFunc("POST /api/transcribe", s.handleTranscribe)
	apiMux.HandleFunc("GET /api/speech", s.handleSpeechInfo)
	apiMux.HandleFunc("GET /api/runs/{id}/chat/speech", localOnlyRun(s.handleRunChatSpeech))
	// Web Push is local only — the subscription belongs to the browser that
	// subscribed to this houston, so these are never forwarded to a peer.
	apiMux.HandleFunc("GET /api/push/vapid", s.handlePushVapid)
	apiMux.HandleFunc("POST /api/push/subscribe", s.handlePushSubscribe)
	apiMux.HandleFunc("DELETE /api/push/subscribe", s.handlePushUnsubscribe)
	// Presence is the visible-client heartbeat, local like the push routes: a
	// browser suppresses only the pushes this houston would send it.
	apiMux.HandleFunc("POST /api/presence", s.handlePresence)
	// Tmux mode leaves the command-executing routes (crew reply, dispatch,
	// launch, repo registry) unregistered, so they 404.
	if s.mode != mode.Tmux {
		apiMux.HandleFunc("POST /api/runs/{id}/reply", s.peerOr(fwdReply, s.handleRunReply))
		apiMux.HandleFunc("POST /api/runs/{id}/crew/action", localOnlyRun(s.handleRunCrewAction))
		apiMux.HandleFunc("POST /api/runs/{id}/restart", s.peerOr(fwdRestart, s.handleRunRestart))
		apiMux.HandleFunc("POST /api/runs/{id}/close", s.peerOr(fwdClose, s.handleRunClose))
		apiMux.HandleFunc("GET /api/runs/{id}/crew/feed", s.peerOr(fwdCrewFeed, s.handleRunCrewFeed))
		apiMux.HandleFunc("GET /api/runs/{id}/crew/feed/stream", s.peerOr(fwdCrewFeedStream, s.handleRunCrewFeedStream))
		apiMux.HandleFunc("POST /api/dispatch", s.handleDispatch)
		apiMux.HandleFunc("GET /api/dispatch/options", s.handleDispatchOptions)
		apiMux.HandleFunc("POST /api/dispatch/dispatcher", s.handleDispatcherLaunch)
		apiMux.HandleFunc("GET /api/repos", s.handleReposList)
		apiMux.HandleFunc("POST /api/repos", s.handleReposAdd)
		apiMux.HandleFunc("DELETE /api/repos", s.handleReposRemove)
		apiMux.HandleFunc("GET /api/repos/candidates", s.handleRepoCandidates)
		// Local only: quota, capacity and policies are this machine's.
		apiMux.HandleFunc("GET /api/ops/{section}", s.handleOps)
		// Forwarded to that peer; a path prefix rather than ?host= so a route
		// left unwired 404s instead of acting on this machine.
		apiMux.HandleFunc("GET /api/hosts/{host}/dispatch/options", s.forwardHost(fwdHostOptions))
		apiMux.HandleFunc("POST /api/hosts/{host}/dispatch", s.forwardHost(fwdHostDispatch))
		apiMux.HandleFunc("POST /api/hosts/{host}/dispatch/dispatcher", s.forwardHost(fwdHostDispatcher))
		apiMux.HandleFunc("GET /api/hosts/{host}/repos", s.forwardHost(fwdHostRepos))
		apiMux.HandleFunc("POST /api/hosts/{host}/repos", s.forwardHost(fwdHostReposAdd))
		apiMux.HandleFunc("DELETE /api/hosts/{host}/repos", s.forwardHost(fwdHostReposRemove))
		apiMux.HandleFunc("GET /api/hosts/{host}/repos/candidates", s.forwardHost(fwdHostCandidates))
	}
	if s.claudeModStore != nil {
		apiMux.HandleFunc("GET /api/debug/claude-mod", s.handleClaudeMod)
	}
	if s.debug {
		pm := http.NewServeMux()
		pm.HandleFunc("/debug/pprof/", pprof.Index)
		pm.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		pm.HandleFunc("/debug/pprof/profile", pprof.Profile)
		pm.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		pm.HandleFunc("/debug/pprof/trace", pprof.Trace)
		apiMux.Handle("/api/debug/pprof/", http.StripPrefix("/api", pm))
	}
	mux.Handle("/api/", s.auth.middleware(apiMux))

	// The host gate wraps everything, including "/", so a rebound domain is
	// never handed the token via SPAHandler's setCookie.
	return s.hosts.middleware(mux)
}

// SPAHandler serves the embedded SPA, falling back to index.html for
// client-side routing. Every response to a loopback connection issues the auth
// cookie, which is how the browser comes to hold a token it can send on
// same-origin fetch, EventSource and WebSocket calls. Other connections get the
// page without it: the host gate admits the Tailscale names, so it cannot keep
// a network client from loading the page. It must also stay inside the host
// gate: served to an unrecognised Host, it would hand the token to a rebound
// attacker.
func SPAHandler(uiFS fs.FS, auth *authGate) http.Handler {
	var fileServer http.Handler
	if uiFS != nil {
		fileServer = http.FileServer(http.FS(uiFS))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLoopbackConn(r) {
			auth.setCookie(w)
		}
		if fileServer == nil {
			w.WriteHeader(http.StatusOK)
			return
		}

		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}
		if _, err := fs.Stat(uiFS, path); err == nil {
			if strings.HasSuffix(path, ".webmanifest") {
				// Go's mime table does not know the extension on every host (the
				// builtin table never does; a system table may), and a manifest
				// served as a generic type is not treated as a web app manifest.
				w.Header().Set("Content-Type", "application/manifest+json")
			}
			// Without a cache header Safari caches the shell heuristically; a
			// home-screen app then keeps showing the previous deploy. The shell,
			// the manifest and the service worker are revalidated on every load,
			// while Vite content-hashes the /assets/ names, so those never change
			// under a given URL. Anything else keeps the default (no header).
			switch {
			case path == "index.html", path == "manifest.webmanifest", path == "sw.js":
				w.Header().Set("Cache-Control", "no-cache")
			case strings.HasPrefix(path, "assets/"):
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// The fallback is the shell too, and must not be cached either.
		w.Header().Set("Cache-Control", "no-cache")
		r.URL.Path = "/"
		fileServer.ServeHTTP(w, r)
	})
}

type imageUpload struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Data string `json:"data"` // base64 encoded
}

// safeImageName reduces an upload's name to at most 64 bytes of
// [A-Za-z0-9._-] that never starts with "-" or ".". The temp path is typed
// into an agent's prompt, so it must carry no control characters or spaces.
func safeImageName(name string) string {
	var b strings.Builder
	for _, r := range filepath.Base(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := b.String()

	stem, ext := s, filepath.Ext(s)
	if len(ext) >= 2 && len(ext) <= 9 && len(ext) < len(s) {
		stem = s[:len(s)-len(ext)]
	} else {
		ext = ""
	}
	if limit := 64 - len(ext); len(stem) > limit {
		stem = stem[:limit]
	}

	rest := strings.TrimLeft(stem, "-.")
	return strings.Repeat("_", len(stem)-len(rest)) + rest + ext
}

// saveImages writes each upload to /tmp and schedules its removal after an
// hour. On failure it removes whatever it already wrote and returns the HTTP
// status and message to report.
func saveImages(images []imageUpload) (paths []string, status int, err error) {
	var tmpFiles []string
	var cleanupOnError []string

	for i, img := range images {
		// Decode base64 image
		imageData, err := base64.StdEncoding.DecodeString(img.Data)
		if err != nil {
			slog.Error("failed to decode base64 image", "error", err, "index", i)
			// Clean up any files created so far on error
			for _, f := range cleanupOnError {
				_ = os.Remove(f)
			}
			return nil, http.StatusBadRequest, fmt.Errorf("invalid image data at index %d", i)
		}

		// Write image to temp file with sanitized filename
		tmpFile, err := os.CreateTemp("/tmp", "houston-*-"+safeImageName(img.Name))
		if err != nil {
			slog.Error("failed to create temp file", "error", err, "index", i)
			// Clean up any files created so far on error
			for _, f := range cleanupOnError {
				_ = os.Remove(f)
			}
			return nil, http.StatusInternalServerError, errors.New("failed to save image")
		}

		if _, err := tmpFile.Write(imageData); err != nil {
			slog.Error("failed to write image", "error", err, "index", i)
			_ = tmpFile.Close()
			_ = os.Remove(tmpFile.Name())
			// Clean up any files created so far on error
			for _, f := range cleanupOnError {
				_ = os.Remove(f)
			}
			return nil, http.StatusInternalServerError, errors.New("failed to save image")
		}
		_ = tmpFile.Close()

		tmpFiles = append(tmpFiles, tmpFile.Name())
		cleanupOnError = append(cleanupOnError, tmpFile.Name())
	}

	// Clean up temp files after 1 hour (gives user time to reference them)
	for _, f := range tmpFiles {
		path := f
		time.AfterFunc(1*time.Hour, func() {
			_ = os.Remove(path)
		})
	}
	return tmpFiles, 0, nil
}

// OpenCode handlers

func (s *Server) buildOpenCodeData(ctx context.Context) OpenCodeData {
	states := s.ocManager.GetAllSessions(ctx)
	servers := s.ocDiscovery.GetServers()

	// Initialize slices to empty (not nil) so JSON serializes as [] not null.
	data := OpenCodeData{
		NeedsAttention: []OpenCodeSession{},
		Active:         []OpenCodeSession{},
		Idle:           []OpenCodeSession{},
		Servers:        servers,
	}

	for _, state := range states {
		ocSession := OpenCodeSession{
			State: state,
		}

		// Determine status category
		switch state.Status {
		case "error":
			ocSession.NeedsAttention = true
			data.NeedsAttention = append(data.NeedsAttention, ocSession)
		case "busy":
			ocSession.IsWorking = true
			data.Active = append(data.Active, ocSession)
		default:
			// Check if there are active todos that might need attention
			if state.ActiveTodos > 0 {
				data.Active = append(data.Active, ocSession)
			} else {
				data.Idle = append(data.Idle, ocSession)
			}
		}
	}

	return data
}

func (s *Server) handleOpenCodeSession(w http.ResponseWriter, r *http.Request) {
	if s.ocManager == nil {
		http.Error(w, "OpenCode integration not enabled", http.StatusNotImplemented)
		return
	}

	// Parse path: /opencode/session/{serverURL}/{sessionID}/action
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/opencode/session/")
	parts := strings.SplitN(path, "/", 3)

	if len(parts) < 2 {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}

	serverURL, err := url.PathUnescape(parts[0])
	if err != nil {
		http.Error(w, "invalid server URL", http.StatusBadRequest)
		return
	}
	sessionID, err := url.PathUnescape(parts[1])
	if err != nil {
		http.Error(w, "invalid session ID", http.StatusBadRequest)
		return
	}
	if !opencode.ValidSessionID(sessionID) {
		http.Error(w, "invalid session ID", http.StatusBadRequest)
		return
	}

	// Handle actions
	if len(parts) == 3 {
		action := parts[2]
		switch action {
		case "send":
			s.handleOpenCodeSend(w, r, serverURL, sessionID)
		case "abort":
			s.handleOpenCodeAbort(w, r, serverURL, sessionID)
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
		}
		return
	}

	// Get session details
	state, err := s.ocManager.GetSessionDetails(r.Context(), serverURL, sessionID)
	if err != nil {
		if errors.Is(err, opencode.ErrUnknownServer) {
			http.Error(w, "unknown OpenCode server", http.StatusNotFound)
			return
		}
		slog.Error("failed to get OpenCode session", "error", err)
		http.Error(w, "failed to get session: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Return JSON
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
}

func (s *Server) handleOpenCodeSend(w http.ResponseWriter, r *http.Request, serverURL, sessionID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	_ = r.ParseForm()
	text := r.FormValue("input")

	if text == "" {
		http.Error(w, "input required", http.StatusBadRequest)
		return
	}

	slog.Info("send to OpenCode", "server", serverURL, "session", sessionID, "text", text)

	if err := s.ocManager.SendPrompt(r.Context(), serverURL, sessionID, text); err != nil {
		if errors.Is(err, opencode.ErrUnknownServer) {
			http.Error(w, "unknown OpenCode server", http.StatusNotFound)
			return
		}
		slog.Error("failed to send to OpenCode", "error", err)
		http.Error(w, "failed to send: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleOpenCodeAbort(w http.ResponseWriter, r *http.Request, serverURL, sessionID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	slog.Info("abort OpenCode session", "server", serverURL, "session", sessionID)

	if err := s.ocManager.AbortSession(r.Context(), serverURL, sessionID); err != nil {
		if errors.Is(err, opencode.ErrUnknownServer) {
			http.Error(w, "unknown OpenCode server", http.StatusNotFound)
			return
		}
		slog.Error("failed to abort OpenCode session", "error", err)
		http.Error(w, "failed to abort: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

// crewCLIFor is the crew runner of a mode: only dispatcher mode has a crew bus.
func crewCLIFor(m mode.Mode, crewPath string) crewview.Runner {
	if m != mode.Dispatcher {
		return nil
	}
	return crewview.ExecRunner(crewPath)
}
