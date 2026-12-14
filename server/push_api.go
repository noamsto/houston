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
	// pushStoreFailed is the generic 500 body for a store write failure: the
	// store's own text names the state dir, which is houston's to fix, not the
	// browser's to read.
	pushStoreFailed = "could not store the subscription"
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
//	POST /api/push/subscribe {"endpoint","keys","events"?} → 200 {"events":{"reply","needsYou"}}, or 400 with the reason, or 500
//
// The 200 echoes the trigger flags the store now holds for that endpoint, after
// the Add — the pair it stored for a new endpoint or a replaced one, and the pair
// it kept when the body carried nil events for a known endpoint. The mount-time
// heal cannot learn that pair any other way: rendering the flags it sent (or the
// both-on defaults) would disagree with the store and the next checkbox toggle
// would re-arm a trigger the owner switched off.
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
		// Two classes of failure. A refusal — the endpoint's shape, host or port,
		// the key lengths, the cap — is the client's to fix, and its text is
		// written for it, naming at most the endpoint's host. A store write
		// failure (a full disk, permissions) is houston's: the detail stays in
		// the log, whose text names the state file and never the endpoint, and
		// the browser gets a generic 500 rather than a client error it cannot
		// act on.
		if errors.Is(err, push.ErrInvalidSubscription) {
			slog.Warn("push subscribe refused", "error", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		slog.Warn("push subscribe failed", "error", err)
		http.Error(w, pushStoreFailed, http.StatusInternalServerError)
		return
	}
	events, ok := s.pushes.Events(req.Endpoint)
	if !ok {
		// Add just stored this endpoint, so a miss is houston's bug, not the
		// client's: answering the defaults would be a lie about the store.
		slog.Error("push subscribe stored an endpoint the store cannot read back")
		http.Error(w, pushStoreFailed, http.StatusInternalServerError)
		return
	}
	writeDispatchJSON(w, http.StatusOK, map[string]push.Events{"events": events})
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
