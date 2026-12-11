package media

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/noamsto/houston/chat"
)

// transcriptRows returns the image rows one run's chat transcript contributes
// to List: the images a tool call read, and the images the owner attached by
// naming their path in a prompt.
//
// The transcript is optional and its reader is too: an empty Transcript, or an
// engine chat.For does not know (codex, cursor, amp — the hub still answers
// Transcript for their hook sessions) contributes nothing rather than failing
// the listing. A read error is the same kind of silence, and is logged unless
// the transcript is merely absent: a transcript houston cannot parse must not
// take the manifest half of the gallery down with it, but "this run has no
// media" and "the transcript could not be read" must stay distinguishable.
//
// Two shapes are picked out of the replayed updates:
//
//   - a tool_call (not tool_call_update — the same call would otherwise list
//     twice) whose Locations[].Path is an absolute path with an image
//     extension: Source is Meta["tool"], the tool name, else "tool";
//   - a user_message_chunk whose text names an absolute image path: an upload,
//     Source "upload". Claude's own image blocks render as the bare text
//     "[image]" (joinTextBlocks, piText), so an attachment with no path lists
//     nothing.
//
// Both anchor on the update's ID, so Chat can place the thumbnail next to the
// row that carried it. An update whose TS is 0 (the readers' "unparseable"
// value) falls back to the transcript file's own mtime, the way a manifest row
// without a usable ts falls back to its file — an entry is never placed before
// the whole thread.
//
// Every path goes through allowedPath, so a relative path, a path outside the
// roots, and a symlink that leaves one are dropped here, before they can reach
// a listing. A path the transcript mentions twice is listed once, at its first
// mention; the merged List dedupes this source against the manifest's the same
// way, by the resolved path Entry.ID is hashed from.
func transcriptRows(o Options) []row {
	r := chat.For(o.Engine)
	if r == nil || o.Transcript == "" {
		return nil
	}
	updates, _, _, err := r.Read(o.Transcript, chat.Cursor{})
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("media transcript unreadable", "path", o.Transcript, "err", err)
		}
		return nil
	}

	rs := roots(o)
	fallback := transcriptMTime(o.Transcript)
	seen := make(map[string]bool)
	rows := make([]row, 0, len(updates))

	add := func(p, source, anchor string, ts int64) {
		if p == "" || !filepath.IsAbs(p) || !hasImageExt(p) {
			return
		}
		resolved, _, ok := allowedPath(p, rs)
		if !ok || seen[resolved] {
			return
		}
		seen[resolved] = true
		if ts == 0 {
			ts = fallback
		}
		rows = append(rows, row{
			Entry: Entry{
				ID:       mediaID(resolved),
				Name:     filepath.Base(resolved),
				Kind:     "image",
				Source:   source,
				TS:       ts,
				Anchor:   anchor,
				Variants: []string{"dark"},
			},
			path: resolved,
		})
	}

	for _, u := range updates {
		switch u.SessionUpdate {
		case chat.SessionUpdateToolCall:
			source := "tool"
			if name, ok := u.Meta["tool"].(string); ok && name != "" {
				source = name
			}
			for _, loc := range u.Locations {
				add(loc.Path, source, u.ID, u.TS)
			}
		case chat.SessionUpdateUserMessageChunk:
			for _, tok := range imageTokens(updateText(u)) {
				add(tok, "upload", u.ID, u.TS)
			}
		}
	}
	return rows
}

// transcriptMTime is the fallback TS of a transcript entry: the transcript
// file's own mtime in unix ms, 0 when it cannot be read (the listing is then
// already empty, so the value is only ever a last resort).
func transcriptMTime(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.ModTime().UnixMilli()
}

// hasImageExt reports whether p ends in one of imageExts, case-insensitively
// ("/x/Shot.PNG" is a png; "/x/shot.png.bak" is not).
func hasImageExt(p string) bool {
	ext := filepath.Ext(p)
	if ext == "" {
		return false
	}
	return slices.Contains(imageExts, strings.ToLower(strings.TrimPrefix(ext, ".")))
}

// imageTokens returns the absolute image paths named in one message's text.
// Words are split on whitespace and stripped of the punctuation a sentence or a
// quoted path puts around them ("see (/tmp/houston-1.png)."), so a path the
// owner typed in prose is found the way one pasted alone is.
func imageTokens(text string) []string {
	if text == "" {
		return nil
	}
	const sentencePunct = `"'` + "`" + `()[]{}<>,;:!?.`
	var out []string
	for field := range strings.FieldsSeq(text) {
		tok := strings.Trim(field, sentencePunct)
		if filepath.IsAbs(tok) && hasImageExt(tok) {
			out = append(out, tok)
		}
	}
	return out
}

// updateText joins an update's text content blocks. Tool results and diffs
// carry no text block here, and they are not uploads either.
func updateText(u chat.Update) string {
	var b strings.Builder
	for _, c := range u.Content {
		if c.Content == nil || c.Content.Type != "text" || c.Content.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(c.Content.Text)
	}
	return b.String()
}
