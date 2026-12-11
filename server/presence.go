package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
)

const (
	// presenceTTL is how long one visible heartbeat counts. The UI beats every
	// 20 s, so two lost beats still read as visible and a third — an app killed
	// without a pagehide, a phone off the network — stops suppressing pushes.
	presenceTTL = 60 * time.Second

	// maxPresenceBody bounds the presence body: one boolean and one id, so
	// 1 KiB is generous and never a buffer worth growing. The bound is far
	// below maxPushBody on purpose; nothing here is a URL.
	maxPresenceBody = 1 << 10

	presenceUnavailable = "presence is not available"
	presenceBadBody     = "malformed request body"
	presenceBodyLarge   = "request body too large"
	presenceNoID        = "id is required"
)

// presenceTracker remembers which houston clients are visible right now, so the
// notifier can hold a push while someone is watching the fleet.
//
// It is in-memory only: presence is a property of open connections, so a
// restart starts with no visible client and the next 20 s heartbeat fills it
// again. A stale entry is pruned on the way through seen/visible rather than by
// a goroutine, so the map cannot grow without bound and houston needs no timer
// for it.
type presenceTracker struct {
	mu sync.Mutex
	at map[string]time.Time
}

// newPresenceTracker builds an empty tracker.
func newPresenceTracker() *presenceTracker {
	return &presenceTracker{at: make(map[string]time.Time)}
}

// seen stamps id as visible at now, dropping stamps that have already expired
// so a long-lived process keeps no more than its live clients.
func (p *presenceTracker) seen(id string, now time.Time) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked(now)
	if p.at == nil {
		p.at = make(map[string]time.Time)
	}
	p.at[id] = now
}

// hidden forgets id: the page went to the background or was closed. An unknown
// id is a no-op, which is the normal case for a page this houston never saw
// visible.
func (p *presenceTracker) hidden(id string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.at, id)
}

// visible reports whether any client is visible at now. Every method is
// nil-safe because the handler fixtures build a Server literal, and a nil
// tracker must answer "not visible" (send the push) rather than panic.
func (p *presenceTracker) visible(now time.Time) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked(now)
	return len(p.at) > 0
}

// pruneLocked drops every stamp that has reached presenceTTL. The caller holds
// p.mu.
func (p *presenceTracker) pruneLocked(now time.Time) {
	for id, at := range p.at {
		if now.Sub(at) >= presenceTTL {
			delete(p.at, id)
		}
	}
}

// presenceRequest is the UI's heartbeat: the client's own id and whether it is
// visible. Nothing else about the client is wanted, and nothing here is logged.
type presenceRequest struct {
	Visible bool   `json:"visible"`
	ID      string `json:"id"`
}

// handlePresence records a visible-client heartbeat.
//
//	POST /api/presence {"visible":bool,"id":"<id>"} → 204, or 400 with the reason
//
// A single client id is a random string the UI keeps per page; it is not a
// credential and its only use is to let one client hide itself without
// clearing another. The body and the id are never logged: an id is a client's
// own handle, and the presence of a client is not something to journal.
func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request) {
	if s.presence == nil {
		http.Error(w, presenceUnavailable, http.StatusServiceUnavailable)
		return
	}
	var req presenceRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxPresenceBody)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reason := presenceBadBody
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			reason = presenceBodyLarge
		}
		http.Error(w, reason, http.StatusBadRequest)
		return
	}
	// An empty id would collapse every client into one anonymous entry, so a
	// request that cannot name itself is refused rather than counted.
	if req.ID == "" {
		http.Error(w, presenceNoID, http.StatusBadRequest)
		return
	}
	if req.Visible {
		s.presence.seen(req.ID, time.Now())
	} else {
		s.presence.hidden(req.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}
