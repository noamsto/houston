package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/noamsto/houston/push"
)

const (
	// maxPushBody bounds both push bodies. They are tiny — an endpoint, two
	// keys and two booleans, well under 3 KiB at the endpoint's 2048-byte
	// limit — so 8 KiB is room to spare and never a buffer worth growing.
	maxPushBody = 8 << 10

	pushUnavailable = "push is not available"
	pushBadBody     = "malformed request body"
	pushBodyLarge   = "request body too large"
	pushNoEndpoint  = "endpoint is required"
)

// pushSubscribeRequest is the browser's PushSubscription.toJSON plus the two
// trigger toggles. Unknown fields are ignored rather than refused:
// toJSON carries expirationTime (null in every current browser) and a
// rejection over a field houston does not use would turn notifications off
// for a device that is entirely valid.
type pushSubscribeRequest struct {
	Endpoint string       `json:"endpoint"`
	Keys     push.Keys    `json:"keys"`
	Events   *push.Events `json:"events"`
}

// pushUnsubscribeRequest is the one thing an unsubscribe needs: the endpoint.
// It is also what identifies a stored subscription, so a browser that lost its
// keys can still ask houston to forget it.
type pushUnsubscribeRequest struct {
	Endpoint string `json:"endpoint"`
}

// handlePushVapid serves the VAPID public key, which the UI hands to
// PushManager.subscribe as applicationServerKey.
//
//	GET /api/push/vapid → {"publicKey": "<base64url>"}
//
// Only the public half is here: the private key signs the VAPID JWT inside the
// push package and never leaves the process, so no response can carry it.
func (s *Server) handlePushVapid(w http.ResponseWriter, _ *http.Request) {
	if s.pushes == nil {
		http.Error(w, pushUnavailable, http.StatusServiceUnavailable)
		return
	}
	writeDispatchJSON(w, http.StatusOK, map[string]string{"publicKey": s.pushes.PublicKey()})
}

// handlePushSubscribe stores a browser's push subscription, or updates a known
// endpoint in place — which is how a checkbox toggles one trigger and how the
// UI heals an entry the sender pruned.
//
//	POST /api/push/subscribe {"endpoint","keys","events"?} → 204, or 400 with the reason
//
// The store validates, so the endpoint's scheme, host and port and both key
// lengths are checked here or not at all: a refused subscription stores
// nothing, and houston therefore never POSTs to an address of the caller's
// choosing.
func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	if s.pushes == nil {
		http.Error(w, pushUnavailable, http.StatusServiceUnavailable)
		return
	}
	var req pushSubscribeRequest
	if !decodePushBody(w, r, &req) {
		return
	}

	sub := push.Subscription{Endpoint: req.Endpoint, Keys: req.Keys}
	if err := s.pushes.Add(sub, req.Events); err != nil {
		// Add's errors are written for the client (it validates first and
		// refuses past the cap) and never quote key material, so the reason is
		// the answer. The log line is the same text, which names at most the
		// endpoint's host — never the endpoint, a capability URL.
		slog.Warn("push subscribe refused", "error", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePushUnsubscribe forgets a subscription. It is idempotent: the sender's
// prune on a 404/410 and a second tap of "off" both land here.
//
//	DELETE /api/push/subscribe {"endpoint"} → 204
func (s *Server) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	if s.pushes == nil {
		http.Error(w, pushUnavailable, http.StatusServiceUnavailable)
		return
	}
	var req pushUnsubscribeRequest
	if !decodePushBody(w, r, &req) {
		return
	}
	if req.Endpoint == "" {
		http.Error(w, pushNoEndpoint, http.StatusBadRequest)
		return
	}
	if err := s.pushes.Delete(req.Endpoint); err != nil {
		// The store only fails here if it cannot write the file, which is not
		// the client's to fix; the detail stays in the log.
		slog.Warn("push unsubscribe failed", "error", err)
		http.Error(w, "could not remove the subscription", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodePushBody reads a push request body, bounded like handleRunInput: a
// body past maxPushBody is refused instead of buffered, so the small bound
// holds whatever a client sends. An over-limit body is a 400, not a 413, to
// match the rest of the push routes' plain-text refusal.
func decodePushBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxPushBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		reason := pushBadBody
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			reason = pushBodyLarge
		}
		http.Error(w, reason, http.StatusBadRequest)
		return false
	}
	return true
}
