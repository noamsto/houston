package push

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

// key material: only the decoded lengths matter to validation, so the tests
// build byte strings of the right size and encode them the way a browser does.
func b64urlN(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func validSub(t *testing.T) Subscription {
	t.Helper()
	return Subscription{
		Endpoint: "https://push.apple.com/webpush/device/abc123",
		Keys:     Keys{P256dh: b64urlN(65), Auth: b64urlN(16)},
	}
}

func TestValidate(t *testing.T) {
	// A second push service, so the allowlist is not proven by one domain.
	fcmEndpoint := "https://fcm.googleapis.com/fcm/send/abcdef"

	valid := validSub(t)
	validFCM := valid
	validFCM.Endpoint = fcmEndpoint

	paddedStd := valid
	paddedStd.Keys = Keys{
		P256dh: base64.StdEncoding.EncodeToString(make([]byte, 65)),
		Auth:   base64.StdEncoding.EncodeToString(make([]byte, 16)),
	}

	// The suffix attack: apple.com appears in the host, but not directly under
	// it — a naive strings.Contains or a single-suffix TrimPrefix would pass it.
	suffixAttack := valid
	suffixAttack.Endpoint = "https://evilpush.apple.com.attacker.tld/x"

	tests := []struct {
		name    string
		sub     Subscription
		wantErr bool
	}{
		{"apple", valid, false},
		{"fcm", validFCM, false},
		{"padded std base64 keys accepted", paddedStd, false},

		{"non-https scheme", Subscription{
			Endpoint: strings.Replace(valid.Endpoint, "https://", "http://", 1),
			Keys:     valid.Keys,
		}, true},
		{"userinfo present", Subscription{
			Endpoint: "https://u:p@push.apple.com/x",
			Keys:     valid.Keys,
		}, true},
		{"port 8080", Subscription{
			Endpoint: "https://push.apple.com:8080/x",
			Keys:     valid.Keys,
		}, true},
		{"explicit port 443", Subscription{
			Endpoint: "https://push.apple.com:443/x",
			Keys:     valid.Keys,
		}, false},
		{"host not allowlisted", Subscription{
			Endpoint: "https://example.com/x",
			Keys:     valid.Keys,
		}, true},
		{"host suffix attack", suffixAttack, true},
		{"p256dh wrong length", Subscription{
			Endpoint: valid.Endpoint,
			Keys:     Keys{P256dh: b64urlN(64), Auth: b64urlN(16)},
		}, true},
		{"auth wrong length", Subscription{
			Endpoint: valid.Endpoint,
			Keys:     Keys{P256dh: b64urlN(65), Auth: b64urlN(15)},
		}, true},
		{"p256dh not base64", Subscription{
			Endpoint: valid.Endpoint,
			Keys:     Keys{P256dh: "!!!not base64!!!", Auth: b64urlN(16)},
		}, true},
		{"oversized endpoint", Subscription{
			Endpoint: "https://push.apple.com/" + strings.Repeat("a", 2048),
			Keys:     valid.Keys,
		}, true},
		{"endpoint at the byte limit is fine", Subscription{
			Endpoint: "https://push.apple.com/" + strings.Repeat("a", 2048-len("https://push.apple.com/")),
			Keys:     valid.Keys,
		}, false},
		{"empty endpoint", Subscription{Keys: valid.Keys}, true},
		{"relative endpoint", Subscription{Endpoint: "/x", Keys: valid.Keys}, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.sub)
			if tc.wantErr && err == nil {
				t.Fatalf("Validate(%q) = nil, want an error", tc.sub.Endpoint)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Validate(%q) = %v, want nil", tc.sub.Endpoint, err)
			}
			if err != nil {
				// The message reaches the client as the 400 body, so it must
				// name the reason and never echo key material.
				msg := err.Error()
				if msg == "" {
					t.Fatal("empty error message")
				}
				if strings.Contains(msg, tc.sub.Keys.P256dh) || strings.Contains(msg, tc.sub.Keys.Auth) {
					t.Fatalf("error message leaks key material: %q", msg)
				}
			}
		})
	}
}

// The endpoint length bound is measured in bytes, not runes: a multi-byte
// path must not sneak past a rune count.
func TestValidateEndpointByteLimit(t *testing.T) {
	sub := validSub(t)
	sub.Endpoint = "https://push.apple.com/" + strings.Repeat("é", 1020) // 2040 bytes of path
	if err := Validate(sub); err == nil {
		t.Fatalf("Validate accepted a %d-byte endpoint", len(sub.Endpoint))
	}
}

// Allowlist membership is exact-or-subdomain, per domain, so a host that only
// happens to end in an allowlisted name is refused.
func TestValidateAllowlist(t *testing.T) {
	hosts := []struct {
		host string
		ok   bool
	}{
		{"push.apple.com", true},
		{"web.push.apple.com", true},
		{"fcm.googleapis.com", true},
		{"android.googleapis.com", true},
		{"push.services.mozilla.com", true},
		{"updates.push.services.mozilla.com", true},
		{"notify.windows.com", true},
		{"wns2.notify.windows.com", true},
		{"notify.windows.com.evil.tld", false},
		{"evil-push.apple.com", false},
		{"apple.com", false},
		{"push.apple.com.", false},
	}
	for _, h := range hosts {
		sub := validSub(t)
		u := url.URL{Scheme: "https", Host: h.host, Path: "/x"}
		sub.Endpoint = u.String()
		err := Validate(sub)
		if h.ok && err != nil {
			t.Errorf("host %q refused: %v", h.host, err)
		}
		if !h.ok && err == nil {
			t.Errorf("host %q accepted, want refusal", h.host)
		}
	}
}
