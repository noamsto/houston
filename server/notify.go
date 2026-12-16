package server

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/noamsto/houston/push"
	"github.com/noamsto/houston/runs"
)

const (
	// notifyTick is how often the notifier looks for a lost update. The
	// registry's fan-out is deliberately lossy (a slow subscriber drops and
	// flags Dirty instead of blocking the source), so the same ticker that
	// runs_api.go's stream uses is required here: a check made only on receive
	// would never run for a drop that is the last update — exactly the blocked
	// edge — and Dirty clears on read, so the resync must live in the loop.
	notifyTick = 2 * time.Second

	// stampTTL is how long an owner's own message arms trigger (a). Past it the
	// stamp is dropped, so an old message cannot fire on a later, unasked turn.
	stampTTL = 15 * time.Minute

	// needsYouSuffix is what trigger (b)'s title ends with: the run's flattened
	// title, then why it is worth a notification.
	needsYouSuffix = " needs you"

	// repliedSuffix builds the super agent's title, which names who answered
	// instead of repeating the task title.
	repliedSuffix = " replied"

	// shortRunIDMax bounds the last-resort title of a run with no crew task, no
	// issue and no branch (a solo session).
	shortRunIDMax = 12

	// armTicksMax bounds the startup window (armPending) in ticks when no source
	// can signal readiness (tmux mode: no crew source): fifteen ticks, thirty
	// seconds on the default notifyTick. It stays finite so that a genuinely empty
	// fleet cannot stay armed forever, suppressing a later, genuinely new blocked
	// run.
	armTicksMax = 15

	// armTicksReadyMax is the same bound when the window waits for a source's
	// readiness signal instead: the crew source's first scan walks every git root
	// serially (up to 5s each plus 10s per bus), so a host with many worktrees
	// outlasts armTicksMax. This is only the backstop for a source that never
	// completes a scan (tmux down); five minutes on the default notifyTick.
	armTicksReadyMax = 150
)

// runsSource is the slice of runs.Registry the notifier reads: subscribe, prime
// from a snapshot, then follow updates, with a Dirty check on the tick. It is a
// narrow interface so the notifier can be driven by a fake that decides exactly
// when an update arrives or goes missing, instead of racing a real registry.
type runsSource interface {
	Subscribe() chan runs.Run
	Unsubscribe(chan runs.Run)
	Snapshot() []runs.Run
	Dirty(chan runs.Run) bool
	// Ready reports whether the named source's first scan has been applied.
	Ready(source string) bool
}

// presenceSource reports whether any houston client is visible at now. The
// notifier holds every push while one is: a client that is watching the fleet
// already shows the change, so a push would double it.
type presenceSource interface {
	visible(now time.Time) bool
}

// notifier turns the run registry's stream into Web Push notifications. Both
// triggers are edge-triggered on consecutive observations, never on a timestamp
// field: neither Run carries a stable per-episode stamp (Run.Since is re-stamped
// by every hook event and stays 0 for crew-layer runs).
//
//	(a) a run the owner messaged finished its turn — armed by ownerAsked, fired
//	    once on the working → settled edge;
//	(b) a run entered needs-you — fired once on the edge into blocked.
//
// run primes lastState from a Snapshot before it reads the channel, so a restart
// cannot replay an episode already in progress; the startup window (armPending)
// then always opens, because a non-empty prime races the sources too.
type notifier struct {
	src       runsSource
	sender    push.Sender
	presence  presenceSource
	superName string

	// tick is the Dirty check interval and now the clock; fields so a test can
	// shorten the tick and freeze time.
	tick time.Duration
	now  func() time.Time

	// ctx is the server's context, set by run before the baseline is recorded
	// (under mu, so a test can tell the notifier is primed), so an in-flight
	// send is cancelled by shutdown.
	ctx context.Context

	mu sync.Mutex
	// lastState is the last state observed per run id — the edge detector.
	lastState map[string]runs.State
	// stamps holds the moment the owner last sent a run its own input, one per
	// run id, cleared on fire, on the edge into settled that never worked, and
	// after stampTTL.
	stamps map[string]time.Time
	// armPending marks the startup window: server.go starts the notifier before the
	// run sources feed the registry, so even a non-empty prime races them. It
	// disarms exactly one thing — a run's first observation, recorded as baseline
	// instead of pushed — while a run it already knows fires its edges normally.
	// It closes at armTicksMax, or later once awaitSource's first scan is replayed.
	armPending bool
	// armTicks counts the ticks spent inside the window, for the bound.
	armTicks int
	// awaitSource, when set, is the run source whose first completed scan closes
	// the window (once a resync has replayed it) instead of the tick count. Set
	// before run starts; empty means the fixed armTicksMax bound.
	awaitSource string
}

// newNotifier builds a notifier over src. sender may be nil (push unavailable),
// in which case it computes the edges but sends nothing.
func newNotifier(src runsSource, sender push.Sender, presence presenceSource, superName string) *notifier {
	return &notifier{
		src:       src,
		sender:    sender,
		presence:  presence,
		superName: superName,
		tick:      notifyTick,
		now:       time.Now,
		lastState: make(map[string]runs.State),
		stamps:    make(map[string]time.Time),
	}
}

// run follows the registry until ctx is cancelled. It subscribes first and
// primes from the snapshot second, the order handleRunsStream uses: a delta
// landing between the two is then a buffered observation instead of a lost one,
// and the baseline it records never fires. The startup window then opens
// whatever the prime held, since the sources feed this registry after the
// notifier.
func (n *notifier) run(ctx context.Context) {
	if n == nil || n.src == nil {
		return
	}
	ch := n.src.Subscribe()
	defer n.src.Unsubscribe(ch)

	// Take the snapshot before the baseline lock section: recording it under one
	// lock is what lets ownerAsked and observe see a consistent map, and it is
	// also the point a test can wait for ("the baseline is armed").
	snap := n.src.Snapshot()

	n.mu.Lock()
	n.ctx = ctx
	if n.lastState == nil {
		n.lastState = make(map[string]runs.State)
	}
	for _, r := range snap {
		// A peer run is mirrored state whose push belongs to the host that owns
		// it, so it is never recorded and never pushed.
		if r.Host != "" || r.Removed {
			continue
		}
		n.lastState[r.ID] = r.State
	}
	// The window always opens: an empty baseline cannot say which blocked episodes
	// were already in progress, and a non-empty one races the sources just as much
	// (the hook, tmux and crew sources report after server.go starts the notifier).
	n.armPending = true
	n.armTicks = 0
	n.mu.Unlock()

	tick := n.tick
	if tick <= 0 {
		tick = notifyTick
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case r, ok := <-ch:
			if !ok {
				return
			}
			n.observe(r)
		case <-ticker.C:
			n.onTick(ch)
		}
	}
}

// onTick is the ticker's work: it replays the snapshot, then closes the startup
// window once the awaited source's first scan is in (readiness is read before the
// resync, so the replay already holds every run that scan listed) or the bound is
// reached. While the window is open the resync is
// unconditional, because Dirty alone would miss a source that has not fed the
// registry yet. The resync runs while the window is still armed, so the runs it
// replays land as baseline instead of as blocked edges. It is a method rather
// than a case body so a test can drive one tick without the timer.
func (n *notifier) onTick(ch chan runs.Run) {
	if n == nil || n.src == nil {
		return
	}

	n.mu.Lock()
	armed := n.armPending
	ready := n.awaitSource != "" && n.src.Ready(n.awaitSource)
	n.mu.Unlock()

	// Dirty clears on read, so it is consumed on every tick, armed or not.
	dirty := n.src.Dirty(ch)
	if armed || dirty {
		n.resync()
	}

	n.mu.Lock()
	if armed {
		n.armTicks++
		bound := armTicksMax
		if n.awaitSource != "" {
			bound = armTicksReadyMax
		}
		// Readiness only extends the window: the other sources (hooks, tmux)
		// report on their own schedule, so the old floor still applies.
		if (ready && n.armTicks >= armTicksMax) || n.armTicks >= bound {
			n.armPending = false
		}
	}
	n.mu.Unlock()
}

// observe records one update and sends the pushes it earned. It is also the
// path a resync takes, so a missed update fires exactly as a received one does.
func (n *notifier) observe(r runs.Run) {
	if n == nil || r.Host != "" {
		return
	}
	n.mu.Lock()
	pends := n.observeLocked(r)
	n.mu.Unlock()
	n.send(pends)
}

// observeLocked applies one observation to the maps and returns the pushes it
// earned. Caller holds mu.
func (n *notifier) observeLocked(r runs.Run) []pendingPush {
	if r.Removed {
		// The registry's listed→unlisted edge: drop the entries, so a long-lived
		// houston does not grow the maps forever and a stamp from the closed run
		// cannot fire on a later one.
		delete(n.lastState, r.ID)
		delete(n.stamps, r.ID)
		return nil
	}
	if n.lastState == nil {
		n.lastState = make(map[string]runs.State)
	}
	if n.stamps == nil {
		n.stamps = make(map[string]time.Time)
	}

	prev, seen := n.lastState[r.ID]
	n.lastState[r.ID] = r.State

	// Inside the arming window a run's first observation is the one thing that is
	// not an edge: the prime knows nothing about the episode in progress, so the
	// first sighting of a run is recorded as baseline, nothing is pushed for it,
	// and a stamp it carries is not spent. A run the window already knows is
	// observed normally, so its blocked edge fires inside the window too.
	if n.armPending && !seen {
		return nil
	}

	var pends []pendingPush
	// (b) needs-you: the edge into blocked from anything else, including from
	// the run being absent (a run that appears blocked for the first time after
	// the baseline fires too — a worker that asks immediately is exactly the
	// case this trigger exists for). A re-broadcast of the same blocked run is
	// not an edge and sends nothing.
	if prev != runs.StateBlocked && r.State == runs.StateBlocked {
		pends = append(pends, pendingPush{
			event:   push.EventNeedsYou,
			payload: push.NeedsPayload(n.needsTitle(r), needsBodyOf(r), r.ID),
		})
	}

	// (a) a reply to the owner: only the working → settled edge after a stamp.
	// blocked is not settled on purpose — (b) owns it — so a run that asks a
	// question mid-turn does not also send a reply push.
	//
	// The stamp is spent on this edge alone. The registry re-broadcasts an idle
	// run whenever a field of its signature changes, and a dirty resync replays a
	// whole snapshot, so a still-settled observation is not a settle and the run
	// keeps its stamp until stampTTL expires it.
	if at, stamped := n.stamps[r.ID]; stamped {
		if settled(r.State) && !settled(prev) {
			if working(prev) && !n.staleStamp(at) {
				pends = append(pends, pendingPush{
					event:   push.EventReply,
					payload: push.ReplyPayload(n.replyTitle(r), replyBodyOf(r), r.ID),
				})
			}
			// Spent even when the run never worked: text typed into a pane that
			// stays settled must not fire on a later unasked turn.
			delete(n.stamps, r.ID)
		}
	}
	return pends
}

// resync replays a fresh Snapshot through the same edge logic, for a tick where
// Registry.Dirty reported a dropped update, and drops the entries of runs that
// left the listing. A dirty resync never sees a Removed payload, so the absent
// runs are pruned here instead — except while the startup window is armed: a run
// can be broadcast on the channel and still be absent from the next composed
// snapshot, so pruning then would delete the baseline the window just recorded.
func (n *notifier) resync() {
	if n == nil || n.src == nil {
		return
	}
	snap := n.src.Snapshot()

	n.mu.Lock()
	seen := make(map[string]struct{}, len(snap))
	var pends []pendingPush
	for _, r := range snap {
		if r.Host != "" {
			continue
		}
		seen[r.ID] = struct{}{}
		pends = append(pends, n.observeLocked(r)...)
	}
	// While the window is armed the prune is skipped: a run can be broadcast on
	// the channel and still be absent from the next composed snapshot, so pruning
	// would delete the baseline this tick just recorded — and the run's next
	// observation would then fire as an edge from absent.
	if !n.armPending {
		for id := range n.lastState {
			if _, ok := seen[id]; !ok {
				delete(n.lastState, id)
			}
		}
		for id := range n.stamps {
			if _, ok := seen[id]; !ok {
				delete(n.stamps, id)
			}
		}
	}
	n.mu.Unlock()

	n.send(pends)
}

// ownerAsked arms trigger (a): the owner just sent this run its own input, so
// the run's next working → settled edge is a reply to them. The handlers that
// carry owner input call it; a keystroke or an empty-field Enter does not.
//
// Every stamp still in the map is checked for the 15 minute clamp on the way
// through, so an old stamp is cleared when it is consulted instead of lingering.
func (n *notifier) ownerAsked(id string) {
	if n == nil || id == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stamps == nil {
		n.stamps = make(map[string]time.Time)
	}
	now := n.clock()
	for runID, at := range n.stamps {
		if now.Sub(at) >= stampTTL {
			delete(n.stamps, runID)
		}
	}
	n.stamps[id] = now
}

// pendingPush is one earned notification: the sender event and the payload the
// push package built from plain strings (push/ never imports runs/).
type pendingPush struct {
	event   string
	payload push.Payload
}

// send delivers the pushes an update earned, unless a houston client is visible
// right now — then the payload is not sent at all, never queued for later.
// A send error is logged and dropped: no retry, no failing run, and the log
// names the event only, never the run id the payload carries.
func (n *notifier) send(pends []pendingPush) {
	if len(pends) == 0 {
		return
	}
	sender, presence, ctx := n.deps()
	if presence != nil && presence.visible(n.clock()) {
		return
	}
	if sender == nil {
		return
	}
	for _, p := range pends {
		if err := sender.Send(ctx, p.event, p.payload); err != nil {
			slog.Warn("push: notify failed", "event", p.event, "error", err)
		}
	}
}

// deps reads the fields send needs under the mutex, so a dependency swapped
// outside the run loop cannot race one in flight.
func (n *notifier) deps() (push.Sender, presenceSource, context.Context) {
	n.mu.Lock()
	defer n.mu.Unlock()
	ctx := n.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return n.sender, n.presence, ctx
}

// clock is now() with a fallback, so a notifier built without one still works.
func (n *notifier) clock() time.Time {
	if n.now == nil {
		return time.Now()
	}
	return n.now()
}

// staleStamp reports whether a stamp is past stampTTL and must no longer arm a
// reply push.
func (n *notifier) staleStamp(at time.Time) bool {
	return n.clock().Sub(at) >= stampTTL
}

// working reports whether s is a state the run is working in; those are the
// states a reply's turn starts from.
func working(s runs.State) bool {
	return s == runs.StateThinking || s == runs.StateRunning || s == runs.StateCompacting
}

// settled reports whether s is a state a turn ended in and the owner may want to
// read the answer. blocked is not settled: a question is its own trigger.
func settled(s runs.State) bool {
	return s == runs.StateIdle || s == runs.StateDone || s == runs.StateFailed || s == runs.StateReview
}

// flattenedTitle is what a notification calls the run: the crew task title, then
// the issue title, then the branch, then — for a solo run with none of them —
// its short id. It is the same order the UI titles a run in.
func flattenedTitle(r runs.Run) string {
	switch {
	case r.Crew != nil && r.Crew.Title != "":
		return r.Crew.Title
	case r.Issue != nil && r.Issue.Title != "":
		return r.Issue.Title
	case r.Branch != "":
		return r.Branch
	default:
		return shortRunID(r.ID)
	}
}

// replyTitle is trigger (a)'s title: the super agent's answer is named by who
// answered, every other run by its own title.
func (n *notifier) replyTitle(r runs.Run) string {
	if r.Crew != nil && r.Crew.Super && n.superName != "" {
		return n.superName + repliedSuffix
	}
	return flattenedTitle(r)
}

// needsTitle is trigger (b)'s title: the flattened title, then why.
func (n *notifier) needsTitle(r runs.Run) string {
	return flattenedTitle(r) + needsYouSuffix
}

// replyBodyOf is what the run did last: the message it sent, else the tool it ran.
// An empty body is left to the push builder's fixed sentence.
func replyBodyOf(r runs.Run) string {
	if r.Activity.Message != "" {
		return r.Activity.Message
	}
	return r.Activity.Tool
}

// needsBodyOf is the question a human must answer, else the attention note that
// explains why the run is blocked.
func needsBodyOf(r runs.Run) string {
	if r.Question != nil {
		return r.Question.Text
	}
	return r.AttentionNote
}

// shortRunID is the last-resort title of a run with no task, issue or branch.
// The source prefix is stripped so a pane run reads as its pane number, and a
// long opaque key is cut to something a notification centre can show.
func shortRunID(id string) string {
	s := id
	for _, prefix := range []string{"pane-", "sess-", "crew-", "key-"} {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			s = rest
			break
		}
	}
	if len(s) > shortRunIDMax {
		s = s[:shortRunIDMax]
	}
	return s
}
