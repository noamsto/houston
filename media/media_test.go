package media

import (
	"bytes"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noamsto/houston/chat"
)

// writeFile creates a file (and its parent) under t.TempDir and returns its path.
func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func eval(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("eval %s: %v", path, err)
	}
	return resolved
}

func TestAllowedPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "images")
	inside := writeFile(t, filepath.Join(root, "shot.png"), "png")
	nested := writeFile(t, filepath.Join(root, "a", "b", "deep.png"), "png")
	dirEntry := filepath.Join(root, "folder.png")
	if err := os.MkdirAll(dirEntry, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	otherDir := filepath.Join(t.TempDir(), "elsewhere")
	outside := writeFile(t, filepath.Join(otherDir, "shot.png"), "png")

	rs := []Root{{Path: root}}

	t.Run("inside", func(t *testing.T) {
		got, info, ok := allowedPath(inside, rs)
		if !ok {
			t.Fatalf("a file inside the root was refused")
		}
		if want := eval(t, inside); got != want {
			t.Fatalf("resolved = %q, want %q", got, want)
		}
		// The identity is the file that was admitted: what a serving caller
		// compares with the descriptor it opens.
		admitted, err := os.Lstat(got)
		if err != nil {
			t.Fatalf("lstat %s: %v", got, err)
		}
		if !os.SameFile(info, admitted) {
			t.Fatalf("allowedPath admitted %v, want the file at %q", info, got)
		}
	})

	t.Run("nested inside", func(t *testing.T) {
		if _, _, ok := allowedPath(nested, rs); !ok {
			t.Fatalf("a nested file inside the root was refused")
		}
	})

	t.Run("outside every root", func(t *testing.T) {
		got, _, ok := allowedPath(outside, rs)
		if ok || got != "" {
			t.Fatalf("a path outside the root was accepted: %q", got)
		}
	})

	t.Run("dotdot outside", func(t *testing.T) {
		escaped := filepath.Join(root, "..", "elsewhere", "shot.png")
		if got, _, ok := allowedPath(escaped, rs); ok {
			t.Fatalf("a path escaping through .. was accepted: %q", got)
		}
	})

	t.Run("dotdot through a symlink", func(t *testing.T) {
		link := filepath.Join(root, "link.png")
		if err := os.Symlink(filepath.Join("..", "elsewhere", "shot.png"), link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if got, _, ok := allowedPath(link, rs); ok {
			t.Fatalf("a symlink leaving the root was accepted: %q", got)
		}
	})

	t.Run("symlink inside the root", func(t *testing.T) {
		link := filepath.Join(root, "alias.png")
		if err := os.Symlink("shot.png", link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		got, _, ok := allowedPath(link, rs)
		if !ok {
			t.Fatalf("a symlink to a file inside the root was refused")
		}
		if want := eval(t, inside); got != want {
			t.Fatalf("resolved = %q, want %q", got, want)
		}
	})

	t.Run("root itself is a symlink", func(t *testing.T) {
		rootLink := filepath.Join(t.TempDir(), "images-link")
		if err := os.Symlink(root, rootLink); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, _, ok := allowedPath(inside, []Root{{Path: rootLink}}); !ok {
			t.Fatalf("a file under a symlinked root was refused")
		}
	})

	t.Run("base prefix", func(t *testing.T) {
		prefixed := writeFile(t, filepath.Join(root, "houston-up.png"), "png")
		other := writeFile(t, filepath.Join(root, "something-else.png"), "png")
		withPrefix := []Root{{Path: root, BasePrefix: "houston-"}}
		if _, _, ok := allowedPath(prefixed, withPrefix); !ok {
			t.Fatalf("a houston- upload under the root was refused")
		}
		if got, _, ok := allowedPath(other, withPrefix); ok {
			t.Fatalf("a file without the base prefix was accepted: %q", got)
		}
		if _, _, ok := allowedPath(other, rs); !ok {
			t.Fatalf("the same file without a base prefix was refused")
		}
	})

	t.Run("directory is not a file", func(t *testing.T) {
		if got, _, ok := allowedPath(dirEntry, rs); ok {
			t.Fatalf("a directory was accepted: %q", got)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		if got, _, ok := allowedPath(filepath.Join(root, "missing.png"), rs); ok {
			t.Fatalf("a missing file was accepted: %q", got)
		}
	})

	t.Run("no roots", func(t *testing.T) {
		if got, _, ok := allowedPath(inside, nil); ok {
			t.Fatalf("a path with no roots was accepted: %q", got)
		}
	})

	t.Run("empty path", func(t *testing.T) {
		if got, _, ok := allowedPath("", rs); ok {
			t.Fatalf("an empty path was accepted: %q", got)
		}
	})

	t.Run("root does not exist", func(t *testing.T) {
		missingRoot := []Root{{Path: filepath.Join(t.TempDir(), "gone")}}
		if got, _, ok := allowedPath(inside, missingRoot); ok {
			t.Fatalf("a nonexistent root admitted a file: %q", got)
		}
	})
}

func TestRoots(t *testing.T) {
	verify := t.TempDir()
	attach := t.TempDir()
	o := Options{
		ManifestDir: "/images",
		Worktree:    verify,
		UploadRoots: []Root{{Path: "/tmp", BasePrefix: "houston-"}, {Path: attach}},
	}
	want := []Root{
		{Path: "/images"},
		{Path: "/tmp", BasePrefix: "houston-"},
		{Path: attach},
		{Path: verify},
	}
	if got := roots(o); !slices.Equal(got, want) {
		t.Fatalf("roots = %v, want %v", got, want)
	}
	if got := roots(Options{}); len(got) != 0 {
		t.Fatalf("empty options produced roots %v", got)
	}
	skipped := roots(Options{UploadRoots: []Root{{Path: ""}, {Path: attach}}})
	if len(skipped) != 1 || skipped[0].Path != attach {
		t.Fatalf("empty upload root was not skipped: %v", skipped)
	}
}

func TestVariantPath(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"dark":      writeFile(t, filepath.Join(dir, "ab12-dark.png"), "png"),
		"dark.svg":  writeFile(t, filepath.Join(dir, "ab12-dark.svg"), "svg"),
		"light":     writeFile(t, filepath.Join(dir, "ab12-light.png"), "png"),
		"light.svg": writeFile(t, filepath.Join(dir, "ab12-light.svg"), "svg"),
	}
	variants := []string{"dark", "light", "dark.svg", "light.svg"}
	r := row{
		Entry:    Entry{Name: "pipeline", Kind: "diagram", Source: "d2", Variants: variants},
		path:     files["dark"],
		vector:   files["dark.svg"],
		light:    files["light"],
		lightSVG: files["light.svg"],
	}

	t.Run("all four names", func(t *testing.T) {
		seen := map[string]string{}
		for _, v := range variants {
			got, ok := variantPath(r, v)
			if !ok {
				t.Fatalf("variant %q was refused although it is listed", v)
			}
			if want := files[v]; got != want {
				t.Fatalf("variant %q = %q, want %q", v, got, want)
			}
			seen[v] = got
		}
		distinct := map[string]bool{}
		for _, v := range variants {
			if distinct[seen[v]] {
				t.Fatalf("variant %q shares a file with another variant", v)
			}
			distinct[seen[v]] = true
		}
	})

	t.Run("variant missing from variants", func(t *testing.T) {
		darkOnly := r
		darkOnly.Variants = []string{"dark", "dark.svg"}
		for _, v := range []string{"light", "light.svg"} {
			if got, ok := variantPath(darkOnly, v); ok {
				t.Fatalf("unlisted variant %q resolved to %q", v, got)
			}
		}
		if _, ok := variantPath(darkOnly, "dark"); !ok {
			t.Fatalf("listed variant dark was refused")
		}
	})

	t.Run("unknown name", func(t *testing.T) {
		for _, v := range []string{"", "medium", "dark.webp", "DARK"} {
			if got, ok := variantPath(r, v); ok {
				t.Fatalf("unknown variant %q resolved to %q", v, got)
			}
		}
	})

	t.Run("no light sibling", func(t *testing.T) {
		plain := row{
			Entry: Entry{Variants: []string{"dark", "light"}},
			path:  filepath.Join(dir, "plain.png"),
		}
		if got, ok := variantPath(plain, "light"); ok {
			t.Fatalf("a row with no light file resolved light to %q", got)
		}
	})

	t.Run("EntryID", func(t *testing.T) {
		first, _, ok := allowedPath(files["dark"], []Root{{Path: dir}})
		if !ok {
			t.Fatalf("dark file refused")
		}
		second, _, ok := allowedPath(files["light"], []Root{{Path: dir}})
		if !ok {
			t.Fatalf("light file refused")
		}
		same := row{path: first}
		sameAgain := row{path: first}
		other := row{path: second}
		if got, want := mediaID(same.path), mediaID(sameAgain.path); got != want {
			t.Fatalf("rows with the same path got ids %q and %q", got, want)
		}
		if mediaID(same.path) == mediaID(other.path) {
			t.Fatalf("different paths share id %q", mediaID(same.path))
		}
		id := mediaID(first)
		if len(id) != 16 {
			t.Fatalf("id %q is not 16 hex digits", id)
		}
		if _, err := hex.DecodeString(id); err != nil {
			t.Fatalf("id %q is not hex: %v", id, err)
		}
	})
}

// mergeFixture is one run whose manifest carries a d2 diagram and a Read image,
// and whose transcript carries an upload path, one image of its own, and a
// second mention of the manifest's image — the collision the merge has to
// dedupe.
type mergeFixture struct {
	o                              Options
	root                           string
	manifest, transcript           string
	dark, darkSVG, light, lightSVG string
	shot, read, upload             string
	shotID, readID, uploadID       string
}

// newMergeFixture writes the fixture files and returns the run's Options plus
// the update ids the transcript source anchors on.
func newMergeFixture(t *testing.T) mergeFixture {
	t.Helper()
	root := t.TempDir()
	images := filepath.Join(root, "images")
	diagrams := filepath.Join(images, "diagrams")
	f := mergeFixture{root: root}
	f.dark = writeFile(t, filepath.Join(diagrams, "ab12-dark.png"), "dark-png")
	f.darkSVG = writeFile(t, filepath.Join(diagrams, "ab12-dark.svg"), "dark-svg")
	f.light = writeFile(t, filepath.Join(diagrams, "ab12-light.png"), "light-png")
	f.lightSVG = writeFile(t, filepath.Join(diagrams, "ab12-light.svg"), "light-svg")
	f.shot = writeFile(t, filepath.Join(images, "shot.png"), "shot-png")
	f.read = writeFile(t, filepath.Join(images, "read.png"), "read-png")
	f.upload = writeFile(t, filepath.Join(root, "uploads", "houston-1-pasted.png"), "upload-png")

	manifestDir := filepath.Join(root, "aeye")
	f.manifest = writeManifest(t, manifestDir, "pane",
		diagRow("pipeline", f.dark, f.darkSVG, "2026-12-10T10:00:03Z", 0),
		imageRow(f.shot, "aeye", "2026-12-10T10:00:05Z", 0),
		// aeye allows duplicate (path, mtime) lines, and they must list once
		imageRow(f.shot, "aeye", "2026-12-10T10:00:05Z", 0),
	)

	f.transcript = writeJSONL(t, filepath.Join(root, "claude.jsonl"),
		// the owner's upload, named in prose
		map[string]any{
			"type":      "user",
			"uuid":      "u-upload",
			"timestamp": "2026-12-10T10:00:01.000Z",
			"message": map[string]any{
				"role":    "user",
				"content": "does (" + f.upload + ") look right?",
			},
		},
		// an image only the transcript knows about
		map[string]any{
			"type":      "assistant",
			"timestamp": "2026-12-10T10:00:02.000Z",
			"message": map[string]any{
				"id":   "msg-read",
				"role": "assistant",
				"content": []any{map[string]any{
					"type":  "tool_use",
					"id":    "tool-read",
					"name":  "Read",
					"input": map[string]any{"file_path": f.read},
				}},
			},
		},
		// the manifest's own image, read again: the manifest row must win
		map[string]any{
			"type":      "assistant",
			"timestamp": "2026-12-10T10:00:04.000Z",
			"message": map[string]any{
				"id":   "msg-shot",
				"role": "assistant",
				"content": []any{map[string]any{
					"type":  "tool_use",
					"id":    "tool-shot",
					"name":  "Read",
					"input": map[string]any{"file_path": f.shot},
				}},
			},
		},
	)

	f.o = Options{
		IDs:         []string{"pane"},
		Session:     "sess-1",
		Worktree:    root,
		ManifestDir: manifestDir,
		Transcript:  f.transcript,
		Engine:      "claude",
		UploadRoots: []Root{{Path: filepath.Join(root, "uploads"), BasePrefix: "houston-"}},
	}

	// The anchors the merged entries must carry come from the reader's own
	// updates, so the test pins propagation, not a guessed id.
	for _, u := range readUpdates(t, f.transcript, "claude") {
		switch u.SessionUpdate {
		case chat.SessionUpdateToolCall:
			for _, loc := range u.Locations {
				switch loc.Path {
				case f.read:
					f.readID = u.ID
				case f.shot:
					f.shotID = u.ID
				}
			}
		case chat.SessionUpdateUserMessageChunk:
			if slices.Contains(imageTokens(updateText(u)), f.upload) {
				f.uploadID = u.ID
			}
		}
	}
	if f.readID == "" || f.shotID == "" || f.uploadID == "" {
		t.Fatalf("the fixture lost an update (read %q, shot %q, upload %q)", f.readID, f.shotID, f.uploadID)
	}
	return f
}

// entryNames is a listing's names in order, the shape most assertions want.
func entryNames(entries []Entry) []string {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names
}

func TestList(t *testing.T) {
	t.Run("merge", func(t *testing.T) {
		f := newMergeFixture(t)
		entries, err := List(f.o)
		if err != nil {
			t.Fatalf("List: %v", err)
		}

		want := []struct {
			name, kind, source, anchor string
			ts                         int64
			variants                   []string
			file                       string
		}{
			{"houston-1-pasted.png", "image", "upload", f.uploadID, unixMilli(t, "2026-12-10T10:00:01.000Z"), []string{"dark"}, f.upload},
			{"read.png", "image", "Read", f.readID, unixMilli(t, "2026-12-10T10:00:02.000Z"), []string{"dark"}, f.read},
			{"pipeline", "diagram", "d2", "", unixMilli(t, "2026-12-10T10:00:03Z"), []string{"dark", "dark.svg", "light", "light.svg"}, f.dark},
			{"shot.png", "image", "aeye", f.shotID, unixMilli(t, "2026-12-10T10:00:05Z"), []string{"dark"}, f.shot},
		}
		if len(entries) != len(want) {
			t.Fatalf("got %d entries %v, want %d", len(entries), entryNames(entries), len(want))
		}
		for i, w := range want {
			e := entries[i]
			if e.Name != w.name || e.Kind != w.kind || e.Source != w.source {
				t.Fatalf("entry %d = %q/%q/%q, want %q/%q/%q", i, e.Name, e.Kind, e.Source, w.name, w.kind, w.source)
			}
			if e.TS != w.ts {
				t.Fatalf("%s ts = %d, want %d", w.name, e.TS, w.ts)
			}
			// The manifest wins on a path collision and the transcript's
			// anchor is carried over onto it; the manifest's own ts stands.
			if e.Anchor != w.anchor {
				t.Fatalf("%s anchor = %q, want %q", w.name, e.Anchor, w.anchor)
			}
			if !slices.Equal(e.Variants, w.variants) {
				t.Fatalf("%s variants = %v, want %v", w.name, e.Variants, w.variants)
			}
			if want := mediaID(eval(t, w.file)); e.ID != want {
				t.Fatalf("%s id = %q, want mediaID of %q = %q", w.name, e.ID, w.file, want)
			}
		}

		// Ascending by TS, and every id distinct.
		seen := map[string]bool{}
		for i, e := range entries {
			if i > 0 && e.TS < entries[i-1].TS {
				t.Fatalf("entry %d (%s, ts %d) comes before ts %d", i, e.Name, e.TS, entries[i-1].TS)
			}
			if seen[e.ID] {
				t.Fatalf("id %q is listed twice", e.ID)
			}
			seen[e.ID] = true
		}

		// The manifest's duplicate line and the transcript's second mention of
		// the same file each list once.
		again, err := List(f.o)
		if err != nil {
			t.Fatalf("List again: %v", err)
		}
		if !slices.EqualFunc(again, entries, func(a, b Entry) bool { return a.ID == b.ID }) {
			t.Fatalf("a second pass listed %v, want %v", entryNames(again), entryNames(entries))
		}
	})

	t.Run("sources are independent", func(t *testing.T) {
		f := newMergeFixture(t)

		manifestOnly, err := List(Options{
			IDs:         f.o.IDs,
			ManifestDir: f.o.ManifestDir,
			Worktree:    f.o.Worktree,
		})
		if err != nil {
			t.Fatalf("List manifest only: %v", err)
		}
		if !slices.Equal(entryNames(manifestOnly), []string{"pipeline", "shot.png"}) {
			t.Fatalf("manifest only = %v, want [pipeline shot.png]", entryNames(manifestOnly))
		}
		for _, e := range manifestOnly {
			if e.Anchor != "" {
				t.Fatalf("%s carries anchor %q with no transcript", e.Name, e.Anchor)
			}
		}

		transcriptOnly, err := List(Options{
			Worktree:    f.o.Worktree,
			Transcript:  f.o.Transcript,
			Engine:      f.o.Engine,
			UploadRoots: f.o.UploadRoots,
		})
		if err != nil {
			t.Fatalf("List transcript only: %v", err)
		}
		if !slices.Equal(entryNames(transcriptOnly), []string{"houston-1-pasted.png", "read.png", "shot.png"}) {
			t.Fatalf("transcript only = %v", entryNames(transcriptOnly))
		}
	})

	t.Run("limit keeps the newest", func(t *testing.T) {
		f := newMergeFixture(t)
		for limit, want := range map[int][]string{
			0:  {"houston-1-pasted.png", "read.png", "pipeline", "shot.png"}, // the default cap
			-1: {"houston-1-pasted.png", "read.png", "pipeline", "shot.png"},
			1:  {"shot.png"},
			2:  {"pipeline", "shot.png"},
			3:  {"read.png", "pipeline", "shot.png"},
		} {
			o := f.o
			o.Limit = limit
			entries, err := List(o)
			if err != nil {
				t.Fatalf("List limit %d: %v", limit, err)
			}
			if !slices.Equal(entryNames(entries), want) {
				t.Fatalf("limit %d = %v, want %v", limit, entryNames(entries), want)
			}
		}
	})

	t.Run("unreadable sources", func(t *testing.T) {
		root := t.TempDir()
		gone := Options{
			ManifestDir: filepath.Join(t.TempDir(), "no-images"),
			Transcript:  filepath.Join(t.TempDir(), "gone.jsonl"),
			Engine:      "claude",
			Worktree:    root,
		}
		entries, err := List(gone)
		if err != nil {
			t.Fatalf("List of an unreadable run errored: %v", err)
		}
		if len(entries) != 0 {
			t.Fatalf("an unreadable run listed %v", entryNames(entries))
		}
		if entries == nil {
			t.Fatalf("an empty listing is nil, want an empty slice")
		}
		if entries, err := List(Options{}); err != nil || len(entries) != 0 {
			t.Fatalf("List(Options{}) = %v, %v; want an empty listing", entryNames(entries), err)
		}
	})
}

// captureLogs redirects the process logger into the returned buffer for the
// rest of the test, so a test can prove a read failure is reported instead of
// looking exactly like "this run has no media".
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// TestReadFailuresAreLogged pins the difference between an absent source (the
// normal case: quiet, and an empty listing) and one that exists but cannot be
// read (logged, still an empty listing).
func TestReadFailuresAreLogged(t *testing.T) {
	t.Run("manifest", func(t *testing.T) {
		dir := t.TempDir()
		// The manifest path exists but is a directory, so reading it fails with
		// something that is not fs.ErrNotExist.
		if err := os.MkdirAll(filepath.Join(dir, "pane.jsonl"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		logs := captureLogs(t)
		if rows := manifestRows(Options{ManifestDir: dir, IDs: []string{"pane"}}, []Root{{Path: dir}}); len(rows) != 0 {
			t.Fatalf("an unreadable manifest listed %+v", rows)
		}
		if !strings.Contains(logs.String(), "media manifest unreadable") {
			t.Fatalf("an unreadable manifest was not logged: %q", logs.String())
		}
	})

	t.Run("transcript", func(t *testing.T) {
		dir := t.TempDir()
		// A self-referencing symlink exists as a name but cannot be opened.
		transcript := filepath.Join(dir, "loop.jsonl")
		if err := os.Symlink("loop.jsonl", transcript); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		logs := captureLogs(t)
		o := Options{Worktree: dir, Transcript: transcript, Engine: "claude"}
		if rows := transcriptRows(o); len(rows) != 0 {
			t.Fatalf("an unreadable transcript listed %+v", rows)
		}
		if !strings.Contains(logs.String(), "media transcript unreadable") {
			t.Fatalf("an unreadable transcript was not logged: %q", logs.String())
		}
	})

	t.Run("absent sources are quiet", func(t *testing.T) {
		logs := captureLogs(t)
		gone := Options{
			ManifestDir: filepath.Join(t.TempDir(), "no-images"),
			Transcript:  filepath.Join(t.TempDir(), "gone.jsonl"),
			Engine:      "claude",
			Worktree:    t.TempDir(),
		}
		entries, err := List(gone)
		if err != nil || len(entries) != 0 {
			t.Fatalf("List of an absent run = %v, %v; want an empty listing", entryNames(entries), err)
		}
		if logs.Len() != 0 {
			t.Fatalf("an absent source logged %q", logs.String())
		}
	})
}

func TestResolve(t *testing.T) {
	f := newMergeFixture(t)
	entries, err := List(f.o)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	byName := make(map[string]Entry, len(entries))
	for _, e := range entries {
		byName[e.Name] = e
	}

	t.Run("four variants", func(t *testing.T) {
		diagram, ok := byName["pipeline"]
		if !ok {
			t.Fatalf("the diagram is not listed: %v", entryNames(entries))
		}
		want := map[string]struct {
			file    string
			content string
		}{
			"dark":      {f.dark, "dark-png"},
			"dark.svg":  {f.darkSVG, "dark-svg"},
			"light":     {f.light, "light-png"},
			"light.svg": {f.lightSVG, "light-svg"},
		}
		paths := map[string]bool{}
		for variant, w := range want {
			path, info, ok := Resolve(f.o, diagram.ID, variant)
			if !ok {
				t.Fatalf("variant %q was refused although it is listed", variant)
			}
			if path != eval(t, w.file) {
				t.Fatalf("variant %q = %q, want %q", variant, path, w.file)
			}
			// The identity handed out is the file at that path: the comparison a
			// serving caller makes against the descriptor it opens.
			admitted, err := os.Lstat(path)
			if err != nil {
				t.Fatalf("lstat %q: %v", path, err)
			}
			if !os.SameFile(info, admitted) {
				t.Fatalf("variant %q resolved to an identity other than %q", variant, path)
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %q: %v", path, err)
			}
			if string(body) != w.content {
				t.Fatalf("variant %q served %q, want %q", variant, body, w.content)
			}
			paths[path] = true
		}
		if len(paths) != 4 {
			t.Fatalf("the four variants resolved to %d files, want 4", len(paths))
		}
		// light is its own file, not a fallback to the dark render
		light, _, _ := Resolve(f.o, diagram.ID, "light")
		dark, _, _ := Resolve(f.o, diagram.ID, "dark")
		if light == dark {
			t.Fatalf("light resolved to the dark file %q", dark)
		}
		body, err := os.ReadFile(light)
		if err != nil {
			t.Fatalf("read light: %v", err)
		}
		if string(body) != "light-png" {
			t.Fatalf("light served %q, want the -light.png bytes", body)
		}
	})

	t.Run("plain image", func(t *testing.T) {
		shot, ok := byName["shot.png"]
		if !ok {
			t.Fatalf("the manifest image is not listed")
		}
		path, admitted, ok := Resolve(f.o, shot.ID, "dark")
		if !ok || path != eval(t, f.shot) {
			t.Fatalf("dark = %q, %v; want %q", path, ok, f.shot)
		}
		admittedStat, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("lstat %q: %v", path, err)
		}
		if !os.SameFile(admitted, admittedStat) {
			t.Fatalf("dark resolved to an identity other than %q", path)
		}
		for _, variant := range []string{"light", "light.svg", "dark.svg"} {
			if got, _, ok := Resolve(f.o, shot.ID, variant); ok {
				t.Fatalf("a non-diagram served variant %q as %q", variant, got)
			}
		}
	})

	t.Run("unlisted variant", func(t *testing.T) {
		diagram, ok := byName["pipeline"]
		if !ok {
			t.Fatalf("the diagram is not listed")
		}
		for _, variant := range []string{"", "medium", "DARK", "dark.webp"} {
			if got, _, ok := Resolve(f.o, diagram.ID, variant); ok {
				t.Fatalf("unlisted variant %q resolved to %q", variant, got)
			}
		}
	})

	t.Run("unlisted id", func(t *testing.T) {
		outside := writeFile(t, filepath.Join(t.TempDir(), "elsewhere.png"), "png")
		ids := []string{"", "0123456789abcdef", mediaID(eval(t, outside))}
		for _, id := range ids {
			if got, _, ok := Resolve(f.o, id, "dark"); ok {
				t.Fatalf("unlisted id %q resolved to %q", id, got)
			}
		}
	})

	t.Run("limited entry is not resolvable", func(t *testing.T) {
		o := f.o
		o.Limit = 1
		upload, ok := byName["houston-1-pasted.png"]
		if !ok {
			t.Fatalf("the upload is not listed")
		}
		if got, _, ok := Resolve(o, upload.ID, "dark"); ok {
			t.Fatalf("an entry older than the cap resolved to %q", got)
		}
	})
}
