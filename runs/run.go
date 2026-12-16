// Package runs models one agent run — a Claude Code, Codex, Cursor, amp,
// OpenCode or pi session — independent of where it happens to be running.
package runs

// Run roles. A run with no role is a solo session.
const (
	RoleDispatcher = "dispatcher"
	RoleWorker     = "worker"
)

// Run is one agent run, anywhere. It is the only object the UI lists.
type Run struct {
	ID    string `json:"id"`
	Host  string `json:"host,omitempty"` // "" means local
	Agent string `json:"agent"`
	State State  `json:"state"`

	// Attention and AttentionNote are computed at composition (composeLocked)
	// and never merged: needs-you holds exactly when State is blocked. A source
	// layer may publish them only as an opinion the composition reads — the
	// crew layer's stuck verdict for a watchdog status.
	Attention     Attention `json:"attention,omitempty"`
	AttentionNote string    `json:"attention_note,omitempty"`

	Repo     string `json:"repo,omitempty"`
	Project  string `json:"project,omitempty"` // main repo name; a worktree resolves to its main repo
	Role     string `json:"role,omitempty"`    // RoleDispatcher, RoleWorker, or "" for a solo run
	Branch   string `json:"branch,omitempty"`
	Worktree string `json:"worktree,omitempty"`

	// DraftKey is an opaque, non-secret id of the session behind a pane run.
	// It changes when the tmux server or the session does, so a draft keyed
	// by it can't reappear in another agent that inherits the pane id. It can
	// change while a layer is still filling in, and with neither server nor
	// session known it is only as unique as the pane id.
	DraftKey string `json:"draft_key,omitempty"`

	Tmux  *TmuxRef  `json:"tmux,omitempty"`
	Issue *IssueRef `json:"issue,omitempty"`
	PR    *PRRef    `json:"pr,omitempty"`
	Crew  *CrewRef  `json:"crew,omitempty"`

	Activity Activity  `json:"activity"`
	Question *Question `json:"question,omitempty"`
	Tokens   Tokens    `json:"tokens"`

	// Context and SpendUSD come from the transcript. SpendUSD is pi only: it
	// is the sum of the cost pi recorded per message, and nothing is priced
	// for other engines.
	Context *Context `json:"context,omitempty"`
	// Model and Effort are the latest assistant message's, as the transcript
	// recorded them. Effort is Claude only.
	Model    string   `json:"model,omitempty"`
	Effort   string   `json:"effort,omitempty"`
	SpendUSD *float64 `json:"spend_usd,omitempty"`

	// Background lists the background shells and monitors a Claude Code run
	// has started and not yet seen finish. Informational: it never changes
	// State.
	Background []BackgroundTask `json:"background,omitempty"`

	// Since is when the current state was entered; StartedAt is fixed while the
	// run is listed (bar a one-time move to an earlier layer-reported start), so
	// a list can sort on it without reordering.
	Since     int64 `json:"since,omitempty"`
	StartedAt int64 `json:"started_at,omitempty"`
	UpdatedAt int64 `json:"updated_at"`

	// Session is the hub session id the hooks layer named. Internal — used to
	// look up the run's chat transcript — and never on the wire.
	Session string `json:"-"`

	// Lineage is the first session of the same-pane handoff chain Session
	// belongs to; draftKeyOf names the chain, so a handoff keeps the draft.
	// Internal, like Session.
	Lineage string `json:"-"`

	// ContinuedFrom is the run id the previous session of a same-pane handoff
	// lists under once it ended; the UI links to it for the earlier history.
	ContinuedFrom string `json:"continued_from,omitempty"`

	// CrewSession is the engine session id the crew bus's dispatch/resume row
	// names for the worker. Internal; it never overrides a hooks-named Session
	// and, unlike Session, is trusted without any pane identity.
	CrewSession string `json:"-"`

	// CrewBus is the crew bus directory (<git-common-dir>/crew) the crew
	// layer read this run from, on both worker and dispatcher layers. For a
	// super crew it is instead the synthetic key crew-super:<id>, not a path
	// (see isSuperBus).
	// Internal; never on the wire.
	CrewBus string `json:"-"`
	// CrewFinished marks a finished worker read from the bus log because crew's
	// view dropped it while its window stayed open; its terminal state outlives
	// the eviction grace (identityOnly), since the pane's own state is stale.
	CrewFinished bool `json:"-"`

	// Stale means a source stopped reporting. The Run keeps its last known
	// values and says so; it is never a State, because a stale run still has
	// one.
	//
	// ConnectionSource sets it while a run's tmux session has no control
	// connection, and clears it by dropping that marker layer (Apply replaces
	// a source's layer wholesale). CrewSource sets it on a worker read from
	// its crew's last listed rows while crew cannot read that roster
	// (spliceHeld). mergeInto ORs it across layers, so a layer that publishes
	// no Stale opinion never blanks another's.
	Stale bool `json:"stale,omitempty"`

	// SuperPane means the pane carries @crew_role=super: a hint any same-user
	// process can set, so it only ever refuses or labels a dispatcher, never
	// pins (that is Crew.Super).
	SuperPane bool `json:"super_pane,omitempty"`

	Caps Caps `json:"caps"`

	// Removed marks a broadcast-only payload telling subscribers a run left
	// the listing. Only ID is set alongside it; every other field is zero.
	// Never present in Snapshot or in a source's layer.
	Removed bool `json:"removed,omitempty"`
}

// listed reports whether a composed Run is an agent run and therefore belongs
// in /api/runs. A pane with no agent is a workspace pane, not a run.
func (r Run) listed() bool { return r.Agent != "" }

// TmuxRef locates a run's pane. Nil for agents with no pane.
type TmuxRef struct {
	Session string `json:"session"`
	Window  int    `json:"window"`
	PaneID  string `json:"pane_id"` // "%307"
	// Server is the tmux server pid that minted PaneID, at the time this ref
	// was recorded. Internal only — unlike the fields above, it is excluded
	// from the runs JSON/SSE API.
	Server string `json:"-"`
}

type IssueRef struct {
	ID       string `json:"id"` // "#320"
	Title    string `json:"title,omitempty"`
	URL      string `json:"url,omitempty"`
	Provider string `json:"provider,omitempty"`
}

type PRRef struct {
	Number     string `json:"number"`
	State      string `json:"state,omitempty"`
	CheckState string `json:"check_state,omitempty"`
	Mergeable  string `json:"mergeable,omitempty"`
	Draft      bool   `json:"draft,omitempty"`
	URL        string `json:"url,omitempty"`
}

type CrewRef struct {
	Name       string          `json:"name"`                  // crew id — the grouping key. Crew bus only (or Inferred from a worker's task header). "" when only tmux knows this run.
	Codename   string          `json:"codename,omitempty"`    // This worker's codename: lazytmux @crew_name, else the crew bus's recorded dispatch identity.
	Color      string          `json:"color,omitempty"`       // "#rrggbb" or "". Same sources as Codename.
	Tier       string          `json:"tier,omitempty"`        // Crew bus only.
	Title      string          `json:"title,omitempty"`       // Task title from the dispatch record. Crew bus only.
	Model      string          `json:"model,omitempty"`       // Model the worker was dispatched on. Crew bus only.
	Detail     string          `json:"detail,omitempty"`      // Latest status detail — the live phase. Crew bus only.
	Sessions   int             `json:"sessions,omitempty"`    // Dispatch and resume rows seen for this worker. Crew bus only.
	Home       string          `json:"home,omitempty"`        // Project of the one bus holding crews/<Name>; unset when none or several do. Crew bus only.
	Origin     string          `json:"origin,omitempty"`      // "local", "remote_worker" or "peer" from crew's view; "" when crew did not say.
	Host       string          `json:"host,omitempty"`        // crew's host name for a remote_worker or peer row; "" for local.
	Attention  []CrewAttention `json:"attention,omitempty"`   // crew's attention items for this worker, or for a dispatcher run its crew-scoped items.
	ViewNotice string          `json:"view_notice,omitempty"` // dispatcher runs: why crew's view is unavailable or unsupported, and the errors it reports; a held worker (Run.Stale): crewRosterHeldNote.
	History    bool            `json:"history,omitempty"`     // One of a crew worker's past or extra sessions, attributed by bus and branch; not the worker itself. Crew bus only.

	// Inferred marks a Name houston attributed from local evidence (a worker's
	// WORKER_TASK.md header agreeing with the bus) for a crew crew's registry
	// does not join. It is display-only attribution: no crew-scoped action may
	// treat the run as that crew's registered dispatcher or worker.
	Inferred bool `json:"inferred,omitempty"`

	// Super marks the super agent's own run: set only by the crew layer's
	// super join (pid-verified discovery), never from tmux options alone.
	Super bool `json:"super,omitempty"`

	// LiveWorkers counts the crew's unfinished workers. Only a dispatcher's crew
	// layer sets it: attentionOf reads it, and the Close confirm shows it.
	LiveWorkers int `json:"live_workers,omitempty"`
}

// CrewAttention is one item from crew's view that needs the operator.
type CrewAttention struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Since    int64  `json:"since"` // unix seconds: view generated_at minus the item's age_sec, stable across views
	// Command is display-only text for an item whose action houston will not
	// run (an inspect verb); it is empty whenever Action is set or the item is
	// peer-origin.
	Command string      `json:"command,omitempty"`
	Action  *CrewAction `json:"action,omitempty"`
}

// CrewAction is what the UI may offer for an item. The argv it runs never
// leaves the server: the action route reads it from crew's view by item id.
type CrewAction struct {
	Verb       string `json:"verb"`
	Label      string `json:"label"`
	Command    string `json:"command"`
	NeedsInput bool   `json:"needs_input"`
	PR         *int   `json:"pr,omitempty"`
}

// Activity is what the run is doing right now.
type Activity struct {
	Tool    string      `json:"tool,omitempty"`
	Hint    string      `json:"hint,omitempty"`
	Message string      `json:"message,omitempty"`
	Task    string      `json:"task,omitempty"`
	Trail   []TrailChip `json:"trail,omitempty"`
	Turn    int         `json:"turn,omitempty"`
}

type TrailChip struct {
	Tool    string `json:"tool"`
	Hint    string `json:"hint,omitempty"`
	Done    bool   `json:"done"`
	IsError bool   `json:"error,omitempty"`
}

// BackgroundTask mirrors hub.BackgroundTask. Kind is "shell" or "monitor";
// Since is unix seconds.
type BackgroundTask struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Hint  string `json:"hint,omitempty"`
	Since int64  `json:"since,omitempty"`
}

// Question is the thing a human answers. Non-nil implies State == StateBlocked.
type Question struct {
	Text string `json:"text"`
	// Via is how an answer is delivered: "pane" (answer at the run's
	// terminal) or "crew" (reply on the crew bus). "watchdog" was houston's
	// synthesized informational note; watchdog statuses no longer produce a
	// Question, so only the UI still recognizes it for compatibility.
	Via string `json:"via"`
	// Kind is what raised the question: "turn" (the turn ended on a `?`; the
	// transcript already shows it and a plain reply answers it), "dialog" (a
	// permission/elicitation dialog or watchdog prompt answered with a
	// keystroke), "ask" (AskUserQuestion) or "crew" (a worker's bus question).
	Kind string `json:"kind,omitempty"`
}

const (
	QuestionTurn   = "turn"
	QuestionDialog = "dialog"
	QuestionAsk    = "ask"
	QuestionCrew   = "crew"
)

// Context is how full the model's context window is. Limit is absent when the
// model's window is unknown.
type Context struct {
	Used  int `json:"used"`
	Limit int `json:"limit,omitempty"`
}

type Tokens struct {
	Input  int `json:"input"`
	Output int `json:"output"`
}

// Caps is what this run supports right now. The UI renders affordances from
// capabilities rather than branching on Agent, so a new agent needs no UI change.
type Caps struct {
	Terminal bool `json:"terminal"`
	Reply    bool `json:"reply"`
	Kill     bool `json:"kill"`
	// Chat is true when the hooks layer names a session whose engine has a
	// chat reader (chat.For(Agent) != nil).
	Chat bool `json:"chat"`
}
