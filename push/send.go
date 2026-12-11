package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// The two triggers a subscription can switch on. They are the wire values the
// notifier passes and the ones Events answers to; anything else is refused by
// Send rather than silently delivered to nobody.
const (
	EventReply    = "reply"
	EventNeedsYou = "needs"
)

const (
	// subscriber is the VAPID JWT's sub claim: who to contact about a push
	// houston sent. It is a local placeholder, not a monitored mailbox.
	subscriber = "mailto:houston@localhost"
	// ttlSeconds is how long the push service holds the message for a device
	// that is offline. Five minutes covers a phone that is asleep; a longer TTL
	// would deliver an already-stale "needs you" hours later.
	ttlSeconds = 300
	// sendTimeout bounds one POST. Each send runs under the caller's ctx, so a
	// hung Apple/FCM connection can never hold the server's shutdown open.
	sendTimeout = 5 * time.Second
)

// Sender delivers one push to every subscription that wants the event. It is an
// interface so the notifier can be tested against a fake that counts pushes, and
// so the web push implementation stays the only thing that touches the network.
type Sender interface {
	Send(ctx context.Context, event string, p Payload) error
}

// webPushSender is the real Sender: it reads the VAPID pair from the store
// (the private half never leaves this package) and the subscription list per
// send, so a subscription added or pruned between sends is honoured without a
// restart.
type webPushSender struct {
	st     *Store
	client *http.Client
}

// NewWebPushSender returns the sender over the real HTTP client.
func NewWebPushSender(st *Store) Sender {
	return NewWebPushSenderWithClient(st, &http.Client{})
}

// NewWebPushSenderWithClient returns the sender over a caller-supplied client,
// which is how tests hand in a fake round-tripper and never dial anything.
//
// The timeout and the redirect policy are applied here, to a copy, so the
// caller's client is not mutated and neither rule can be weakened by
// accident: every push is bounded at 5 s and refuses every redirect (a push
// service that answers with a redirect is a failure, and houston never follows
// one to an address it did not validate).
func NewWebPushSenderWithClient(st *Store, base *http.Client) Sender {
	client := &http.Client{}
	if base != nil {
		*client = *base
	}
	client.Timeout = sendTimeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &webPushSender{st: st, client: client}
}

// Send marshals p and POSTs it to every subscription whose events flag for
// event is on.
//
// One subscription's failure never stops the others. A 404 or 410 means the
// push service says the subscription is gone, so it is deleted through the
// store (the same single removal the unsubscribe route uses) and does not count
// as a failure: pruning is the expected outcome. Every other failure — a
// transport error, a 5xx, a redirect — is logged with the status only and the
// subscription is kept, so a push-service outage never silently unsubscribes a
// healthy device. Send's error reports the remaining failures as a count: no
// endpoint, no key material, and no title or body ever reaches the log.
func (s *webPushSender) Send(ctx context.Context, event string, p Payload) error {
	if !knownEvent(event) {
		return fmt.Errorf("push: unknown event %q, want %q or %q", event, EventReply, EventNeedsYou)
	}
	message, err := json.Marshal(p)
	if err != nil {
		// Unreachable for four strings, but the failure must stay a failure.
		return fmt.Errorf("push: encode payload: %w", err)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var attempted, failed int
	for _, sub := range s.st.List() {
		if !sub.Events.wants(event) {
			continue
		}
		attempted++
		if err := s.sendOne(ctx, event, sub, message); err != nil {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("push: %d of %d %s pushes failed", failed, attempted, event)
	}
	return nil
}

// sendOne delivers one push. It reports only the failures that are not a prune:
// a 404/410 deletes the subscription and returns nil, because every other device
// must still be pushed and a gone device is not an outage.
func (s *webPushSender) sendOne(ctx context.Context, event string, sub StoredSubscription, message []byte) error {
	public, private := s.st.signingKeys()
	resp, err := webpush.SendNotificationWithContext(ctx, message, &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys:     webpush.Keys{P256dh: sub.Keys.P256dh, Auth: sub.Keys.Auth},
	}, &webpush.Options{
		Subscriber:      subscriber,
		TTL:             ttlSeconds,
		VAPIDPublicKey:  public,
		VAPIDPrivateKey: private,
		HTTPClient:      s.client,
		// No Topic: RFC 8030 caps it at 32 base64url characters and a rejected
		// Topic would fail a push that is otherwise fine. The payload's tag
		// already collapses repeats in the notification centre.
	})
	if err != nil {
		// Never log the error's text: a *url.Error carries the endpoint, which is
		// a capability URL. The classification is all a log may say.
		slog.Warn("push: send failed", "event", event, "reason", failureReason(err))
		return err
	}
	if resp == nil {
		slog.Warn("push: send failed", "event", event, "reason", "no response")
		return errors.New("push: webpush returned no response and no error")
	}
	// bodyclose: the response body is read below when it is a failure and closed
	// either way; the push service sends no useful body on success.
	defer func() {
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}()

	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		s.prune(sub.Endpoint, resp.StatusCode)
		return nil
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	default:
		slog.Warn("push: push service refused", "event", event, "status", resp.StatusCode)
		return fmt.Errorf("push: push service answered %d", resp.StatusCode)
	}
}

// prune deletes a subscription the push service says is gone. A failed delete
// leaves the entry behind (the next send prunes it again), so it is logged
// rather than reported: no endpoint, no status — only that the prune failed.
func (s *webPushSender) prune(endpoint string, status int) {
	if err := s.st.Delete(endpoint); err != nil {
		// The error's text names the state file, never the endpoint or a key.
		slog.Warn("push: prune failed", "status", status, "error", err)
	}
}

// failureReason classifies a send error without quoting it, so the endpoint a
// *url.Error carries never reaches the log.
func failureReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		var uerr *url.Error
		if errors.As(err, &uerr) {
			return "request failed"
		}
		// Encryption and VAPID errors name no URL and no key material.
		return "prepare failed"
	}
}

// knownEvent reports whether event is one of the two triggers.
func knownEvent(event string) bool {
	return event == EventReply || event == EventNeedsYou
}

// wants reports whether a subscription asked for event. An event it does not
// name is not delivered: the switch stays explicit so a new trigger cannot
// silently fan out to everyone.
func (e Events) wants(event string) bool {
	switch event {
	case EventReply:
		return e.Reply
	case EventNeedsYou:
		return e.NeedsYou
	default:
		return false
	}
}
