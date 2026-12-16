package push

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const subsTestFileName = "push-subscriptions.json"

// newStore opens a store over a fresh status dir.
func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open on an empty status dir: %v", err)
	}
	return s
}

// subAt returns a valid subscription whose endpoint differs by id, so one test
// can hold several devices without touching their keys.
func subAt(t *testing.T, id string) Subscription {
	t.Helper()
	sub := validSub(t)
	sub.Endpoint = "https://push.apple.com/webpush/device/" + id
	return sub
}

// altKeys returns key material that validates and differs from validSub's, so
// an in-place update can be observed.
func altKeys() Keys {
	p256dh := make([]byte, 65)
	for i := range p256dh {
		p256dh[i] = 0xA5
	}
	auth := make([]byte, 16)
	for i := range auth {
		auth[i] = 0x5A
	}
	return Keys{
		P256dh: base64.RawURLEncoding.EncodeToString(p256dh),
		Auth:   base64.RawURLEncoding.EncodeToString(auth),
	}
}

func readSubsFile(t *testing.T, s *Store) []byte {
	t.Helper()
	body, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatalf("read %s: %v", subsTestFileName, err)
	}
	return body
}

// decodeSubsFile decodes the file the way a reader would, and checks every
// entry carries the four wire fields (created_at included, in the file only)
// and a complete events object.
func decodeSubsFile(t *testing.T, s *Store) []StoredSubscription {
	t.Helper()
	body := readSubsFile(t, s)
	var doc struct {
		Subscriptions []map[string]json.RawMessage `json:"subscriptions"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("%s is not decodable: %v", subsTestFileName, err)
	}
	out := make([]StoredSubscription, 0, len(doc.Subscriptions))
	for _, raw := range doc.Subscriptions {
		for _, field := range []string{"endpoint", "keys", "events", "created_at"} {
			if _, ok := raw[field]; !ok {
				t.Fatalf("%s entry is missing %q: %s", subsTestFileName, field, body)
			}
		}
		var entry StoredSubscription
		for field, dst := range map[string]any{
			"endpoint":   &entry.Endpoint,
			"keys":       &entry.Keys,
			"events":     &entry.Events,
			"created_at": &entry.CreatedAt,
		} {
			if err := json.Unmarshal(raw[field], dst); err != nil {
				t.Fatalf("%s entry %q is not decodable: %v", subsTestFileName, field, err)
			}
		}
		var events map[string]json.RawMessage
		if err := json.Unmarshal(raw["events"], &events); err != nil {
			t.Fatalf("%s events is not an object: %v", subsTestFileName, err)
		}
		for _, field := range []string{"reply", "needsYou"} {
			if _, ok := events[field]; !ok {
				t.Fatalf("%s events is missing %q: %s", subsTestFileName, field, raw["events"])
			}
		}
		out = append(out, entry)
	}
	return out
}

func TestOpenStoreEmpty(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open on an empty status dir: %v", err)
	}

	// The public half is the VAPID public key, and the private half is not
	// reachable from the store's API at all.
	keys, err := loadVAPID(dir)
	if err != nil {
		t.Fatalf("loadVAPID: %v", err)
	}
	if s.PublicKey() == "" {
		t.Fatal("Store.PublicKey is empty")
	}
	if s.PublicKey() != keys.Public {
		t.Fatal("Store.PublicKey does not match the stored VAPID public key")
	}
	if s.PublicKey() == keys.Private {
		t.Fatal("Store.PublicKey returned the private key")
	}

	// An absent subscription file is an empty store, not an error — and Open
	// does not create one until something is stored.
	if got := s.List(); len(got) != 0 {
		t.Fatalf("List on a fresh store returned %d entries, want 0", len(got))
	}
	if _, err := os.Stat(filepath.Join(dir, subsTestFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Open wrote %s for an empty store: %v", subsTestFileName, err)
	}
}

func TestOpenStoreCreatesDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "houston", "status")

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open on a missing status dir: %v", err)
	}
	if _, err := s.Add(subAt(t, "one"), nil); err != nil {
		t.Fatalf("Add on a store opened over a created dir: %v", err)
	}
	if _, err := os.Stat(s.path); err != nil {
		t.Fatalf("stat %s: %v", subsTestFileName, err)
	}
}

func TestOpenStoreSameVAPIDTwice(t *testing.T) {
	dir := t.TempDir()

	first, err := Open(dir)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	second, err := Open(dir)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	if first.PublicKey() != second.PublicKey() {
		t.Fatal("Open twice on the same dir returned different VAPID public keys")
	}
}

func TestStoreAddList(t *testing.T) {
	s := newStore(t)
	sub := subAt(t, "one")

	if _, err := s.Add(sub, nil); err != nil {
		t.Fatalf("Add: %v", err)
	}

	got := s.List()
	if len(got) != 1 {
		t.Fatalf("List returned %d entries, want 1", len(got))
	}
	entry := got[0]
	if entry.Endpoint != sub.Endpoint {
		t.Fatalf("stored endpoint %q, want %q", entry.Endpoint, sub.Endpoint)
	}
	if entry.Keys != sub.Keys {
		t.Fatal("stored keys differ from the subscription's keys")
	}
	if entry.Events != (Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("stored events %+v, want both triggers on", entry.Events)
	}
	if entry.CreatedAt <= 0 {
		t.Fatalf("stored created_at is %d, want a unix timestamp", entry.CreatedAt)
	}

	// The copy List returns cannot be used to mutate the store.
	got[0].Endpoint = subAt(t, "mutated").Endpoint
	if again := s.List(); again[0].Endpoint != sub.Endpoint {
		t.Fatal("List returned the store's own slice")
	}

	// The file holds the entry in the wire shape and survives a reopen.
	onDisk := decodeSubsFile(t, s)
	if len(onDisk) != 1 || onDisk[0].Endpoint != sub.Endpoint {
		t.Fatalf("file holds %+v, want the one subscription", onDisk)
	}
	if onDisk[0].Events != (Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("file events %+v, want both triggers on", onDisk[0].Events)
	}
	if onDisk[0].CreatedAt != entry.CreatedAt {
		t.Fatalf("file created_at %d, want %d", onDisk[0].CreatedAt, entry.CreatedAt)
	}

	reopened, err := Open(s.dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reread := reopened.List(); len(reread) != 1 || reread[0] != entry {
		t.Fatalf("reopened store lists %+v, want %+v", reread, entry)
	}
}

func TestStoreAddUpdatesInPlace(t *testing.T) {
	s := newStore(t)
	sub := subAt(t, "one")

	if _, err := s.Add(sub, &Events{Reply: true, NeedsYou: false}); err != nil {
		t.Fatalf("first Add: %v", err)
	}
	first := s.List()
	if len(first) != 1 {
		t.Fatalf("List returned %d entries after the first Add, want 1", len(first))
	}

	// Re-subscribing the same endpoint with new keys and a flipped trigger is an
	// update, not a second device.
	updated := sub
	updated.Keys = altKeys()
	if _, err := s.Add(updated, &Events{Reply: false, NeedsYou: true}); err != nil {
		t.Fatalf("second Add: %v", err)
	}

	got := s.List()
	if len(got) != 1 {
		t.Fatalf("List returned %d entries after re-subscribing, want 1", len(got))
	}
	if got[0].Keys != updated.Keys {
		t.Fatal("re-subscribe did not update the stored keys")
	}
	if got[0].Events != (Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("re-subscribe stored events %+v, want {reply:false needsYou:true}", got[0].Events)
	}
	if got[0].CreatedAt != first[0].CreatedAt {
		t.Fatalf("re-subscribe changed created_at from %d to %d", first[0].CreatedAt, got[0].CreatedAt)
	}
	if onDisk := decodeSubsFile(t, s); len(onDisk) != 1 || onDisk[0] != got[0] {
		t.Fatalf("file holds %+v after re-subscribe, want the updated single entry", onDisk)
	}
}

// TestStoreAddKeepsEventsWhenNil is the nothing-remembered fallback of the
// app-open heal: when localStorage holds no flags for the endpoint, the UI
// omits the events object, so a nil events must not re-arm a trigger the owner
// turned off. An explicit events object is still a replace.
func TestStoreAddKeepsEventsWhenNil(t *testing.T) {
	s := newStore(t)
	sub := subAt(t, "one")

	if got, err := s.Add(sub, &Events{Reply: false, NeedsYou: true}); err != nil {
		t.Fatalf("Add with events: %v", err)
	} else if got != (Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("Add returned %+v, want the stored pair {reply:false needsYou:true}", got)
	}
	first := s.List()
	if len(first) != 1 {
		t.Fatalf("List returned %d entries after the first Add, want 1", len(first))
	}

	// The heal path: same endpoint, no events object, flags kept — and the
	// return value says so, since that pair is what the subscribe route echoes.
	if got, err := s.Add(sub, nil); err != nil {
		t.Fatalf("re-Add with nil events: %v", err)
	} else if got != (Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("re-Add with nil events returned %+v, want the kept pair {reply:false needsYou:true}", got)
	}
	got := s.List()
	if len(got) != 1 {
		t.Fatalf("re-Add with nil events left %d entries, want 1", len(got))
	}
	if got[0].Events != (Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("re-Add with nil events stored %+v, want {reply:false needsYou:true} kept", got[0].Events)
	}
	if got[0].CreatedAt != first[0].CreatedAt {
		t.Fatalf("re-Add with nil events changed created_at from %d to %d", first[0].CreatedAt, got[0].CreatedAt)
	}
	if onDisk := decodeSubsFile(t, s); len(onDisk) != 1 || onDisk[0] != got[0] {
		t.Fatalf("file holds %+v after a nil re-Add, want %+v", onDisk, got)
	}

	// An explicit events object still replaces the stored flags, and the return
	// value reports the new pair.
	if got, err := s.Add(sub, &Events{Reply: true, NeedsYou: false}); err != nil {
		t.Fatalf("re-Add with events: %v", err)
	} else if got != (Events{Reply: true, NeedsYou: false}) {
		t.Fatalf("re-Add with events returned %+v, want the new pair {reply:true needsYou:false}", got)
	}
	got = s.List()
	if len(got) != 1 || got[0].Events != (Events{Reply: true, NeedsYou: false}) {
		t.Fatalf("re-Add with events stored %+v, want {reply:true needsYou:false}", got)
	}

	// A new endpoint with nil events is the plain default: both triggers on,
	// and that is the pair the Add returned.
	other := subAt(t, "two")
	if got, err := s.Add(other, nil); err != nil {
		t.Fatalf("Add a new endpoint with nil events: %v", err)
	} else if got != (Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("Add of a new endpoint with nil events returned %+v, want both triggers on", got)
	}
	listed := s.List()
	if len(listed) != 2 {
		t.Fatalf("List returned %d entries, want 2", len(listed))
	}
	for _, entry := range listed {
		if entry.Endpoint == other.Endpoint && entry.Events != (Events{Reply: true, NeedsYou: true}) {
			t.Fatalf("a new endpoint with nil events stored %+v, want both triggers on", entry.Events)
		}
	}
}

// TestStoreAddReturnsThePairItStored is the atomicity proof for the subscribe
// echo: Add's return value must be the pair the store holds after the write —
// the same pair List reports and the same pair the file decodes to — because the
// route answers with it instead of reading the store back in a second step, in
// which a concurrent sender prune or another subscribe could make the echo report
// a row that no longer exists. It cannot be written against an Add that returns
// only an error.
func TestStoreAddReturnsThePairItStored(t *testing.T) {
	off := Events{Reply: false, NeedsYou: true}
	on := Events{Reply: true, NeedsYou: true}
	replyOnly := Events{Reply: true, NeedsYou: false}

	storeWith := func(t *testing.T, s *Store, events Events) {
		t.Helper()
		if _, err := s.Add(subAt(t, "one"), &events); err != nil {
			t.Fatalf("seed Add with %+v: %v", events, err)
		}
	}

	for _, tc := range []struct {
		name string
		// setup seeds the store before the Add under test: it may store, replace
		// or prune the endpoint, so the Add sees the state that decides the pair.
		setup  func(t *testing.T, s *Store)
		events *Events
		want   Events
	}{
		{
			name: "a new endpoint stores both triggers",
			want: on,
		},
		{
			name:  "a nil-events heal on a known endpoint returns the kept pair",
			setup: func(t *testing.T, s *Store) { storeWith(t, s, off) },
			want:  off,
		},
		{
			name:   "an explicit events object returns the replaced pair",
			setup:  func(t *testing.T, s *Store) { storeWith(t, s, off) },
			events: &replyOnly,
			want:   replyOnly,
		},
		{
			// A sender 404/410 prune removes the row; a later heal that omits
			// events is a new endpoint to the store, so it re-creates it with both
			// triggers on and the echo says so instead of soft-pedalling it.
			name: "a pruned endpoint healed with nil events re-arms both triggers",
			setup: func(t *testing.T, s *Store) {
				storeWith(t, s, off)
				if err := s.Delete(subAt(t, "one").Endpoint); err != nil {
					t.Fatalf("prune Delete: %v", err)
				}
			},
			want: on,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			if tc.setup != nil {
				tc.setup(t, s)
			}

			got, err := s.Add(subAt(t, "one"), tc.events)
			if err != nil {
				t.Fatalf("Add: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Add returned %+v, want %+v", got, tc.want)
			}

			listed := s.List()
			if len(listed) != 1 {
				t.Fatalf("List returned %d entries, want 1", len(listed))
			}
			if listed[0].Events != got {
				t.Fatalf("List reports %+v, Add returned %+v", listed[0].Events, got)
			}

			onDisk := decodeSubsFile(t, s)
			if len(onDisk) != 1 {
				t.Fatalf("%s holds %d entries, want 1", subsTestFileName, len(onDisk))
			}
			if onDisk[0].Events != got {
				t.Fatalf("%s decodes to %+v, Add returned %+v", subsTestFileName, onDisk[0].Events, got)
			}
		})
	}

	// Every error returns the zero pair as well, so a failed Add can never echo
	// a pair that belongs to something else.
	t.Run("an invalid endpoint returns the zero pair and an error", func(t *testing.T) {
		s := newStore(t)
		lan := subAt(t, "lan")
		lan.Endpoint = "http://192.168.1.10/push"

		got, err := s.Add(lan, &off)
		if err == nil {
			t.Fatal("Add stored a subscription on a LAN endpoint")
		}
		if !errors.Is(err, ErrInvalidSubscription) {
			t.Fatalf("validation error %q is not an ErrInvalidSubscription", err)
		}
		if got != (Events{}) {
			t.Fatalf("a refused Add returned %+v, want the zero pair", got)
		}
	})

	t.Run("an Add past the cap returns the zero pair and an error", func(t *testing.T) {
		s := newStore(t)
		for i := range maxSubscriptions {
			if _, err := s.Add(subAt(t, fmt.Sprintf("device-%02d", i)), nil); err != nil {
				t.Fatalf("Add device %d of %d: %v", i+1, maxSubscriptions, err)
			}
		}

		got, err := s.Add(subAt(t, "one-too-many"), &off)
		if err == nil {
			t.Fatal("Add past the cap succeeded")
		}
		if !errors.Is(err, ErrInvalidSubscription) {
			t.Fatalf("cap error %q is not an ErrInvalidSubscription", err)
		}
		if got != (Events{}) {
			t.Fatalf("a refused Add past the cap returned %+v, want the zero pair", got)
		}
	})
}

func TestStoreEventDefaults(t *testing.T) {
	s := newStore(t)

	// A nil events object is a subscription with no stated preferences: both
	// triggers on.
	if _, err := s.Add(subAt(t, "nil"), nil); err != nil {
		t.Fatalf("Add with nil events: %v", err)
	}

	// A partial events object keeps the field it carries and defaults the one
	// it omits, whether it is present with a true or a false value.
	var missingNeedsYou Events
	if err := json.Unmarshal([]byte(`{"reply":false}`), &missingNeedsYou); err != nil {
		t.Fatalf("decode partial events: %v", err)
	}
	if missingNeedsYou != (Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("partial events decoded to %+v, want {reply:false needsYou:true}", missingNeedsYou)
	}
	if _, err := s.Add(subAt(t, "partial"), &missingNeedsYou); err != nil {
		t.Fatalf("Add with partial events: %v", err)
	}

	var missingReply Events
	if err := json.Unmarshal([]byte(`{"needsYou":false}`), &missingReply); err != nil {
		t.Fatalf("decode partial events: %v", err)
	}
	if missingReply != (Events{Reply: true, NeedsYou: false}) {
		t.Fatalf("partial events decoded to %+v, want {reply:true needsYou:false}", missingReply)
	}

	// An empty events object means the defaults, not "both off".
	var empty Events
	if err := json.Unmarshal([]byte(`{}`), &empty); err != nil {
		t.Fatalf("decode empty events: %v", err)
	}
	if empty != (Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("empty events decoded to %+v, want both triggers on", empty)
	}

	byEndpoint := map[string]Events{}
	for _, entry := range s.List() {
		byEndpoint[entry.Endpoint] = entry.Events
	}
	if got := byEndpoint[subAt(t, "nil").Endpoint]; got != (Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("nil events stored as %+v, want both triggers on", got)
	}
	if got := byEndpoint[subAt(t, "partial").Endpoint]; got != (Events{Reply: false, NeedsYou: true}) {
		t.Fatalf("partial events stored as %+v, want {reply:false needsYou:true}", got)
	}

	// An entry loaded from a file without an events object keeps the defaults
	// rather than decoding to two zero bools.
	dir := t.TempDir()
	sub := subAt(t, "hand-written")
	body := fmt.Sprintf(`{"subscriptions":[{"endpoint":%q,"keys":%s,"created_at":1700000000}]}`,
		sub.Endpoint, mustJSON(t, sub.Keys))
	if err := os.WriteFile(filepath.Join(dir, subsTestFileName), []byte(body), 0o600); err != nil {
		t.Fatalf("seed %s: %v", subsTestFileName, err)
	}
	hand, err := Open(dir)
	if err != nil {
		t.Fatalf("Open a file without an events object: %v", err)
	}
	if got := hand.List(); len(got) != 1 || got[0].Events != (Events{Reply: true, NeedsYou: true}) {
		t.Fatalf("entry without events loaded as %+v, want both triggers on", got)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	return string(body)
}

func TestStoreCap(t *testing.T) {
	s := newStore(t)

	for i := range maxSubscriptions {
		if _, err := s.Add(subAt(t, fmt.Sprintf("device-%02d", i)), nil); err != nil {
			t.Fatalf("Add device %d of %d: %v", i+1, maxSubscriptions, err)
		}
	}
	if got := len(s.List()); got != maxSubscriptions {
		t.Fatalf("stored %d subscriptions, want %d", got, maxSubscriptions)
	}
	before := readSubsFile(t, s)

	_, err := s.Add(subAt(t, "one-too-many"), nil)
	if err == nil {
		t.Fatal("Add past the cap succeeded")
	}
	if !strings.Contains(err.Error(), "cap") {
		t.Fatalf("cap error %q does not mention the cap", err)
	}
	// The cap is a refusal the client can act on, so it is classified as one:
	// the subscribe route answers 400 with the reason, not a generic 500.
	if !errors.Is(err, ErrInvalidSubscription) {
		t.Fatalf("cap error %q is not an ErrInvalidSubscription", err)
	}
	if got := len(s.List()); got != maxSubscriptions {
		t.Fatalf("a refused Add left %d subscriptions, want %d", got, maxSubscriptions)
	}
	if after := readSubsFile(t, s); string(after) != string(before) {
		t.Fatal("a refused Add rewrote the subscription file")
	}

	// At the cap an existing endpoint still updates: the cap counts devices,
	// not subscribe calls.
	if _, err := s.Add(subAt(t, "device-00"), &Events{Reply: true, NeedsYou: false}); err != nil {
		t.Fatalf("re-subscribe at the cap: %v", err)
	}
	if got := len(s.List()); got != maxSubscriptions {
		t.Fatalf("re-subscribe at the cap changed the count to %d", got)
	}
}

func TestStoreDelete(t *testing.T) {
	s := newStore(t)
	keep := subAt(t, "keep")
	gone := subAt(t, "gone")

	for _, sub := range []Subscription{keep, gone} {
		if _, err := s.Add(sub, nil); err != nil {
			t.Fatalf("Add %s: %v", sub.Endpoint, err)
		}
	}

	if err := s.Delete(gone.Endpoint); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	got := s.List()
	if len(got) != 1 || got[0].Endpoint != keep.Endpoint {
		t.Fatalf("after Delete, List returned %+v, want only %q", got, keep.Endpoint)
	}
	if onDisk := decodeSubsFile(t, s); len(onDisk) != 1 || onDisk[0].Endpoint != keep.Endpoint {
		t.Fatalf("after Delete, the file holds %+v", onDisk)
	}

	// Delete is the only removal and it is idempotent: an unknown endpoint (a
	// second unsubscribe, or a prune of a subscription that was already gone)
	// is a no-op, not an error.
	if err := s.Delete(gone.Endpoint); err != nil {
		t.Fatalf("second Delete: %v", err)
	}
	if err := s.Delete(subAt(t, "never-seen").Endpoint); err != nil {
		t.Fatalf("Delete of an unknown endpoint: %v", err)
	}
	if got := s.List(); len(got) != 1 {
		t.Fatalf("a no-op Delete changed the store to %d entries", len(got))
	}

	// Removing the last device leaves an empty, decodable file.
	if err := s.Delete(keep.Endpoint); err != nil {
		t.Fatalf("Delete the last endpoint: %v", err)
	}
	if got := s.List(); len(got) != 0 {
		t.Fatalf("after deleting everything, List returned %d entries", len(got))
	}
	if onDisk := decodeSubsFile(t, s); len(onDisk) != 0 {
		t.Fatalf("after deleting everything, the file holds %+v", onDisk)
	}
}

func TestStoreRejectsInvalidSubscription(t *testing.T) {
	s := newStore(t)

	lan := subAt(t, "lan")
	lan.Endpoint = "http://192.168.1.10/push"
	_, err := s.Add(lan, nil)
	if err == nil {
		t.Fatal("Add stored a subscription on a LAN endpoint")
	}
	if !errors.Is(err, ErrInvalidSubscription) {
		t.Fatalf("validation error %q is not an ErrInvalidSubscription", err)
	}
	if got := s.List(); len(got) != 0 {
		t.Fatalf("a refused Add left %d subscriptions", len(got))
	}
	if _, err := os.Stat(s.path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused Add wrote %s: %v", subsTestFileName, err)
	}
}

func TestStoreFileMode(t *testing.T) {
	s := newStore(t)
	if _, err := s.Add(subAt(t, "one"), nil); err != nil {
		t.Fatalf("Add: %v", err)
	}

	info, err := os.Stat(s.path)
	if err != nil {
		t.Fatalf("stat %s: %v", subsTestFileName, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("%s mode is %04o, want 0600", subsTestFileName, got)
	}
	if info.Size() == 0 {
		t.Fatalf("%s is empty", subsTestFileName)
	}

	// A temp file left behind by a write would show up here; the rename must
	// leave only the final name.
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatalf("read status dir: %v", err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("status dir holds a leftover temp file %q", entry.Name())
		}
	}
}

// TestStoreConcurrentAddDelete races subscribe, re-subscribe and prune the way
// the server does: the file must end decodable and agree with List, with no
// duplicate endpoint and no lost entry.
func TestStoreConcurrentAddDelete(t *testing.T) {
	s := newStore(t)
	const (
		goroutines = 50
		devices    = 25 // below the cap, so a valid Add never fails
	)

	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Go(func() {
			sub := subAt(t, fmt.Sprintf("device-%02d", i%devices))
			// Re-subscribe with alternating triggers and keys: every Add
			// rewrites the whole file under the one mutex.
			if i%2 == 0 {
				sub.Keys = altKeys()
			}
			if _, err := s.Add(sub, &Events{Reply: true, NeedsYou: i%2 == 0}); err != nil {
				t.Errorf("Add device %d: %v", i, err)
				return
			}
			if i%2 == 1 {
				if err := s.Delete(sub.Endpoint); err != nil {
					t.Errorf("Delete device %d: %v", i, err)
				}
			}
		})
	}

	// Readers run alongside: List and PublicKey must be safe during a rewrite.
	for range 4 {
		wg.Go(func() {
			for range 10 {
				_ = s.List()
				_ = s.PublicKey()
			}
		})
	}
	wg.Wait()

	listed := s.List()
	seen := make(map[string]bool, len(listed))
	for _, entry := range listed {
		if seen[entry.Endpoint] {
			t.Fatalf("List returned duplicate endpoint %q", entry.Endpoint)
		}
		seen[entry.Endpoint] = true
		if entry.CreatedAt <= 0 {
			t.Fatalf("entry %q has no created_at", entry.Endpoint)
		}
	}

	// The file must decode and hold exactly what List says, whichever order the
	// goroutines happened to finish in.
	onDisk := decodeSubsFile(t, s)
	if len(onDisk) != len(listed) {
		t.Fatalf("file holds %d entries, List says %d", len(onDisk), len(listed))
	}
	onDiskSet := make(map[string]StoredSubscription, len(onDisk))
	for _, entry := range onDisk {
		onDiskSet[entry.Endpoint] = entry
	}
	for _, entry := range listed {
		stored, ok := onDiskSet[entry.Endpoint]
		if !ok {
			t.Fatalf("List holds %q but the file does not", entry.Endpoint)
		}
		if stored != entry {
			t.Fatalf("file entry %+v disagrees with List %+v", stored, entry)
		}
	}

	reopened, err := Open(s.dir)
	if err != nil {
		t.Fatalf("reopen after the race: %v", err)
	}
	if again := reopened.List(); len(again) != len(listed) {
		t.Fatalf("reopened store lists %d entries, List says %d", len(again), len(listed))
	}
}

// TestStoreAddReturnsThePairItStoredUnderConcurrentWrites pins that the pair Add
// returns is read under the lock that wrote it. Writers racing on one endpoint
// each store a distinct pair; a shape that wrote under the lock but read the pair
// back in a second critical section would hand a writer the other's pair.
func TestStoreAddReturnsThePairItStoredUnderConcurrentWrites(t *testing.T) {
	s := newStore(t)
	sub := subAt(t, "one")
	if _, err := s.Add(sub, &Events{Reply: true, NeedsYou: true}); err != nil {
		t.Fatalf("seed Add: %v", err)
	}

	const writers, rounds = 8, 200
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan string, writers)
	for w := range writers {
		// Pairs that differ from every other writer's neighbour, so a swapped
		// read-back is visible.
		want := Events{Reply: w%2 == 0, NeedsYou: w%4 < 2}
		wg.Go(func() {
			<-start
			for range rounds {
				got, err := s.Add(sub, &want)
				if err != nil {
					errs <- fmt.Sprintf("writer %d: Add: %v", w, err)
					return
				}
				if got != want {
					errs <- fmt.Sprintf("writer %d: Add returned %+v, stored %+v", w, got, want)
					return
				}
			}
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
