package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// pushableSub returns a subscription the library can actually encrypt to: a real
// uncompressed P-256 point as p256dh and a 16-byte auth secret. subAt's keys are
// only long enough to validate — the store tests need nothing more — while a
// send runs RFC 8291 encryption, which rejects a key that is not on the curve.
func pushableSub(t *testing.T, id string) Subscription {
	t.Helper()
	browser, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate browser key: %v", err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatalf("generate auth secret: %v", err)
	}
	return Subscription{
		Endpoint: "https://push.apple.com/webpush/device/" + id,
		Keys: Keys{
			P256dh: base64.RawURLEncoding.EncodeToString(browser.PublicKey().Bytes()),
			Auth:   base64.RawURLEncoding.EncodeToString(auth),
		},
	}
}

// sentRequest is one request the fake push service saw, recorded before the
// response goes back so a test can inspect what houston actually sent.
type sentRequest struct {
	method string
	url    string
	header http.Header
	ctx    context.Context
	body   []byte
}

// pushServiceStub is a fake push service: a round-tripper that answers each
// endpoint with a status the test chose and records every request. It never
// touches the network.
type pushServiceStub struct {
	mu       sync.Mutex
	statuses map[string]int // endpoint -> status; anything else gets fallback
	fallback int
	location string
	requests []sentRequest
	err      error // when set, every request fails with it
}

func newPushServiceStub() *pushServiceStub {
	return &pushServiceStub{statuses: map[string]int{}, fallback: http.StatusCreated}
}

// answer makes endpoint answer with status.
func (p *pushServiceStub) answer(endpoint string, status int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.statuses[endpoint] = status
}

// requestsTo returns the recorded requests aimed at endpoint.
func (p *pushServiceStub) requestsTo(endpoint string) []sentRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []sentRequest
	for _, r := range p.requests {
		if r.url == endpoint {
			out = append(out, r)
		}
	}
	return out
}

// count returns how many requests were recorded in total.
func (p *pushServiceStub) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

// all returns a copy of every recorded request.
func (p *pushServiceStub) all() []sentRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]sentRequest, len(p.requests))
	copy(out, p.requests)
	return out
}

func (p *pushServiceStub) RoundTrip(req *http.Request) (*http.Response, error) {
	// The encrypted record is small; reading it is what lets a test prove a
	// body was sent at all. http.Client closes req.Body itself.
	body, _ := io.ReadAll(req.Body)

	p.mu.Lock()
	p.requests = append(p.requests, sentRequest{
		method: req.Method,
		url:    req.URL.String(),
		header: req.Header.Clone(),
		ctx:    req.Context(),
		body:   body,
	})
	status, ok := p.statuses[req.URL.String()]
	if !ok {
		status = p.fallback
	}
	location := p.location
	err := p.err
	p.mu.Unlock()

	if err != nil {
		return nil, err
	}
	resp := &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}
	if location != "" {
		resp.Header.Set("Location", location)
	}
	return resp, nil
}

// newTestSender builds the sender over a fake push service. No test constructs
// the real client, so no test can reach the network.
func newTestSender(t *testing.T, st *Store, svc *pushServiceStub) Sender {
	t.Helper()
	return NewWebPushSenderWithClient(st, &http.Client{Transport: svc})
}

// captureSlog points the package's logger at a buffer for one test and restores
// the previous default afterwards.
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// requireNoEndpointInLogs proves a log line never carries the capability URL or
// the VAPID private key: the endpoint alone is enough to push to the device.
func requireNoEndpointInLogs(t *testing.T, logs *bytes.Buffer, st *Store, endpoints ...string) {
	t.Helper()
	for _, endpoint := range endpoints {
		if strings.Contains(logs.String(), endpoint) {
			t.Errorf("log output carries an endpoint: %s", logs.String())
		}
		host := strings.TrimPrefix(endpoint, "https://")
		if strings.Contains(logs.String(), host) {
			t.Errorf("log output carries an endpoint host: %s", logs.String())
		}
	}
	if strings.Contains(logs.String(), st.vapid.Private) {
		t.Errorf("log output carries the VAPID private key")
	}
}

// TestSendOnePerEnabledSubscription is the fan-out shape: each stored
// subscription whose events flag is on gets exactly one POST, and one whose flag
// is off gets none.
func TestSendOnePerEnabledSubscription(t *testing.T) {
	st := newStore(t)
	svc := newPushServiceStub()

	both := pushableSub(t, "both")
	replyOnly := pushableSub(t, "reply-only")
	if _, err := st.Add(both, nil); err != nil {
		t.Fatalf("Add both: %v", err)
	}
	if _, err := st.Add(replyOnly, &Events{Reply: true, NeedsYou: false}); err != nil {
		t.Fatalf("Add reply-only: %v", err)
	}

	sender := newTestSender(t, st, svc)
	ctx := context.Background()

	if err := sender.Send(ctx, EventReply, ReplyPayload("houston replied", "done", payloadTestRunID)); err != nil {
		t.Fatalf("Send reply: %v", err)
	}
	if got, want := len(svc.requestsTo(both.Endpoint)), 1; got != want {
		t.Errorf("reply sent %d pushes to the all-events subscription, want %d", got, want)
	}
	if got, want := len(svc.requestsTo(replyOnly.Endpoint)), 1; got != want {
		t.Errorf("reply sent %d pushes to the reply-only subscription, want %d", got, want)
	}

	if err := sender.Send(ctx, EventNeedsYou, NeedsPayload("houston needs you", "may I?", payloadTestRunID)); err != nil {
		t.Fatalf("Send needs: %v", err)
	}
	if got, want := len(svc.requestsTo(both.Endpoint)), 2; got != want {
		t.Errorf("after both events, the all-events subscription has %d pushes, want %d", got, want)
	}
	if got, want := len(svc.requestsTo(replyOnly.Endpoint)), 1; got != want {
		t.Errorf("the needs push reached a subscription with needsYou off: %d pushes, want %d", got, want)
	}
	if got, want := svc.count(), 3; got != want {
		t.Errorf("total pushes = %d, want %d", got, want)
	}

	for _, r := range svc.all() {
		if r.method != http.MethodPost {
			t.Errorf("push to %s used %s, want POST", r.url, r.method)
		}
		if len(r.body) == 0 {
			t.Errorf("push to %s carried no body", r.url)
		}
	}
}

// TestSendPruneOn404And410 proves the two "gone" statuses delete the
// subscription, and only that one.
func TestSendPruneOn404And410(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			logs := captureSlog(t)
			st := newStore(t)
			svc := newPushServiceStub()

			gone := pushableSub(t, "gone")
			kept := pushableSub(t, "kept")
			for _, sub := range []Subscription{gone, kept} {
				if _, err := st.Add(sub, nil); err != nil {
					t.Fatalf("Add %s: %v", sub.Endpoint, err)
				}
			}
			svc.answer(gone.Endpoint, status)

			if err := newTestSender(t, st, svc).Send(context.Background(), EventReply, ReplyPayload("t", "b", payloadTestRunID)); err != nil {
				t.Fatalf("a pruned subscription must not fail the send: %v", err)
			}

			subs := st.List()
			if len(subs) != 1 {
				t.Fatalf("store holds %d subscriptions after a %d prune, want 1", len(subs), status)
			}
			if subs[0].Endpoint != kept.Endpoint {
				t.Errorf("the prune removed the wrong subscription")
			}
			if got, want := svc.count(), 2; got != want {
				t.Errorf("pushes = %d, want %d (the other subscription is still pushed)", got, want)
			}
			if body := readSubsFile(t, st); !bytes.Contains(body, []byte(kept.Endpoint)) {
				t.Errorf("the kept subscription is missing from the file")
			}
			requireNoEndpointInLogs(t, logs, st, gone.Endpoint, kept.Endpoint)
		})
	}
}

// TestSendKeepsSubscriptionOn500 proves a push-service outage never
// unsubscribes a healthy device, and the log names the status and nothing else.
func TestSendKeepsSubscriptionOn500(t *testing.T) {
	logs := captureSlog(t)
	st := newStore(t)
	svc := newPushServiceStub()

	failing := pushableSub(t, "failing")
	fine := pushableSub(t, "fine")
	for _, sub := range []Subscription{failing, fine} {
		if _, err := st.Add(sub, nil); err != nil {
			t.Fatalf("Add %s: %v", sub.Endpoint, err)
		}
	}
	svc.answer(failing.Endpoint, http.StatusInternalServerError)

	err := newTestSender(t, st, svc).Send(context.Background(), EventReply, ReplyPayload("t", "b", payloadTestRunID))
	if err == nil {
		t.Errorf("a 500 was reported as a successful send")
	}
	// The error counts the failures; it never names the endpoint.
	if err != nil && strings.Contains(err.Error(), failing.Endpoint) {
		t.Errorf("Send's error carries the endpoint: %v", err)
	}

	if got, want := len(st.List()), 2; got != want {
		t.Fatalf("store holds %d subscriptions after a 500, want %d", got, want)
	}
	if got, want := len(svc.requestsTo(fine.Endpoint)), 1; got != want {
		t.Errorf("a failing subscription stopped the healthy one: %d pushes, want %d", got, want)
	}
	logged := logs.String()
	if !strings.Contains(logged, "500") {
		t.Errorf("the 500 was not logged: %q", logged)
	}
	if !strings.Contains(logged, EventReply) {
		t.Errorf("the log does not name the event: %q", logged)
	}
	requireNoEndpointInLogs(t, logs, st, failing.Endpoint, fine.Endpoint)
}

// TestSendRefusesRedirect proves the sender's client refuses every redirect:
// a push service cannot bounce houston's POST to another address.
func TestSendRefusesRedirect(t *testing.T) {
	logs := captureSlog(t)
	st := newStore(t)
	svc := newPushServiceStub()

	sub := pushableSub(t, "redirected")
	if _, err := st.Add(sub, nil); err != nil {
		t.Fatalf("Add: %v", err)
	}
	svc.answer(sub.Endpoint, http.StatusFound)
	svc.location = "https://evil.example/collect"

	if err := newTestSender(t, st, svc).Send(context.Background(), EventReply, ReplyPayload("t", "b", payloadTestRunID)); err == nil {
		t.Errorf("a refused redirect was reported as a successful send")
	}

	if got, want := svc.count(), 1; got != want {
		t.Fatalf("the redirect was followed: %d requests, want %d", got, want)
	}
	if got := svc.all()[0].url; got != sub.Endpoint {
		t.Errorf("the single request went to %q, want %q", got, sub.Endpoint)
	}
	if got, want := len(st.List()), 1; got != want {
		t.Errorf("a redirect produced a prune: %d subscriptions, want %d", got, want)
	}
	requireNoEndpointInLogs(t, logs, st, sub.Endpoint, "evil.example")
}

// TestSendRequestShape proves the request carries the VAPID authorization, a 300
// second TTL, no Topic header, and no copy of the raw private key.
func TestSendRequestShape(t *testing.T) {
	logs := captureSlog(t)
	st := newStore(t)
	svc := newPushServiceStub()

	sub := pushableSub(t, "headers")
	if _, err := st.Add(sub, nil); err != nil {
		t.Fatalf("Add: %v", err)
	}

	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "kept")
	if err := newTestSender(t, st, svc).Send(ctx, EventNeedsYou, NeedsPayload("t", "b", payloadTestRunID)); err != nil {
		t.Fatalf("Send: %v", err)
	}

	reqs := svc.requestsTo(sub.Endpoint)
	if len(reqs) != 1 {
		t.Fatalf("pushes = %d, want 1", len(reqs))
	}
	req := reqs[0]

	if got := req.ctx.Value(ctxKey{}); got != "kept" {
		// The context must be the caller's, not a fresh background one.
		t.Errorf("the request did not carry the caller's context")
	}

	if got, want := req.header.Get("TTL"), "300"; got != want {
		t.Errorf("TTL header = %q, want %q", got, want)
	}
	if got, want := req.header.Get("Content-Encoding"), "aes128gcm"; got != want {
		t.Errorf("Content-Encoding = %q, want %q", got, want)
	}
	if got := req.header.Values("Topic"); len(got) != 0 {
		t.Errorf("the request carries a Topic header: %v", got)
	}
	if got := req.header.Get("Urgency"); got != "" {
		t.Errorf("the request carries an Urgency header: %q", got)
	}

	auth := req.header.Get("Authorization")
	if auth == "" {
		t.Fatalf("no Authorization header")
	}
	if strings.Contains(auth, st.vapid.Private) {
		t.Fatalf("the Authorization header carries the raw private key")
	}
	if want := "k=" + st.PublicKey(); !strings.Contains(auth, want) {
		t.Errorf("the VAPID public key is not in the Authorization header")
	}

	// Everything in the header block, not just Authorization, must be free of
	// the private key.
	for name, values := range req.header {
		for _, value := range values {
			if strings.Contains(value, st.vapid.Private) {
				t.Errorf("header %s carries the raw private key", name)
			}
		}
	}

	// The JWT's aud is the subscription's origin, so a token signed for one push
	// service cannot be replayed at another.
	claims := jwtClaims(t, auth)
	if got, want := claims["aud"], "https://push.apple.com"; got != want {
		t.Errorf("VAPID JWT aud = %v, want %v", got, want)
	}
	if sub, _ := claims["sub"].(string); !strings.Contains(sub, "houston@localhost") {
		t.Errorf("VAPID JWT sub = %q, want the houston mailto subscriber", sub)
	}
	requireNoEndpointInLogs(t, logs, st, sub.Endpoint)
}

// jwtClaims decodes the claims of the VAPID JWT out of an Authorization header
// without verifying it (the test is about what houston put in, and the signature
// is the library's business).
func jwtClaims(t *testing.T, authorization string) map[string]any {
	t.Helper()
	token := strings.TrimPrefix(strings.SplitN(authorization, ",", 2)[0], "vapid t=")
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("VAPID JWT is not three parts")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("VAPID JWT payload is not base64url: %v", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatalf("VAPID JWT payload is not JSON: %v", err)
	}
	return claims
}

// TestSendTransportErrorKeepsSubscription proves a transport failure (a refused
// connection, a timeout) is logged without the endpoint and keeps the
// subscription, like any other non-404/410 failure.
func TestSendTransportErrorKeepsSubscription(t *testing.T) {
	logs := captureSlog(t)
	st := newStore(t)
	svc := newPushServiceStub()

	sub := pushableSub(t, "unreachable")
	if _, err := st.Add(sub, nil); err != nil {
		t.Fatalf("Add: %v", err)
	}
	// An error that carries the URL, the way net/http's url.Error does.
	svc.err = fmt.Errorf("dial %s: connection refused", sub.Endpoint)

	err := newTestSender(t, st, svc).Send(context.Background(), EventReply, ReplyPayload("t", "b", payloadTestRunID))
	if err == nil {
		t.Errorf("a transport error was reported as a successful send")
	}
	// Send's own error must not repeat the URL the transport error carried.
	if err != nil && strings.Contains(err.Error(), sub.Endpoint) {
		t.Errorf("Send's error carries the endpoint: %v", err)
	}

	if got, want := len(st.List()), 1; got != want {
		t.Fatalf("a transport error pruned the subscription: %d stored, want %d", got, want)
	}
	if logs.Len() == 0 {
		t.Errorf("the transport error was not logged")
	}
	requireNoEndpointInLogs(t, logs, st, sub.Endpoint)
}

// TestSendConcurrentPruneAndSubscribe is the -race case the SPEC requires: a
// re-subscribe and a 410-triggered prune interleave N times, and the store ends
// with the live subscription present and a decodable file.
func TestSendConcurrentPruneAndSubscribe(t *testing.T) {
	const iterations = 50

	st := newStore(t)
	svc := newPushServiceStub()

	gone := pushableSub(t, "gone")
	live := pushableSub(t, "live")
	for _, sub := range []Subscription{gone, live} {
		if _, err := st.Add(sub, nil); err != nil {
			t.Fatalf("Add %s: %v", sub.Endpoint, err)
		}
	}
	svc.answer(gone.Endpoint, http.StatusGone)

	sender := newTestSender(t, st, svc)
	ctx := context.Background()

	var wg sync.WaitGroup
	wg.Go(func() {
		for range iterations {
			// Re-subscribing the live endpoint is an in-place update, so it races
			// the prune's read-modify-write inside the store.
			if _, err := st.Add(live, &Events{Reply: true, NeedsYou: true}); err != nil {
				t.Errorf("concurrent Add: %v", err)
				return
			}
		}
	})

	for i := range iterations {
		if err := sender.Send(ctx, EventReply, ReplyPayload("t", "b", payloadTestRunID)); err != nil {
			t.Errorf("Send iteration %d: %v", i, err)
			break
		}
	}
	wg.Wait()

	subs := st.List()
	if len(subs) != 1 {
		t.Fatalf("store holds %d subscriptions after the prune, want 1", len(subs))
	}
	if subs[0].Endpoint != live.Endpoint {
		t.Errorf("the prune took the live subscription")
	}
	// The file is still a complete document, so a restart reads it back.
	decoded := decodeSubsFile(t, st)
	if len(decoded) != 1 || decoded[0].Endpoint != live.Endpoint {
		t.Errorf("the file does not decode to the live subscription")
	}
	// And the store the next Open would build agrees with memory.
	reopened, err := Open(st.dir)
	if err != nil {
		t.Fatalf("reopen after the concurrent prune: %v", err)
	}
	if got := reopened.List(); len(got) != 1 || got[0].Endpoint != live.Endpoint {
		t.Errorf("reopened store holds %d subscriptions, want the live one", len(got))
	}
}

// TestSendUnknownEventSendsNothing proves a typo in an event name is refused
// loudly rather than silently pushing nothing.
func TestSendUnknownEventSendsNothing(t *testing.T) {
	st := newStore(t)
	svc := newPushServiceStub()
	if _, err := st.Add(pushableSub(t, "any"), nil); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if err := newTestSender(t, st, svc).Send(context.Background(), "needs-you", ReplyPayload("t", "b", payloadTestRunID)); err == nil {
		t.Errorf("an unknown event was accepted")
	}
	if got := svc.count(); got != 0 {
		t.Errorf("an unknown event sent %d pushes, want 0", got)
	}
}

// TestSendNoSubscriptions proves an empty store is not an error.
func TestSendNoSubscriptions(t *testing.T) {
	st := newStore(t)
	svc := newPushServiceStub()

	if err := newTestSender(t, st, svc).Send(context.Background(), EventReply, ReplyPayload("t", "b", payloadTestRunID)); err != nil {
		t.Fatalf("Send with an empty store: %v", err)
	}
	if got := svc.count(); got != 0 {
		t.Errorf("pushes = %d, want 0", got)
	}
}
