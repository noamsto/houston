package runs

import (
	"context"
	"encoding/base64"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/noamsto/houston/chat"
	"github.com/noamsto/houston/mode"
)

// Delta is one source's view of one run. A source publishes only the fields it
// owns; everything else stays zero and is filled by another layer.
type Delta struct {
	Source string
	Key    string // correlation key — the tmux pane id where there is one
	Run    Run
	Gone   bool // this source no longer describes Key
	// Ready marks Source's first complete scan as applied: every Delta it sent
	// before this one is already in the registry. It carries no Key or Run.
	Ready bool
}

// Source produces Deltas until ctx is cancelled.
type Source interface {
	Name() string
	Run(ctx context.Context, out chan<- Delta) error
}

// DefaultOrder is the precedence, lowest first. Hooks win because they fire
// synchronously with the event they describe; tmux options lose because they
// are a periodic scrape.
var DefaultOrder = []string{"tmux", "crew", "hooks"}

// Order is the precedence for a mode; tmux mode has no crew layer.
func Order(m mode.Mode) []string {
	if m == mode.Tmux {
		return []string{"tmux", "hooks"}
	}
	return DefaultOrder
}

// sub is one subscriber's channel plus whether an update was dropped since the
// last check. dropped is atomic because the hot fan-out path in Apply only
// holds RLock — it must not need the write lock just to flag a drop.
type sub struct {
	ch      chan Run
	dropped atomic.Bool
}

// Registry composes per-source layers into one Run per key.
type Registry struct {
	order map[string]int

	mu         sync.RWMutex
	layers     map[string]map[string]Run // key -> source -> layer
	listedKeys map[string]bool           // key -> currently listed (an agent run)
	lastSig    map[string]signature      // key -> signature of the last broadcast update
	subs       map[chan Run]*sub
	started    map[string]startStamp // key -> start time of a listed run
	ready      map[string]bool       // source -> its first scan has been applied
	now        func() time.Time
}

// startStamp is a listed run's start time. fromSource marks a time a layer
// reported (a hook session start) rather than the registry's first sight of
// the key, which a layer's earlier time may replace once.
type startStamp struct {
	ts         int64
	fromSource bool
}

func NewRegistry(order []string) *Registry {
	idx := make(map[string]int, len(order))
	for i, name := range order {
		idx[name] = i
	}
	return &Registry{
		order:      idx,
		layers:     map[string]map[string]Run{},
		listedKeys: map[string]bool{},
		lastSig:    map[string]signature{},
		subs:       map[chan Run]*sub{},
		started:    map[string]startStamp{},
		ready:      map[string]bool{},
		now:        time.Now,
	}
}

// Apply records a source's layer and broadcasts the recomposed run.
func (r *Registry) Apply(d Delta) {
	if d.Ready {
		r.mu.Lock()
		r.ready[d.Source] = true
		r.mu.Unlock()
		return
	}
	r.mu.Lock()
	keys := []string{d.Key}
	// A layer that names a session can shadow that session's history card, so
	// its old and new Session/CrewSession both need re-settling.
	// A peer crew worker likewise shadows the crewremote row crew's view
	// reports for it.
	named := func(l Run) {
		for _, sid := range []string{l.CrewSession, l.Session} {
			if sid != "" {
				keys = append(keys, sessionKeyFor(sid))
			}
		}
		if d.Source != PeerLayer {
			return
		}
		if k, ok := crewRemoteKeyOf(l); ok {
			keys = append(keys, k)
		}
	}
	if old, ok := r.layers[d.Key][d.Source]; ok {
		named(old)
	}
	if d.Gone {
		if bySource, ok := r.layers[d.Key]; ok {
			delete(bySource, d.Source)
			if len(bySource) == 0 {
				delete(r.layers, d.Key)
			}
		}
	} else {
		if r.layers[d.Key] == nil {
			r.layers[d.Key] = map[string]Run{}
		}
		r.layers[d.Key][d.Source] = d.Run
		named(d.Run)
	}

	var payloads []Run
	for _, key := range keys {
		if p, ok := r.settleLocked(key); ok {
			payloads = append(payloads, p)
		}
	}
	r.mu.Unlock()

	if len(payloads) == 0 {
		return
	}

	// Fan out under RLock, as before. Unsubscribe takes the write lock to
	// close a channel, so it cannot close one while we hold this — which is
	// what stops a send racing a close and panicking.
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, payload := range payloads {
		for _, sb := range r.subs {
			select {
			case sb.ch <- payload:
			default: // a slow subscriber drops updates; flag it, never block the source
				sb.dropped.Store(true)
			}
		}
	}
}

// settleLocked recomposes one key and returns the update to broadcast, if any.
// Caller holds mu.
func (r *Registry) settleLocked(key string) (Run, bool) {
	composed, live := r.composeLocked(key)

	// A key is listed only while some layer describes it AND the composed run
	// has an agent. Removal fires on the listed -> not-listed edge, which
	// covers both "last layer gone" and "agent lost", and means a plain shell
	// emits nothing ever. The edge is load-bearing: without it, a hooks layer
	// going Gone while the tmux layer survives leaves the key live with no
	// agent, so the update is suppressed and nothing tells the subscriber.
	listed := live && composed.listed() && !r.shadowedLocked(key)
	was := r.listedKeys[key]
	switch {
	case listed:
		r.listedKeys[key] = true
		r.stampLocked(key)
		composed.StartedAt = r.started[key].ts
	case was:
		delete(r.listedKeys, key)
		delete(r.started, key)
	}

	switch {
	case listed:
		sig := runSignature(composed)
		if prev, ok := r.lastSig[key]; !ok || prev != sig {
			r.lastSig[key] = sig
			return composed, true
		}
	case was:
		delete(r.lastSig, key)
		host, _ := peerHost(key)
		return Run{ID: idFor(key), Host: host, Removed: true}, true
	}
	return Run{}, false
}

// stampLocked fixes a listed key's start time: the earliest time a layer
// reports, else the registry's first sight. A first-sight stamp is replaced
// once by an earlier layer time (the hooks layer lands after tmux); a later one
// never moves it, and after that nothing does. Caller holds mu.
func (r *Registry) stampLocked(key string) {
	var srcTS int64
	for _, l := range r.layers[key] {
		if l.StartedAt != 0 && (srcTS == 0 || l.StartedAt < srcTS) {
			srcTS = l.StartedAt
		}
	}
	cur, ok := r.started[key]
	switch {
	case !ok && srcTS != 0:
		r.started[key] = startStamp{srcTS, true}
	case !ok:
		r.started[key] = startStamp{r.now().Unix(), false}
	case !cur.fromSource && srcTS != 0 && srcTS < cur.ts:
		r.started[key] = startStamp{srcTS, true}
	}
}

// sessionKeyFor is the key the hooks layer files a session under when it has
// no pane to trust (see sessionKey in hooksource.go).
func sessionKeyFor(sid string) string { return "claude/" + sid }

const crewRemotePrefix = "crewremote/"

// CrewRemoteKey is the key of a worker crew's view reports on another machine.
// It names no bus because crew ids are globally unique, and the registry must
// compute it from a peer layer that knows no bus.
func CrewRemoteKey(crew, branch string) string { return crewRemotePrefix + crew + "/" + branch }

// crewRemoteKeyOf is the crewremote key a peer layer's crew worker would
// duplicate, if it is one.
func crewRemoteKeyOf(peer Run) (string, bool) {
	if peer.Role != RoleWorker || peer.Crew == nil || peer.Crew.Name == "" || peer.Crew.History || peer.Branch == "" {
		return "", false
	}
	return CrewRemoteKey(peer.Crew.Name, peer.Branch), true
}

// shadowedLocked reports whether key is a session-keyed history card whose
// session another key's worker card already carries: that key's crew layer
// names it, the bus engine has a chat reader, and the card's hooks layer (if
// any) shows the same session rather than a newer one after /clear. A
// crewremote key is shadowed while a peer layer publishes the same crew worker,
// which carries more than crew's view does. Caller holds mu.
func (r *Registry) shadowedLocked(key string) bool {
	if strings.HasPrefix(key, crewRemotePrefix) {
		for _, bySource := range r.layers {
			peer, ok := bySource[PeerLayer]
			if !ok {
				continue
			}
			if k, ok := crewRemoteKeyOf(peer); ok && k == key {
				return true
			}
		}
		return false
	}
	sid, ok := strings.CutPrefix(key, "claude/")
	if !ok || sid == "" {
		return false
	}
	for other, bySource := range r.layers {
		crew := bySource["crew"]
		if other == key || crew.CrewSession != sid || chat.For(crew.Agent) == nil {
			continue
		}
		if hs := bySource["hooks"].Session; hs == "" || hs == sid {
			return true
		}
	}
	return false
}

// composeLocked merges one key's layers in precedence order. Caller holds mu.
func (r *Registry) composeLocked(key string) (Run, bool) {
	bySource, ok := r.layers[key]
	if !ok || len(bySource) == 0 {
		return Run{}, false
	}

	names := make([]string, 0, len(bySource))
	for name := range bySource {
		names = append(names, name)
	}
	// A name absent from order is strictly lowest precedence (merged first),
	// rather than tying with index 0 and landing wherever the unstable sort
	// happens to put it.
	rank := func(name string) int {
		if i, ok := r.order[name]; ok {
			return i
		}
		return -1
	}
	sort.Slice(names, func(i, j int) bool { return rank(names[i]) < rank(names[j]) })

	var out Run
	for _, name := range names {
		mergeInto(&out, bySource[name])
	}
	out.ID = idFor(key)
	// The stamp wins over any layer's own StartedAt; it is read-only here
	// because Snapshot composes under RLock.
	out.StartedAt = r.started[key].ts
	if crew := bySource["crew"]; out.Session == "" && chat.For(crew.Agent) != nil {
		out.Session = crew.CrewSession
	}
	out.DraftKey = draftKeyOf(out)
	out.Caps = deriveCaps(bySource)
	// A finished worker's pane can keep a stale processing/thinking stamp (its
	// last turn was cut off); the crew layer's terminal verdict, read from the
	// bus, beats it. A blocked state is never overridden: needs-you stays
	// exactly blocked.
	if cs := bySource["crew"].State; (cs == StateDone || cs == StateFailed) && bySource["crew"].CrewFinished &&
		(out.State == StateThinking || out.State == StateRunning || out.State == StateCompacting) {
		out.State = cs
	}
	// run.go documents "non-nil Question implies State == StateBlocked", and
	// composition is where that invariant must actually hold: hooksource.go
	// keys on the same pane id as the crew layer and sits above it in
	// DefaultOrder, so a worker blocked on `crew await` merges as State ==
	// StateRunning from hooks while the crew layer's Question survives. Forcing
	// it here restores the invariant without touching precedence: a layer that
	// reports blocked without a Question is unaffected.
	if out.Question != nil {
		out.State = StateBlocked
	}
	out.Attention, out.AttentionNote = attentionOf(out, bySource)
	return out, true
}

const tmuxFailedNote = "Its last turn failed — check its terminal."

// attentionOf derives the attention dimension from the composed run and its
// layers. The tmux layer's failed verdict (lazytmux's `error`, written on
// StopFailure and kept until the next prompt) is read from the layer because
// the hooks layer has no StopFailure mapping and would otherwise hide it; the
// crew layer's done/review likewise holds after hooks' idle wins State.
func attentionOf(out Run, bySource map[string]Run) (Attention, string) {
	if peer, ok := bySource[PeerLayer]; ok {
		return peerAttention(out, peer)
	}
	if out.State == StateBlocked {
		return AttentionNeedsYou, ""
	}
	crew := bySource["crew"]
	tmuxFailed := bySource["tmux"].State == StateFailed
	switch {
	case crew.Attention == AttentionStuck, crew.State == StateFailed:
		return AttentionStuck, crew.AttentionNote
	case out.State == StateFailed || tmuxFailed:
		return AttentionStuck, tmuxFailedNote
	case out.State == StateReview, crew.State == StateDone, crew.State == StateReview:
		return AttentionDone, ""
	case out.Role == RoleDispatcher && out.State == StateIdle && crew.Crew != nil && crew.Crew.LiveWorkers > 0:
		return AttentionStandby, ""
	}
	return AttentionNone, ""
}

// deriveCaps derives Caps from which layers are present for a key, not from
// any Caps field a source publishes — only TmuxSource's poll is ground truth
// for "a live pane exists right now," since it diffs against a fresh
// ListPaneOptions call every tick and emits Gone the instant a pane
// disappears, whereas HookSource asserts from a cached ref that can outlive
// the pane it names. A composed run can still carry a non-nil Tmux ref
// (hooksource.go's cached ref) alongside Caps.Terminal == false — that's
// intended: Caps is the affordance signal, not Tmux != nil. Chat is likewise
// derived from the hooks layer's own Session and Agent, not the composed
// run's — a lower layer's Agent must never grant it. The one other grant is a
// crew-named session (the bus's engine_session) whose engine, from that same
// bus record, has a reader. A crew layer grants Reply only for a local worker:
// crew's view reports remote and peer workers this host has no bus for, and
// never for a history session, which is not the worker. A peer
// key's caps are its peer layer's own, already intersected with what this host
// can forward.
func deriveCaps(bySource map[string]Run) Caps {
	if p, ok := bySource[PeerLayer]; ok {
		return p.Caps
	}
	_, hasTmux := bySource["tmux"]
	crew, hasCrew := bySource["crew"]
	hooks, hasHooks := bySource["hooks"]
	return Caps{
		Terminal: hasTmux,
		Kill:     hasTmux,
		Reply:    hasTmux || hasCrew && (crew.Crew == nil || (crew.Crew.Origin == "" || crew.Crew.Origin == "local") && !crew.Crew.History),
		Chat: hasHooks && hooks.Session != "" && chat.For(hooks.Agent) != nil ||
			hasCrew && crew.CrewSession != "" && chat.For(crew.Agent) != nil,
	}
}

// PaneRunID is the Run.ID Fleet gives a tmux pane, so callers outside this
// package never re-derive idFor's encoding.
func PaneRunID(paneID string) string { return idFor(paneID) }

// idFor derives a URL-path-safe Run.ID from a source's correlation key. The
// key itself keeps flowing internally unchanged — it is load-bearing for layer
// bookkeeping — only the externally visible ID differs. Without this, "%307"
// decodes as a path segment to "/07", and "crew/<busDir>/<branch>" or
// "claude/<sid>" contain slashes that break /api/runs/{id} segment routing
// outright.
func idFor(key string) string {
	switch {
	case strings.HasPrefix(key, "%"):
		return "pane-" + strings.TrimPrefix(key, "%")
	case strings.HasPrefix(key, "claude/"):
		return "sess-" + strings.TrimPrefix(key, "claude/")
	case strings.HasPrefix(key, "crew/"):
		b := strings.TrimPrefix(key, "crew/")
		return "crew-" + base64.RawURLEncoding.EncodeToString([]byte(b))
	case strings.HasPrefix(key, peerKeyPrefix):
		host, id, _ := strings.Cut(strings.TrimPrefix(key, peerKeyPrefix), "/")
		return "peer-" + host + "." + id
	default:
		return "key-" + base64.RawURLEncoding.EncodeToString([]byte(key))
	}
}

type signature struct {
	agent, state, repo, project, role, branch, worktree string

	attention, attentionNote string

	issueID string

	hasPR                                      bool
	prNumber, prState, prCheck, prMerge, prURL string

	hasCrew                                                bool
	crewName, crewCodename, crewColor, crewTier, crewTitle string
	crewModel, crewDetail                                  string
	crewSessions                                           int
	crewHome                                               string
	crewHistory, crewInferred, crewSuper                   bool
	crewOrigin, crewHost, crewViewNotice                   string
	// crewAttention encodes the items as a string; the struct must stay comparable.
	crewAttention string

	hasQuestion        bool
	qText, qVia, qKind string

	actTool, actHint, actMessage, actTask string

	session, draftKey, continuedFrom string

	tokens Tokens
	turn   int
	// trail digests the chips, including Done/IsError, which change without
	// the chip count changing.
	trail string

	// background encodes the task list as a string; the struct must stay comparable.
	background string

	ctxUsed, ctxLimit int
	model, effort     string
	spend             float64

	startedAt int64

	stale, superPane, capTerminal, capReply, capKill, capChat bool
}

// runSignature is a cheap comparable summary of the fields that matter to a
// subscriber, mirroring hub.broadcastIfChanged: skip fan-out when nothing
// material changed since the last broadcast for this key, so a poller that
// re-emits an unchanged layer every tick does not cost every subscriber an
// SSE event every tick too.
func runSignature(r Run) signature {
	s := signature{
		agent:         r.Agent,
		state:         string(r.State),
		attention:     string(r.Attention),
		attentionNote: r.AttentionNote,
		repo:          r.Repo,
		project:       r.Project,
		role:          r.Role,
		branch:        r.Branch,
		worktree:      r.Worktree,
		actTool:       r.Activity.Tool,
		actHint:       r.Activity.Hint,
		actMessage:    r.Activity.Message,
		actTask:       r.Activity.Task,
		tokens:        r.Tokens,
		turn:          r.Activity.Turn,
		session:       r.Session,
		draftKey:      r.DraftKey,
		continuedFrom: r.ContinuedFrom,
		startedAt:     r.StartedAt,
		stale:         r.Stale,
		superPane:     r.SuperPane,
		capTerminal:   r.Caps.Terminal,
		capReply:      r.Caps.Reply,
		capKill:       r.Caps.Kill,
		capChat:       r.Caps.Chat,
	}
	for _, t := range r.Background {
		s.background += t.ID + "\x00"
	}
	if r.Context != nil {
		s.ctxUsed, s.ctxLimit = r.Context.Used, r.Context.Limit
	}
	s.model, s.effort = r.Model, r.Effort
	if r.SpendUSD != nil {
		s.spend = *r.SpendUSD
	}
	var trail strings.Builder
	for _, c := range r.Activity.Trail {
		trail.WriteString(c.Tool + "\x00" + c.Hint + "\x00")
		trail.WriteString(flagDigit(c.Done))
		trail.WriteString(flagDigit(c.IsError))
		trail.WriteByte(1)
	}
	s.trail = trail.String()
	if r.Issue != nil {
		s.issueID = r.Issue.ID
	}
	if r.PR != nil {
		s.hasPR = true
		s.prNumber, s.prState, s.prCheck, s.prMerge, s.prURL = r.PR.Number, r.PR.State, r.PR.CheckState, r.PR.Mergeable, r.PR.URL
	}
	if r.Crew != nil {
		s.hasCrew = true
		s.crewName, s.crewCodename, s.crewColor, s.crewTier = r.Crew.Name, r.Crew.Codename, r.Crew.Color, r.Crew.Tier
		s.crewTitle, s.crewModel, s.crewDetail = r.Crew.Title, r.Crew.Model, r.Crew.Detail
		s.crewSessions = r.Crew.Sessions
		s.crewHome = r.Crew.Home
		s.crewHistory, s.crewInferred, s.crewSuper = r.Crew.History, r.Crew.Inferred, r.Crew.Super
		s.crewOrigin, s.crewHost, s.crewViewNotice = r.Crew.Origin, r.Crew.Host, r.Crew.ViewNotice
		s.crewAttention = attentionDigest(r.Crew.Attention)
	}
	if r.Question != nil {
		s.hasQuestion = true
		s.qText, s.qVia, s.qKind = r.Question.Text, r.Question.Via, r.Question.Kind
	}
	return s
}

func attentionDigest(items []CrewAttention) string {
	var b strings.Builder
	for _, a := range items {
		b.WriteString(a.ID + "\x00" + a.Kind + "\x00" + a.Severity + "\x00" + a.Message + "\x00")
		b.WriteString(strconv.FormatInt(a.Since, 10) + "\x00" + a.Command + "\x00")
		if act := a.Action; act != nil {
			b.WriteString(act.Verb + "\x00" + act.Label + "\x00" + act.Command + "\x00")
			b.WriteString(flagDigit(act.NeedsInput))
			if act.PR != nil {
				b.WriteString(strconv.Itoa(*act.PR))
			}
		}
		b.WriteByte(1)
	}
	return b.String()
}

func flagDigit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// mergeInto copies every set field of src over dst. A zero field means "this
// source has no opinion", so it never blanks a value a lower layer supplied.
func mergeInto(dst *Run, src Run) {
	if src.Host != "" {
		dst.Host = src.Host
	}
	if src.Agent != "" {
		dst.Agent = src.Agent
	}
	if src.State != "" {
		dst.State = src.State
	}
	if src.Repo != "" {
		dst.Repo = src.Repo
	}
	// First opinion wins, unlike the fields around it: a hook's cwd drifts
	// (a `cd` into another checkout) and must not overwrite the project a
	// lower layer took from the window's @git_root.
	if src.Project != "" && dst.Project == "" {
		dst.Project = src.Project
	}
	// First opinion wins, like Project.
	if src.Session != "" && dst.Session == "" {
		dst.Session = src.Session
		dst.Lineage = src.Lineage
		dst.ContinuedFrom = src.ContinuedFrom
	}
	if src.CrewFinished {
		dst.CrewFinished = true
	}
	if src.CrewBus != "" && dst.CrewBus == "" {
		dst.CrewBus = src.CrewBus
	}
	// A dispatcher window also carries a crew record, so the crew source's
	// "worker" must not demote it.
	if src.Role != "" && (src.Role != RoleWorker || dst.Role != RoleDispatcher) {
		dst.Role = src.Role
	}
	if src.Branch != "" {
		dst.Branch = src.Branch
	}
	if src.Worktree != "" {
		dst.Worktree = src.Worktree
	}
	if src.Tmux != nil {
		// Field-wise when both layers name the same pane: a higher layer that
		// publishes a ref with an empty Server (a legacy hook state file written
		// before tmux_server existed) must not erase the server pid the
		// tmux-polling layer recorded. runPane's send-time mismatch check treats
		// an empty Server as "unknown" and never refuses, so erasing it silently
		// disables the guard. A ref for a different pane still wins wholesale:
		// its server pid belongs to a different server incarnation and must not
		// be grafted onto this pane.
		switch {
		case dst.Tmux == nil:
			dst.Tmux = src.Tmux
		case dst.Tmux.PaneID != src.Tmux.PaneID:
			dst.Tmux = src.Tmux
		default:
			// dst.Tmux may alias a lower layer's ref; copy before writing so that
			// layer keeps the values it published.
			merged := *dst.Tmux
			if src.Tmux.Session != "" {
				merged.Session = src.Tmux.Session
			}
			if src.Tmux.Window != 0 {
				merged.Window = src.Tmux.Window
			}
			if src.Tmux.Server != "" {
				merged.Server = src.Tmux.Server
			}
			dst.Tmux = &merged
		}
	}
	if src.Issue != nil {
		dst.Issue = src.Issue
	}
	if src.PR != nil {
		// Field-wise: tmux owns State/CheckState/Mergeable, the crew bus owns
		// URL. Crew sits above tmux in DefaultOrder, so it can only fill fields
		// tmux leaves empty or restate the same number.
		if dst.PR == nil {
			dst.PR = &PRRef{}
		}
		prevNumber := dst.PR.Number
		if src.PR.Number != "" {
			dst.PR.Number = src.PR.Number
		}
		if src.PR.State != "" {
			dst.PR.State = src.PR.State
		}
		if src.PR.CheckState != "" {
			dst.PR.CheckState = src.PR.CheckState
		}
		if src.PR.Mergeable != "" {
			dst.PR.Mergeable = src.PR.Mergeable
		}
		if src.PR.Draft {
			dst.PR.Draft = true
		}
		// A URL for a different PR than tmux reports would make a hybrid.
		if src.PR.URL != "" && (src.PR.Number == "" || prevNumber == "" || src.PR.Number == prevNumber) {
			dst.PR.URL = src.PR.URL
		}
	}
	if src.Crew != nil {
		// Field-wise, not wholesale: tmux owns Codename/Color (the crew bus fills
		// them when tmux has none) and the crew bus owns Name/Tier, so two layers
		// can each set half of this struct on the same key. Wholesale replacement
		// would let whichever layer merges last erase the other's half.
		if dst.Crew == nil {
			dst.Crew = &CrewRef{}
		}
		if src.Crew.Name != "" {
			dst.Crew.Name = src.Crew.Name
		}
		// First opinion wins, as one pair: tmux merges first, and the crew bus only
		// supplies an identity for a worker whose window gave no codename, so a
		// bus colour never lands beside a tmux codename.
		if dst.Crew.Codename == "" {
			if src.Crew.Codename != "" {
				dst.Crew.Codename = src.Crew.Codename
			}
			if src.Crew.Color != "" {
				dst.Crew.Color = src.Crew.Color
			}
		}
		if src.Crew.Home != "" {
			dst.Crew.Home = src.Crew.Home
		}
		if src.Crew.Tier != "" {
			dst.Crew.Tier = src.Crew.Tier
		}
		if src.Crew.Title != "" {
			dst.Crew.Title = src.Crew.Title
		}
		if src.Crew.Model != "" {
			dst.Crew.Model = src.Crew.Model
		}
		if src.Crew.Detail != "" {
			dst.Crew.Detail = src.Crew.Detail
		}
		if src.Crew.Sessions != 0 {
			dst.Crew.Sessions = src.Crew.Sessions
		}
		if src.Crew.Origin != "" {
			dst.Crew.Origin = src.Crew.Origin
		}
		if src.Crew.Host != "" {
			dst.Crew.Host = src.Crew.Host
		}
		if src.Crew.ViewNotice != "" {
			dst.Crew.ViewNotice = src.Crew.ViewNotice
		}
		if src.Crew.Attention != nil {
			dst.Crew.Attention = src.Crew.Attention
		}
		if src.Crew.History {
			dst.Crew.History = true
		}
		if src.Crew.Inferred {
			dst.Crew.Inferred = true
		}
		if src.Crew.Super {
			dst.Crew.Super = true
		}
		if src.Crew.LiveWorkers != 0 {
			dst.Crew.LiveWorkers = src.Crew.LiveWorkers
		}
	}
	if src.Question != nil {
		dst.Question = src.Question
	}
	if src.Activity.Tool != "" {
		dst.Activity.Tool = src.Activity.Tool
	}
	if src.Activity.Hint != "" {
		dst.Activity.Hint = src.Activity.Hint
	}
	if src.Activity.Message != "" {
		dst.Activity.Message = src.Activity.Message
	}
	if src.Activity.Task != "" {
		dst.Activity.Task = src.Activity.Task
	}
	if len(src.Activity.Trail) > 0 {
		dst.Activity.Trail = append([]TrailChip(nil), src.Activity.Trail...)
	}
	if src.Activity.Turn != 0 {
		dst.Activity.Turn = src.Activity.Turn
	}
	// Only the hooks layer sets Background, so "no opinion" is safe to treat
	// as "keep the lower layer's list" like Trail above.
	if len(src.Background) > 0 {
		dst.Background = append([]BackgroundTask(nil), src.Background...)
	}
	if src.Tokens.Input != 0 {
		dst.Tokens.Input = src.Tokens.Input
	}
	if src.Tokens.Output != 0 {
		dst.Tokens.Output = src.Tokens.Output
	}
	if src.Context != nil {
		dst.Context = src.Context
	}
	if src.Model != "" {
		dst.Model = src.Model
		if src.Effort != "" {
			dst.Effort = src.Effort
		}
	}
	if src.SpendUSD != nil {
		dst.SpendUSD = src.SpendUSD
	}
	if src.Since != 0 {
		dst.Since = src.Since
	}
	if src.UpdatedAt > dst.UpdatedAt {
		dst.UpdatedAt = src.UpdatedAt
	}
	if src.Stale {
		dst.Stale = true
	}
	if src.SuperPane {
		dst.SuperPane = true
	}
}

func (r *Registry) Snapshot() []Run {
	r.mu.RLock()
	defer r.mu.RUnlock()

	keys := make([]string, 0, len(r.layers))
	for k := range r.layers {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]Run, 0, len(keys))
	for _, k := range keys {
		if run, ok := r.composeLocked(k); ok && run.listed() && !r.shadowedLocked(k) {
			out = append(out, run)
		}
	}
	return out
}

// Ready reports whether source's first scan has been applied. Deltas are applied
// in the order they were sent, so every run that scan listed is already in
// Snapshot once this is true.
func (r *Registry) Ready(source string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.ready[source]
}

func (r *Registry) Subscribe() chan Run {
	ch := make(chan Run, 64)
	r.mu.Lock()
	r.subs[ch] = &sub{ch: ch}
	r.mu.Unlock()
	return ch
}

func (r *Registry) Unsubscribe(ch chan Run) {
	r.mu.Lock()
	if _, ok := r.subs[ch]; ok {
		delete(r.subs, ch)
		close(ch)
	}
	r.mu.Unlock()
}

// Dirty reports whether ch missed at least one update since the last call,
// and clears the flag. The SSE handler uses this on its keepalive tick to
// decide whether a bare ping is enough or a full resync is owed.
func (r *Registry) Dirty(ch chan Run) bool {
	r.mu.RLock()
	sb, ok := r.subs[ch]
	r.mu.RUnlock()
	if !ok {
		return false
	}
	return sb.dropped.Swap(false)
}
