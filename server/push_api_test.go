package server

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/push"
)

const (
	// pushAppleURL is shaped like a real Apple endpoint: https, no port, a host
	// directly under a push service domain.
	pushAppleURL = "https://web.push.apple.com/QGx3vB48oRnJZ7l0Vf3iu1MGQ0y4Oab_Q6s1P0Gq8a1Jf0"
	// pushLanURL is what a hostile page (or a mistaken client) would try to
	// point houston's POST at: a LAN address, not a push service.
	pushLanURL = "https://192.168.1.10/push/abc"
)

// pushAPIFixture is a real New over a temp status dir, so the store, the VAPID
// pair and the token are the production wiring. newFullServer registers Close
// as cleanup, so the goroutines stop before t.TempDir removes the directory.
type pushAPIFixture struct {
	s     *Server
	dir   string
	token string
}

func newPushAPIFixture(t *testing.T) pushAPIFixture {
	t.Helper()
	dir := t.TempDir()
	s := newFullServer(t, Config{StatusDir: dir, AuthEnabled: true, Mode: mode.Dispatcher})
	if s.pushes == nil {
		t.Fatal("New did not build the push store")
	}
	if s.auth.token == "" {
		t.Fatal("test server has no token; the gate is not really enabled")
	}
	return pushAPIFixture{s: s, dir: dir, token: s.auth.token}
}

// pushRequest is a token-gated request with the host the gate allows. An empty
// token sends no credentials at all.
func pushRequest(method, target, body, token string) *http.Request {
	req := httptest.NewRequest(method, "http://"+dispatchHost+target, strings.NewReader(body))
	req.Host = dispatchHost
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: authCookie, Value: token})
	}
	return req
}

func (f pushAPIFixture) do(t *testing.T, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, pushRequest(method, target, body, f.token))
	return rec
}

// pushTestKeys is valid key material: 65 bytes of P-256 public key and a
// 16-byte auth secret, unpadded base64url as a browser sends them.
func pushTestKeys() map[string]string {
	p256dh := make([]byte, 65)
	auth := make([]byte, 16)
	for i := range p256dh {
		p256dh[i] = byte(i + 1)
	}
	for i := range auth {
		auth[i] = byte(i + 100)
	}
	return map[string]string{
		"p256dh": base64.RawURLEncoding.EncodeToString(p256dh),
		"auth":   base64.RawURLEncoding.EncodeToString(auth),
	}
}

// pushSubscribeBody posts a subscription. extra carries an events object (or
// anything else the caller wants to add) into the same document.
func pushSubscribeBody(t *testing.T, endpoint string, extra map[string]any) string {
	t.Helper()
	body := map[string]any{"endpoint": endpoint, "keys": pushTestKeys()}
	maps.Copy(body, extra)
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal subscribe body: %v", err)
	}
	return string(b)
}

func pushDeleteBody(t *testing.T, endpoint string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"endpoint": endpoint})
	if err != nil {
		t.Fatalf("marshal delete body: %v", err)
	}
	return string(b)
}

// pushSubscribeEvents reads the echoed events of a subscribe answer, which is a
// 200 carrying exactly {"events":{"reply","needsYou"}} — the pair the store now
// holds for that endpoint. Anything else (a 204 with no body, extra fields) is
// a contract change the UI heal would render as a default it does not have.
func pushSubscribeEvents(t *testing.T, rec *httptest.ResponseRecorder) push.Events {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("subscribe: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatalf("subscribe body is not JSON: %v (body %s)", err, rec.Body.String())
	}
	if len(fields) != 1 {
		t.Fatalf("subscribe body has %d fields, want only events (body %s)", len(fields), rec.Body.String())
	}
	var resp struct {
		Events push.Events `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("subscribe body carries no events object: %v (body %s)", err, rec.Body.String())
	}
	return resp.Events
}

func TestPushAPIRequestsWithoutTokenAreRefused(t *testing.T) {
	f := newPushAPIFixture(t)

	for _, tc := range []struct {
		method, target, body string
	}{
		{"POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, nil)},
		{"DELETE", "/api/push/subscribe", pushDeleteBody(t, pushAppleURL)},
		{"GET", "/api/push/vapid", ""},
	} {
		rec := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(rec, pushRequest(tc.method, tc.target, tc.body, ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without a token: status %d, want 401", tc.method, tc.target, rec.Code)
		}
	}
	if got := f.s.pushes.List(); len(got) != 0 {
		t.Fatalf("store holds %d subscriptions after refused requests, want 0", len(got))
	}
}

func TestPushAPISubscribeListAndUnsubscribe(t *testing.T) {
	f := newPushAPIFixture(t)

	rec := f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, nil))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("echoed events = %+v, want both triggers on for a new endpoint", got)
	}
	subs := f.s.pushes.List()
	if len(subs) != 1 {
		t.Fatalf("store holds %d subscriptions after a subscribe, want 1", len(subs))
	}
	if subs[0].Endpoint != pushAppleURL {
		t.Fatal("the stored subscription is not the one the client POSTed")
	}
	if !subs[0].Events.Reply || !subs[0].Events.NeedsYou {
		t.Fatalf("events = %+v, want both triggers on by default", subs[0].Events)
	}

	// Unsubscribe is idempotent: the second DELETE answers 204 too.
	for i := range 2 {
		rec := f.do(t, "DELETE", "/api/push/subscribe", pushDeleteBody(t, pushAppleURL))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("delete #%d: status %d, want 204 (body %s)", i+1, rec.Code, rec.Body.String())
		}
		if i == 0 {
			if got := f.s.pushes.List(); len(got) != 0 {
				t.Fatalf("store still holds %d subscriptions after the delete", len(got))
			}
		}
	}
}

func TestPushAPIResubscribeUpdatesEventsInPlace(t *testing.T) {
	f := newPushAPIFixture(t)

	// A new endpoint with no events object: the store defaults to both triggers
	// on, and the echo is that pair rather than nothing at all.
	rec := f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, nil))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("echoed events = %+v, want both triggers on for a new endpoint", got)
	}

	// An explicit events object replaces the pair, and the echo is that pair.
	rec = f.do(t, "POST", "/api/push/subscribe",
		pushSubscribeBody(t, pushAppleURL, map[string]any{
			"events": map[string]bool{"reply": false, "needsYou": true},
		}))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("echoed events = %+v, want the pair the client sent", got)
	}
	subs := f.s.pushes.List()
	if len(subs) != 1 {
		t.Fatalf("a re-POST of a known endpoint left %d subscriptions, want 1", len(subs))
	}
	if subs[0].Events.Reply || !subs[0].Events.NeedsYou {
		t.Fatalf("events = %+v, want reply off and needsYou on", subs[0].Events)
	}

	// A re-POST with no events object keeps the stored pair — the heal shape — and
	// the echo must report that kept pair, not the default the request implies.
	rec = f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, nil))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("echoed events = %+v, want the pair kept for a known endpoint", got)
	}
	subs = f.s.pushes.List()
	if len(subs) != 1 || subs[0].Events != (push.Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("a nil-events re-POST changed the stored events: %+v", subs)
	}

	// A partial events object keeps the trigger it does not name.
	rec = f.do(t, "POST", "/api/push/subscribe",
		pushSubscribeBody(t, pushAppleURL, map[string]any{
			"events": map[string]bool{"reply": true},
		}))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("echoed events = %+v, want both triggers on again", got)
	}
	subs = f.s.pushes.List()
	if len(subs) != 1 || !subs[0].Events.Reply || !subs[0].Events.NeedsYou {
		t.Fatalf("events = %+v, want both triggers on again", subs[0].Events)
	}
}

// TestPushAPIHealAfterPruneKeepsEvents is the bug-2 contract: a sender prune
// removes the row, and the next app open re-creates it. A heal is the only
// POST that can restore the owner's flags after a prune, so it must carry the
// remembered events; a bare re-POST would store the new-endpoint defaults and
// re-arm a trigger the owner turned off.
func TestPushAPIHealAfterPruneKeepsEvents(t *testing.T) {
	f := newPushAPIFixture(t)
	events := map[string]any{"reply": false, "needsYou": true}

	rec := f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, map[string]any{"events": events}))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("echoed events = %+v, want the pair the client sent", got)
	}

	// The sender prunes a row its push service reported gone (404/410).
	rec = f.do(t, "DELETE", "/api/push/subscribe", pushDeleteBody(t, pushAppleURL))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: status %d, want 204 (body %s)", rec.Code, rec.Body.String())
	}
	if got := f.s.pushes.List(); len(got) != 0 {
		t.Fatalf("store holds %d subscriptions after the delete, want 0", len(got))
	}

	// What the UI heal now sends: the same endpoint with the remembered events.
	rec = f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, map[string]any{"events": events}))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("heal echoed events = %+v, want the remembered pair", got)
	}
	subs := f.s.pushes.List()
	if len(subs) != 1 {
		t.Fatalf("store holds %d subscriptions after the heal, want 1", len(subs))
	}
	if subs[0].Endpoint != pushAppleURL {
		t.Fatalf("the healed subscription is endpoint %q, want the one the client POSTed", subs[0].Endpoint)
	}
	if subs[0].Events != (push.Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("events = %+v, want {reply:false needsYou:true} remembered across the prune", subs[0].Events)
	}
}

// TestPushAPINilEventsAfterPruneRearmsBothTriggers pins the store's documented
// new-endpoint rule at the route: once a prune has removed the row, a heal that
// omits events is no longer a known endpoint, so the store re-creates it with
// both triggers on and the echo says so. The UI must therefore never omit the
// pair by guessing — only when the device genuinely remembers none — because
// omission is not "keep what was there": after a prune it is "turn everything
// back on".
func TestPushAPINilEventsAfterPruneRearmsBothTriggers(t *testing.T) {
	f := newPushAPIFixture(t)

	rec := f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, map[string]any{
		"events": map[string]bool{"reply": false, "needsYou": true},
	}))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("echoed events = %+v, want {reply:false needsYou:true}", got)
	}

	// The prune: the sender removes a subscription its push service reported gone.
	rec = f.do(t, "DELETE", "/api/push/subscribe", pushDeleteBody(t, pushAppleURL))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: status %d, want 204 (body %s)", rec.Code, rec.Body.String())
	}
	if got := f.s.pushes.List(); len(got) != 0 {
		t.Fatalf("store holds %d subscriptions after the prune, want 0", len(got))
	}

	// A nil-events POST is now a new endpoint to the store: both triggers on, and
	// the echo reports exactly that rather than the pair the row used to hold.
	rec = f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, nil))
	if got := pushSubscribeEvents(t, rec); got != (push.Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("echoed events = %+v, want both triggers on after a nil-events re-create", got)
	}
	subs := f.s.pushes.List()
	if len(subs) != 1 {
		t.Fatalf("store holds %d subscriptions after the re-create, want exactly 1", len(subs))
	}
	if subs[0].Endpoint != pushAppleURL {
		t.Fatalf("the re-created subscription is endpoint %q, want the one the client POSTed", subs[0].Endpoint)
	}
	if subs[0].Events != (push.Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("events = %+v, want both triggers on", subs[0].Events)
	}
}

func TestPushAPIRefusesEndpointsOutsidePushServices(t *testing.T) {
	f := newPushAPIFixture(t)

	for _, tc := range []struct{ name, endpoint string }{
		{"plain http", "http://web.push.apple.com/push"},
		{"LAN address", pushLanURL},
		{"userinfo", "https://no-userinfo-allowed@web.push.apple.com/push"},
		{"port 8443", "https://web.push.apple.com:8443/push"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, tc.endpoint, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
			if strings.TrimSpace(rec.Body.String()) == "" {
				t.Fatal("the refusal carried no reason")
			}
		})
	}
	if got := f.s.pushes.List(); len(got) != 0 {
		t.Fatalf("store holds %d subscriptions after refused endpoints, want 0", len(got))
	}
}

// TestPushAPIParseFailureDoesNotEchoEndpoint covers the refusal whose text is
// not houston's: url.Parse's *url.Error quotes the whole URL, and an endpoint is
// a capability URL — whoever holds one can push to that device.
func TestPushAPIParseFailureDoesNotEchoEndpoint(t *testing.T) {
	f := newPushAPIFixture(t)
	logs := captureServerLogs(t)

	endpoint := "https://web.push.apple.com/%zz"
	rec := f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, endpoint, nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400 (body %q)", rec.Code, rec.Body.String())
	}
	if strings.TrimSpace(rec.Body.String()) == "" {
		t.Fatal("the refusal carried no reason")
	}
	for name, text := range map[string]string{"body": rec.Body.String(), "log": logs.String()} {
		if strings.Contains(text, endpoint) {
			t.Fatalf("the %s echoes the endpoint: %q", name, text)
		}
		if strings.Contains(text, "push.apple.com") {
			t.Fatalf("the %s echoes the endpoint's host: %q", name, text)
		}
	}
	if got := f.s.pushes.List(); len(got) != 0 {
		t.Fatalf("a refused parse stored %d subscriptions", len(got))
	}
}

// TestPushAPISubscribeWriteFailureAnswers500 keeps the two error classes apart: a
// status dir houston cannot write is not the client's fault, so the store's text
// (which names the state dir) stays in the log and the browser gets a generic 500.
func TestPushAPISubscribeWriteFailureAnswers500(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root")
	}
	f := newPushAPIFixture(t)
	logs := captureServerLogs(t)
	if err := os.Chmod(f.dir, 0o500); err != nil {
		t.Fatalf("make the status dir read-only: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(f.dir, 0o700); err != nil {
			t.Errorf("restore the status dir mode: %v", err)
		}
	})

	rec := f.do(t, "POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500 (body %q)", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != pushStoreFailed {
		t.Fatalf("500 body %q, want the generic %q", got, pushStoreFailed)
	}
	if got := logs.String(); !strings.Contains(got, "push subscribe failed") {
		t.Fatalf("the write failure was not logged: %q", got)
	}
	if strings.Contains(logs.String(), pushAppleURL) {
		t.Fatalf("the log carries the endpoint: %q", logs.String())
	}
	if got := f.s.pushes.List(); len(got) != 0 {
		t.Fatalf("a failed write left %d subscriptions in memory", len(got))
	}
}

func TestPushAPIBodyLimits(t *testing.T) {
	f := newPushAPIFixture(t)

	for _, tc := range []struct{ name, body string }{
		{"malformed", `{"endpoint":`},
		{"oversized", `{"endpoint":"` + strings.Repeat("a", maxPushBody) + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.do(t, "POST", "/api/push/subscribe", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
		})
	}

	// A DELETE with no endpoint is refused rather than pruning everything.
	rec := f.do(t, "DELETE", "/api/push/subscribe", `{"endpoint":""}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete without an endpoint: status %d, want 400", rec.Code)
	}
	if got := f.s.pushes.List(); len(got) != 0 {
		t.Fatalf("store holds %d subscriptions after bad bodies, want 0", len(got))
	}
}

func TestPushAPIVapidServesPublicKeyOnly(t *testing.T) {
	f := newPushAPIFixture(t)

	rec := f.do(t, "GET", "/api/push/vapid", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("vapid: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var resp struct {
		PublicKey string `json:"publicKey"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("vapid body is not JSON: %v", err)
	}
	if resp.PublicKey == "" {
		t.Fatal("publicKey is empty")
	}
	if resp.PublicKey != f.s.pushes.PublicKey() {
		t.Fatal("publicKey is not the store's key")
	}
	raw, err := base64.RawURLEncoding.DecodeString(resp.PublicKey)
	if err != nil || len(raw) != 65 {
		t.Fatalf("publicKey is not a base64url P-256 point (decode err %v, %d bytes)", err, len(raw))
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatalf("vapid body is not a JSON object: %v", err)
	}
	if len(fields) != 1 {
		t.Fatalf("vapid body has %d fields, want only publicKey", len(fields))
	}

	// The private half lives on disk in this temp status dir; the response must
	// not contain it. Only a boolean outcome is ever reported, never the value.
	body, err := os.ReadFile(filepath.Join(f.dir, "vapid.json"))
	if err != nil {
		t.Fatalf("read key file: %v", err)
	}
	var keys struct {
		Private string `json:"private"`
	}
	if err := json.Unmarshal(body, &keys); err != nil || keys.Private == "" {
		t.Fatalf("key file holds no private half to check against (err %v)", err)
	}
	if strings.Contains(rec.Body.String(), keys.Private) {
		t.Fatal("the vapid response carried the private key")
	}

	// A wrong method is refused by the mux, like every other method-pinned route.
	if rec := f.do(t, "PUT", "/api/push/vapid", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT vapid: status %d, want 405", rec.Code)
	}
}

func TestPushAPIWithoutStoreAnswers503(t *testing.T) {
	// Fixtures elsewhere build a Server literal without a store, so the handlers
	// must refuse rather than dereference nil.
	allowed := []string{dispatchOrigin}
	s := &Server{
		auth:  &authGate{token: dispatchToken, enabled: true, allowedOrigins: allowed},
		hosts: deriveHosts(nil, allowed),
	}

	for _, tc := range []struct{ method, target, body string }{
		{"GET", "/api/push/vapid", ""},
		{"POST", "/api/push/subscribe", pushSubscribeBody(t, pushAppleURL, nil)},
		{"DELETE", "/api/push/subscribe", pushDeleteBody(t, pushAppleURL)},
	} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, pushRequest(tc.method, tc.target, tc.body, dispatchToken))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s without a store: status %d, want 503", tc.method, tc.target, rec.Code)
		}
	}
}

func TestPushAPIExistsInTmuxMode(t *testing.T) {
	// Push is registered outside the dispatcher-only block: it does not depend
	// on the crew layer, and a tmux-mode houston notifies too.
	s := newFullServer(t, Config{StatusDir: t.TempDir(), AuthEnabled: true, Mode: mode.Tmux})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, pushRequest("GET", "/api/push/vapid", "", s.auth.token))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET vapid in tmux mode: status %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestPushAPICorruptVapidFailsNew(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "vapid.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write corrupt key file: %v", err)
	}

	s, err := New(Config{StatusDir: dir, Mode: mode.Dispatcher})
	if err == nil {
		_ = s.Close()
		t.Fatal("New started with a corrupt VAPID key file")
	}
	if s != nil {
		t.Fatal("New returned a server alongside the error")
	}
}
