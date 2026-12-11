// Package media merges a run's media sources — the aeye image manifest and the
// chat transcript — into one list of Entries, keeps every path it lists inside
// an allowed root, and maps a variant name to the one file that serves it.
//
// The package imports only the standard library and houston's chat readers: the
// HTTP layer marshals what List returns and opens the file that Resolve names,
// so the whole of the media policy (which paths are servable, which file a
// variant means) lives here and is testable without a server.
//
// Serving is the security boundary: a path that does not resolve to a regular
// file under an allowed root is never listed, and Resolve rebuilds the same
// list, so a client-supplied path never reaches the filesystem.
package media

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Root is one allowed root. BasePrefix, when non-empty, must prefix the base
// name of a path under it, so the temp root admits only houston's own uploads
// (/tmp/houston-*) and not the whole of /tmp. An empty Path is skipped by roots.
type Root struct {
	Path       string
	BasePrefix string // prefix "" means the whole tree
}

// Options names one run's media inputs. Every source is optional: an empty
// ManifestDir or Transcript simply contributes nothing.
type Options struct {
	IDs         []string // "<server>-<pane>", "<pane>", Run.Session, Run.CrewSession if different
	Session     string   // Run.Session; .owner equality uses only this
	Worktree    string
	ManifestDir string // Server.mediaDir; "" skips the manifest
	Transcript  string // from Hub.Transcript
	Engine      string // chat.For key, from Hub.Transcript
	UploadRoots []Root // {"/tmp","houston-"}, {attachDir,""}
	Limit       int    // 0 → 200 newest
}

// Entry is one listed file, as it goes over the wire. It carries no path and no
// URL: the raw path lives in row, and the client composes the URL from the run
// id it already holds. ID is hex(sha256(resolved path))[:16]; see mediaID.
type Entry struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`             // "diagram" | "image"
	Source   string   `json:"source"`           // manifest source, Meta["tool"], or "upload"
	TS       int64    `json:"ts"`               // unix ms
	Anchor   string   `json:"anchor,omitempty"` // chat.Update.ID
	Variants []string `json:"variants"`         // subset of dark, light, dark.svg, light.svg
}

// row is an Entry's raw source. The manifest's files live here and never on the
// wire: they are the files the variant table maps onto.
//
// All four are resolved (symlink-free) paths handed out by allowedPath at the
// time the row was built, so a light variant is judged in the directory its
// resolved dark sibling actually lives in — not in the unresolved name the
// manifest happened to spell.
type row struct {
	Entry
	path     string // the source file (the -dark.png of a diagram)
	vector   string // the diagram's SVG vector, "" when there is none
	light    string // the diagram's -light.png, "" when there is none
	lightSVG string // the diagram's -light.svg, "" when there is none
}

// imageExts are the extensions houston lists and serves. It is also the
// extension → Content-Type allowlist of the serving step. The manifest and
// transcript sources consume it; this one list owns the rule.
var imageExts = []string{"png", "jpg", "jpeg", "gif", "webp", "bmp", "svg"}

// roots returns the allowed roots of o, in the order they are checked: the
// images dir, the run's upload roots, then its worktree. Empty paths are
// skipped, so an unknown manifest dir or worktree contributes no root.
func roots(o Options) []Root {
	rs := make([]Root, 0, len(o.UploadRoots)+2)
	add := func(r Root) {
		if r.Path != "" {
			rs = append(rs, r)
		}
	}
	add(Root{Path: o.ManifestDir})
	for _, r := range o.UploadRoots {
		add(r)
	}
	add(Root{Path: o.Worktree})
	return rs
}

// allowedPath resolves p and reports whether it is a regular file inside one of
// rs. The resolved (symlink-free, absolute) path is what gets listed, served and
// hashed into Entry.ID, so listing and serving share one judgement.
//
// Both sides are resolved with EvalSymlinks, so a symlink that leaves a root is
// refused even when the manifest lists it, and macOS's /tmp → /private/tmp does
// not split an upload from its root. Containment is filepath.Rel, which refuses
// an escape as ".." or "../…"; a directory is not a regular file, and a root that
// does not exist admits nothing.
//
// info is the file that was admitted, identity and all: the caller that opens
// path can compare it with the descriptor's own stat (os.SameFile) and prove the
// bytes it holds are the file this judgement admitted. That is what closes the
// window in which an intermediate directory of path is swapped for a symlink
// leaving the roots: the name still resolves, but to another inode.
func allowedPath(p string, rs []Root) (resolved string, info os.FileInfo, ok bool) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", nil, false
	}
	resolved, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", nil, false
	}
	for _, r := range rs {
		root, err := filepath.EvalSymlinks(r.Path)
		if err != nil {
			continue // a root that does not resolve admits nothing
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil {
			continue
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		if r.BasePrefix != "" && !strings.HasPrefix(filepath.Base(resolved), r.BasePrefix) {
			continue
		}
		info, err := os.Lstat(resolved)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		return resolved, info, true
	}
	return "", nil, false
}

// variantPath maps one listed variant of r to its file. The table is fixed:
//
//	dark      → r.path      (the -dark.png)
//	dark.svg  → r.vector    (the -dark.svg)
//	light     → r.light     (the -light.png)
//	light.svg → r.lightSVG  (the -light.svg)
//
// ok is false when the variant is not listed on r, and false when the field is
// empty — never a silent fallback to the dark file. The light fields are filled
// by diagramRow from lightPath of the resolved dark files, so the same judgement
// that listed a variant is the one that produces its path.
func variantPath(r row, variant string) (path string, ok bool) {
	if !slices.Contains(r.Variants, variant) {
		return "", false
	}
	switch variant {
	case "dark":
		path = r.path
	case "dark.svg":
		path = r.vector
	case "light":
		path = r.light
	case "light.svg":
		path = r.lightSVG
	default:
		return "", false
	}
	if path == "" {
		return "", false
	}
	return path, true
}

// lightPath rewrites a content-addressed diagram render's -dark. marker to
// -light. in its base name, keeping the directory. ok is false when there is no
// marker, because that name has no light sibling.
func lightPath(p string) (string, bool) {
	const radix = "-dark."
	if p == "" {
		return "", false
	}
	dir, base := filepath.Split(p)
	i := strings.LastIndex(base, radix)
	if i < 0 {
		return "", false
	}
	return dir + base[:i] + "-light." + base[i+len(radix):], true
}

// defaultLimit is the newest-N cap of a listing when Options.Limit does not ask
// for another one.
const defaultLimit = 200

// List returns the merged media listing of one run, oldest first: the rows of
// the aeye manifest and of the chat transcript, deduped by resolved path (the
// manifest wins, the transcript contributes its Anchor), sorted by TS ascending
// and capped to the newest o.Limit (defaultLimit when it is 0).
//
// It never fails on an unreadable source: a manifest that is absent or owned by
// another pane, and a transcript that is missing or unparseable, each contribute
// nothing, so a run with no media gets an empty listing rather than an error.
// The error result exists for the caller's symmetry with the serving step; there
// is no failure List could report.
func List(o Options) ([]Entry, error) {
	return entriesOf(rowsFor(o)), nil
}

// Resolve returns the absolute path of one listed entry's variant file. It
// rebuilds the same listing List returns and finds the entry whose ID matches,
// so a client-supplied path never reaches the filesystem, and an id that is not
// listed for this run, or a variant that entry does not list, is ok=false.
//
// The file is judged again at this point of use (allowedPath over the run's
// roots): a path that has become a symlink leaving them, or is no longer a
// regular file, is refused rather than opened.
//
// info is the file that judgement admitted, so a caller that opens path can
// compare it with the descriptor's own stat (os.SameFile) before serving: a
// swap between this resolve and that open — of the final component or of an
// intermediate directory — then opens a different inode and is refused. Callers
// treat info as read-only: only os.SameFile compares it.
func Resolve(o Options, id, variant string) (path string, info os.FileInfo, ok bool) {
	if id == "" {
		return "", nil, false
	}
	return resolveRows(rowsFor(o), roots(o), id, variant)
}

// rowsFor is the merged listing before it is projected: manifest rows, then
// transcript rows, deduped by resolved path, oldest first, capped.
func rowsFor(o Options) []row {
	sources := manifestRows(o, roots(o))
	rows := make([]row, 0, len(sources))
	index := make(map[string]int, len(sources))
	add := func(r row) {
		if r.path == "" {
			return
		}
		if i, dup := index[r.path]; dup {
			// A duplicate manifest line names a file already listed; the
			// transcript's row for a manifest path only contributes its anchor.
			if rows[i].Anchor == "" {
				rows[i].Anchor = r.Anchor
			}
			return
		}
		index[r.path] = len(rows)
		rows = append(rows, r)
	}
	for _, r := range sources {
		add(r)
	}
	for _, r := range transcriptRows(o) {
		add(r)
	}

	// Oldest first. The sort is stable, so rows with the same TS keep the
	// source order — the manifest's row before the transcript's.
	slices.SortStableFunc(rows, func(a, b row) int {
		switch {
		case a.TS < b.TS:
			return -1
		case a.TS > b.TS:
			return 1
		}
		return 0
	})

	limit := o.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if len(rows) > limit {
		rows = rows[len(rows)-limit:] // the newest are kept
	}
	return rows
}

// entriesOf projects rows to the wire form. Each Variants slice is cloned, so
// the caller cannot reach into a cached row.
func entriesOf(rows []row) []Entry {
	entries := make([]Entry, 0, len(rows))
	for _, r := range rows {
		e := r.Entry
		e.Variants = slices.Clone(r.Variants)
		entries = append(entries, e)
	}
	return entries
}

// resolveRows finds id among rows and maps variant onto its file. rs are the
// roots the path is judged against once more, and info is the file that
// judgement admitted.
func resolveRows(rows []row, rs []Root, id, variant string) (string, os.FileInfo, bool) {
	for _, r := range rows {
		if r.ID != id {
			continue
		}
		p, ok := variantPath(r, variant)
		if !ok || !isImageExt(p) {
			return "", nil, false
		}
		resolved, info, ok := allowedPath(p, rs)
		if !ok {
			return "", nil, false
		}
		return resolved, info, true
	}
	return "", nil, false
}

// mediaID is Entry.ID: the first 16 hex digits of sha256 over the resolved path,
// so the same file has the same id whichever source listed it, and a listing
// fetch and a file fetch agree on the id. Callers pass the path allowedPath
// returned.
func mediaID(resolved string) string {
	sum := sha256.Sum256([]byte(resolved))
	return hex.EncodeToString(sum[:])[:16]
}
