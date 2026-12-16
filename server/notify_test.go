package server

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/push"
	"github.com/noamsto/houston/runs"
)

// fakeRunsSource is a runsSource a test drives by hand: it decides when an
// update arrives (the channel), when one is lost (the snapshot plus the dirty
// flag), and it signals when the notifier has primed from the first snapshot.
type fakeRunsSource struct {
	ch chan runs.Run

	mu      sync.Mutex
	snap    []runs.Run
	dirty   bool
	ready   map[string]bool
	primed  bool
	primeCh chan struct{}
	unsub   chan struct{}

	primeOnce sync.Once
	unsubOnce sync.Once
}

func newFakeRunsSource(snap ...runs.Run) *fakeRunsSource {
	return &fakeRunsSource{
		ch:      make(chan runs.Run, 64),
		snap:    snap,
		primeCh: make(chan struct{}),
		unsub:   make(chan struct{}),
	}
}

func (f *fakeRunsSource) Subscribe() chan runs.Run { return f.ch }

func (f *fakeRunsSource) Unsubscribe(chan runs.Run) {
	f.unsubOnce.Do(func() { close(f.unsub) })
}

// Snapshot returns the current snapshot, and closes primeCh once the first call
// has returned: that is the prime the notifier arms from, so a test waits for it
// before publishing state the notifier must see as new.
func (f *fakeRunsSource) Snapshot() []runs.Run {
	f.mu.Lock()
	out := append([]runs.Run(nil), f.snap...)
	first := !f.primed
	f.primed = true
	f.mu.Unlock()

	if first {
		f.primeOnce.Do(func() { close(f.primeCh) })
	}
	return out
}

// Dirty reports and clears the flag, like Registry.Dirty.
func (f *fakeRunsSource) Dirty(chan runs.Run) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.dirty
	f.dirty = false
	return d
}

func (f *fakeRunsSource) Ready(source string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready[source]
}

func (f *fakeRunsSource) setReady(source string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ready == nil {
		f.ready = map[string]bool{}
	}
	f.ready[source] = true
}

func (f *fakeRunsSource) setSnapshot(rs ...runs.Run) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snap = rs
}

func (f *fakeRunsSource) setDirty() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirty = true
}

// sentPush is one recorded Sender.Send call.
type sentPush struct {
	event   string
	payload push.Payload
}

// fakeSender records every push instead of dialling anything.
type fakeSender struct {
	mu   sync.Mutex
	sent []sentPush
	err  error
}

func (f *fakeSender) Send(_ context.Context, event string, p push.Payload) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentPush{event: event, payload: p})
	return f.err
}

func (f *fakeSender) pushes() []sentPush {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentPush(nil), f.sent...)
}

// fakePresence is the one-method presence interface over a set of client ids, so
// a test can hide one client and leave another visible.
type fakePresence struct {
	mu  sync.Mutex
	ids map[string]bool
}

func newFakePresence() *fakePresence { return &fakePresence{ids: make(map[string]bool)} }

func (p *fakePresence) visible(time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.ids) > 0
}

func (p *fakePresence) show(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ids[id] = true
}

func (p *fakePresence) hide(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.ids, id)
}

// notifyFixture is a notifier over the fakes, with a frozen clock and a short
// tick so a goroutine test does not wait two seconds.
type notifyFixture struct {
	n     *notifier
	src   *fakeRunsSource
	send  *fakeSender
	pres  *fakePresence
	clock time.Time
}

func newNotifyFixture(t *testing.T, snap ...runs.Run) *notifyFixture {
	t.Helper()
	f := &notifyFixture{
		src:   newFakeRunsSource(snap...),
		send:  &fakeSender{},
		pres:  newFakePresence(),
		clock: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC),
	}
	f.n = newNotifier(f.src, f.send, f.pres, "Garage")
	f.n.now = func() time.Time { return f.clock }
	f.n.tick = 20 * time.Millisecond
	return f
}

// start runs the notifier in a goroutine and returns a stop function that
// cancels it and waits for it to return, so no test leaves it behind.
func (f *notifyFixture) start(t *testing.T) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.n.run(ctx)
	}()
	select {
	case <-f.src.primeCh:
	case <-time.After(2 * time.Second):
		t.Fatal("notifier never primed")
	}
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("notifier did not stop")
		}
	}
}

func (f *notifyFixture) stamp(id string) {
	f.n.ownerAsked(id)
}

// closeWindow ends the startup window, so a steady-state test does not have to
// spend armTicksMax ticks on it. Wait for the arm first (armed): run sets
// armPending under the same lock as ctx, so closing it earlier would only be
// overwritten by the prime.
func (f *notifyFixture) closeWindow() { f.n.closeWindow() }

// closeWindow clears the window under the lock; it is also the helper for a
// test that drives a notifier built by New rather than by the fixture.
func (n *notifier) closeWindow() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.armPending = false
}

// startNoTick runs the notifier with a tick long enough that the timer never
// fires during a test, so the test owns the tick: "before the first tick" and
// "after it" are exact rather than a race with a 20 ms timer. tick() drives it.
func (f *notifyFixture) startNoTick(t *testing.T) func() {
	t.Helper()
	f.n.tick = time.Hour
	return f.start(t)
}

// armed waits until run has primed the baseline under the lock (ctx and
// armPending are set in that section), so an update enqueued after it is read
// after the prime.
func (f *notifyFixture) armed(t *testing.T) {
	t.Helper()
	waitUntil(t, "the baseline arm", func() bool {
		f.n.mu.Lock()
		defer f.n.mu.Unlock()
		return f.n.ctx != nil
	})
}

// tick drives one ticker tick by hand.
func (f *notifyFixture) tick() { f.n.onTick(f.src.ch) }

// observed waits until the notifier has recorded id in st, so a test can assert
// on what an update did before a tick that follows it.
func (f *notifyFixture) observed(t *testing.T, id string, st runs.State) {
	t.Helper()
	waitUntil(t, "the observation of "+id, func() bool {
		f.n.mu.Lock()
		defer f.n.mu.Unlock()
		return f.n.lastState[id] == st
	})
}

// localRun is a run that is listed on this host.
func localRun(id string, st runs.State) runs.Run {
	return runs.Run{ID: id, Agent: "claude", State: st, UpdatedAt: 1}
}

// waitUntil polls cond for up to two seconds, so a goroutine test fails loudly
// instead of hanging.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// pushesFor is the pushes recorded for one run id.
func pushesFor(sent []sentPush, id string) []sentPush {
	var out []sentPush
	for _, p := range sent {
		if strings.Contains(p.payload.Tag, id) {
			out = append(out, p)
		}
	}
	return out
}

// TestNotifyReplyEdge covers trigger (a): one push per stamped working → settled
// turn, and none while a houston client is visible.
func TestNotifyReplyEdge(t *testing.T) {
	const id = "sess-reply"

	t.Run("visible client suppresses", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.pres.show("phone")
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateThinking))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes while a client is visible: %v", got)
		}
	})

	t.Run("hidden before the settle sends", func(t *testing.T) {
		f := newNotifyFixture(t)
		// The dominant sequence: message the super agent from the phone, then
		// background it. The pagehide heartbeat must end suppression in time.
		f.pres.show("phone")
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateRunning))
		f.pres.hide("phone")
		f.n.observe(localRun(id, runs.StateIdle))

		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes = %d, want 1: %v", len(got), got)
		}
		if got[0].event != push.EventReply {
			t.Errorf("event = %q, want %q", got[0].event, push.EventReply)
		}
		if want := "houston-run:" + id + ":reply"; got[0].payload.Tag != want {
			t.Errorf("tag = %q, want %q", got[0].payload.Tag, want)
		}
		if want := "/#/fleet/" + id + "/chat"; got[0].payload.URL != want {
			t.Errorf("url = %q, want %q", got[0].payload.URL, want)
		}
	})

	t.Run("second client still visible suppresses", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.pres.show("phone")
		f.pres.show("console")
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateRunning))
		// The phone went away; the desktop console at the desk is still open, so
		// a client is still watching and the push is held.
		f.pres.hide("phone")
		f.n.observe(localRun(id, runs.StateIdle))
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes with a second client visible: %d", len(got))
		}
	})

	t.Run("every working state starts the edge", func(t *testing.T) {
		for _, working := range []runs.State{runs.StateThinking, runs.StateRunning, runs.StateCompacting} {
			for _, settled := range []runs.State{runs.StateIdle, runs.StateDone, runs.StateFailed, runs.StateReview} {
				f := newNotifyFixture(t)
				f.stamp(id)
				f.n.observe(localRun(id, working))
				f.n.observe(localRun(id, settled))
				if got := len(f.send.pushes()); got != 1 {
					t.Errorf("%s -> %s sent %d pushes, want 1", working, settled, got)
				}
			}
		}
	})

	t.Run("blocked is not a reply", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateBlocked))
		got := f.send.pushes()
		if len(got) != 1 || got[0].event != push.EventNeedsYou {
			t.Fatalf("working -> blocked must send only the needs push, got %v", got)
		}
	})
}

// TestNotifyReplyStamp covers the stamp's lifetime: no stamp, no push; a stamp
// past 15 minutes is dropped; a fired stamp cannot fire twice; and a settle that
// never worked spends the stamp.
func TestNotifyReplyStamp(t *testing.T) {
	const id = "sess-stamp"

	t.Run("no stamp sends nothing", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes without a stamp: %v", got)
		}
	})

	t.Run("a stamp older than 15 minutes sends nothing", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.stamp(id)
		f.clock = f.clock.Add(stampTTL + time.Minute)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes from a stale stamp: %v", got)
		}
		if _, ok := f.n.stamps[id]; ok {
			t.Fatal("stale stamp was not cleared")
		}
	})

	t.Run("a stamp exactly at 15 minutes is stale", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.stamp(id)
		f.clock = f.clock.Add(stampTTL)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes at the clamp boundary: %v", got)
		}
	})

	t.Run("the stamp is spent by firing", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes = %d, want 1", got)
		}
		if _, ok := f.n.stamps[id]; ok {
			t.Fatal("stamp survived firing")
		}
		// The same run works again, with no owner message in between.
		f.n.observe(localRun(id, runs.StateIdle))
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes after a second unasked turn = %d, want 1", got)
		}
	})

	t.Run("a settle without working spends the stamp", func(t *testing.T) {
		f := newNotifyFixture(t)
		// Text typed into an idle pane: the run settles at once, so nothing is
		// owed now — and the stamp must not survive to a later unasked turn.
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes = %d, want 1", got)
		}

		f2 := newNotifyFixture(t)
		f2.stamp(id)
		f2.n.observe(localRun(id, runs.StateIdle)) // settled, never worked
		if got := len(f2.send.pushes()); got != 0 {
			t.Fatalf("pushes for a settle with no working observation: %d", got)
		}
		if _, ok := f2.n.stamps[id]; ok {
			t.Fatal("stamp survived a settle that never worked")
		}
	})

	t.Run("ownerAsked clamps old stamps on the way through", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.stamp("sess-old")
		f.clock = f.clock.Add(stampTTL + time.Minute)
		f.stamp(id)
		if _, ok := f.n.stamps["sess-old"]; ok {
			t.Fatal("old stamp survived ownerAsked")
		}
		if _, ok := f.n.stamps[id]; !ok {
			t.Fatal("fresh stamp missing")
		}
	})

	t.Run("a second stamp asks again", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 2 {
			t.Fatalf("pushes across two asked turns = %d, want 2", got)
		}
	})
}

// TestNotifyReplyStampSurvivesRebroadcast covers the stamp's spend edge: only
// the transition into settled spends it, never an observation that just reports
// a settled state. The registry re-broadcasts an idle run whenever a field of
// its signature changes, and a dirty resync replays a whole snapshot — spending
// the stamp there would drop it before the run ever reached working.
func TestNotifyReplyStampSurvivesRebroadcast(t *testing.T) {
	const id = "sess-rebroadcast"

	t.Run("an idle re-broadcast keeps the stamp and the turn still fires", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateIdle)) // the run is idle when the owner writes
		f.stamp(id)

		// Every field the registry's signature carries, changed while idle.
		rebroadcast := localRun(id, runs.StateIdle)
		rebroadcast.Activity = runs.Activity{Message: "wrote the design note", Tool: "edit"}
		rebroadcast.Tokens = runs.Tokens{Input: 1200, Output: 340}
		rebroadcast.Context = &runs.Context{Used: 9000, Limit: 200000}
		rebroadcast.DraftKey = "draft-2"
		f.n.observe(rebroadcast)
		f.n.observe(rebroadcast)
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes for an idle re-broadcast: %v", got)
		}
		f.n.mu.Lock()
		_, stamped := f.n.stamps[id]
		f.n.mu.Unlock()
		if !stamped {
			t.Fatal("an idle re-broadcast spent the stamp")
		}

		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		got := f.send.pushes()
		if len(got) != 1 || got[0].event != push.EventReply {
			t.Fatalf("pushes for the asked turn = %v, want one reply", got)
		}
	})

	t.Run("idle → idle then a real turn fires once", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateIdle))
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateIdle))
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes = %d, want 1", got)
		}
		// Firing spent the stamp: the next unasked turn is silent.
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes after a second unasked turn = %d, want 1", got)
		}
	})

	t.Run("a settle that never worked still spends the stamp", func(t *testing.T) {
		f := newNotifyFixture(t)
		// Text typed into an idle pane whose run was never seen working: the first
		// observation of the run is the settle itself, which is the edge into
		// settled and spends the stamp.
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateIdle))
		f.n.mu.Lock()
		_, stamped := f.n.stamps[id]
		f.n.mu.Unlock()
		if stamped {
			t.Fatal("the stamp survived a settle that never worked")
		}
		// A later unasked turn must not fire on it.
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 0 {
			t.Fatalf("pushes for a later unasked turn = %d, want 0", got)
		}

		// Same on a real transition: blocked → idle settles without working, so
		// only the needs push went out and the stamp is gone.
		f2 := newNotifyFixture(t)
		f2.n.observe(localRun(id, runs.StateBlocked))
		f2.stamp(id)
		f2.n.observe(localRun(id, runs.StateIdle))
		if got := f2.send.pushes(); len(got) != 1 || got[0].event != push.EventNeedsYou {
			t.Fatalf("pushes = %v, want only the needs push", got)
		}
		f2.n.mu.Lock()
		_, stamped = f2.n.stamps[id]
		f2.n.mu.Unlock()
		if stamped {
			t.Fatal("the stamp survived a blocked → idle settle")
		}
	})

	t.Run("a dirty resync does not spend the stamp", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateIdle))
		f.stamp(id)

		// The fan-out dropped an update, so the tick replays the whole snapshot,
		// idle run included.
		f.src.setSnapshot(localRun(id, runs.StateIdle))
		f.n.resync()
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes from a resync of an idle stamped run: %v", got)
		}
		f.n.mu.Lock()
		_, stamped := f.n.stamps[id]
		f.n.mu.Unlock()
		if !stamped {
			t.Fatal("a dirty resync spent the stamp")
		}

		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes after the resync = %d, want 1", got)
		}
	})
}

// TestNotifyNeedsEdge covers trigger (b): one push per blocked episode, none for
// a re-broadcast of the same episode, and works for a crew-layer run whose Since
// is 0 (it carries no stamp of its own).
func TestNotifyNeedsEdge(t *testing.T) {
	const id = "crew-worker"

	blocked := runs.Run{
		ID:       id,
		Agent:    "claude",
		State:    runs.StateBlocked,
		Crew:     &runs.CrewRef{Title: "fix the flaky test"},
		Question: &runs.Question{Text: "May I push?"},
		Since:    0, // crew-layer runs never carry a per-episode stamp
	}

	t.Run("one push per episode", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(blocked)
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes into blocked = %d, want 1", got)
		}
		// A re-broadcast of the same still-blocked run is not an edge.
		f.n.observe(blocked)
		f.n.observe(blocked)
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes after repeats = %d, want 1", got)
		}
	})

	t.Run("two episodes across a working state", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(blocked)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(blocked)
		if got := len(f.send.pushes()); got != 2 {
			t.Fatalf("pushes across two episodes = %d, want 2", got)
		}
	})

	t.Run("blocked straight from idle", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateIdle))
		f.n.observe(blocked)
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes idle -> blocked = %d, want 1", got)
		}
	})

	t.Run("a run absent from the baseline fires", func(t *testing.T) {
		// SPEC trigger (b): "the edge into StateBlocked from anything else (or
		// from the run being absent)". A run that appears already blocked — a
		// worker that asks on its first turn — is exactly that case, and the
		// baseline prime is what keeps a restart from replaying an old episode
		// (TestNotifyBaseline).
		f := newNotifyFixture(t)
		f.n.observe(blocked)
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes for a run absent from the baseline = %d, want 1", got)
		}
	})

	t.Run("payload", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(blocked)
		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes = %d, want 1", len(got))
		}
		if got[0].event != push.EventNeedsYou {
			t.Errorf("event = %q, want %q", got[0].event, push.EventNeedsYou)
		}
		if want := "fix the flaky test needs you"; got[0].payload.Title != want {
			t.Errorf("title = %q, want %q", got[0].payload.Title, want)
		}
		if want := "May I push?"; got[0].payload.Body != want {
			t.Errorf("body = %q, want %q", got[0].payload.Body, want)
		}
		if want := "houston-run:" + id + ":needs"; got[0].payload.Tag != want {
			t.Errorf("tag = %q, want %q", got[0].payload.Tag, want)
		}
	})

	t.Run("attention note is the body without a question", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(runs.Run{ID: id, Agent: "claude", State: runs.StateBlocked, AttentionNote: "its last turn failed"})
		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes = %d, want 1", len(got))
		}
		if want := "its last turn failed"; got[0].payload.Body != want {
			t.Errorf("body = %q, want %q", got[0].payload.Body, want)
		}
		if !strings.Contains(got[0].payload.Title, "needs you") {
			t.Errorf("title = %q, want a needs-you suffix", got[0].payload.Title)
		}
	})
}

// TestNotifyPayloads pins the title/body flattening from Run fields, which is
// all push/ ever sees: no transcript, no session id.
func TestNotifyPayloads(t *testing.T) {
	const id = "sess-payload"

	// reply drives one stamped working → settled turn and returns the payload
	// it earned, so a subtest can make several calls on one fixture.
	reply := func(t *testing.T, f *notifyFixture, r runs.Run) push.Payload {
		t.Helper()
		before := len(f.send.pushes())
		f.stamp(r.ID)
		r.State = runs.StateRunning
		f.n.observe(r)
		r.State = runs.StateIdle
		f.n.observe(r)
		got := f.send.pushes()
		if len(got) != before+1 {
			t.Fatalf("pushes = %d, want %d", len(got), before+1)
		}
		return got[len(got)-1].payload
	}
	// needs drives one blocked episode and returns the payload it earned.
	needs := func(t *testing.T, f *notifyFixture, r runs.Run) push.Payload {
		t.Helper()
		before := len(f.send.pushes())
		work := r
		work.State = runs.StateRunning
		f.n.observe(work)
		r.State = runs.StateBlocked
		f.n.observe(r)
		got := f.send.pushes()
		if len(got) != before+1 {
			t.Fatalf("pushes = %d, want %d", len(got), before+1)
		}
		return got[len(got)-1].payload
	}

	t.Run("super agent reply names who answered", func(t *testing.T) {
		f := newNotifyFixture(t)
		p := reply(t, f, runs.Run{
			ID: id, Agent: "claude", Branch: "garage/dispatch",
			Crew: &runs.CrewRef{Title: "wire the notifier", Super: true},
		})
		if want := "Garage replied"; p.Title != want {
			t.Errorf("title = %q, want %q", p.Title, want)
		}
	})

	t.Run("a super run without a super name falls back", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.superName = ""
		p := reply(t, f, runs.Run{
			ID: id, Agent: "claude",
			Crew: &runs.CrewRef{Title: "wire the notifier", Super: true},
		})
		if want := "wire the notifier"; p.Title != want {
			t.Errorf("title = %q, want %q", p.Title, want)
		}
	})

	t.Run("worker reply uses the crew task title", func(t *testing.T) {
		f := newNotifyFixture(t)
		p := reply(t, f, runs.Run{
			ID: id, Agent: "claude", Branch: "feat/x",
			Crew: &runs.CrewRef{Title: "wire the notifier"},
		})
		if want := "wire the notifier"; p.Title != want {
			t.Errorf("title = %q, want %q", p.Title, want)
		}
	})

	t.Run("issue title, then branch, then the short id", func(t *testing.T) {
		f := newNotifyFixture(t)
		if p := reply(t, f, runs.Run{ID: id, Agent: "claude", Branch: "feat/x", Issue: &runs.IssueRef{ID: "#455", Title: "the PWA issue"}}); p.Title != "the PWA issue" {
			t.Errorf("title = %q, want the issue title", p.Title)
		}
		if p := reply(t, f, runs.Run{ID: id, Agent: "claude", Branch: "feat/x"}); p.Title != "feat/x" {
			t.Errorf("title = %q, want the branch", p.Title)
		}
		// A solo run with none of them still gets a title, not an empty one.
		if p := reply(t, f, runs.Run{ID: "pane-307", Agent: "claude"}); p.Title != "307" {
			t.Errorf("title = %q, want the short run id", p.Title)
		}
		if p := reply(t, f, runs.Run{ID: "crew-abcdefghijklmnop", Agent: "claude"}); p.Title != "abcdefghijkl" {
			t.Errorf("title = %q, want the id cut short", p.Title)
		}
	})

	t.Run("reply body is the message, else the tool", func(t *testing.T) {
		f := newNotifyFixture(t)
		if p := reply(t, f, runs.Run{ID: id, Agent: "claude", Branch: "feat/x", Activity: runs.Activity{Message: "PR #455 is green", Tool: "bash"}}); p.Body != "PR #455 is green" {
			t.Errorf("body = %q, want the message", p.Body)
		}
		if p := reply(t, f, runs.Run{ID: id, Agent: "claude", Branch: "feat/x", Activity: runs.Activity{Tool: "bash"}}); p.Body != "bash" {
			t.Errorf("body = %q, want the tool", p.Body)
		}
		// Nothing to show: the push builder's fixed sentence, never a blank body.
		if p := reply(t, f, runs.Run{ID: id, Agent: "claude", Branch: "feat/x"}); p.Body != "replied" {
			t.Errorf("body = %q, want the fallback sentence", p.Body)
		}
	})

	t.Run("needs title and body", func(t *testing.T) {
		f := newNotifyFixture(t)
		p := needs(t, f, runs.Run{ID: id, Agent: "claude", Branch: "feat/x", Question: &runs.Question{Text: "Which branch?"}})
		if want := "feat/x needs you"; p.Title != want {
			t.Errorf("title = %q, want %q", p.Title, want)
		}
		if p.Body != "Which branch?" {
			t.Errorf("body = %q, want the question", p.Body)
		}
		if p := needs(t, f, runs.Run{ID: id, Agent: "claude", Branch: "feat/x"}); p.Body != "waiting on you" {
			t.Errorf("body = %q, want the fallback sentence", p.Body)
		}
	})

	t.Run("no payload carries a session id", func(t *testing.T) {
		f := newNotifyFixture(t)
		r := runs.Run{ID: id, Agent: "claude", Branch: "feat/x", Session: "internal-session", CrewSession: "internal-crew-session"}
		for _, p := range []push.Payload{reply(t, f, r), needs(t, f, r)} {
			for _, field := range []string{p.Title, p.Body, p.Tag, p.URL} {
				if strings.Contains(field, "internal-session") || strings.Contains(field, "internal-crew-session") {
					t.Fatalf("payload field %q carries an internal session id", field)
				}
			}
		}
	})
}

// TestNotifyBaseline covers the subscribe-then-prime order: a snapshot that is
// already blocked sends nothing (no replay after restart), while a delta that
// arrived between Subscribe and the prime is a buffered observation that fires.
func TestNotifyBaseline(t *testing.T) {
	const idA = "sess-baseline"
	const idB = "sess-delta"

	blockedA := runs.Run{ID: idA, Agent: "claude", State: runs.StateBlocked, Crew: &runs.CrewRef{Title: "already waiting"}}

	t.Run("an already blocked snapshot sends nothing", func(t *testing.T) {
		f := newNotifyFixture(t, blockedA)
		stop := f.start(t)
		defer stop()
		f.armed(t)
		f.closeWindow()

		// Both updates are queued in order and read in order: A is a repeat of
		// the baseline state and must send nothing, B is new and must fire.
		f.src.ch <- blockedA
		f.src.ch <- runs.Run{ID: idB, Agent: "claude", State: runs.StateBlocked, Crew: &runs.CrewRef{Title: "just asked"}}

		waitUntil(t, "the new run's push", func() bool {
			return len(f.send.pushes()) > 0
		})
		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes = %d, want only the new run's: %v", len(got), got)
		}
		if len(pushesFor(got, idB)) != 1 {
			t.Fatalf("the push was not for the new run: %v", got)
		}
		if len(pushesFor(got, idA)) != 0 {
			t.Fatalf("the baseline run replayed: %v", got)
		}
	})

	t.Run("a delta buffered before the prime fires", func(t *testing.T) {
		// A populated baseline is a real one: a run that appears after it is an
		// ordinary observation once the window is over (TestNotifyStartupArming
		// covers the window itself). Two updates are buffered before the prime so
		// the assertion does not depend on whether the window is closed by the
		// time the loop reads them: the first is the run's first observation
		// either way, and the second is the blocked edge, which fires because the
		// run is known by then.
		f := newNotifyFixture(t, localRun("sess-other", runs.StateIdle))
		f.src.ch <- localRun(idA, runs.StateRunning) // arrives between Subscribe and Snapshot
		f.src.ch <- blockedA
		stop := f.start(t)
		defer stop()
		f.armed(t)
		f.closeWindow()

		waitUntil(t, "the buffered run's push", func() bool {
			return len(pushesFor(f.send.pushes(), idA)) > 0
		})
		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes = %d, want 1: %v", len(got), got)
		}
		if got[0].event != push.EventNeedsYou {
			t.Errorf("event = %q, want %q", got[0].event, push.EventNeedsYou)
		}
	})
}

// TestNotifyStartupArming covers the startup window: server.go starts the
// notifier before the run sources feed the registry, so the prime races them
// whatever it holds. The window disarms a run's first observation only — that
// run is recorded as baseline instead of pushed, so a restart does not send one
// "needs you" per already-blocked run — while a run the window already knows
// fires its edges normally, and the window closes only at armTicksMax.
func TestNotifyStartupArming(t *testing.T) {
	const idA = "sess-blocked-at-startup"

	blocked := runs.Run{ID: idA, Agent: "claude", State: runs.StateBlocked, Crew: &runs.CrewRef{Title: "already waiting"}}

	t.Run("a blocked run in the window sends nothing and stays baseline", func(t *testing.T) {
		f := newNotifyFixture(t) // empty snapshot: the startup case
		stop := f.startNoTick(t)
		defer stop()
		f.armed(t)

		f.src.ch <- blocked
		f.observed(t, idA, runs.StateBlocked)
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes inside the arming window: %v", got)
		}

		// The registry composes the same run, so the window's resync records it
		// as the baseline.
		f.src.setSnapshot(blocked)
		f.tick() // resyncs; the window stays open until the bound
		// Still blocked after it: the run is baseline now, so a repeat is not an
		// edge. A second run gates the assertion, since the repeat leaves the
		// recorded state unchanged.
		f.src.ch <- blocked
		f.src.ch <- localRun("sess-fence", runs.StateIdle)
		f.observed(t, "sess-fence", runs.StateIdle)
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes after the tick for a baseline run: %v", got)
		}
	})

	t.Run("a run seen in the window still fires its blocked edge", func(t *testing.T) {
		f := newNotifyFixture(t)
		stop := f.startNoTick(t)
		defer stop()
		f.armed(t)

		// The run was already working when houston started: recorded, not pushed.
		f.src.ch <- localRun(idA, runs.StateRunning)
		f.observed(t, idA, runs.StateRunning)
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes inside the arming window: %v", got)
		}

		// The snapshot follows the channel: Snapshot() is the registry's
		// composition, so it lists the run still working.
		f.src.setSnapshot(localRun(idA, runs.StateRunning))
		f.tick()            // still inside the window
		f.src.ch <- blocked // working → blocked: the run is known, so this is an edge
		waitUntil(t, "the needs push", func() bool {
			return len(pushesFor(f.send.pushes(), idA)) > 0
		})
		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes = %d, want 1: %v", len(got), got)
		}
		if got[0].event != push.EventNeedsYou {
			t.Errorf("event = %q, want %q", got[0].event, push.EventNeedsYou)
		}
	})

	t.Run("a run first observed blocked after a populated baseline sends nothing", func(t *testing.T) {
		// The window always opens, because a non-empty prime races the sources
		// as well: the hook, tmux and crew sources start feeding the registry
		// after this notifier. A run that first shows up after such a baseline is
		// still a first observation — it may have been blocked before houston
		// started — so it is recorded instead of pushed.
		f := newNotifyFixture(t) // empty snapshot: the startup case
		stop := f.startNoTick(t)
		defer stop()
		f.armed(t)

		f.src.setSnapshot(localRun("sess-hook", runs.StateIdle))
		f.tick()
		for range 3 {
			f.tick()
		}
		f.n.mu.Lock()
		arming := f.n.armPending
		f.n.mu.Unlock()
		if !arming {
			t.Error("the window closed before the bound")
		}

		f.src.ch <- blocked
		f.observed(t, idA, runs.StateBlocked)
		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes for a first observation inside the window: %v", got)
		}
	})

	t.Run("a known run's blocked edge fires inside the window", func(t *testing.T) {
		// The window disarms exactly one thing, a run's first observation: a run
		// it already knows is observed normally, so its blocked edge is not
		// delayed until the bound.
		f := newNotifyFixture(t)
		stop := f.startNoTick(t)
		defer stop()
		f.armed(t)

		f.src.ch <- localRun(idA, runs.StateRunning)
		f.observed(t, idA, runs.StateRunning)
		f.tick()
		f.n.mu.Lock()
		arming := f.n.armPending
		f.n.mu.Unlock()
		if !arming {
			t.Error("the window closed before the bound")
		}

		f.src.ch <- blocked
		waitUntil(t, "the needs push", func() bool {
			return len(pushesFor(f.send.pushes(), idA)) > 0
		})
		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes = %d, want 1: %v", len(got), got)
		}
		if got[0].event != push.EventNeedsYou {
			t.Errorf("event = %q, want %q", got[0].event, push.EventNeedsYou)
		}
	})

	t.Run("a non-empty snapshot is still armed", func(t *testing.T) {
		// A non-empty prime races the sources too, so the window opens whatever
		// the prime held.
		f := newNotifyFixture(t, localRun("sess-idle-baseline", runs.StateIdle))
		stop := f.startNoTick(t)
		defer stop()
		f.armed(t)

		f.n.mu.Lock()
		arming := f.n.armPending
		f.n.mu.Unlock()
		if !arming {
			t.Fatal("a non-empty baseline did not arm the startup window")
		}

		// Once the window is over, a run that appears blocked after the baseline
		// fires without waiting for a tick.
		f.closeWindow()
		f.src.ch <- blocked
		waitUntil(t, "the needs push", func() bool {
			return len(pushesFor(f.send.pushes(), idA)) > 0
		})
	})

	t.Run("a first-tick dirty resync records the startup baseline", func(t *testing.T) {
		// The window's first tick resyncs the empty baseline from a fresh
		// snapshot, so a run that was already blocked before houston started
		// lands as baseline instead of firing a needs-you edge, and the stamp it
		// carries is not spent.
		const idB = "sess-after"
		f := newNotifyFixture(t) // empty snapshot: the startup case
		stop := f.startNoTick(t)
		defer stop()
		f.armed(t)

		f.stamp(idB)
		f.src.setSnapshot(localRun(idA, runs.StateBlocked), localRun(idB, runs.StateIdle))
		f.src.setDirty()
		f.tick()

		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes on the first-tick resync: %v", got)
		}
		f.n.mu.Lock()
		state := f.n.lastState[idA]
		arming := f.n.armPending
		_, stamped := f.n.stamps[idB]
		f.n.mu.Unlock()
		if state != runs.StateBlocked {
			t.Errorf("lastState[%s] = %q, want %q", idA, state, runs.StateBlocked)
		}
		if !arming {
			t.Error("the window closed before the bound")
		}
		if !stamped {
			t.Error("the first-tick resync spent a stamp")
		}

		// The window is still open, but idB is one the window already knows, so its
		// blocked edge fires inside it: only a first observation is disarmed.
		f.src.setSnapshot(localRun(idA, runs.StateBlocked), localRun(idB, runs.StateBlocked))
		f.src.setDirty()
		f.tick()
		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes after the window = %d, want 1: %v", len(got), got)
		}
		if len(pushesFor(got, idB)) != 1 {
			t.Fatalf("the push was not for %s: %v", idB, got)
		}
	})

	t.Run("a run only in the snapshot fires nothing on the first tick", func(t *testing.T) {
		// The run sources may not have fed the registry by the first tick, so
		// nothing reports a drop and Dirty stays false. The window must still take
		// that tick's snapshot as the baseline: clearing on an empty one would
		// prune nothing but start the next observation from prev == "", which
		// fires needs-you for an episode that was already in progress.
		f := newNotifyFixture(t) // empty snapshot: the startup case
		stop := f.startNoTick(t)
		defer stop()
		f.armed(t)

		f.src.setSnapshot(localRun(idA, runs.StateBlocked))
		f.tick() // no setDirty(): nothing reported a dropped update

		if got := f.send.pushes(); len(got) != 0 {
			t.Fatalf("pushes on the first tick: %v", got)
		}
		f.n.mu.Lock()
		state := f.n.lastState[idA]
		arming := f.n.armPending
		f.n.mu.Unlock()
		if state != runs.StateBlocked {
			t.Errorf("lastState[%s] = %q, want %q", idA, state, runs.StateBlocked)
		}
		if !arming {
			t.Error("the window closed before the bound")
		}
	})

	t.Run("an empty fleet ends the window at the bound", func(t *testing.T) {
		// A genuinely empty fleet must not stay armed forever: that would suppress
		// a later, genuinely new blocked run rather than an already-running one.
		f := newNotifyFixture(t) // empty snapshot, and no channel traffic
		stop := f.startNoTick(t)
		defer stop()
		f.armed(t)

		for range armTicksMax {
			f.tick()
		}
		f.n.mu.Lock()
		arming := f.n.armPending
		f.n.mu.Unlock()
		if arming {
			t.Fatalf("the window was still open after %d ticks on an empty fleet", armTicksMax)
		}

		// Closed: the same run entering blocked now is an edge, not baseline.
		f.src.setSnapshot(localRun(idA, runs.StateBlocked))
		f.src.setDirty()
		f.tick()
		got := f.send.pushes()
		if len(got) != 1 {
			t.Fatalf("pushes after the bound = %d, want 1: %v", len(got), got)
		}
		if len(pushesFor(got, idA)) != 1 {
			t.Fatalf("the push was not for %s: %v", idA, got)
		}
		if got[0].event != push.EventNeedsYou {
			t.Errorf("event = %q, want %q", got[0].event, push.EventNeedsYou)
		}
	})
}

// TestNotifyPeerRunSkipped pins the population: a peer run is mirrored state
// whose push belongs to the host that owns it, and no owner stamp can land here
// (the peer-addressed routes are forwarded, peerOr).
func TestNotifyPeerRunSkipped(t *testing.T) {
	f := newNotifyFixture(t)
	peer := func(st runs.State) runs.Run {
		return runs.Run{ID: "peer-a.pane-42", Host: "peer-a", Agent: "claude", State: st, Branch: "feat/remote"}
	}
	f.n.observe(peer(runs.StateRunning))
	f.n.observe(peer(runs.StateBlocked))
	f.n.observe(peer(runs.StateIdle))
	f.n.observe(peer(runs.StateBlocked))
	// Even a stamp cannot make a peer run push.
	f.stamp("peer-a.pane-42")
	f.n.observe(peer(runs.StateRunning))
	f.n.observe(peer(runs.StateIdle))

	if got := f.send.pushes(); len(got) != 0 {
		t.Fatalf("pushes for peer runs: %v", got)
	}
	f.n.mu.Lock()
	defer f.n.mu.Unlock()
	if _, ok := f.n.lastState["peer-a.pane-42"]; ok {
		t.Fatal("a peer run was recorded in lastState")
	}
}

// TestNotifyRemoved covers the registry's listed→unlisted broadcast: the
// entries go, so a stamp from the closed run can never fire on a later one.
func TestNotifyRemoved(t *testing.T) {
	const id = "sess-gone"

	t.Run("a stale stamp is dropped with the run", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.stamp(id)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(runs.Run{ID: id, Removed: true})
		f.n.mu.Lock()
		_, hadState := f.n.lastState[id]
		_, hadStamp := f.n.stamps[id]
		f.n.mu.Unlock()
		if hadState || hadStamp {
			t.Fatalf("Removed left entries: state=%v stamp=%v", hadState, hadStamp)
		}
		// The run is gone; nothing fires afterwards.
		f.n.observe(localRun(id, runs.StateIdle))
		if got := len(f.send.pushes()); got != 0 {
			t.Fatalf("pushes after removal = %d, want 0", got)
		}
	})

	t.Run("a fresh episode after removal fires", func(t *testing.T) {
		f := newNotifyFixture(t)
		f.n.observe(localRun(id, runs.StateRunning))
		f.n.observe(runs.Run{ID: id, Removed: true})
		// The same key can be listed again (a re-listing keeps the pane id), and
		// an absent run entering blocked is trigger (b)'s edge.
		f.n.observe(localRun(id, runs.StateBlocked))
		if got := len(f.send.pushes()); got != 1 {
			t.Fatalf("pushes for a fresh blocked episode = %d, want 1", got)
		}
	})
}

// TestNotifyDirtyResync covers a lost broadcast: the registry's fan-out drops an
// update and sets Dirty, so the tick must resync from a fresh snapshot — the
// dropped update being the blocked edge is exactly the case a receive-only check
// would miss. It primes from a real baseline because the startup window's
// first-tick resync records the baseline instead (TestNotifyStartupArming).
func TestNotifyDirtyResync(t *testing.T) {
	f := newNotifyFixture(t, localRun("sess-baseline", runs.StateIdle))
	stop := f.start(t)
	defer stop()
	f.armed(t)
	f.closeWindow()

	// The channel is full: a real broadcast would have been dropped and flagged.
	for i := range 64 {
		f.src.ch <- localRun("sess-filler-"+strconv.Itoa(i), runs.StateIdle)
	}
	missed := runs.Run{ID: "sess-lost", Agent: "claude", State: runs.StateBlocked, Crew: &runs.CrewRef{Title: "dropped update"}}
	f.src.setSnapshot(missed)
	f.src.setDirty()

	waitUntil(t, "the resynced push", func() bool {
		return len(f.send.pushes()) > 0
	})
	got := f.send.pushes()
	if len(got) != 1 {
		t.Fatalf("pushes = %d, want 1: %v", len(got), got)
	}
	if len(pushesFor(got, "sess-lost")) != 1 {
		t.Fatalf("the push was not for the missed run: %v", got)
	}
	// Dirty clears on read, so the next tick does not re-fire it.
	time.Sleep(4 * f.n.tick)
	if got := f.send.pushes(); len(got) != 1 {
		t.Fatalf("pushes after the resync = %d, want still 1", len(got))
	}
}

// TestNotifyResyncPrunesAbsentRuns covers resync's other half: a dirty resync
// never sees a Removed payload, so the runs it no longer lists are pruned here.
func TestNotifyResyncPrunesAbsentRuns(t *testing.T) {
	f := newNotifyFixture(t)
	f.stamp("sess-closed")
	f.n.observe(localRun("sess-closed", runs.StateRunning))
	f.n.observe(localRun("sess-open", runs.StateRunning))

	f.src.setSnapshot(localRun("sess-open", runs.StateRunning))
	f.n.resync()

	f.n.mu.Lock()
	defer f.n.mu.Unlock()
	if _, ok := f.n.lastState["sess-closed"]; ok {
		t.Fatal("lastState kept a run absent from the snapshot")
	}
	if _, ok := f.n.stamps["sess-closed"]; ok {
		t.Fatal("stamps kept a run absent from the snapshot")
	}
	if _, ok := f.n.lastState["sess-open"]; !ok {
		t.Fatal("resync dropped a run still in the snapshot")
	}
}

// TestNotifySenderError covers a failed send: it is logged and dropped, and the
// next episode still goes out.
func TestNotifySenderError(t *testing.T) {
	f := newNotifyFixture(t)
	f.send.err = errors.New("push: 1 of 1 needs pushes failed")

	f.n.observe(localRun("sess-a", runs.StateRunning))
	f.n.observe(localRun("sess-a", runs.StateBlocked))
	f.n.observe(localRun("sess-a", runs.StateRunning))
	f.n.observe(localRun("sess-a", runs.StateBlocked))

	if got := len(f.send.pushes()); got != 2 {
		t.Fatalf("send attempts = %d, want 2 (a failure is not retried but never blocks)", got)
	}
}

// TestNotifyNoSender covers a houston with push unavailable: it computes the
// edges and sends nothing, rather than panicking.
func TestNotifyNoSender(t *testing.T) {
	f := newNotifyFixture(t)
	f.n.sender = nil
	f.n.observe(localRun("sess-a", runs.StateRunning))
	f.n.observe(localRun("sess-a", runs.StateBlocked))
	if got := len(f.send.pushes()); got != 0 {
		t.Fatalf("pushes with no sender: %d", got)
	}
}

// TestNotifyStopsOnCancel proves the property Close relies on: run returns on
// cancellation and unsubscribes, so it cannot be left holding a channel.
func TestNotifyStopsOnCancel(t *testing.T) {
	f := newNotifyFixture(t)
	stop := f.start(t)
	stop()
	select {
	case <-f.src.unsub:
	default:
		t.Fatal("notifier did not unsubscribe")
	}
}

// TestNotifyNewServerWiring proves New builds the notifier, starts it on
// sourcesWG against the real registry, and that Close returns well inside
// closeTimeout with it running.
func TestNotifyNewServerWiring(t *testing.T) {
	s := newFullServer(t, Config{StatusDir: t.TempDir(), Mode: mode.Dispatcher})

	if s.notifier == nil {
		t.Fatal("New built no notifier")
	}
	if s.notifier.src != s.runs {
		t.Fatal("the notifier does not read the server's registry")
	}
	if s.notifier.sender != s.pushSender {
		t.Fatal("the notifier does not use the server's sender")
	}
	if s.notifier.presence != s.presence {
		t.Fatal("the notifier does not consult the server's presence")
	}

	// The prime records ctx and the baseline under one lock, so seeing ctx set
	// proves the baseline is armed and the channel is being read; applying after
	// that is an observation the notifier must treat as new.
	waitUntil(t, "the notifier baseline", func() bool {
		s.notifier.mu.Lock()
		defer s.notifier.mu.Unlock()
		return s.notifier.ctx != nil
	})

	rec := &fakeSender{}
	s.notifier.mu.Lock()
	s.notifier.sender = rec
	s.notifier.mu.Unlock()
	// server.go starts the notifier before the run sources, so the startup
	// window is always open here; this test drives the steady state, which
	// TestNotifyStartupArming covers.
	s.notifier.closeWindow()

	// Drive the real registry through its own Apply, so the wiring is proven end
	// to end: a listed local run that starts working, then asks the owner.
	const key = "%999901"
	id := runs.PaneRunID(key)
	s.runs.Apply(runs.Delta{Source: "hooks", Key: key, Run: runs.Run{Agent: "claude", State: runs.StateRunning}})
	s.runs.Apply(runs.Delta{Source: "hooks", Key: key, Run: runs.Run{
		Agent:    "claude",
		State:    runs.StateBlocked,
		Question: &runs.Question{Text: "May I proceed?"},
	}})
	waitUntil(t, "the needs push", func() bool {
		return len(pushesFor(rec.pushes(), id)) > 0
	})
	if got := len(pushesFor(rec.pushes(), id)); got != 1 {
		t.Fatalf("pushes for the run = %d, want 1", got)
	}

	start := time.Now()
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= closeTimeout {
		t.Fatalf("Close took %s with the notifier running, want under %s", elapsed, closeTimeout)
	}

	// Nothing reads the registry on this run's behalf once Close has returned:
	// the notifier is gone (it returned from the cancelled ctx, or Close waited
	// for it — the wiring puts it on sourcesWG, so either way it is not tracked
	// as live any more), and no further push goes out.
	before := len(pushesFor(rec.pushes(), id))
	s.runs.Apply(runs.Delta{Source: "hooks", Key: key, Run: runs.Run{Agent: "claude", State: runs.StateRunning}})
	s.runs.Apply(runs.Delta{Source: "hooks", Key: key, Run: runs.Run{Agent: "claude", State: runs.StateBlocked}})
	time.Sleep(100 * time.Millisecond)
	if after := len(pushesFor(rec.pushes(), id)); after != before {
		t.Fatalf("the notifier still reads the registry after Close: %d new pushes", after-before)
	}
}

// TestNotifyResyncSkipsPruneWhileArmed pins resync's prune skip directly: while
// the startup window is armed a run absent from the snapshot keeps its baseline
// and stamp, and the same resync prunes it once the window has closed.
func TestNotifyResyncSkipsPruneWhileArmed(t *testing.T) {
	f := newNotifyFixture(t)
	f.stamp("sess-gone")
	f.n.observe(localRun("sess-gone", runs.StateRunning))
	f.n.observe(localRun("sess-open", runs.StateRunning))
	f.src.setSnapshot(localRun("sess-open", runs.StateRunning))

	f.n.mu.Lock()
	f.n.armPending = true
	f.n.mu.Unlock()
	f.n.resync()

	f.n.mu.Lock()
	_, stateKept := f.n.lastState["sess-gone"]
	_, stampKept := f.n.stamps["sess-gone"]
	f.n.mu.Unlock()
	if !stateKept || !stampKept {
		t.Fatalf("armed resync pruned sess-gone: lastState kept=%v, stamps kept=%v", stateKept, stampKept)
	}

	f.closeWindow()
	f.n.resync()

	f.n.mu.Lock()
	defer f.n.mu.Unlock()
	if _, ok := f.n.lastState["sess-gone"]; ok {
		t.Fatal("resync after the window closed kept an absent run")
	}
}

// TestNotifyStartupWaitsForSourceReadiness covers a slow first scan: with an
// awaited source the window outlasts armTicksMax, so a blocked run the source
// reports for the first time late is baseline, not a needs-you push; the window
// closes on the tick after the source reports ready, so a later edge fires.
func TestNotifyStartupWaitsForSourceReadiness(t *testing.T) {
	const idA = "sess-blocked-before-restart"

	f := newNotifyFixture(t)
	f.n.awaitSource = "crew"
	stop := f.startNoTick(t)
	defer stop()
	f.armed(t)

	for range armTicksMax + 5 {
		f.tick()
	}
	f.n.mu.Lock()
	arming := f.n.armPending
	f.n.mu.Unlock()
	if !arming {
		t.Fatalf("the window closed after %d ticks with the crew source still scanning", armTicksMax+5)
	}

	// The slow scan finally lists the already-blocked run.
	f.src.setSnapshot(localRun(idA, runs.StateBlocked))
	f.src.setDirty()
	f.tick()
	if got := f.send.pushes(); len(got) != 0 {
		t.Fatalf("a run first seen by the slow scan fired: %v", got)
	}

	f.src.setReady("crew")
	f.tick()
	f.n.mu.Lock()
	arming = f.n.armPending
	f.n.mu.Unlock()
	if arming {
		t.Fatal("the window stayed open after the crew source reported ready")
	}

	// Closed: a run settling and turning blocked again is an edge.
	f.src.setSnapshot(localRun(idA, runs.StateRunning))
	f.src.setDirty()
	f.tick()
	f.src.setSnapshot(localRun(idA, runs.StateBlocked))
	f.src.setDirty()
	f.tick()
	if got := f.send.pushes(); len(got) != 1 {
		t.Fatalf("pushes after the window closed = %d, want 1: %v", len(got), got)
	}
}

// TestNotifyReadinessNeverShortensTheWindow covers a fast crew scan: the other
// sources (hooks, tmux) report on their own schedule, so a blocked run one of
// them lists after crew is ready is still baseline inside the armTicksMax floor.
func TestNotifyReadinessNeverShortensTheWindow(t *testing.T) {
	const idA = "sess-blocked-hook-late"

	f := newNotifyFixture(t)
	f.n.awaitSource = "crew"
	f.src.setReady("crew")
	stop := f.startNoTick(t)
	defer stop()
	f.armed(t)

	f.tick()
	f.src.setSnapshot(localRun(idA, runs.StateBlocked))
	f.src.setDirty()
	f.tick()
	if got := f.send.pushes(); len(got) != 0 {
		t.Fatalf("a late hook run fired inside the floor: %v", got)
	}
	for range armTicksMax {
		f.tick()
	}
	f.n.mu.Lock()
	arming := f.n.armPending
	f.n.mu.Unlock()
	if arming {
		t.Fatal("the window stayed open past the floor with crew ready")
	}
}
