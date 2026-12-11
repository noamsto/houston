package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/noamsto/houston/chat"
)

// TestChatThread pins the composite chatSource a super run's chat is served
// from: one global seq axis over the chain of engine sessions, a boundary
// marker per handoff, a namespaced id space, the hidden handoff turn, the
// thread epoch, and the page/since/tool answers the chat routes depend on.
//
// Every transcript is hand-written claude JSONL in a fresh t.TempDir(); no real
// transcript is ever read. The live session is the fake hub's chatSID, and the
// fake ring is seeded with the ids the live file's own reader mints.
const (
	threadCrew     = "c-1"
	threadOldCall  = "tool-old-1"
	threadLiveCall = "tool-live-1"
)

// threadFixture is a two-segment chain on disk plus the fake hub that holds the
// live segment's ring.
type threadFixture struct {
	dir      string
	livePath string
	oldPath  string
	src      *fakeChat
	oldIDs   []string // the older file's reader ids, in local order
	liveIDs  []string // the live file's reader ids, in local order
}

func newThreadFixture(t *testing.T) *threadFixture {
	t.Helper()
	dir := t.TempDir()
	livePath := filepath.Join(dir, "s-live.jsonl")
	oldPath := filepath.Join(dir, "s-old.jsonl")

	// The replaced session: the handoff prompt, a reply, and a tool call only
	// this file holds.
	writeTranscript(t, oldPath,
		claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(threadCrew)),
		claudeAssistantLine("2026-12-01T09:00:05Z", "reading the plan"),
		claudeToolLine("2026-12-01T09:00:06Z", threadOldCall, "Read", `{"file_path":"/tmp/plan.md"}`),
	)
	// The live session: the handoff prompt and a reply — two updates. The two
	// appends below make the hub ring's four; their ids are the live reader's
	// own, read from the file rather than hardcoded.
	writeTranscript(t, livePath,
		claudeUserLine("2026-12-02T09:00:00Z", claudeHandoff(threadCrew)),
		claudeAssistantLine("2026-12-02T09:00:05Z", "carrying on"),
	)

	reader := chat.For("claude")
	if reader == nil {
		t.Fatal("chat.For(claude) = nil")
	}
	first, cursor, _, err := reader.Read(livePath, chat.Cursor{})
	if err != nil {
		t.Fatalf("read the live transcript: %v", err)
	}
	appendTranscript(t, livePath,
		claudeAssistantLine("2026-12-02T09:00:10Z", "the plan is sound"),
		claudeAssistantLine("2026-12-02T09:00:15Z", "on it"),
	)
	rest, _, _, err := reader.Read(livePath, cursor)
	if err != nil {
		t.Fatalf("read the live transcript's appends: %v", err)
	}
	oldUps, _, _, err := reader.Read(oldPath, chat.Cursor{})
	if err != nil {
		t.Fatalf("read the older transcript: %v", err)
	}
	live := append(first, rest...)
	if len(live) != 4 {
		t.Fatalf("the live transcript decodes to %d updates, want 4", len(live))
	}
	if len(oldUps) != 3 {
		t.Fatalf("the older transcript decodes to %d updates, want 3", len(oldUps))
	}

	// The hub's ring, as it would hold the live session's own updates.
	ups := make([]chat.Update, 0, len(live))
	for i, u := range live {
		u.Seq = uint64(i + 1) //nolint:gosec // four updates
		ups = append(ups, u)
	}
	// A Meta map on the ring's first update: decorate must copy it, never write
	// into it (the hub hands out the map itself).
	ups[0].Meta = map[string]any{"messageId": "msg-live"}

	src := newFakeChat(0)
	src.path = livePath
	seedChat(src, ups)
	src.tools[threadLiveCall] = &chat.Update{ToolCallID: threadLiveCall, Title: "live call", Kind: chat.KindRead}

	return &threadFixture{
		dir:      dir,
		livePath: livePath,
		oldPath:  oldPath,
		src:      src,
		oldIDs:   updateIDs(oldUps),
		liveIDs:  updateIDs(live),
	}
}

// seedChat replaces src's ring with exactly these updates, contiguous from seq
// 1, as the hub's ring would hold them. It lives here so runs_chat_test.go's own
// fake stays untouched.
func seedChat(src *fakeChat, ups []chat.Update) {
	src.mu.Lock()
	defer src.mu.Unlock()
	src.ups = append([]chat.Update{}, ups...)
	src.total = uint64(len(ups)) //nolint:gosec // test fixture
}

// ringMeta is the Meta map of src's update at local seq, for the mutation
// check above: the ring holds the map itself, not a copy.
func ringMeta(src *fakeChat, seq uint64) map[string]any {
	src.mu.Lock()
	defer src.mu.Unlock()
	for _, u := range src.ups {
		if u.Seq == seq {
			return u.Meta
		}
	}
	return nil
}

// fakeRing is a fake hub holding n updates at path, optionally trimmed at its
// oldest end as the hub's ring trims.
func fakeRing(t *testing.T, path string, n, drop int) *fakeChat {
	t.Helper()
	f := newFakeChat(n)
	f.path = path
	if drop > 0 {
		f.dropOldest(drop)
	}
	return f
}

func claudeToolLine(ts, callID, name, input string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg-tool","role":"assistant","content":[{"type":"tool_use","id":%q,"name":%q,"input":%s}]}}`, ts, callID, name, input)
}

func updateIDs(ups []chat.Update) []string {
	ids := make([]string, len(ups))
	for i, u := range ups {
		ids[i] = u.ID
	}
	return ids
}

// wantSegmentKey is the rule, restated: 8 hex of the canonical path's hash.
func wantSegmentKey(path string) string {
	sum := sha256.Sum256([]byte(canonicalChainPath(path)))
	return hex.EncodeToString(sum[:])[:8]
}

// wantRangeSeqs is seqsOf's spelling of a contiguous run.
func wantRangeSeqs(from, to uint64) string {
	parts := make([]string, 0, to-from+1)
	for seq := from; seq <= to; seq++ {
		parts = append(parts, strconv.FormatUint(seq, 10))
	}
	return strings.Join(parts, ",")
}

func mustBuildThread(t *testing.T, src *fakeChat, crewID string) *chatThread {
	t.Helper()
	th, _, err := buildThread(src, chatSID, crewID, "claude")
	if err != nil {
		t.Fatalf("buildThread: %v", err)
	}
	if th == nil {
		t.Fatal("buildThread returned no thread for a two-segment chain")
	}
	return th
}

func TestChatThread(t *testing.T) {
	t.Run("one global axis markers and hidden turns", func(t *testing.T) {
		fx := newThreadFixture(t)
		th := mustBuildThread(t, fx.src, threadCrew)
		oldKey, liveKey := wantSegmentKey(fx.oldPath), wantSegmentKey(fx.livePath)

		if th.total != 8 {
			t.Fatalf("thread total = %d, want 8 (old 3, marker, live 4)", th.total)
		}
		epoch, err := th.ChatEpoch(chatSID)
		if err != nil {
			t.Fatalf("ChatEpoch: %v", err)
		}
		if epoch != th.epoch || len(epoch) != 12 {
			t.Errorf("ChatEpoch = %q, want the thread's own 12-hex epoch", epoch)
		}

		page, err := th.ChatPage(chatSID, 0, 50)
		if err != nil {
			t.Fatalf("ChatPage: %v", err)
		}
		if got := seqsOf(page.Updates); got != "1,2,3,4,5,6,7,8" {
			t.Fatalf("page seqs = %s, want 1..8", got)
		}
		if page.Epoch != epoch || page.More {
			t.Errorf("page = epoch %q more %v, want %q more false", page.Epoch, page.More, epoch)
		}

		// The older segment's three updates, namespaced by its own key.
		for i, id := range fx.oldIDs {
			if want := oldKey + ":" + id; page.Updates[i].ID != want {
				t.Errorf("update %d id = %q, want %q", i+1, page.Updates[i].ID, want)
			}
		}
		// The marker at global seq 4, before the live segment.
		marker := page.Updates[3]
		if want := "session-start:" + liveKey; marker.ID != want {
			t.Errorf("marker id = %q, want %q", marker.ID, want)
		}
		if marker.Seq != 4 {
			t.Errorf("marker seq = %d, want 4", marker.Seq)
		}
		if marker.SessionUpdate != chat.SessionUpdateUserMessageChunk || len(marker.Content) != 0 {
			t.Errorf("marker = %+v, want an empty user message chunk", marker)
		}
		if got := marker.Meta["origin"]; got != "session-start" {
			t.Errorf("marker _meta.origin = %v, want session-start", got)
		}
		if want := tsMillis(t, "2026-12-02T09:00:00Z"); marker.TS != want {
			t.Errorf("marker ts = %d, want the live segment's start %d", marker.TS, want)
		}
		// The live segment's four updates after it.
		for i, id := range fx.liveIDs {
			if want := liveKey + ":" + id; page.Updates[4+i].ID != want {
				t.Errorf("live update %d id = %q, want %q", i+1, page.Updates[4+i].ID, want)
			}
		}
		// Ids never carry the session id.
		for _, u := range page.Updates {
			if strings.Contains(u.ID, "s-old") || strings.Contains(u.ID, "s-live") {
				t.Errorf("id %q names a session file", u.ID)
			}
		}

		// Both segments' opening handoff turns are hidden, and only those.
		if got := page.Updates[0].Meta["hidden"]; got != "handoff" {
			t.Errorf("older segment's first turn hidden = %v, want handoff", got)
		}
		if got := page.Updates[4].Meta["hidden"]; got != "handoff" {
			t.Errorf("live segment's first turn hidden = %v, want handoff", got)
		}
		for _, i := range []int{1, 2, 5, 6, 7} {
			if _, ok := page.Updates[i].Meta["hidden"]; ok {
				t.Errorf("update %d is hidden: %+v", i+1, page.Updates[i].Meta)
			}
		}
		// The hub's own Meta map was copied, not written into.
		if _, ok := ringMeta(fx.src, 1)["hidden"]; ok {
			t.Error("the hub ring's _meta was mutated by the hidden flag")
		}

		// A page that ends in the older segment's tail and the marker.
		earlier, err := th.ChatPage(chatSID, 5, 2)
		if err != nil {
			t.Fatalf("ChatPage(before=5): %v", err)
		}
		if got := seqsOf(earlier.Updates); got != "3,4" {
			t.Fatalf("ChatPage(before=5, limit=2) seqs = %s, want 3,4", got)
		}
		if want := oldKey + ":" + fx.oldIDs[2]; earlier.Updates[0].ID != want {
			t.Errorf("page item 0 id = %q, want %q", earlier.Updates[0].ID, want)
		}
		if earlier.Updates[1].ID != "session-start:"+liveKey || !earlier.More {
			t.Errorf("page = %+v more %v, want the marker and more", earlier.Updates, earlier.More)
		}

		// A before past the thread, and limit 0, are the newest page.
		newest, err := th.ChatPage(chatSID, 500, 0)
		if err != nil {
			t.Fatalf("ChatPage(before=500): %v", err)
		}
		if got := seqsOf(newest.Updates); got != "1,2,3,4,5,6,7,8" {
			t.Errorf("ChatPage(before=500, limit=0) seqs = %s", got)
		}
		// A cursor at the end of the thread is servable and empty.
		end, ok, err := th.ChatSince(chatSID, epoch, th.total)
		if err != nil || !ok || len(end) != 0 {
			t.Errorf("ChatSince(total) = %v ok=%v err=%v, want ok and empty", seqsOf(end), ok, err)
		}

		// The catch-up: the marker plus the live segment, never the older one.
		held, ok, err := th.ChatSince(chatSID, epoch, 0)
		if err != nil || !ok {
			t.Fatalf("ChatSince(epoch, 0) = ok %v err %v", ok, err)
		}
		if got := seqsOf(held); got != "4,5,6,7,8" {
			t.Fatalf("ChatSince(epoch, 0) seqs = %s, want the marker and the live segment", got)
		}
		if held[0].ID != "session-start:"+liveKey {
			t.Errorf("catch-up starts with %q, want the live marker", held[0].ID)
		}
		if got := held[1].Meta["hidden"]; got != "handoff" {
			t.Errorf("catch-up's first live update hidden = %v, want handoff", got)
		}

		// A cursor at the marker serves the live segment alone; a cursor inside
		// the older segment, or a stale epoch, is not servable.
		if ups, ok, err := th.ChatSince(chatSID, epoch, 4); err != nil || !ok || seqsOf(ups) != "5,6,7,8" {
			t.Errorf("ChatSince(epoch, 4) = %s ok=%v err=%v, want 5..8", seqsOf(ups), ok, err)
		}
		if _, ok, err := th.ChatSince(chatSID, epoch, 3); err != nil || ok {
			t.Errorf("ChatSince(epoch, 3) = ok %v err %v, want not ok", ok, err)
		}
		if _, ok, err := th.ChatSince(chatSID, "other", 4); err != nil || ok {
			t.Errorf("ChatSince(other, 4) = ok %v err %v, want not ok", ok, err)
		}
		if _, ok, err := th.ChatSince(chatSID, "other", 0); err != nil || ok {
			t.Errorf("ChatSince(other, 0) = ok %v err %v, want not ok", ok, err)
		}

		// Tool detail: the live segment first, then the older file.
		live, err := th.ChatTool(chatSID, threadLiveCall)
		if err != nil || live.ToolCallID != threadLiveCall {
			t.Fatalf("ChatTool(live) = %+v err %v", live, err)
		}
		past, err := th.ChatTool(chatSID, threadOldCall)
		if err != nil {
			t.Fatalf("ChatTool(old) from a past segment: %v", err)
		}
		if past.ToolCallID != threadOldCall || !strings.Contains(string(past.RawInput), "/tmp/plan.md") {
			t.Errorf("ChatTool(old) = %+v, want the older file's call", past)
		}
		if _, err := th.ChatTool(chatSID, "nope"); !errors.Is(err, chat.ErrToolNotFound) {
			t.Errorf("ChatTool(unknown) err = %v, want ErrToolNotFound", err)
		}

		// ChatPath and ChatSubscribe delegate to the live session.
		if path, err := th.ChatPath(chatSID); err != nil || path != fx.livePath {
			t.Errorf("ChatPath = %q err %v, want %q", path, err, fx.livePath)
		}
		if _, unsubscribe, err := th.ChatSubscribe(chatSID); err != nil {
			t.Errorf("ChatSubscribe: %v", err)
		} else if fx.src.subCount() != 1 {
			t.Errorf("live subscribers = %d, want 1", fx.src.subCount())
		} else {
			unsubscribe()
			if fx.src.subCount() != 0 {
				t.Errorf("after unsubscribe: %d subscribers, want 0", fx.src.subCount())
			}
		}
	})

	t.Run("a trimmed live ring starts the catch-up at the oldest held update", func(t *testing.T) {
		fx := newThreadFixture(t)
		// 600 updates, the oldest 101 gone: the ring holds 102..600, more than
		// a page, so the answer is the ring's own range and not a page end.
		src := fakeRing(t, fx.livePath, 600, 101)
		th := mustBuildThread(t, src, threadCrew)
		epoch, err := th.ChatEpoch(chatSID)
		if err != nil {
			t.Fatalf("ChatEpoch: %v", err)
		}
		if th.total != 604 {
			t.Fatalf("thread total = %d, want 604 (marker 4 + 600 live updates)", th.total)
		}

		ups, ok, err := th.ChatSince(chatSID, epoch, 0)
		if err != nil || !ok {
			t.Fatalf("ChatSince(epoch, 0) = ok %v err %v, want ok on a trimmed ring", ok, err)
		}
		first := src.first()
		want := "4," + wantRangeSeqs(first+4, src.total+4)
		if got := seqsOf(ups); got != want {
			t.Fatalf("ChatSince(epoch, 0) seqs = %s, want the marker then the held range %s", got, want)
		}
		if ups[0].ID != "session-start:"+wantSegmentKey(fx.livePath) {
			t.Errorf("catch-up starts with %q, want the live marker", ups[0].ID)
		}
		// The first servable global seq is the ring's oldest held update (global
		// first+4); one below it is a gap, so the client reloads.
		if _, ok, err := th.ChatSince(chatSID, epoch, first+2); err != nil || ok {
			t.Errorf("ChatSince(epoch, below the ring) = ok %v err %v, want not ok", ok, err)
		}
		if raised, ok, err := th.ChatSince(chatSID, epoch, first+3); err != nil || !ok || seqsOf(raised) != wantRangeSeqs(first+4, src.total+4) {
			t.Errorf("ChatSince(epoch, at the ring's oldest) = %s ok=%v err=%v, want the held range", seqsOf(raised), ok, err)
		}
		if raised, ok, err := th.ChatSince(chatSID, epoch, first+4); err != nil || !ok || seqsOf(raised) != wantRangeSeqs(first+5, src.total+4) {
			t.Errorf("ChatSince(epoch, one past the oldest) = %s ok=%v err=%v, want the rest", seqsOf(raised), ok, err)
		}
	})

	t.Run("a live session with no updates pages the marker and the old tail", func(t *testing.T) {
		fx := newThreadFixture(t)
		th := mustBuildThread(t, fakeRing(t, fx.livePath, 0, 0), threadCrew)

		if th.total != 4 {
			t.Fatalf("thread total = %d, want 4 (old 3 + marker, no live updates)", th.total)
		}
		page, err := th.ChatPage(chatSID, 0, 50)
		if err != nil {
			t.Fatalf("ChatPage: %v", err)
		}
		if got := seqsOf(page.Updates); got != "1,2,3,4" {
			t.Fatalf("newest page seqs = %s, want the previous segment's tail and the marker", got)
		}
		if page.More || page.Updates[3].ID != "session-start:"+wantSegmentKey(fx.livePath) {
			t.Errorf("page = seqs %s more %v last id %q, want no more and the marker last",
				seqsOf(page.Updates), page.More, page.Updates[3].ID)
		}
		// The catch-up is the marker alone: there is no live update to serve.
		epoch, err := th.ChatEpoch(chatSID)
		if err != nil {
			t.Fatalf("ChatEpoch: %v", err)
		}
		ups, ok, err := th.ChatSince(chatSID, epoch, 0)
		if err != nil || !ok || seqsOf(ups) != "4" {
			t.Errorf("ChatSince(epoch, 0) = %s ok=%v err=%v, want the marker alone", seqsOf(ups), ok, err)
		}
	})

	t.Run("the epoch follows the chain not the live appends", func(t *testing.T) {
		fx := newThreadFixture(t)
		first := mustBuildThread(t, fx.src, threadCrew)
		epoch := first.epoch

		// A live append: new update, same transcript head, same hub epoch.
		appendTranscript(t, fx.livePath, claudeAssistantLine("2026-12-02T09:01:00Z", "still going"))
		fx.src.appendN(1)
		if after := mustBuildThread(t, fx.src, threadCrew); after.epoch != epoch {
			t.Errorf("epoch after a live append = %q, want %q (live appends must not reset a client)", after.epoch, epoch)
		}

		// A restarted live stream changes it, through the hub epoch.
		fx.src.setEpoch("ep2")
		if restarted := mustBuildThread(t, fx.src, threadCrew); restarted.epoch == epoch {
			t.Errorf("epoch after a hub restart = %q, want a new one", restarted.epoch)
		}
		fx.src.setEpoch(chatEpoch)

		// A handoff: one more segment in the chain.
		writeTranscript(t, filepath.Join(fx.dir, "s-older.jsonl"),
			claudeUserLine("2026-11-30T09:00:00Z", claudeHandoff(threadCrew)),
			claudeAssistantLine("2026-11-30T09:00:05Z", "older still"),
		)
		three := mustBuildThread(t, fx.src, threadCrew)
		if three.epoch == epoch {
			t.Errorf("epoch after a handoff = %q, want a new one", three.epoch)
		}
		// The numbering grew by the new segment and its marker, and the two
		// markers keep their own segments' start times.
		page, err := three.ChatPage(chatSID, 0, 50)
		if err != nil {
			t.Fatalf("ChatPage: %v", err)
		}
		if got := seqsOf(page.Updates); got != wantRangeSeqs(1, 12) {
			t.Fatalf("three-segment page seqs = %s, want 1..12", got)
		}
		markers := map[uint64]int64{}
		for _, u := range page.Updates {
			if u.Meta["origin"] == "session-start" {
				markers[u.Seq] = u.TS
			}
		}
		if len(markers) != 2 {
			t.Fatalf("markers = %v, want one before each of the two later segments", markers)
		}
		if got, want := markers[3], tsMillis(t, "2026-12-01T09:00:00Z"); got != want {
			t.Errorf("marker at 3 ts = %d, want the replaced session's start %d", got, want)
		}
		if got, want := markers[7], tsMillis(t, "2026-12-02T09:00:00Z"); got != want {
			t.Errorf("marker at 7 ts = %d, want the live session's start %d", got, want)
		}
	})

	// The thread's total is frozen at build time while the live segment appends
	// past it on every hub tick, so a cursor that outran the build is the normal
	// live case and must not reset the stream.
	t.Run("a live append past the build's total stays servable", func(t *testing.T) {
		fx := newThreadFixture(t)
		th := mustBuildThread(t, fx.src, threadCrew)
		if th.total != 8 {
			t.Fatalf("thread total = %d, want 8", th.total)
		}
		fx.src.appendN(2)

		ups, ok, err := th.ChatSince(chatSID, th.epoch, th.total)
		if err != nil || !ok {
			t.Fatalf("ChatSince(epoch, %d) = ok %v err %v, want ok: a live append must not reset the stream", th.total, ok, err)
		}
		liveKey := wantSegmentKey(fx.livePath)
		if got := seqsOf(ups); got != "9,10" {
			t.Fatalf("ChatSince(epoch, %d) seqs = %s, want the two appended updates 9,10", th.total, got)
		}
		for i, want := range []string{liveKey + ":u5", liveKey + ":u6"} {
			if ups[i].ID != want {
				t.Errorf("appended update %d id = %q, want %q", i+1, ups[i].ID, want)
			}
		}

		// The client's own cursor after those appends runs PAST the build's
		// total: that is the pull every other hub tick makes.
		ups, ok, err = th.ChatSince(chatSID, th.epoch, th.total+1)
		if err != nil || !ok {
			t.Fatalf("ChatSince(epoch, %d) = ok %v err %v, want ok: a cursor past the build's total is served by the hub", th.total+1, ok, err)
		}
		if got := seqsOf(ups); got != "10" {
			t.Errorf("ChatSince(epoch, %d) seqs = %s, want the last append alone", th.total+1, got)
		}
		// A cursor at the newest seq is servable and empty.
		if ups, ok, err := th.ChatSince(chatSID, th.epoch, th.total+2); err != nil || !ok || len(ups) != 0 {
			t.Errorf("ChatSince(epoch, %d) = %s ok %v err %v, want ok and empty", th.total+2, seqsOf(ups), ok, err)
		}

		// A stale epoch is still not servable.
		if _, ok, err := th.ChatSince(chatSID, "other", th.total); err != nil || ok {
			t.Errorf("ChatSince(other, %d) = ok %v err %v, want not ok", th.total, ok, err)
		}
	})

	// A brand-new live session whose head holds only bookkeeping lines has no
	// classifiable first turn yet: its boundary marker would carry ts 0 and the
	// handoff turn would stay visible, so the hub serves the chat until the
	// prompt lands.
	t.Run("a live session with no prompt yet is no thread", func(t *testing.T) {
		dir := t.TempDir()
		livePath := filepath.Join(dir, "s-live.jsonl")
		oldPath := filepath.Join(dir, "s-old.jsonl")
		writeTranscript(t, oldPath,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(threadCrew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		writeTranscript(t, livePath,
			`{"type":"summary","summary":"no user turn yet"}`,
			`{"type":"permission-mode","permissionMode":"default"}`,
		)
		f := newFakeChat(0)
		f.path = livePath
		th, shape, err := buildThread(f, chatSID, threadCrew, "claude")
		if err != nil || th != nil {
			t.Fatalf("buildThread = %+v err %v, want (nil, nil) while the live session has no prompt", th, err)
		}
		// The shape is what tells this window from a chain that is really gone:
		// the scan ran, one older segment matched, and there is no live turn to
		// place the marker at.
		if shape.older != 1 || shape.prompt || !shape.scanned {
			t.Fatalf("shape = %+v, want a scan that ran, 1 older segment and no live prompt", shape)
		}

		// The prompt lands: the thread is built, with the live segment's start.
		appendTranscript(t, livePath,
			claudeUserLine("2026-12-02T09:00:00Z", claudeHandoff(threadCrew)),
			claudeAssistantLine("2026-12-02T09:00:05Z", "carrying on"),
		)
		f.appendN(2)
		built := mustBuildThread(t, f, threadCrew)
		if built.live.firstID == "" {
			t.Fatalf("live classification = %+v, want the appended prompt", built.live)
		}
		if want := tsMillis(t, "2026-12-02T09:00:00Z"); built.live.startTS != want {
			t.Errorf("live.startTS = %d, want %d", built.live.startTS, want)
		}
		if built.total != 5 {
			t.Errorf("thread total = %d, want 5 (old 2, marker, live 2)", built.total)
		}
	})

	// An older transcript rewritten under a live thread changes what its seqs
	// count, so the page is rebuilt under the fresh epoch and the fresh numbering.
	t.Run("a page is rebuilt when an older segment grows", func(t *testing.T) {
		fx := newThreadFixture(t)
		th := mustBuildThread(t, fx.src, threadCrew)
		if th.total != 8 {
			t.Fatalf("thread total = %d, want 8", th.total)
		}
		// The replaced session gains a turn: the older file's version moves, so
		// the thread's epoch has to.
		appendTranscript(t, fx.oldPath, claudeAssistantLine("2026-12-01T09:00:07Z", "one more"))

		page, err := th.ChatPage(chatSID, 0, 50)
		if err != nil {
			t.Fatalf("ChatPage: %v", err)
		}
		if page.Epoch == th.epoch {
			t.Fatalf("page epoch = %q, want the rebuilt thread's epoch, not the stale one", page.Epoch)
		}
		if len(page.Epoch) != 12 {
			t.Errorf("page epoch = %q, want a 12-hex thread epoch", page.Epoch)
		}
		// Fresh numbering: the older segment holds four updates now, so the
		// marker sits at 5 and the thread runs to 9.
		if got := seqsOf(page.Updates); got != wantRangeSeqs(1, 9) {
			t.Fatalf("rebuilt page seqs = %s, want 1..9", got)
		}
		marker := page.Updates[4]
		if want := "session-start:" + wantSegmentKey(fx.livePath); marker.ID != want {
			t.Errorf("marker id = %q, want %q at the fresh seq 5", marker.ID, want)
		}
		if marker.Seq != 5 {
			t.Errorf("marker seq = %d, want 5", marker.Seq)
		}
	})

	t.Run("a chain with one segment is no thread", func(t *testing.T) {
		dir := t.TempDir()
		livePath := filepath.Join(dir, "s-live.jsonl")
		writeTranscript(t, livePath,
			claudeUserLine("2026-12-02T09:00:00Z", claudeHandoff(threadCrew)),
			claudeAssistantLine("2026-12-02T09:00:05Z", "carrying on"),
		)
		f := newFakeChat(2)
		f.path = livePath
		th, shape, err := buildThread(f, chatSID, threadCrew, "claude")
		if err != nil || th != nil {
			t.Fatalf("buildThread = %+v err %v, want (nil, nil) for today's behavior", th, err)
		}
		if shape.older != 0 || !shape.prompt || !shape.scanned {
			t.Fatalf("shape = %+v, want a scan that ran, the live session alone with its prompt", shape)
		}
		// A crew id the files do not name is the same answer.
		fx := newThreadFixture(t)
		if th, _, err := buildThread(fx.src, chatSID, "other-crew", "claude"); err != nil || th != nil {
			t.Fatalf("buildThread for another crew = %+v err %v, want (nil, nil)", th, err)
		}
	})

	// An engine houston has no chat reader for cannot have a chain at all. The
	// shape must say so — nothing was scanned — instead of reading as one
	// segment that happens to match nothing, which is what a real one-segment
	// chain looks like.
	t.Run("an engine with no chat reader is no shape", func(t *testing.T) {
		fx := newThreadFixture(t)
		if chat.For("amp") != nil {
			t.Fatal("chat.For(amp) is a reader, want an engine without one for this case")
		}
		th, shape, err := buildThread(fx.src, chatSID, threadCrew, "amp")
		if err != nil || th != nil {
			t.Fatalf("buildThread(amp) = %+v err %v, want (nil, nil)", th, err)
		}
		if shape != (threadShape{}) {
			t.Fatalf("shape = %+v, want the zero shape: nothing was scanned", shape)
		}
	})

	// A live transcript houston cannot read is a real failure, told apart from
	// the transient "no first user turn yet": the build answers the error, so the
	// chat route can log it instead of waiting forever for a prompt that is never
	// coming.
	t.Run("a live transcript that cannot be read is an error", func(t *testing.T) {
		dir := t.TempDir()
		livePath := filepath.Join(dir, "s-live.jsonl")
		oldPath := filepath.Join(dir, "s-old.jsonl")
		writeTranscript(t, oldPath,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(threadCrew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		// A dangling symlink: the path is named, but there is no file behind it for
		// the reader to open.
		if err := os.Symlink(filepath.Join(dir, "gone.jsonl"), livePath); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		f := newFakeChat(2)
		f.path = livePath
		th, _, err := buildThread(f, chatSID, threadCrew, "claude")
		if err == nil {
			t.Fatalf("buildThread = %+v with no error, want the reader's failure for an unreadable live transcript", th)
		}
		if th != nil {
			t.Errorf("buildThread = %+v, want no thread on a failed read", th)
		}
	})
}
