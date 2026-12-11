package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/noamsto/houston/chat"
	"github.com/noamsto/houston/hub"
)

// A super crew is one conversation spread over several engine sessions: every
// handoff opens a fresh transcript, and the owner expects to scroll back
// through all of them as one thread. chatThread is the composite chatSource
// that composes them, keeping the single monotone seq axis, one epoch and one
// id space that the chat routes, the SSE stream and the UI already speak —
// while the live segment stays served by the hub ring (its tick, its
// subscribers and its file re-read are untouched).
//
// The numbering: the chain is a list of segments, the older transcripts oldest
// first and the live session last. prefix[i] is the global seq of segment i's
// boundary marker — 0 for the first segment, which has none — so segment i's
// own updates take prefix[i]+1 … prefix[i]+count[i] and the thread ends at
// prefix[n-1]+count[n-1]. A marker sits before every segment after the first;
// appending a live update, or a whole handoff segment, never moves an existing
// seq.
//
// Every emitted update's Seq is on that global axis and its ID is namespaced
// by a key derived from the segment's path, because a reader mints ids from the
// transcript's byte offset and those repeat across files.
const (
	// threadEpochSalt separates the thread epoch from the hub's own, so the two
	// 12-hex namespaces can never be mistaken for each other.
	threadEpochSalt = "thread-v1"
	// segmentKeyLen is how many hex characters of the segment path's hash name
	// a segment; it is short enough to read and long enough that two
	// transcripts in one directory never collide.
	segmentKeyLen = 8
	// threadEpochLen matches hub.chatEpoch's look, so a client sees the same
	// kind of epoch name either way.
	threadEpochLen = 12
	// threadPageLimit is the hub's own page ceiling: it answers the live
	// segment's count from a page of this size.
	threadPageLimit = 100
	// threadHiddenHandoff is the _meta value that marks a segment's opening
	// handoff turn; the UI skips it (display-only — the seq stays exact).
	threadHiddenHandoff = "handoff"
	// threadMarkerOrigin tags a boundary marker's _meta, which is how the UI
	// labels it "new session".
	threadMarkerOrigin = "session-start"
)

// chatThread composes a super crew's chain into one chatSource. It is built
// once per request (buildThread is cheap: the chain's cheap classification
// hangs off chat_chain.go's version caches) and is immutable afterwards.
type chatThread struct {
	hub     chatSource // the live segment's source, and the delegating target
	liveSID string
	crewID  string
	agent   string
	reader  chat.Reader

	olders    []segment // older transcripts, oldest first (never the live file)
	live      chainInfo // the live file's classification
	liveCount uint64    // the live segment's count: the hub ring's total
	keys      []string  // one segment key per segment, oldest first
	prefix    []uint64  // one global marker seq per segment (0 for the first)
	total     uint64    // the newest global seq
	epoch     string    // the thread epoch this numbering belongs to
	liveEpoch string    // the hub's epoch at build time, part of the thread epoch
}

var _ chatSource = (*chatThread)(nil)

// threadShape is what a build saw in the chain, whether or not it could compose
// one: the older segments the scan matched, whether the live transcript already had
// a first user turn to classify, and whether a scan ran at all. A thread needs the
// first two, so the shape is the whole reason a build declined — and the chat route
// reports it, because a decline with no older segment is drift (no chain at all)
// while a decline with no live prompt is only the window between a handoff writing
// its bookkeeping lines and the handoff prompt landing.
//
// scanned is what keeps those two apart from an engine houston cannot read: with no
// chat reader, or a transcript directory that does not exist, nothing was scanned,
// so older and prompt carry no information and the counts a caller derives from
// them must be 0 rather than "the live session alone".
type threadShape struct {
	older   int  // older transcripts that are segments of this chain
	prompt  bool // the live transcript's first user turn is in the file
	scanned bool // scanChainEpoch listed the directory: older and prompt describe a real scan
}

// buildThread composes the chain of the live session liveSID into a thread, or
// answers nil when there is nothing to compose: a chain with no older segment
// is served by the hub alone, exactly as today.
//
// It answers nil while the live transcript has no classifiable first user turn
// yet — a brand-new session whose head holds only bookkeeping lines. The thread
// places its last boundary marker at that turn's time, so building one before
// the prompt landed would ship a fabricated ts and leave the handoff turn
// visible; the next request builds the thread once the prompt is in the file.
// The shape it returns says which of those it saw, so a caller can tell that
// transient window from a chain that is really gone.
//
// An engine with no chat reader (chat.For answers nil) is no shape at all: nothing
// was scanned, and the build says so rather than answering an empty chain that
// reads exactly like one real segment.
//
// A real failure (no transcript path, no hub epoch, an unreadable hub page, a
// transcript directory that cannot be listed, a live transcript the reader cannot
// read) is returned; the caller degrades to today's behavior.
func buildThread(hubSource chatSource, liveSID, crewID, agent string) (*chatThread, threadShape, error) {
	path, err := hubSource.ChatPath(liveSID)
	if err != nil {
		return nil, threadShape{}, err
	}
	liveEpoch, err := hubSource.ChatEpoch(liveSID)
	if err != nil {
		return nil, threadShape{}, err
	}
	reader := chat.For(agent)
	if reader == nil {
		return nil, threadShape{}, nil
	}
	older, live, scanned, err := scanChainEpoch(filepath.Dir(path), agent, crewID, path, liveEpoch)
	if err != nil {
		return nil, threadShape{}, err // a directory that cannot be listed, or a live transcript that cannot be read, is no shape at all
	}
	shape := threadShape{older: len(older), prompt: live.firstID != "", scanned: scanned}
	if len(older) == 0 || live.firstID == "" {
		return nil, shape, nil
	}
	liveCount, err := liveChatTotal(hubSource, liveSID)
	if err != nil {
		return nil, shape, err
	}

	t := &chatThread{
		hub:       hubSource,
		liveSID:   liveSID,
		crewID:    crewID,
		agent:     agent,
		reader:    reader,
		olders:    older,
		live:      live,
		liveCount: liveCount,
		liveEpoch: liveEpoch,
	}

	counts := make([]uint64, 0, len(older)+1)
	for _, seg := range older {
		counts = append(counts, seg.count)
		t.keys = append(t.keys, segmentKey(seg.path))
	}
	counts = append(counts, liveCount)
	t.keys = append(t.keys, segmentKey(live.path))

	// prefix[i] = prefix[i-1] + count[i-1] + 1: one marker between segments.
	t.prefix = make([]uint64, len(counts))
	var total uint64
	for i, count := range counts {
		if i > 0 {
			total++ // the boundary marker before this segment
		}
		t.prefix[i] = total
		total += count
	}
	t.total = total
	t.epoch = chainEpoch(older, liveEpoch)
	return t, shape, nil
}

// liveChatTotal is the live segment's count: the seq of the hub's newest
// update. A page is exact for any ring state — it always ends at the newest
// update, trimmed or not — where ChatSince(epoch, 0) answers not-ok on a
// trimmed ring and would leave the count to be guessed from a page length.
func liveChatTotal(src chatSource, liveSID string) (uint64, error) {
	page, err := src.ChatPage(liveSID, 0, threadPageLimit)
	if err != nil {
		return 0, err
	}
	if len(page.Updates) == 0 {
		return 0, nil
	}
	return page.Updates[len(page.Updates)-1].Seq, nil
}

// ChatPage returns up to limit updates with global seq < before, oldest first,
// walking the segments in chain order and intersecting each one's global range
// with the page's.
//
// before 0 (or past the thread) means the newest page. A page is stamped with
// the epoch it was built under: the chain identity is re-read afterwards, and
// when it moved under the read — an older file rewritten, the live stream
// restarted — the newest page under the new epoch is answered instead, once.
func (t *chatThread) ChatPage(sid string, before uint64, limit int) (hub.ChatPage, error) {
	limit = clampChatLimit(limit)
	page, err := t.page(before, limit)
	if err != nil {
		return hub.ChatPage{}, err
	}
	if !t.chainMoved() {
		return page, nil
	}
	// Rebuild once, never in a loop: the fresh thread's numbering is the one
	// the fresh epoch names. A rebuild that cannot be made (the chain lost its
	// older segments under the read) leaves the assembled page as the answer.
	if fresh, _, err := buildThread(t.hub, t.liveSID, t.crewID, t.agent); err == nil && fresh != nil {
		return fresh.page(0, limit)
	}
	return page, nil
}

// page assembles the page itself, under the numbering this thread was built
// with.
func (t *chatThread) page(before uint64, limit int) (hub.ChatPage, error) {
	if before == 0 || before > t.total+1 {
		before = t.total + 1
	}
	from := uint64(1)
	if before > uint64(limit) { //nolint:gosec // limit is clamped to [1, 100]
		from = before - uint64(limit) //nolint:gosec // limit is clamped to [1, 100]
	}

	// Segments are walked oldest first, each one's block built ascending and its
	// marker ahead of it, so the page lands in ascending global seq order.
	ups := make([]chat.Update, 0, limit)
	for i := 0; i < len(t.prefix); i++ {
		prefix := t.prefix[i]
		if i >= 1 && prefix >= from && prefix < before {
			ups = append(ups, t.marker(i))
		}
		lo, hi := prefix+1, prefix+t.segmentCount(i)
		if hi < from || lo >= before {
			continue
		}
		seg, err := t.segmentSlice(i, max(from, lo), min(before-1, hi))
		if err != nil {
			return hub.ChatPage{}, err
		}
		ups = append(ups, seg...)
	}
	// More is computed on the global axis, never inherited from the hub page,
	// which reports it for the live segment alone.
	return hub.ChatPage{Epoch: t.epoch, Updates: ups, More: len(ups) > 0 && ups[0].Seq > 1}, nil
}

// segmentSlice returns segment i's updates whose global seq is in [from, to],
// decorated onto the global axis.
func (t *chatThread) segmentSlice(i int, from, to uint64) ([]chat.Update, error) {
	prefix := t.prefix[i]
	key := t.keys[i]
	hidden := t.segmentHiddenID(i)
	want := int(to - from + 1) //nolint:gosec // the page is clamped to [1, 100]

	if i == len(t.olders) {
		// The live segment: the hub owns it, so ask it in its own (local)
		// numbers. A local before of 0 means "the newest page" there, so it is
		// never passed down: this range starts at local 1 at the earliest and
		// ends at local liveCount.
		page, err := t.hub.ChatPage(t.liveSID, to-prefix+1, want)
		if err != nil {
			return nil, err
		}
		out := make([]chat.Update, 0, len(page.Updates))
		for _, u := range page.Updates {
			if u.Seq < from-prefix || u.Seq > to-prefix {
				continue // the ring served what it still held
			}
			out = append(out, decorate(u, key, prefix, hidden))
		}
		return out, nil
	}

	// An older segment is an immutable file: read it for the page that needs
	// it (≤ 100 updates, the hub's own precedent) and slice.
	all, _, _, err := t.reader.Read(t.olders[i].path, chat.Cursor{})
	if err != nil {
		return nil, err
	}
	if all == nil {
		all = []chat.Update{}
	}
	out := make([]chat.Update, 0, want)
	for local := from - prefix; local <= to-prefix; local++ {
		if local > uint64(len(all)) {
			break // the file lost updates under us; the epoch check catches it
		}
		u := all[local-1]
		u.Seq = local
		out = append(out, decorate(u, key, prefix, hidden))
	}
	return out, nil
}

// ChatSince serves the stream. The cursor's epoch is compared with the thread's
// — never with the hub's, which a stale pre-handoff cursor would sail past.
//
// after 0 is a cursorless pull: it gets the live segment's whole held region,
// its marker plus every update the hub can serve from now on. Older segments
// are a page's job (replaying them into one batch is not a catch-up). Any
// non-zero after below the live marker is not-ok: the client reloads, the same
// contract the ring already has.
//
// A cursor past the thread is NOT checked here: t.total is frozen at build time
// and the live segment appends past it on every hub tick, so a cursor that
// outran the build is exactly the normal live case. The hub refuses a cursor
// past its own total, which is the only cursor that is really unservable.
func (t *chatThread) ChatSince(sid, epoch string, after uint64) ([]chat.Update, bool, error) {
	if epoch != t.epoch {
		return nil, false, nil
	}
	last := len(t.prefix) - 1
	marker := t.prefix[last]

	if after == 0 {
		// No capacity hint: t.liveCount is a lifetime total (thousands on a long
		// session) while this batch holds at most what the ring still holds.
		var out []chat.Update
		if last >= 1 {
			out = append(out, t.marker(last))
		}
		held, err := t.liveHeld()
		if err != nil {
			return nil, false, err
		}
		ups, ok, err := t.hub.ChatSince(t.liveSID, t.liveEpoch, held)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, nil // the ring moved under the probe
		}
		return append(out, t.decorateLive(ups)...), true, nil
	}

	if after < marker {
		return nil, false, nil
	}
	ups, ok, err := t.hub.ChatSince(t.liveSID, t.liveEpoch, after-marker)
	if err != nil || !ok {
		return nil, false, err
	}
	return t.decorateLive(ups), true, nil
}

// liveHeld is the smallest local cursor the hub can serve from: one before the
// oldest update its ring still holds, and 0 for an untrimmed ring.
//
// The hub's servability is monotone in after (ok iff the epoch matches and
// first-1 <= after <= total), so a binary search over [0, liveCount] finds it.
// A page walk cannot: a page older than the ring is re-read from the transcript
// and keeps reporting seq 1 long after the ring dropped it.
func (t *chatThread) liveHeld() (uint64, error) {
	lo, hi := uint64(0), t.liveCount
	for lo < hi {
		mid := lo + (hi-lo)/2
		_, ok, err := t.hub.ChatSince(t.liveSID, t.liveEpoch, mid)
		if err != nil {
			return 0, err
		}
		if ok {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo, nil
}

// decorateLive rewrites the hub's live updates onto the global axis.
func (t *chatThread) decorateLive(ups []chat.Update) []chat.Update {
	last := len(t.olders)
	key, prefix, hidden := t.keys[last], t.prefix[last], t.segmentHiddenID(last)
	out := make([]chat.Update, 0, len(ups))
	for _, u := range ups {
		out = append(out, decorate(u, key, prefix, hidden))
	}
	return out
}

// ChatEpoch is the thread's epoch, so a client that held any seq of this
// numbering can tell when it stopped being valid.
func (t *chatThread) ChatEpoch(sid string) (string, error) { return t.epoch, nil }

// ChatSubscribe delegates to the live segment: older segments never change, so
// only live appends (and restarts) can bring new updates.
func (t *chatThread) ChatSubscribe(sid string) (<-chan struct{}, func(), error) {
	return t.hub.ChatSubscribe(t.liveSID)
}

// ChatPath delegates to the hub: the thread's own transcript is the live one.
func (t *chatThread) ChatPath(sid string) (string, error) {
	return t.hub.ChatPath(t.liveSID)
}

// ChatTool finds a tool call's detail in the live segment first, then in each
// older segment newest-first, so a tool card in a past session still opens.
func (t *chatThread) ChatTool(sid, callID string) (*chat.Update, error) {
	u, err := t.hub.ChatTool(t.liveSID, callID)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, chat.ErrToolNotFound) {
		return nil, err
	}
	for i := len(t.olders) - 1; i >= 0; i-- {
		u, err := t.reader.Tool(t.olders[i].path, callID)
		if err == nil {
			return u, nil
		}
		if !errors.Is(err, chat.ErrToolNotFound) {
			return nil, err
		}
	}
	return nil, chat.ErrToolNotFound
}

// marker synthesizes segment i's boundary marker: an empty user message chunk
// at the segment's marker seq, carrying the handoff origin and the segment's
// own start time. It is not decorated — its seq is already global and its id
// names the segment by key, never by index.
func (t *chatThread) marker(i int) chat.Update {
	return chat.Update{
		ID:            threadMarkerOrigin + ":" + t.keys[i],
		Seq:           t.prefix[i],
		TS:            t.segmentStartTS(i),
		SessionUpdate: chat.SessionUpdateUserMessageChunk,
		Meta:          map[string]any{"origin": threadMarkerOrigin},
	}
}

// segmentCount is one segment's update count: an older file's decoded count, or
// the hub ring's total for the live one.
func (t *chatThread) segmentCount(i int) uint64 {
	if i == len(t.olders) {
		return t.liveCount
	}
	return t.olders[i].count
}

// segmentStartTS is one segment's first user turn time, which places its marker.
func (t *chatThread) segmentStartTS(i int) int64 {
	if i == len(t.olders) {
		return t.live.startTS
	}
	return t.olders[i].startTS
}

// segmentHiddenID is the reader id of the segment's opening turn when that turn
// is this crew's handoff prompt, and "" otherwise: the turn stays in the stream
// (its seq must) but is flagged hidden.
func (t *chatThread) segmentHiddenID(i int) string {
	if i == len(t.olders) {
		if t.live.crew != t.crewID {
			return ""
		}
		return t.live.firstID
	}
	return t.olders[i].firstID // an older segment matched the crew to be here
}

// chainMoved reports whether the chain identity moved since the thread was
// built: an older segment's version changed, or the live stream restarted. A
// failing hub probe counts as unmoved — the assembled page is the best answer
// there is.
func (t *chatThread) chainMoved() bool {
	liveEpoch, err := t.hub.ChatEpoch(t.liveSID)
	if err != nil {
		return false
	}
	return chainEpoch(t.olders, liveEpoch) != t.epoch
}

// chainEpoch names the thread: the salt, each older segment's canonical path,
// size and mtime, then the live session's hub epoch.
//
// A live append never changes it — the live file is not part of the identity,
// only its hub epoch is — so a client's cursor survives the whole session. A
// handoff adds a segment and bumps it, and a rewritten or truncated live
// transcript bumps it through the hub epoch.
func chainEpoch(older []segment, liveEpoch string) string {
	h := sha256.New()
	h.Write([]byte(threadEpochSalt))
	for _, seg := range older {
		size, mtime := chainFileVersion(seg.path)
		fmt.Fprintf(h, "\x00%s\x00%d\x00%d", canonicalChainPath(seg.path), size, mtime)
	}
	h.Write([]byte("\x00" + liveEpoch))
	return hex.EncodeToString(h.Sum(nil))[:threadEpochLen]
}

// chainFileVersion is one file's version, as the epoch's identity and the
// chain's count cache both need it. A file that vanished is version 0/0, which
// no live file has.
func chainFileVersion(path string) (size, mtime int64) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0
	}
	return info.Size(), info.ModTime().UnixNano()
}

// segmentKey names one segment: the first 8 hex of its canonical path's hash.
// Stable across rebuilds (so a client's ids survive a page reload) and never
// derived from the segment's index or its session id.
func segmentKey(path string) string {
	sum := sha256.Sum256([]byte(canonicalChainPath(path)))
	return hex.EncodeToString(sum[:])[:segmentKeyLen]
}

// decorate rewrites one segment's update onto the thread's global axis: its Seq
// becomes offset plus its local seq, its ID is namespaced by the segment key,
// and the segment's opening turn — the update whose ID is that turn's — is
// flagged hidden when the segment matched the crew.
//
// Meta is copied before the key is added, never written in place: the hub's
// ring handed out the map itself, and every reader of the same session shares
// it.
func decorate(u chat.Update, key string, offset uint64, hiddenID string) chat.Update {
	hidden := hiddenID != "" && u.ID == hiddenID
	u.ID = key + ":" + u.ID
	u.Seq += offset
	if hidden {
		if u.Meta == nil {
			u.Meta = map[string]any{}
		} else {
			u.Meta = maps.Clone(u.Meta)
		}
		u.Meta["hidden"] = threadHiddenHandoff
	}
	return u
}

// clampChatLimit is the hub's own page clamp, so a thread page and a hub page
// answer the same request with the same number of updates.
func clampChatLimit(limit int) int {
	switch {
	case limit == 0:
		return 50
	case limit < 1:
		return 1
	case limit > threadPageLimit:
		return threadPageLimit
	}
	return limit
}
