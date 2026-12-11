package hub

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"strconv"

	"github.com/noamsto/houston/chat"
)

// ErrNoChat is returned by the Chat* methods for a session the hub doesn't
// know, or whose agent has no chat.Reader.
var ErrNoChat = errors.New("hub: no chat for session")

// chatRingSize bounds the updates a session keeps in memory; older pages are
// served by re-reading the transcript.
const chatRingSize = 500

// chatState is one session's chat stream. Seq is an update's ordinal in the
// transcript's update stream (1-based), so a re-read from byte 0 lands on the
// same seqs the ring assigned; gen bumps whenever ordinals restart.
type chatState struct {
	reader chat.Reader
	path   string
	head   string // firstLineHash of path, captured whenever the stream starts at byte 0
	cursor chat.Cursor
	gen    uint64
	total  uint64        // Seq of the newest update
	ring   []chat.Update // newest ≤ chatRingSize updates, seq-ascending
	subs   map[chan struct{}]struct{}
	// primed is set once a read from the stream's start has been applied.
	// The tick refreshes only primed rings; a restart keeps it, so the tick
	// re-reads a moved or truncated transcript a client is already following.
	primed bool
}

// ChatPage is a run of consecutive updates, oldest first.
type ChatPage struct {
	Epoch   string        `json:"epoch"`
	Updates []chat.Update `json:"updates"`
	More    bool          `json:"more"`
}

// chatEpoch names a stream. gen restarts at 0 with houston, so the epoch
// also names the file (path and first line): after a restart, an epoch a
// client already holds can only come back for the same transcript.
func chatEpoch(sessionID, path, head string, gen uint64) string {
	sum := sha256.Sum256([]byte(sessionID + "\x00" + path + "\x00" + head + "\x00" + strconv.FormatUint(gen, 10)))
	return hex.EncodeToString(sum[:])[:12]
}

func (c *chatState) epoch(sessionID string) string {
	return chatEpoch(sessionID, c.path, c.head, c.gen)
}

// firstLineHash hashes the file's first complete line, or returns "" while
// it has none. It streams, so a huge first line costs no memory.
func firstLineHash(path string) string {
	f, err := os.Open(path) //nolint:gosec // transcript path is agent-supplied via hook state (not a request); reading it is the feature
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	r := bufio.NewReader(f)
	for {
		chunk, err := r.ReadSlice('\n')
		h.Write(chunk)
		if err == nil {
			return hex.EncodeToString(h.Sum(nil))
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return ""
		}
	}
}

// chatLocked returns the session's chat state, creating it on first use, or
// nil when its agent has no reader. Called under h.mu.
func (s *Session) chatLocked() *chatState {
	if s.chat != nil {
		return s.chat
	}
	r := chat.For(s.view.Agent)
	if r == nil {
		return nil
	}
	s.chat = &chatState{reader: r, path: s.transcriptPath, subs: map[chan struct{}]struct{}{}}
	return s.chat
}

// setPath restarts the stream when the session's transcript moves (e.g. a
// hook rewrite naming a new file). Called under h.mu.
func (c *chatState) setPath(path string) {
	if c.path == path {
		return
	}
	c.restart(path)
	c.notify()
}

func (c *chatState) restart(path string) {
	c.path = path
	c.head = ""
	c.cursor = chat.Cursor{}
	c.gen++
	c.total = 0
	c.ring = []chat.Update{}
}

// notify never blocks: each channel has room for one pending signal, and
// subscribers pull by seq, so coalesced signals lose nothing.
func (c *chatState) notify() {
	for ch := range c.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (c *chatState) closeSubs() {
	for ch := range c.subs {
		delete(c.subs, ch)
		close(ch)
	}
}

// first is the oldest seq the ring holds, or total+1 when it is empty.
func (c *chatState) first() uint64 {
	if len(c.ring) == 0 {
		return c.total + 1
	}
	return c.ring[0].Seq
}

// slice copies the ring's updates with seq in [from, to); first() <= from.
func (c *chatState) slice(from, to uint64) []chat.Update {
	f := c.first()
	return append(make([]chat.Update, 0, to-from), c.ring[from-f:to-f]...)
}

func (c *chatState) page(sessionID string, from, to uint64) ChatPage {
	return ChatPage{Epoch: c.epoch(sessionID), Updates: c.slice(from, to), More: from > 1 && from < to}
}

// pageFrom is the oldest seq of a limit-sized page ending before before.
func pageFrom(before uint64, limit int) uint64 {
	if before > uint64(limit) { //nolint:gosec // ChatPage clamps limit to [1, 100]
		return before - uint64(limit) //nolint:gosec // ChatPage clamps limit to [1, 100]
	}
	return 1
}

// chatFor resolves a session's chat state. Called under h.mu.
func (h *Hub) chatFor(sessionID string) (*Session, *chatState, error) {
	sess, ok := h.sessions[sessionID]
	if !ok {
		return nil, nil, ErrNoChat
	}
	c := sess.chatLocked()
	if c == nil {
		return nil, nil, ErrNoChat
	}
	return sess, c, nil
}

// primeChat creates the session's chat state and, until it is primed, reads
// the transcript into it. Every public chat entry that serves the ring must
// call it first, because the tick skips unprimed rings: the ring is built
// only for sessions someone opens, not for every session houston knows.
func (h *Hub) primeChat(sessionID string) error {
	h.mu.Lock()
	_, c, err := h.chatFor(sessionID)
	if err != nil {
		h.mu.Unlock()
		return err
	}
	primed := c.primed
	h.mu.Unlock()
	if primed {
		return nil
	}
	h.refreshChat(sessionID, true)
	return nil
}

// refreshChat reads the transcript's new complete lines into the ring. It
// never creates chat state, and only a cold read (primeChat) touches an
// unprimed ring. The read runs outside h.mu; its result is dropped if the
// stream restarted or advanced meanwhile, which also settles concurrent
// primes: one applies, the rest are dropped. A stream starting at byte 0 also
// (re)captures the file's first line for the epoch; while the file has none,
// the first one to arrive changes the epoch, so a brand-new session's stream
// resets once.
func (h *Hub) refreshChat(sessionID string, cold bool) {
	h.mu.Lock()
	sess, ok := h.sessions[sessionID]
	if !ok || sess.transcriptPath == "" || sess.chat == nil || (!sess.chat.primed && !cold) {
		h.mu.Unlock()
		return
	}
	c := sess.chat
	reader, path, cursor, gen, head := c.reader, c.path, c.cursor, c.gen, c.head
	h.mu.Unlock()

	updates, next, reset, err := reader.Read(path, cursor)
	if errors.Is(err, fs.ErrNotExist) {
		// Not written yet: an empty read, so the tick keeps polling for it.
		updates, next, reset, err = nil, cursor, false, nil
	}
	if err != nil {
		h.log.Debug("read chat transcript", "path", path, "err", err)
		return
	}
	newHead := head
	if reset || head == "" {
		newHead = firstLineHash(path)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions[sessionID] != sess || c.gen != gen || c.path != path || c.head != head || c.cursor.Offset != cursor.Offset {
		return
	}
	c.primed = true
	if reset {
		c.restart(path)
	}
	c.head = newHead
	c.cursor = next
	if len(updates) == 0 && !reset && newHead == head {
		return
	}
	for _, u := range updates {
		c.total++
		u.Seq = c.total
		c.ring = append(c.ring, u)
	}
	if n := len(c.ring) - chatRingSize; n > 0 {
		c.ring = c.ring[n:]
	}
	c.notify()
}

// ChatPage returns up to limit updates with seq < before, oldest first
// (before 0 = the newest page). limit is clamped to [1, 100]; 0 means 50.
// Pages older than the ring are served by re-reading the transcript.
func (h *Hub) ChatPage(sessionID string, before uint64, limit int) (ChatPage, error) {
	switch {
	case limit == 0:
		limit = 50
	case limit < 1:
		limit = 1
	case limit > 100:
		limit = 100
	}

	if err := h.primeChat(sessionID); err != nil {
		return ChatPage{}, err
	}
	h.mu.Lock()
	sess, c, err := h.chatFor(sessionID)
	if err != nil {
		h.mu.Unlock()
		return ChatPage{}, err
	}
	if before == 0 || before > c.total+1 {
		before = c.total + 1
	}
	from := pageFrom(before, limit)
	if from >= c.first() {
		p := c.page(sessionID, from, before)
		h.mu.Unlock()
		return p, nil
	}
	reader, path, gen, head, total := c.reader, c.path, c.gen, c.head, c.total
	h.mu.Unlock()

	all, _, _, err := reader.Read(path, chat.Cursor{})
	if err != nil {
		return ChatPage{}, err
	}
	if all == nil {
		all = []chat.Update{}
	}
	// The reader is chunking-independent, so the first total updates of a
	// full re-read are exactly those the ring numbered 1..total.
	if uint64(len(all)) > total {
		all = all[:total]
	}
	ups := make([]chat.Update, 0, before-from)
	for seq := from; seq < before && seq <= uint64(len(all)); seq++ {
		u := all[seq-1]
		u.Seq = seq
		ups = append(ups, u)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions[sessionID] != sess {
		return ChatPage{}, ErrNoChat
	}
	if c.gen != gen || c.path != path || c.head != head {
		// The stream restarted under the re-read; its newest page is
		// always inside the ring (limit ≤ 100 < chatRingSize).
		to := c.total + 1
		return c.page(sessionID, max(c.first(), pageFrom(to, limit)), to), nil
	}
	return ChatPage{Epoch: chatEpoch(sessionID, path, head, gen), Updates: ups, More: len(ups) > 0 && ups[0].Seq > 1}, nil
}

// ChatSince returns the ring's updates with seq > after. ok is false when
// epoch is not the current one or after is not servable from the ring
// (newer than the newest, or older than the oldest-1); the caller then
// restarts from a fresh page.
func (h *Hub) ChatSince(sessionID, epoch string, after uint64) ([]chat.Update, bool, error) {
	if err := h.primeChat(sessionID); err != nil {
		return nil, false, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, c, err := h.chatFor(sessionID)
	if err != nil {
		return nil, false, err
	}
	if epoch != c.epoch(sessionID) || after > c.total || after+1 < c.first() {
		return nil, false, nil
	}
	return c.slice(after+1, c.total+1), true, nil
}

// ChatEpoch returns the session's current stream epoch.
func (h *Hub) ChatEpoch(sessionID string) (string, error) {
	if err := h.primeChat(sessionID); err != nil {
		return "", err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, c, err := h.chatFor(sessionID)
	if err != nil {
		return "", err
	}
	return c.epoch(sessionID), nil
}

// ChatSubscribe returns a channel signalled (coalescing, never blocking the
// hub) whenever the session's stream gains updates or restarts, and closed
// when the session goes away. The returned func unsubscribes; it is
// idempotent and safe after the channel was closed.
func (h *Hub) ChatSubscribe(sessionID string) (<-chan struct{}, func(), error) {
	if err := h.primeChat(sessionID); err != nil {
		return nil, nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, c, err := h.chatFor(sessionID)
	if err != nil {
		return nil, nil, err
	}
	ch := make(chan struct{}, 1)
	c.subs[ch] = struct{}{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := c.subs[ch]; ok {
			delete(c.subs, ch)
			close(ch)
		}
	}, nil
}

// ChatPath returns a session's transcript path: where the chat stream reads
// from, and the directory a chain source scans for the sessions a handoff
// replaced. A session with no transcript is an error, not an empty path.
func (h *Hub) ChatPath(sessionID string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sess, ok := h.sessions[sessionID]
	if !ok {
		return "", ErrNoChat
	}
	if sess.transcriptPath == "" {
		return "", errors.New("hub: session has no transcript")
	}
	return sess.transcriptPath, nil
}

// ChatTool returns the full detail of one tool call; chat.ErrToolNotFound
// when the transcript has no such call.
func (h *Hub) ChatTool(sessionID, toolCallID string) (*chat.Update, error) {
	h.mu.Lock()
	_, c, err := h.chatFor(sessionID)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	reader, path := c.reader, c.path
	h.mu.Unlock()

	if path == "" {
		return nil, chat.ErrToolNotFound
	}
	return reader.Tool(path, toolCallID)
}

// Transcript names the file a session's chat reads and the engine whose reader
// parses it. A caller outside the hub (the media listing) needs both to map a
// tool call's path to a file, and it must not build chat state to find them, so
// this only reads what the session already holds: a session houston has never
// seen, or one whose transcript is unknown yet, has no chat to mirror and no
// media to list.
func (h *Hub) Transcript(sessionID string) (engine, path string, ok bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	sess, ok := h.sessions[sessionID]
	if !ok || sess.transcriptPath == "" {
		return "", "", false
	}
	return sess.view.Agent, sess.transcriptPath, true
}
