package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/noamsto/houston/mode"
)

// presenceNow is a fixed instant for the tracker's TTL arithmetic, so the test
// never depends on the wall clock.
var presenceNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// TestPresenceTrackerStampsAndClears proves the two halves of the contract: a
// visible beat makes the tracker visible, the hidden beat makes it invisible
// again, and the map is empty afterwards — hidden deletes rather than stamps.
func TestPresenceTrackerStampsAndClears(t *testing.T) {
	p := newPresenceTracker()
	if p.visible(presenceNow) {
		t.Fatal("a fresh tracker reports a visible client")
	}

	p.seen("a", presenceNow)
	if !p.visible(presenceNow) {
		t.Fatal("seen(id) did not make the client visible")
	}

	p.hidden("a")
	if p.visible(presenceNow) {
		t.Fatal("hidden(id) left the client visible")
	}
	if len(p.at) != 0 {
		t.Fatalf("hidden(id) left an entry behind: %d", len(p.at))
	}
}

// TestPresenceTrackerTwoIDs proves suppression is per client: hiding one
// client says nothing about another that is still watching.
func TestPresenceTrackerTwoIDs(t *testing.T) {
	p := newPresenceTracker()
	p.seen("a", presenceNow)
	p.seen("b", presenceNow)

	p.hidden("a")
	if !p.visible(presenceNow) {
		t.Fatal("hiding one of two visible clients made houston invisible")
	}

	p.hidden("b")
	if p.visible(presenceNow) {
		t.Fatal("hiding both clients left houston visible")
	}
}

// TestPresenceTrackerTTL proves a stamp expires: a client that stopped beating
// (an app killed without a pagehide, a lost network) cannot suppress pushes
// forever.
func TestPresenceTrackerTTL(t *testing.T) {
	p := newPresenceTracker()
	p.seen("a", presenceNow)

	if !p.visible(presenceNow.Add(presenceTTL - time.Second)) {
		t.Fatal("a stamp one second short of the TTL is not visible")
	}
	if p.visible(presenceNow.Add(presenceTTL)) {
		t.Fatal("a stamp exactly at the TTL is still visible")
	}
	if len(p.at) != 0 {
		t.Fatalf("the expired entry was not pruned: %d entries", len(p.at))
	}
}

// TestPresenceTrackerUnknownHidden proves a hidden beat for an id houston never
// saw is a no-op — the common case, since a page that was never visible on
// this houston still hides itself on pagehide.
func TestPresenceTrackerUnknownHidden(t *testing.T) {
	p := newPresenceTracker()
	p.seen("a", presenceNow)

	p.hidden("never-seen")
	if !p.visible(presenceNow) {
		t.Fatal("hidden(id) for an unknown id disturbed a visible client")
	}
	if len(p.at) != 1 {
		t.Fatalf("hidden(id) for an unknown id changed the map: %d entries", len(p.at))
	}
}

// TestPresenceTrackerNil proves every method tolerates a nil receiver: the
// handler fixtures that build a Server literal leave presence nil, and a nil
// tracker must answer "not visible" rather than panic — a panic there would
// turn suppression into a crash.
func TestPresenceTrackerNil(t *testing.T) {
	var p *presenceTracker
	p.seen("a", presenceNow) // must not panic
	p.hidden("a")            // must not panic
	if p.visible(presenceNow) {
		t.Fatal("a nil tracker reports a visible client")
	}
}

// presenceRouteFixture is a real New over a temp status dir, so the token gate
// and the presence tracker are the production wiring. newFullServer registers
// Close as cleanup.
type presenceRouteFixture struct {
	s     *Server
	token string
}

func newPresenceRouteFixture(t *testing.T) presenceRouteFixture {
	t.Helper()
	s := newFullServer(t, Config{StatusDir: t.TempDir(), AuthEnabled: true, Mode: mode.Dispatcher})
	if s.presence == nil {
		t.Fatal("New did not build the presence tracker")
	}
	if s.auth.token == "" {
		t.Fatal("test server has no token; the gate is not really enabled")
	}
	return presenceRouteFixture{s: s, token: s.auth.token}
}

// post is a token-gated POST /api/presence with the host the gate allows. An
// empty token sends no credentials at all.
func (f presenceRouteFixture) post(t *testing.T, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://"+dispatchHost+"/api/presence", strings.NewReader(body))
	req.Host = dispatchHost
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: authCookie, Value: token})
	}
	rec := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, req)
	return rec
}

// TestPresenceRouteAuth proves the route is behind the token gate: without a
// token it is refused, and it must not stamp anything on the way out.
func TestPresenceRouteAuth(t *testing.T) {
	f := newPresenceRouteFixture(t)
	rec := f.post(t, `{"visible":true,"id":"a"}`, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: status %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if f.s.presence.visible(time.Now()) {
		t.Fatal("an unauthorised request stamped a visible client")
	}
}

// TestPresenceRouteStampsAndHidden drives the real route: visible:true makes
// the tracker visible, the second visible:false for the same id leaves nothing
// visible, and both answer 204.
func TestPresenceRouteStampsAndHidden(t *testing.T) {
	f := newPresenceRouteFixture(t)

	rec := f.post(t, `{"visible":true,"id":"a"}`, f.token)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("visible:true: status %d, want %d (%s)", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if !f.s.presence.visible(time.Now()) {
		t.Fatal("visible:true did not make the client visible")
	}

	rec = f.post(t, `{"visible":false,"id":"a"}`, f.token)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("visible:false: status %d, want %d (%s)", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if f.s.presence.visible(time.Now()) {
		t.Fatal("visible:false left the client visible")
	}
}

// TestPresenceRouteRefusals proves the two refusals: an empty id (which would
// otherwise be one anonymous entry for every client) and a body past the bound.
func TestPresenceRouteRefusals(t *testing.T) {
	f := newPresenceRouteFixture(t)

	for _, body := range []string{
		`{"visible":true,"id":""}`,
		`{"visible":true}`,
		`{"visible":true,"id":"` + strings.Repeat("a", maxPresenceBody+1) + `"}`,
		`not json`,
	} {
		rec := f.post(t, body, f.token)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q: status %d, want %d", body[:min(len(body), 40)], rec.Code, http.StatusBadRequest)
		}
	}
	if f.s.presence.visible(time.Now()) {
		t.Fatal("a refused body stamped a visible client")
	}
}
