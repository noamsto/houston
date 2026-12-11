package push

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	payloadTestRunID = "sess-0a1b2c3d"

	// A body that is 400 runes long, every rune two bytes in UTF-8, so a clamp
	// that cut bytes instead of runes would leave half a character behind.
	hebrewRune = 'א'
	hebrewBody = 400
)

// hebrewText returns a Hebrew-only body of n runes. Hebrew is outside Latin-1,
// so byte and rune counts differ by a factor of two and a byte-wise truncation
// is visible as invalid UTF-8.
func hebrewText(n int) string {
	return strings.Repeat(string(hebrewRune), n)
}

// TestPayloadShape covers both builders end to end: the four fields, the tag
// and the URL shape.
func TestPayloadShape(t *testing.T) {
	reply := ReplyPayload("houston replied", "the tests pass", payloadTestRunID)
	if got, want := reply.Title, "houston replied"; got != want {
		t.Errorf("ReplyPayload title = %q, want %q", got, want)
	}
	if got, want := reply.Body, "the tests pass"; got != want {
		t.Errorf("ReplyPayload body = %q, want %q", got, want)
	}
	if got, want := reply.Tag, "houston-run:"+payloadTestRunID+":reply"; got != want {
		t.Errorf("ReplyPayload tag = %q, want %q", got, want)
	}
	if got, want := reply.URL, "/#/fleet/"+payloadTestRunID+"/chat"; got != want {
		t.Errorf("ReplyPayload url = %q, want %q", got, want)
	}

	needs := NeedsPayload("houston needs you", "may I run this?", payloadTestRunID)
	if got, want := needs.Title, "houston needs you"; got != want {
		t.Errorf("NeedsPayload title = %q, want %q", got, want)
	}
	if got, want := needs.Body, "may I run this?"; got != want {
		t.Errorf("NeedsPayload body = %q, want %q", got, want)
	}
	if got, want := needs.Tag, "houston-run:"+payloadTestRunID+":needs"; got != want {
		t.Errorf("NeedsPayload tag = %q, want %q", got, want)
	}
	if got, want := needs.URL, "/#/fleet/"+payloadTestRunID+"/chat"; got != want {
		t.Errorf("NeedsPayload url = %q, want %q", got, want)
	}

	// The two tags differ, so the two kinds never collapse into one another in
	// the notification centre.
	if reply.Tag == needs.Tag {
		t.Errorf("reply and needs share tag %q", reply.Tag)
	}
}

// TestPayloadRuneClamp proves the clamp counts runes, never bytes: a Hebrew body
// is exactly 120 runes after the clamp, still valid UTF-8, and carries no
// replacement character.
func TestPayloadRuneClamp(t *testing.T) {
	body := hebrewText(hebrewBody)
	if got := utf8.RuneCountInString(body); got != hebrewBody {
		t.Fatalf("test body is %d runes, want %d", got, hebrewBody)
	}

	for _, tc := range []struct {
		name string
		got  Payload
	}{
		{"reply", ReplyPayload("t", body, payloadTestRunID)},
		{"needs", NeedsPayload("t", body, payloadTestRunID)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, want := utf8.RuneCountInString(tc.got.Body), maxBodyRunes; got != want {
				t.Errorf("body is %d runes, want %d", got, want)
			}
			if got, want := len(tc.got.Body), maxBodyRunes*len(string(hebrewRune)); got != want {
				t.Errorf("body is %d bytes, want %d (a byte-wise clamp would cut a rune)", got, want)
			}
			if !utf8.ValidString(tc.got.Body) {
				t.Errorf("body is not valid UTF-8: %q", tc.got.Body)
			}
			if strings.ContainsRune(tc.got.Body, utf8.RuneError) {
				t.Errorf("body carries a replacement character")
			}
			if !strings.HasPrefix(tc.got.Body, string(hebrewRune)) {
				t.Errorf("body lost its head: %q", tc.got.Body)
			}
		})
	}
}

// TestPayloadClampKeepsShortBody proves a body at or under the limit is not
// touched at all.
func TestPayloadClampKeepsShortBody(t *testing.T) {
	exact := hebrewText(maxBodyRunes)
	for _, body := range []string{"ok", exact, ""} {
		if body == "" {
			continue
		}
		if got := ReplyPayload("t", body, payloadTestRunID).Body; got != body {
			t.Errorf("body %q was rewritten to %q", body, got)
		}
	}
}

// TestPayloadClampDoesNotSplitMultiByteRune proves a surrogate-free astral rune
// (four UTF-8 bytes) is whole after the clamp.
func TestPayloadClampDoesNotSplitMultiByteRune(t *testing.T) {
	const emoji = "🤖"
	body := strings.Repeat(emoji, maxBodyRunes+7)
	got := ReplyPayload("t", body, payloadTestRunID).Body
	if want := strings.Repeat(emoji, maxBodyRunes); got != want {
		t.Errorf("clamped body is not %d whole runes: %d runes", maxBodyRunes, utf8.RuneCountInString(got))
	}
	if !utf8.ValidString(got) {
		t.Errorf("clamped body is not valid UTF-8")
	}
}

// TestPayloadEmptyBodyFallback proves an empty body becomes the fixed sentence
// for each kind, never an empty notification.
func TestPayloadEmptyBodyFallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  string
		want string
	}{
		{"reply empty", ReplyPayload("t", "", payloadTestRunID).Body, "replied"},
		{"reply blank", ReplyPayload("t", "  \n\t ", payloadTestRunID).Body, "replied"},
		{"needs empty", NeedsPayload("t", "", payloadTestRunID).Body, "waiting on you"},
		{"needs blank", NeedsPayload("t", " \n", payloadTestRunID).Body, "waiting on you"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("body = %q, want %q", tc.got, tc.want)
			}
		})
	}
}

// TestPayloadJSONShape proves the wire shape: exactly the four keys the service
// worker reads, so nothing else — no transcript, no endpoint, no key material —
// can ride along in the push body.
func TestPayloadJSONShape(t *testing.T) {
	wantKeys := []string{"title", "body", "tag", "url"}
	for _, tc := range []struct {
		name string
		p    Payload
	}{
		{"reply", ReplyPayload("t", hebrewText(hebrewBody), payloadTestRunID)},
		{"needs", NeedsPayload("t", "", payloadTestRunID)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(tc.p)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var doc map[string]json.RawMessage
			if err := json.Unmarshal(body, &doc); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(doc) != len(wantKeys) {
				t.Errorf("payload has %d keys (%v), want exactly %d", len(doc), keysOf(doc), len(wantKeys))
			}
			for _, key := range wantKeys {
				if _, ok := doc[key]; !ok {
					t.Errorf("payload is missing %q: %s", key, body)
				}
			}
		})
	}
}

// keysOf lists a decoded object's keys for diagnostics.
func keysOf(doc map[string]json.RawMessage) []string {
	out := make([]string, 0, len(doc))
	for key := range doc {
		out = append(out, key)
	}
	return out
}
