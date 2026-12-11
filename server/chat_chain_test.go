package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestScanChain pins chain classification: a super crew's chain is the set of
// transcripts in the live session's directory whose FIRST user turn opens with
// the handoff prompt for this crew id, ordered by that turn's time.
//
// Every fixture is hand-written JSONL (both the claude and the pi shape) in a
// fresh t.TempDir(); no real transcript is ever read.
func TestScanChain(t *testing.T) {
	const crew = "1-2"

	// (a) two handoff transcripts plus one whose first turn is something else.
	t.Run("a two matched files in start order", func(t *testing.T) {
		dir := t.TempDir()
		olderF := filepath.Join(dir, "aa-older.jsonl")
		newerF := filepath.Join(dir, "zz-newer.jsonl")
		otherF := filepath.Join(dir, "mm-other.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")

		writeTranscript(t, olderF,
			claudeUserLine("2026-11-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-11-01T09:00:05Z", "on it"),
		)
		writeTranscript(t, newerF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "first"),
			claudeAssistantLine("2026-12-01T09:00:06Z", "second"),
		)
		writeTranscript(t, otherF,
			claudeUserLine("2026-12-02T09:00:00Z", "look at the failing build"),
			claudeAssistantLine("2026-12-02T09:00:05Z", "sure"),
		)
		writeTranscript(t, liveF,
			claudeUserLine("2026-12-03T09:00:00Z", "carry on"),
			claudeAssistantLine("2026-12-03T09:00:05Z", "ok"),
		)

		older, live, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("scanChain: %v", err)
		}
		if len(older) != 2 {
			t.Fatalf("older = %d segments, want 2: %+v", len(older), older)
		}
		// Start-time order, not filename order: aa- is the older one here.
		wantSegments(t, older, []segment{
			{path: olderF, count: 2, startTS: tsMillis(t, "2026-11-01T09:00:00Z")},
			{path: newerF, count: 3, startTS: tsMillis(t, "2026-12-01T09:00:00Z")},
		})
		if live.path != liveF {
			t.Errorf("live.path = %q, want %q", live.path, liveF)
		}
		if live.crew != "" {
			t.Errorf("live.crew = %q, want empty (its first turn is not a handoff)", live.crew)
		}
		if live.startTS != tsMillis(t, "2026-12-03T09:00:00Z") {
			t.Errorf("live.startTS = %d, want the first user turn's time", live.startTS)
		}
		for _, s := range older {
			if s.path == liveF {
				t.Errorf("live file %q leaked into older", liveF)
			}
		}
	})

	// (b) a crew id that is a prefix of another must not stitch the two.
	t.Run("b crew id boundary", func(t *testing.T) {
		dir := t.TempDir()
		exactF := filepath.Join(dir, "exact.jsonl")
		commaF := filepath.Join(dir, "comma.jsonl")
		siblingF := filepath.Join(dir, "sibling.jsonl")
		suffixF := filepath.Join(dir, "suffix.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")

		// crew 1-20 is a different crew; "1-2x" is not a crew id boundary.
		writeTranscript(t, siblingF,
			claudeUserLine("2026-12-01T10:00:00Z", "Handoff: you are a fresh dispatcher session for crew 1-20, replacing the previous session"),
		)
		writeTranscript(t, suffixF,
			claudeUserLine("2026-12-01T10:01:00Z", "Handoff: you are a fresh dispatcher session for crew 1-2x, replacing the previous session"),
		)
		// end of text after the id, and a non-word-ish rune after it: both match.
		writeTranscript(t, exactF,
			claudeUserLine("2026-12-02T10:00:00Z", "Handoff: you are a fresh dispatcher session for crew 1-2"),
		)
		writeTranscript(t, commaF,
			claudeUserLine("2026-12-02T10:05:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-02T10:05:01Z", "ok"),
		)
		writeTranscript(t, liveF, claudeUserLine("2026-12-03T10:00:00Z", "carry on"))

		older, _, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("scanChain: %v", err)
		}
		wantSegments(t, older, []segment{
			{path: exactF, count: 1, startTS: tsMillis(t, "2026-12-02T10:00:00Z")},
			{path: commaF, count: 2, startTS: tsMillis(t, "2026-12-02T10:05:00Z")},
		})
	})

	// (c) the live file is always classified, matched or not, and never older.
	t.Run("c live file classified not older", func(t *testing.T) {
		dir := t.TempDir()
		oldF := filepath.Join(dir, "old.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")

		writeTranscript(t, oldF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		writeTranscript(t, liveF,
			claudeUserLine("2026-12-05T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-05T09:00:05Z", "first"),
			claudeAssistantLine("2026-12-05T09:00:06Z", "second"),
		)

		older, live, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("scanChain: %v", err)
		}
		wantSegments(t, older, []segment{
			{path: oldF, count: 2, startTS: tsMillis(t, "2026-12-01T09:00:00Z")},
		})
		if live.path != liveF {
			t.Errorf("live.path = %q, want %q", live.path, liveF)
		}
		if live.crew != crew {
			t.Errorf("live.crew = %q, want %q", live.crew, crew)
		}
		if live.startTS != tsMillis(t, "2026-12-05T09:00:00Z") {
			t.Errorf("live.startTS = %d, want the live file's first user turn", live.startTS)
		}
		// The live file's opening line is at byte 0, so its reader identity is
		// the one the hub mints for the same turn.
		if live.firstID != "0:0" {
			t.Errorf("live.firstID = %q, want %q", live.firstID, "0:0")
		}
	})

	// (d) a pi-shaped transcript classifies with its count and start.
	t.Run("d pi shape", func(t *testing.T) {
		dir := t.TempDir()
		oldF := filepath.Join(dir, "p-old.jsonl")
		liveF := filepath.Join(dir, "p-live.jsonl")

		writeTranscript(t, oldF,
			piSessionLine("2026-11-01T09:00:00Z"),
			piUserLine("2026-11-01T09:00:00Z", claudeHandoff(crew)),
			piAssistantLine("2026-11-01T09:00:02Z", "on it"),
		)
		writeTranscript(t, liveF,
			piSessionLine("2026-12-01T09:00:00Z"),
			piUserLine("2026-12-01T09:00:00Z", "carry on"),
		)

		older, live, err := scanChain(dir, "pi", crew, liveF)
		if err != nil {
			t.Fatalf("scanChain: %v", err)
		}
		wantSegments(t, older, []segment{
			{path: oldF, count: 2, startTS: tsMillis(t, "2026-11-01T09:00:00Z")},
		})
		if live.crew != "" {
			t.Errorf("live.crew = %q, want empty", live.crew)
		}
	})

	// (e) a negative live classification is recomputed, never latched.
	t.Run("e live negative result not cached", func(t *testing.T) {
		dir := t.TempDir()
		liveF := filepath.Join(dir, "live.jsonl")

		writeTranscript(t, liveF,
			`{"type":"summary","summary":"no user turn yet"}`,
			`{"type":"permission-mode","permissionMode":"default"}`,
		)

		older, live, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("first scanChain: %v", err)
		}
		if len(older) != 0 {
			t.Fatalf("older = %d segments, want 0: %+v", len(older), older)
		}
		if live.crew != "" || live.firstID != "" || live.startTS != 0 {
			t.Fatalf("live = %+v, want an empty classification", live)
		}

		// The session's first user turn arrives later; the same key must not
		// hold the negative answer.
		appendTranscript(t, liveF,
			claudeUserLine("2026-12-05T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-05T09:00:05Z", "on it"),
		)

		_, live, err = scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("second scanChain: %v", err)
		}
		if live.crew != crew {
			t.Errorf("live.crew = %q after the handoff line, want %q", live.crew, crew)
		}
		if live.startTS != tsMillis(t, "2026-12-05T09:00:00Z") {
			t.Errorf("live.startTS = %d, want the appended turn's time", live.startTS)
		}
		if live.firstID == "" || live.firstID == "0:0" {
			t.Errorf("live.firstID = %q, want the offset of the appended turn", live.firstID)
		}
	})

	// (f) a garbage line is skipped, the scan still classifies the rest.
	t.Run("f garbage line skipped", func(t *testing.T) {
		dir := t.TempDir()
		goodF := filepath.Join(dir, "good.jsonl")
		garbledF := filepath.Join(dir, "garbled.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")

		writeTranscript(t, goodF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		writeTranscript(t, garbledF,
			claudeUserLine("2026-12-02T09:00:00Z", claudeHandoff(crew)),
			`not json at all {{{`,
			claudeAssistantLine("2026-12-02T09:00:05Z", "still here"),
		)
		writeTranscript(t, liveF, claudeUserLine("2026-12-03T09:00:00Z", "carry on"))

		older, _, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("scanChain: %v", err)
		}
		wantSegments(t, older, []segment{
			{path: goodF, count: 2, startTS: tsMillis(t, "2026-12-01T09:00:00Z")},
			{path: garbledF, count: 2, startTS: tsMillis(t, "2026-12-02T09:00:00Z")},
		})
	})

	// (g) a missing directory degrades to empty results, no error.
	t.Run("g missing directory", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "no-such-dir")
		liveF := filepath.Join(dir, "live.jsonl")

		older, live, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("scanChain on a missing dir: %v", err)
		}
		if len(older) != 0 {
			t.Errorf("older = %+v, want empty", older)
		}
		if live != (chainInfo{}) {
			t.Errorf("live = %+v, want the zero classification", live)
		}
	})

	// (h) the same file reachable twice is deduped once.
	t.Run("h same file reachable twice", func(t *testing.T) {
		dir := t.TempDir()
		realF := filepath.Join(dir, "real.jsonl")
		aliasF := filepath.Join(dir, "alias.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")

		writeTranscript(t, realF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		writeTranscript(t, liveF, claudeUserLine("2026-12-03T09:00:00Z", "carry on"))
		if err := os.Symlink(realF, aliasF); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}

		// The live file is named twice too: once by the listing, once by a
		// path that only differs in spelling.
		older, live, err := scanChain(dir, "claude", crew, filepath.Join(dir, ".", "live.jsonl"))
		if err != nil {
			t.Fatalf("scanChain: %v", err)
		}
		if len(older) != 1 {
			t.Fatalf("older = %d segments, want 1: %+v", len(older), older)
		}
		if older[0].count != 2 {
			t.Errorf("older[0].count = %d, want 2", older[0].count)
		}
		if older[0].startTS != tsMillis(t, "2026-12-01T09:00:00Z") {
			t.Errorf("older[0].startTS = %d, want the shared file's start", older[0].startTS)
		}
		if base := filepath.Base(older[0].path); base != "real.jsonl" && base != "alias.jsonl" {
			t.Errorf("older[0].path = %q, want one of the two spellings of the file", older[0].path)
		}
		if live.crew != "" {
			t.Errorf("live.crew = %q, want empty (the live file is not a handoff)", live.crew)
		}
	})

	// (i) a segment whose first-turn time cannot be parsed sorts LAST: startTS 0
	// is not the oldest time, it is no time, and an unknown time must never
	// reorder the conversation.
	t.Run("i unparsable time sorts last", func(t *testing.T) {
		dir := t.TempDir()
		// The undated file's name sorts first, so only the rule can order it.
		undatedF := filepath.Join(dir, "a-undated.jsonl")
		datedF := filepath.Join(dir, "z-dated.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")

		writeTranscript(t, undatedF,
			claudeUserLine("not-a-time", claudeHandoff(crew)),
			claudeAssistantLine("not-a-time", "on it"),
		)
		writeTranscript(t, datedF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		writeTranscript(t, liveF, claudeUserLine("2026-12-03T09:00:00Z", "carry on"))

		older, _, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("scanChain: %v", err)
		}
		wantSegments(t, older, []segment{
			{path: datedF, count: 2, startTS: tsMillis(t, "2026-12-01T09:00:00Z")},
			{path: undatedF, count: 2, startTS: 0},
		})
	})

	// (j) an older transcript that never matches is decoded once, however much
	// its body grows: the head cache answers the changed version without reading
	// it, so the neighbour session in the same project directory costs nothing
	// per request.
	t.Run("j non-matching file decoded once", func(t *testing.T) {
		dir := t.TempDir()
		neighbourF := filepath.Join(dir, "neighbour.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")

		writeTranscript(t, neighbourF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff("zz-other")),
			claudeAssistantLine("2026-12-01T09:00:05Z", "another crew's session"),
		)
		writeTranscript(t, liveF, claudeUserLine("2026-12-03T09:00:00Z", "carry on"))

		older, _, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("first scanChain: %v", err)
		}
		if len(older) != 0 {
			t.Fatalf("older = %+v, want no segment for another crew", older)
		}
		decoded, ok := chainOlderEntry(neighbourF)
		if !ok || decoded.crew != "zz-other" {
			t.Fatalf("cached classification = %+v ok %v, want the first pass's decode", decoded, ok)
		}
		if head, ok := chainHeadEntry(neighbourF); !ok || head.head == "" {
			t.Fatalf("head cache = %+v ok %v, want the file's first line hashed", head, ok)
		}

		// One more turn in the neighbour: a new size and mtime, the same first
		// line. A re-decode would overwrite the cached version (its result is
		// positive — it finds a user turn), so the unchanged entry is the proof
		// that the file was answered from the head cache.
		appendTranscript(t, neighbourF, claudeAssistantLine("2026-12-01T09:00:06Z", "still going"))
		for range 2 {
			older, _, err = scanChain(dir, "claude", crew, liveF)
			if err != nil {
				t.Fatalf("later scanChain: %v", err)
			}
			if len(older) != 0 {
				t.Fatalf("older after an append = %+v, want still no segment", older)
			}
			if again, ok := chainOlderEntry(neighbourF); !ok || again.size != decoded.size || again.mtime != decoded.mtime {
				t.Fatalf("cached version = %+v, want the first pass's %+v (a re-decode would have refreshed it)", again, decoded)
			}
		}
	})

	// (k) a file whose first line changes is re-classified: the head cache never
	// answers a stale match, and never a stale non-match either.
	t.Run("k changed head reclassified", func(t *testing.T) {
		dir := t.TempDir()
		shiftF := filepath.Join(dir, "shift.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")
		writeTranscript(t, liveF, claudeUserLine("2026-12-03T09:00:00Z", "carry on"))

		writeTranscript(t, shiftF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff("zz-other")),
			claudeAssistantLine("2026-12-01T09:00:05Z", "another crew"),
		)
		older, _, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("first scanChain: %v", err)
		}
		if len(older) != 0 {
			t.Fatalf("older = %+v, want no segment before the rewrite", older)
		}

		// The head now names this crew: the negative must not be latched.
		writeTranscript(t, shiftF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		older, _, err = scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("second scanChain: %v", err)
		}
		wantSegments(t, older, []segment{
			{path: shiftF, count: 2, startTS: tsMillis(t, "2026-12-01T09:00:00Z")},
		})

		// And back: the match must not survive its head naming another crew.
		writeTranscript(t, shiftF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff("zz-other")),
			claudeAssistantLine("2026-12-01T09:00:05Z", "another crew"),
		)
		older, _, err = scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("third scanChain: %v", err)
		}
		if len(older) != 0 {
			t.Fatalf("older = %+v, want the stale match dropped", older)
		}
	})

	// (l) an older transcript whose head is bookkeeping is no segment, and its
	// negative is never latched on the head. A head is the file's FIRST line, so a
	// negative keyed there would hold for the file's whole life: the handoff prompt
	// that lands a moment later could never make the file a segment. The negative
	// lives on the version instead — decoded once per version, and again as soon as
	// the file grows.
	t.Run("l bookkeeping head never latches", func(t *testing.T) {
		dir := t.TempDir()
		pendingF := filepath.Join(dir, "pending.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")
		writeTranscript(t, liveF, claudeUserLine("2026-12-03T09:00:00Z", "carry on"))

		// The session is open; its handoff prompt has not been written yet.
		writeTranscript(t, pendingF,
			claudeSystemLine("2026-12-01T09:00:00Z"),
			claudePermissionModeLine("2026-12-01T09:00:00Z"),
		)
		older, _, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("first scanChain: %v", err)
		}
		if len(older) != 0 {
			t.Fatalf("older = %+v, want no segment before the prompt lands", older)
		}
		if head, ok := chainHeadEntry(pendingF); ok {
			t.Fatalf("head cache = %+v, want no entry for a bookkeeping head", head)
		}
		if neg, ok := chainOlderEntry(pendingF); !ok || neg.firstID != "" || neg.crew != "" {
			t.Fatalf("version cache = %+v ok %v, want the no-turn negative keyed on the version", neg, ok)
		}

		// One more bookkeeping line: the version moves, so the negative is
		// re-decoded and re-stored on the new version.
		appendTranscript(t, pendingF, claudeSystemLine("2026-12-01T09:00:01Z"))
		if _, _, err := scanChain(dir, "claude", crew, liveF); err != nil {
			t.Fatalf("second scanChain: %v", err)
		}
		info, statErr := os.Stat(pendingF)
		if statErr != nil {
			t.Fatalf("stat %s: %v", pendingF, statErr)
		}
		if neg, ok := chainOlderEntry(pendingF); !ok || neg.size != info.Size() || neg.mtime != info.ModTime().UnixNano() {
			t.Fatalf("version cache = %+v ok %v, want the grown version's negative", neg, ok)
		}

		// And the handoff prompt lands: the next scan makes the file a segment.
		appendTranscript(t, pendingF, claudeUserLine("2026-12-01T09:00:02Z", claudeHandoff(crew)))
		older, _, err = scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("third scanChain: %v", err)
		}
		wantSegments(t, older, []segment{
			{path: pendingF, count: 1, startTS: tsMillis(t, "2026-12-01T09:00:02Z")},
		})

		// The same rule for pi, whose bookkeeping head is its `session` header.
		piDir := t.TempDir()
		piPendingF := filepath.Join(piDir, "pending.jsonl")
		piLiveF := filepath.Join(piDir, "live.jsonl")
		writeTranscript(t, piLiveF, piUserLine("2026-12-03T09:00:00Z", "carry on"))
		writeTranscript(t, piPendingF, piSessionLine("2026-12-01T09:00:00Z"))
		if piOlder, _, err := scanChain(piDir, "pi", crew, piLiveF); err != nil || len(piOlder) != 0 {
			t.Fatalf("pi scan = %+v err %v, want no segment before the prompt lands", piOlder, err)
		}
		if head, ok := chainHeadEntry(piPendingF); ok {
			t.Fatalf("pi head cache = %+v, want no entry for a session header", head)
		}
		appendTranscript(t, piPendingF, piUserLine("2026-12-01T09:00:01Z", claudeHandoff(crew)))
		piOlder, _, err := scanChain(piDir, "pi", crew, piLiveF)
		if err != nil {
			t.Fatalf("pi second scanChain: %v", err)
		}
		wantSegments(t, piOlder, []segment{
			{path: piPendingF, count: 1, startTS: tsMillis(t, "2026-12-01T09:00:01Z")},
		})
	})
	// (m) a live transcript that cannot be read at all is an error, not the
	// transient "its first user turn has not landed yet": the caller must be able to
	// tell a prompt that is still coming from a file that will never be readable.
	t.Run("m unreadable live transcript is an error", func(t *testing.T) {
		dir := t.TempDir()
		oldF := filepath.Join(dir, "old.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")
		writeTranscript(t, oldF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		// A dangling symlink is the one file os.Open refuses: a directory would be
		// opened (the reader's read loop then swallows the read error as no lines).
		if err := os.Symlink(filepath.Join(dir, "gone.jsonl"), liveF); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}

		older, _, err := scanChain(dir, "claude", crew, liveF)
		if err == nil {
			t.Fatal("scanChain with an unreadable live transcript = no error, want the reader's failure")
		}
		// The older segments the scan already matched survive the failure: the
		// error is the live file's, not the chain's.
		wantSegments(t, older, []segment{
			{path: oldF, count: 2, startTS: tsMillis(t, "2026-12-01T09:00:00Z")},
		})
	})

	// (n) an older transcript that cannot be read is a skip, never the scan's
	// error: one unreadable file in the project directory must not fail the owner's
	// chain, and the other segments still compose.
	t.Run("n unreadable older transcript is a skip", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can read a 0000 file")
		}
		dir := t.TempDir()
		unreadableF := filepath.Join(dir, "unreadable.jsonl")
		goodF := filepath.Join(dir, "good.jsonl")
		liveF := filepath.Join(dir, "live.jsonl")
		writeTranscript(t, unreadableF,
			claudeUserLine("2026-11-01T09:00:00Z", claudeHandoff(crew)),
		)
		writeTranscript(t, goodF,
			claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)),
			claudeAssistantLine("2026-12-01T09:00:05Z", "on it"),
		)
		writeTranscript(t, liveF, claudeUserLine("2026-12-03T09:00:00Z", "carry on"))
		if err := os.Chmod(unreadableF, 0o000); err != nil {
			t.Fatalf("chmod %s: %v", unreadableF, err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadableF, 0o600) })

		older, _, err := scanChain(dir, "claude", crew, liveF)
		if err != nil {
			t.Fatalf("scanChain with an unreadable older transcript: %v, want a skip", err)
		}
		wantSegments(t, older, []segment{
			{path: goodF, count: 2, startTS: tsMillis(t, "2026-12-01T09:00:00Z")},
		})
	})

	// (o) a path's canonical spelling is memoized: the readlink chain is walked
	// once per spelling, not once per scan per file, which is what keeps the
	// per-tick chain scan off the filesystem.
	t.Run("o canonical path memoized", func(t *testing.T) {
		dir := t.TempDir()
		realF := filepath.Join(dir, "real.jsonl")
		aliasF := filepath.Join(dir, "alias.jsonl")
		writeTranscript(t, realF, claudeUserLine("2026-12-01T09:00:00Z", claudeHandoff(crew)))
		if err := os.Symlink(realF, aliasF); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		want, err := filepath.EvalSymlinks(realF)
		if err != nil {
			t.Fatalf("EvalSymlinks %s: %v", realF, err)
		}
		if got := canonicalChainPath(aliasF); got != want {
			t.Fatalf("canonicalChainPath(%q) = %q, want the resolved %q", aliasF, got, want)
		}

		// The alias goes away: a fresh walk would fall back to the alias's own
		// spelling. The memoized answer survives, which is the proof that the walk is
		// off the repeated path.
		if err := os.Remove(aliasF); err != nil {
			t.Fatalf("remove %s: %v", aliasF, err)
		}
		if got := canonicalChainPath(aliasF); got != want {
			t.Fatalf("canonicalChainPath(%q) after the alias went away = %q, want the memoized %q", aliasF, got, want)
		}
	})
}

// chainOlderEntry, chainHeadEntry and chainCanonEntry read the chain's caches
// under the chain mutex, so a case can tell a cached answer from a fresh lookup.
func chainOlderEntry(path string) (fileClass, bool) {
	chainMu.Lock()
	defer chainMu.Unlock()
	class, ok := chainOlder[path]
	return class, ok
}

func chainHeadEntry(path string) (headClass, bool) {
	chainMu.Lock()
	defer chainMu.Unlock()
	head, ok := chainHead[path]
	return head, ok
}

// wantSegments compares the segment list's path, count and start time,
// ignoring firstID (which is the reader's byte offset).
func wantSegments(t *testing.T, got []segment, want []segment) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("segments = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].path != want[i].path {
			t.Errorf("segment %d path = %q, want %q", i, got[i].path, want[i].path)
		}
		if got[i].count != want[i].count {
			t.Errorf("segment %d count = %d, want %d", i, got[i].count, want[i].count)
		}
		if got[i].startTS != want[i].startTS {
			t.Errorf("segment %d startTS = %d, want %d", i, got[i].startTS, want[i].startTS)
		}
		if got[i].firstID == "" {
			t.Errorf("segment %d firstID is empty", i)
		}
	}
}

// claudeHandoff is the real prompt's opening for one crew id, followed by the
// comma the dispatcher launcher writes.
func claudeHandoff(crew string) string {
	return "Handoff: you are a fresh dispatcher session for crew " + crew + ", replacing the previous session"
}

func claudeUserLine(ts, text string) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":%q}}`, ts, text)
}

func claudeAssistantLine(ts, text string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg-1","role":"assistant","content":[{"type":"text","text":%q}]}}`, ts, text)
}

func piSessionLine(ts string) string {
	return fmt.Sprintf(`{"type":"session","id":"sess-1","timestamp":%q}`, ts)
}

func piUserLine(ts, text string) string {
	return fmt.Sprintf(`{"type":"message","timestamp":%q,"message":{"role":"user","content":%q}}`, ts, text)
}

func piAssistantLine(ts, text string) string {
	return fmt.Sprintf(`{"type":"message","timestamp":%q,"message":{"role":"assistant","content":[{"type":"text","text":%q}]}}`, ts, text)
}

// claudeSystemLine is claude's bookkeeping session line: neither a user nor an
// assistant turn, so a transcript holding only these decodes to nothing and has
// no first user turn.
func claudeSystemLine(ts string) string {
	return fmt.Sprintf(`{"type":"system","subtype":"init","uuid":"s0","timestamp":%q}`, ts)
}

// claudePermissionModeLine is the other bookkeeping line claude writes when a
// session opens, and the one that most often lands first.
func claudePermissionModeLine(ts string) string {
	return fmt.Sprintf(`{"type":"permission-mode","permissionMode":"default","uuid":"s0","timestamp":%q}`, ts)
}

func writeTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func appendTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // test fixture in t.TempDir
	if err != nil {
		t.Fatalf("append %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatalf("append %s: %v", path, err)
	}
}

func tsMillis(t *testing.T, ts string) int64 {
	t.Helper()
	tm, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		t.Fatalf("parse %q: %v", ts, err)
	}
	return tm.UnixMilli()
}
