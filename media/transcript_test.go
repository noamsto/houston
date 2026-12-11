package media

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noamsto/houston/chat"
)

// writeJSONL writes records as one JSON object per line — the shape every
// engine transcript chats from — and returns the file's path. The repo never
// commits transcript content (CLAUDE.md, "Never commit transcript content"), so
// every fixture below is built in a t.TempDir.
func writeJSONL(t *testing.T, path string, records ...map[string]any) string {
	t.Helper()
	var b strings.Builder
	for _, rec := range records {
		line, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal record: %v", err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return writeFile(t, path, b.String())
}

// unixMilli parses an RFC3339 timestamp, so a fixture never hand-writes an
// epoch value.
func unixMilli(t *testing.T, s string) int64 {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return parsed.UnixMilli()
}

// claudeFixture is one hand-written Claude Code transcript and the image files
// it names.
type claudeFixture struct {
	o          Options
	transcript string
	read       string // absolute Read of a png: listed
	upload     string // absolute upload path in a prompt: listed
	uploaded   string // the token as it appears in the text, wrapped in punctuation
	mtimeShot  string // image behind an update with TS == 0: listed at the file mtime
	relative   string // relative path that only resolves if CWD is chdir'd to the root
	outside    string // absolute path outside every root: dropped
	mtime      int64  // the transcript's mtime in ms, the TS fallback
}

// newClaudeFixture writes a Claude Code transcript (the shape chat/claude.go
// reads) with a Read of a png, an "[image]"-only chunk, an upload path in a
// prompt, a relative path, a path outside the roots, and a Read whose record
// carries no timestamp at all.
func newClaudeFixture(t *testing.T) claudeFixture {
	t.Helper()
	root := t.TempDir()
	pics := filepath.Join(root, "images")
	read := writeFile(t, filepath.Join(pics, "read.png"), "png")
	uploaded := writeFile(t, filepath.Join(pics, "upload.jpg"), "jpg")
	mtimeShot := writeFile(t, filepath.Join(pics, "mtime.webp"), "webp")
	relative := writeFile(t, filepath.Join(pics, "relative.png"), "png")
	outside := writeFile(t, filepath.Join(t.TempDir(), "outside.png"), "png")

	transcript := writeJSONL(t, filepath.Join(root, "claude.jsonl"),
		// an upload the owner named in prose, wrapped in the sentence's punctuation
		map[string]any{
			"type":      "user",
			"uuid":      "u-upload",
			"timestamp": "2026-12-10T10:00:00.000Z",
			"message": map[string]any{
				"role":    "user",
				"content": "does (" + uploaded + ") look right?",
			},
		},
		// a Read of a png
		map[string]any{
			"type":      "assistant",
			"timestamp": "2026-12-10T10:00:05.000Z",
			"message": map[string]any{
				"id":   "msg-read",
				"role": "assistant",
				"content": []any{map[string]any{
					"type":  "tool_use",
					"id":    "tool-read",
					"name":  "Read",
					"input": map[string]any{"file_path": read},
				}},
			},
		},
		// an attachment with no path: the block renders as "[image]"
		map[string]any{
			"type":      "user",
			"uuid":      "u-image",
			"timestamp": "2026-12-10T10:00:10.000Z",
			"message": map[string]any{
				"role": "user",
				"content": []any{map[string]any{
					"type":   "image",
					"source": map[string]any{"type": "base64", "media_type": "image/png", "data": "iVBORw0KGgo="},
				}},
			},
		},
		// a relative path: the file exists under the worktree, and is dropped anyway
		map[string]any{
			"type":      "assistant",
			"timestamp": "2026-12-10T10:00:15.000Z",
			"message": map[string]any{
				"id":   "msg-relative",
				"role": "assistant",
				"content": []any{map[string]any{
					"type":  "tool_use",
					"id":    "tool-relative",
					"name":  "Read",
					"input": map[string]any{"file_path": "images/relative.png"},
				}},
			},
		},
		// an absolute path that is outside every root
		map[string]any{
			"type":      "assistant",
			"timestamp": "2026-12-10T10:00:20.000Z",
			"message": map[string]any{
				"id":   "msg-outside",
				"role": "assistant",
				"content": []any{map[string]any{
					"type":  "tool_use",
					"id":    "tool-outside",
					"name":  "Read",
					"input": map[string]any{"file_path": outside},
				}},
			},
		},
		// no timestamp at all: the reader's TS is 0, so the file mtime stands in
		map[string]any{
			"type": "assistant",
			"message": map[string]any{
				"id":   "msg-mtime",
				"role": "assistant",
				"content": []any{map[string]any{
					"type":  "tool_use",
					"id":    "tool-mtime",
					"name":  "Read",
					"input": map[string]any{"file_path": mtimeShot},
				}},
			},
		},
	)

	// Give the transcript a mtime every fixture timestamp is far from, so a row
	// that fell back to it is unmistakable.
	when := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(transcript, when, when); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	info, err := os.Stat(transcript)
	if err != nil {
		t.Fatalf("stat transcript: %v", err)
	}

	return claudeFixture{
		o: Options{
			Worktree:    root,
			UploadRoots: []Root{{Path: root}},
			ManifestDir: filepath.Join(root, "missing-images"),
			Transcript:  transcript,
			Engine:      "claude",
		},
		transcript: transcript,
		read:       read,
		upload:     uploaded,
		uploaded:   uploaded,
		mtimeShot:  mtimeShot,
		relative:   relative,
		outside:    outside,
		mtime:      info.ModTime().UnixMilli(),
	}
}

// piFixture is one hand-written pi session file and the image files it names.
type piFixture struct {
	o          Options
	read       string
	upload     string
	uploaded   string
	transcript string
}

// newPiFixture writes a pi session (the shape chat/pi.go reads) with a read
// tool call of a png, an upload path in a prompt, and an image-only message.
func newPiFixture(t *testing.T) piFixture {
	t.Helper()
	root := t.TempDir()
	pics := filepath.Join(root, "pics")
	read := writeFile(t, filepath.Join(pics, "pi-read.png"), "png")
	uploaded := writeFile(t, filepath.Join(pics, "pi-upload.gif"), "gif")

	transcript := writeJSONL(t, filepath.Join(root, "pi.jsonl"),
		map[string]any{
			"type":      "message",
			"id":        "p-upload",
			"timestamp": "2026-12-10T10:00:00Z",
			"message": map[string]any{
				"role":      "user",
				"timestamp": unixMilli(t, "2026-12-10T10:00:00Z"),
				"content":   []any{map[string]any{"type": "text", "text": "look at " + uploaded + "."}},
			},
		},
		map[string]any{
			"type":      "message",
			"id":        "p-read",
			"timestamp": "2026-12-10T10:00:05Z",
			"message": map[string]any{
				"role":      "assistant",
				"timestamp": unixMilli(t, "2026-12-10T10:00:05Z"),
				"content": []any{map[string]any{
					"type":      "toolCall",
					"id":        "call-read",
					"name":      "read",
					"arguments": map[string]any{"path": read},
				}},
			},
		},
		map[string]any{
			"type":      "message",
			"id":        "p-image",
			"timestamp": "2026-12-10T10:00:10Z",
			"message": map[string]any{
				"role":      "user",
				"timestamp": unixMilli(t, "2026-12-10T10:00:10Z"),
				"content":   []any{map[string]any{"type": "image"}},
			},
		},
	)

	return piFixture{
		o: Options{
			Worktree:    root,
			UploadRoots: []Root{{Path: root}},
			Transcript:  transcript,
			Engine:      "pi",
		},
		read:       read,
		upload:     uploaded,
		uploaded:   uploaded,
		transcript: transcript,
	}
}

// rowsByPath indexes transcript rows by their resolved path.
func rowsByPath(rows []row) map[string]row {
	byPath := make(map[string]row, len(rows))
	for _, r := range rows {
		byPath[r.path] = r
	}
	return byPath
}

func TestTranscriptMedia(t *testing.T) {
	t.Run("claude", func(t *testing.T) {
		f := newClaudeFixture(t)

		// The anchors and TS values the rows must carry come from the reader's
		// own updates, so the test pins propagation, not a guessed id.
		var (
			readID, uploadID, imageID string
			readTS, uploadTS          int64
		)
		for _, u := range readUpdates(t, f.transcript, "claude") {
			switch u.SessionUpdate {
			case chat.SessionUpdateToolCall:
				for _, loc := range u.Locations {
					if loc.Path == f.read {
						readID, readTS = u.ID, u.TS
					}
				}
			case chat.SessionUpdateUserMessageChunk:
				switch {
				case strings.Contains(updateText(u), "upload.jpg"):
					uploadID, uploadTS = u.ID, u.TS
				case updateText(u) == "[image]":
					imageID = u.ID
				}
			}
		}
		if readID == "" || uploadID == "" || imageID == "" {
			t.Fatalf("the fixture lost an update (read %q, upload %q, image %q)", readID, uploadID, imageID)
		}

		// A relative path only escapes the IsAbs guard when the CWD happens to
		// sit under a root, which is exactly the case here.
		t.Chdir(f.o.Worktree)
		rows := transcriptRows(f.o)
		if len(rows) != 3 {
			t.Fatalf("got %d rows, want 3: %+v", len(rows), rows)
		}
		byPath := rowsByPath(rows)

		read, ok := byPath[eval(t, f.read)]
		if !ok {
			t.Fatalf("the Read of a png is not listed: %v", rows)
		}
		if read.Kind != "image" {
			t.Fatalf("kind = %q, want image", read.Kind)
		}
		if read.Source != "Read" {
			t.Fatalf("source = %q, want the tool name Read", read.Source)
		}
		if want := filepath.Base(f.read); read.Name != want {
			t.Fatalf("name = %q, want %q", read.Name, want)
		}
		if read.Anchor != readID {
			t.Fatalf("anchor = %q, want the tool call's update id %q", read.Anchor, readID)
		}
		if read.TS != readTS || read.TS == 0 {
			t.Fatalf("ts = %d, want the update's %d", read.TS, readTS)
		}
		if !slices.Equal(read.Variants, []string{"dark"}) {
			t.Fatalf("variants = %v, want [dark]", read.Variants)
		}
		if read.ID != mediaID(read.path) || len(read.ID) != 16 {
			t.Fatalf("id = %q, want mediaID of the resolved path", read.ID)
		}

		upload, ok := byPath[eval(t, f.upload)]
		if !ok {
			t.Fatalf("the upload path in a prompt is not listed: %v", rows)
		}
		if upload.Source != "upload" {
			t.Fatalf("source = %q, want upload", upload.Source)
		}
		if upload.Anchor != uploadID {
			t.Fatalf("anchor = %q, want the chunk's update id %q", upload.Anchor, uploadID)
		}
		if upload.TS != uploadTS || upload.TS == 0 {
			t.Fatalf("ts = %d, want the update's %d", upload.TS, uploadTS)
		}

		mtimeRow, ok := byPath[eval(t, f.mtimeShot)]
		if !ok {
			t.Fatalf("the Read behind a TS == 0 update is not listed: %v", rows)
		}
		if mtimeRow.TS != f.mtime {
			t.Fatalf("ts = %d, want the transcript mtime %d", mtimeRow.TS, f.mtime)
		}
		if mtimeRow.TS == read.TS {
			t.Fatalf("the fallback TS collided with a record ts (%d)", mtimeRow.TS)
		}

		for _, dropped := range []string{f.relative, f.outside} {
			if got, ok := byPath[evalIfExists(t, dropped)]; ok {
				t.Fatalf("a path that must be dropped was listed: %+v", got)
			}
		}
		for _, r := range rows {
			if r.Anchor == imageID {
				t.Fatalf("an [image]-only chunk with no path produced a row: %+v", r)
			}
		}

		if again := transcriptRows(f.o); !slices.EqualFunc(again, rows, func(a, b row) bool { return a.ID == b.ID }) {
			t.Fatalf("a second pass listed %v, want %v", again, rows)
		}
	})

	t.Run("pi", func(t *testing.T) {
		f := newPiFixture(t)
		rows := transcriptRows(f.o)
		if len(rows) != 2 {
			t.Fatalf("got %d rows, want 2: %+v", len(rows), rows)
		}
		byPath := rowsByPath(rows)

		read, ok := byPath[eval(t, f.read)]
		if !ok {
			t.Fatalf("the pi read tool call is not listed: %v", rows)
		}
		if read.Source != "read" {
			t.Fatalf("source = %q, want the tool name read", read.Source)
		}
		if read.TS != unixMilli(t, "2026-12-10T10:00:05Z") {
			t.Fatalf("ts = %d, want the message's ts", read.TS)
		}
		if read.Anchor == "" {
			t.Fatalf("a pi row must anchor on its update")
		}

		upload, ok := byPath[eval(t, f.upload)]
		if !ok {
			t.Fatalf("the pi upload path is not listed: %v", rows)
		}
		if upload.Source != "upload" {
			t.Fatalf("source = %q, want upload", upload.Source)
		}
		if upload.TS != unixMilli(t, "2026-12-10T10:00:00Z") {
			t.Fatalf("ts = %d, want the prompt's ts", upload.TS)
		}
	})

	t.Run("no image at all", func(t *testing.T) {
		root := t.TempDir()
		transcript := writeJSONL(t, filepath.Join(root, "plain.jsonl"),
			map[string]any{
				"type":      "user",
				"uuid":      "u1",
				"timestamp": "2026-12-10T10:00:00.000Z",
				"message":   map[string]any{"role": "user", "content": "no pictures here, only /tmp/claude-status/images notes"},
			},
			map[string]any{
				"type":      "assistant",
				"timestamp": "2026-12-10T10:00:05.000Z",
				"message": map[string]any{
					"id":      "m1",
					"role":    "assistant",
					"content": []any{map[string]any{"type": "text", "text": "ok"}},
				},
			},
		)
		o := Options{Worktree: root, Transcript: transcript, Engine: "claude"}
		if rows := transcriptRows(o); len(rows) != 0 {
			t.Fatalf("a transcript without an image listed %+v", rows)
		}
	})

	t.Run("engine without a reader", func(t *testing.T) {
		f := newClaudeFixture(t)
		if chat.For("codex") != nil {
			t.Fatalf("codex has a reader; the fixture no longer proves the nil case")
		}
		for _, engine := range []string{"codex", "cursor", "amp", ""} {
			o := f.o
			o.Engine = engine
			rows := transcriptRows(o) // must not panic on a nil reader
			if len(rows) != 0 {
				t.Fatalf("engine %q listed %+v with no reader", engine, rows)
			}
		}
	})

	t.Run("no transcript path", func(t *testing.T) {
		o := Options{Worktree: t.TempDir(), UploadRoots: []Root{{Path: t.TempDir()}}, Engine: "claude"}
		if rows := transcriptRows(o); len(rows) != 0 {
			t.Fatalf("an empty transcript path listed %+v", rows)
		}
	})

	t.Run("unreadable transcript", func(t *testing.T) {
		o := Options{
			Worktree:   t.TempDir(),
			Transcript: filepath.Join(t.TempDir(), "gone.jsonl"),
			Engine:     "claude",
		}
		if rows := transcriptRows(o); len(rows) != 0 {
			t.Fatalf("a missing transcript listed %+v", rows)
		}
	})
}

// readUpdates replays a fixture with its engine's own reader, the way
// transcriptRows does, so a test can pin the ids and timestamps a row carries.
func readUpdates(t *testing.T, path, engine string) []chat.Update {
	t.Helper()
	r := chat.For(engine)
	if r == nil {
		t.Fatalf("no reader for engine %q", engine)
	}
	updates, _, _, err := r.Read(path, chat.Cursor{})
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return updates
}

// evalIfExists resolves a path, or returns it unchanged when it does not exist.
func evalIfExists(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return resolved
}
