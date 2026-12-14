package push

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Events selects which push triggers reach a subscription. Both default to
// true: a browser that subscribes without naming the triggers it wants is
// asking for all of them, and the UI's checkbox only has to send the one it
// turned off.
type Events struct {
	Reply    bool `json:"reply"`
	NeedsYou bool `json:"needsYou"`
}

// defaultEvents is what an absent or partial events object means.
func defaultEvents() Events { return Events{Reply: true, NeedsYou: true} }

// UnmarshalJSON reads an events object that may be partial: every field it
// carries wins, every field it leaves out keeps its default. Without this a
// body that omitted needsYou would decode as false and silently disable a
// trigger the subscriber never asked to turn off.
func (e *Events) UnmarshalJSON(body []byte) error {
	var wire struct {
		Reply    *bool `json:"reply"`
		NeedsYou *bool `json:"needsYou"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return err
	}
	events := defaultEvents()
	if wire.Reply != nil {
		events.Reply = *wire.Reply
	}
	if wire.NeedsYou != nil {
		events.NeedsYou = *wire.NeedsYou
	}
	*e = events
	return nil
}

// StoredSubscription is one subscription as the store keeps it and List
// returns it: the browser's endpoint and key material, the triggers it wants,
// and when it first subscribed. CreatedAt is for the file only — no response
// carries it — so a re-subscribe can be told apart from a fresh device on disk.
type StoredSubscription struct {
	Endpoint  string `json:"endpoint"`
	Keys      Keys   `json:"keys"`
	Events    Events `json:"events"`
	CreatedAt int64  `json:"created_at"`
}

const (
	subsFileName = "push-subscriptions.json"
	// subsFileMode is the only mode the subscription file is ever created with.
	// The endpoints are capability URLs: whoever holds one can push to the
	// device, so the file is owner-only like the key file.
	subsFileMode = 0o600
	// maxSubscriptions is how many devices one houston pushes to. A new
	// endpoint past it is refused rather than evicting a live device's
	// subscription, which would leave that phone silently unsubscribed.
	maxSubscriptions = 32
)

// Store is houston's push state: the VAPID pair and the subscription list,
// both under the status dir.
//
// One mutex owns every read-modify-write — subscribe, unsubscribe, the
// sender's prune on 404/410 — so a whole-file atomic rename can never drop a
// concurrent update. List, PublicKey and the sender's signingKeys take the same
// mutex, so a reader never sees a slice that a writer is rewriting. The
// VAPID pair itself is minted once in Open and never written again; it is read
// under that one mutex too, so there is only one story about the store's state.
type Store struct {
	dir   string
	path  string
	vapid vapidKeys
	mu    sync.Mutex
	subs  []StoredSubscription
}

// Open is the single construction point for push state: it loads (or on first
// start creates) the VAPID pair in <statusDir>/vapid.json and the subscription
// list in <statusDir>/push-subscriptions.json.
//
// An absent subscription file is an empty store, not an error. An unreadable or
// corrupt one is an error, like a corrupt key file: silently starting empty
// would turn notifications off for every installed browser, and the owner is
// better told than left guessing.
func Open(statusDir string) (*Store, error) {
	keys, err := loadVAPID(statusDir)
	if err != nil {
		return nil, err
	}
	s := &Store{
		dir:   statusDir,
		path:  filepath.Join(statusDir, subsFileName),
		vapid: keys,
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// PublicKey is the VAPID public key the UI hands to PushManager.subscribe.
// There is deliberately no accessor for the private half: only this package's
// sender signs with it, and it never leaves the process.
func (s *Store) PublicKey() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vapid.Public
}

// signingKeys returns both halves of the VAPID pair, under the same mutex as
// every other accessor. The sender uses it instead of reading the field so the
// store has one locked way in; the pair is minted once in Open and never
// changes, so this is the one story rather than a race being guarded against.
func (s *Store) signingKeys() (public, private string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vapid.Public, s.vapid.Private
}

// load reads the subscription file into s.subs. It runs before the store is
// published, so it needs no lock.
func (s *Store) load() error {
	body, err := os.ReadFile(s.path) //nolint:gosec // houston's own state file
	switch {
	case err == nil:
		return s.loadJSON(body)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("push: read %s: %w", subsFileName, err)
	}
}

// loadJSON decodes the file. An entry written without an events object keeps
// the defaults rather than decoding to two false bools (see subsEntryWire).
func (s *Store) loadJSON(body []byte) error {
	var doc subsFileWire
	if err := json.Unmarshal(body, &doc); err != nil {
		// json's text names at most the offending byte, never the endpoints.
		return fmt.Errorf("push: %s is not valid JSON: %w", subsFileName, err)
	}
	subs := make([]StoredSubscription, 0, len(doc.Subscriptions))
	for _, entry := range doc.Subscriptions {
		events := defaultEvents()
		if entry.Events != nil {
			events = *entry.Events
		}
		subs = append(subs, StoredSubscription{
			Endpoint:  entry.Endpoint,
			Keys:      entry.Keys,
			Events:    events,
			CreatedAt: entry.CreatedAt,
		})
	}
	s.subs = subs
	return nil
}

// Add stores a subscription, or updates a known endpoint in place.
//
// The endpoint is validated before anything is touched, so a refused
// subscription leaves neither memory nor the file changed. For a known
// endpoint, events nil keeps the flags already stored — the nothing-remembered
// fallback of the app-open heal, which otherwise re-POSTs the flags it
// remembers in localStorage and must not re-arm a trigger the owner turned off
// — while an events object replaces them (a partial one has its defaults filled
// by Events.UnmarshalJSON). A new endpoint with nil events is the plain default:
// both triggers on. A known endpoint also keeps its original CreatedAt, so a
// re-POST neither adds an entry nor ages the device. A new endpoint past
// maxSubscriptions is refused with an ErrInvalidSubscription naming the cap; it
// is never stored and never evicts a device.
//
// It returns the trigger pair the store holds for that endpoint after the
// write: the pair it replaced or kept for a known endpoint, the pair it stored
// for a new one. That pair is the subscribe route's echo, so the response the
// UI renders can never disagree with the store — a second read would be a
// window in which a concurrent sender prune or another subscribe could make the
// answer report a row that no longer exists. Every error returns Events{}.
func (s *Store) Add(sub Subscription, events *Events) (Events, error) {
	if err := Validate(sub); err != nil {
		return Events{}, err
	}
	wanted := defaultEvents()
	if events != nil {
		wanted = *events
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.subs {
		if s.subs[i].Endpoint != sub.Endpoint {
			continue
		}
		prev := s.subs[i]
		s.subs[i].Keys = sub.Keys
		if events != nil {
			s.subs[i].Events = wanted
		}
		if err := s.writeLocked(); err != nil {
			// Keep memory and disk agreeing: a failed write must not leave an
			// update that only List() can see.
			s.subs[i] = prev
			return Events{}, err
		}
		// Read back under the same lock that wrote: this is the pair the store
		// now holds, replaced or kept.
		return s.subs[i].Events, nil
	}

	if len(s.subs) >= maxSubscriptions {
		return Events{}, fmt.Errorf("%w: %d subscriptions are stored, the cap is %d; not adding another", ErrInvalidSubscription, len(s.subs), maxSubscriptions)
	}

	s.subs = append(s.subs, StoredSubscription{
		Endpoint:  sub.Endpoint,
		Keys:      sub.Keys,
		Events:    wanted,
		CreatedAt: time.Now().Unix(),
	})
	if err := s.writeLocked(); err != nil {
		s.subs = s.subs[:len(s.subs)-1]
		return Events{}, err
	}
	return s.subs[len(s.subs)-1].Events, nil
}

// Delete removes a subscription. It is the only removal — the route's
// unsubscribe and the sender's prune on 404/410 both go through it — and it is
// idempotent: an endpoint the store does not hold is a no-op, because a second
// unsubscribe and a prune of an already-pruned device are both normal.
func (s *Store) Delete(endpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.subs {
		if s.subs[i].Endpoint == endpoint {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil
	}

	prev := s.subs
	next := make([]StoredSubscription, 0, len(s.subs)-1)
	next = append(next, s.subs[:idx]...)
	next = append(next, s.subs[idx+1:]...)
	s.subs = next
	if err := s.writeLocked(); err != nil {
		s.subs = prev
		return err
	}
	return nil
}

// List returns a copy of the stored subscriptions, in subscription order. The
// caller may keep or modify it; the store's own slice is not shared.
func (s *Store) List() []StoredSubscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]StoredSubscription, len(s.subs))
	copy(out, s.subs)
	return out
}

// writeLocked stores s.subs atomically: a temp file in the status dir, chmod-ed
// 0600 before the first byte is written, renamed into place. A reader — or a
// reopen after a crash — sees either the previous complete file or the new
// complete file, never a half-written list. The caller holds s.mu.
func (s *Store) writeLocked() error {
	body, err := marshalSubs(s.subs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, vapidDirMode); err != nil {
		return fmt.Errorf("push: create status dir: %w", err)
	}
	f, err := os.CreateTemp(s.dir, subsFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("push: create %s: %w", subsFileName, err)
	}
	tmp := f.Name()
	// CreateTemp makes the file 0600 before umask, but chmod explicitly so the
	// mode holds whatever the umask does, and before any endpoint lands.
	if err := f.Chmod(subsFileMode); err != nil {
		discardSubsTemp(f, tmp)
		return fmt.Errorf("push: set %s mode: %w", subsFileName, err)
	}
	if _, err := f.Write(body); err != nil {
		discardSubsTemp(f, tmp)
		return fmt.Errorf("push: write %s: %w", subsFileName, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("push: write %s: %w", subsFileName, err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("push: store %s: %w", subsFileName, err)
	}
	return nil
}

// discardSubsTemp drops a failed temp file; its bytes, if any, were written by
// this package only.
func discardSubsTemp(f *os.File, tmp string) {
	_ = f.Close()
	_ = os.Remove(tmp)
}

// marshalSubs encodes the file. An empty store is still {"subscriptions": []},
// so the file is a valid document rather than null.
func marshalSubs(subs []StoredSubscription) ([]byte, error) {
	doc := subsFile{Subscriptions: subs}
	if doc.Subscriptions == nil {
		doc.Subscriptions = []StoredSubscription{}
	}
	body, err := json.Marshal(doc)
	if err != nil {
		// Unreachable for these types, but the failure must stay a failure.
		return nil, fmt.Errorf("push: encode %s: %w", subsFileName, err)
	}
	return append(body, '\n'), nil
}

// subsFile is the on-disk shape: {"subscriptions": [...]}, every entry in the
// wire shape the SPEC names, created_at included.
type subsFile struct {
	Subscriptions []StoredSubscription `json:"subscriptions"`
}

// subsFileWire is the read shape. Events is a pointer so an entry written
// without an events object (a hand-edited file, an older file) gets the
// defaults instead of two zero bools.
type subsFileWire struct {
	Subscriptions []subsEntryWire `json:"subscriptions"`
}

type subsEntryWire struct {
	Endpoint  string  `json:"endpoint"`
	Keys      Keys    `json:"keys"`
	Events    *Events `json:"events"`
	CreatedAt int64   `json:"created_at"`
}
