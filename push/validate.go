package push

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Subscription is a browser PushSubscription, as the client POSTs it.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     Keys   `json:"keys"`
}

// Keys are the subscription's client key material: p256dh is the browser's
// public key for RFC 8291 encryption, auth the 16-byte authentication secret.
type Keys struct {
	P256dh string `json:"p256dh"`
	Auth   string `json:"auth"`
}

// Limits on what a subscription may say. They are the only thing standing
// between the owner's browser (or a hostile page with the token) and a POST
// from houston to an address of the caller's choosing, so they are strict
// rather than accommodating.
const (
	maxEndpointBytes = 2048
	maxHostBytes     = 253
	p256dhBytes      = 65
	authBytes        = 16
)

// pushDomains are the hosts a web push service lives on. Anything else — a
// LAN address, a link-local address, an attacker's collector — is refused
// before it can be stored, and houston never resolves the host itself once it
// is accepted.
var pushDomains = []string{
	"push.apple.com",
	"fcm.googleapis.com",
	"android.googleapis.com",
	"push.services.mozilla.com",
	"notify.windows.com",
}

// ErrInvalidSubscription marks a refusal the client can act on: the endpoint's
// shape, host or port, the key lengths, or the subscription cap. Every error
// Validate and Add report for those carries it, which is what the subscribe
// route keys on to answer 400 with the reason. A store write failure is a
// different class and is never wrapped with it.
var ErrInvalidSubscription = errors.New("invalid subscription")

// invalid wraps one client-facing reason so the caller can classify it by
// errors.Is without matching text.
func invalid(err error) error { return fmt.Errorf("%w: %w", ErrInvalidSubscription, err) }

// Validate reports whether sub may be stored. It checks the endpoint's shape
// and host and both key lengths; it never dials or resolves anything.
//
// Errors are written for the client: they name the reason and never echo key
// material, and never the endpoint either — the endpoint is a capability URL,
// so at most its host may be named, and only by the allowlist refusal.
func Validate(sub Subscription) error {
	if err := validateEndpoint(sub.Endpoint); err != nil {
		return invalid(err)
	}
	if err := checkKeyBytes(sub.Keys.P256dh, "p256dh", p256dhBytes); err != nil {
		return invalid(err)
	}
	if err := checkKeyBytes(sub.Keys.Auth, "auth", authBytes); err != nil {
		return invalid(err)
	}
	return nil
}

func validateEndpoint(endpoint string) error {
	if endpoint == "" {
		return errors.New("endpoint is required")
	}
	if len(endpoint) > maxEndpointBytes {
		return fmt.Errorf("endpoint is %d bytes, over the %d-byte limit", len(endpoint), maxEndpointBytes)
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		// Deliberately not %w: url.Parse wraps a *url.Error whose text quotes the
		// whole URL, and an endpoint is a capability URL.
		return errors.New("endpoint is not a valid URL")
	}
	if !u.IsAbs() || u.Opaque != "" {
		return errors.New("endpoint must be an absolute URL")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("endpoint scheme is %q, want https", u.Scheme)
	}
	if u.User != nil {
		return errors.New("endpoint must not carry userinfo")
	}
	if port := u.Port(); port != "" && port != "443" {
		return fmt.Errorf("endpoint port is %q, want none or 443", port)
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("endpoint has no host")
	}
	if len(host) > maxHostBytes {
		return fmt.Errorf("endpoint host is %d bytes, over the %d-byte limit", len(host), maxHostBytes)
	}
	for _, d := range pushDomains {
		// Exact, or directly under the domain: "web.push.apple.com" yes,
		// "evilpush.apple.com.attacker.tld" and "apple.com" no.
		if host == d || strings.HasSuffix(host, "."+d) {
			return nil
		}
	}
	return fmt.Errorf("endpoint host %q is not a push service", host)
}

// checkKeyBytes decodes one subscription key and checks its length. Browsers send
// unpadded base64url, but a padded (url or standard) encoding decodes to the
// same bytes and is harmless, so all four are accepted; the length is what
// matters.
func checkKeyBytes(s, name string, want int) error {
	if s == "" {
		return fmt.Errorf("%s key is required", name)
	}
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.StdEncoding,
	} {
		b, err := enc.DecodeString(s)
		if err != nil {
			continue
		}
		if len(b) != want {
			return fmt.Errorf("%s key decodes to %d bytes, want %d", name, len(b), want)
		}
		return nil
	}
	return fmt.Errorf("%s key is not valid base64", name)
}
