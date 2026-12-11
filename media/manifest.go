package media

// The aeye manifest source. aeye (the owner's capture adapter) appends one JSON
// object per line to <images dir>/<key>.jsonl, where <key> is the tmux pane's
// "<server pid>-<pane id>" when it ran inside tmux, a bare pane id in the legacy
// form, or the engine session id otherwise. Alongside the manifest aeye writes
// <key>.owner (the owning session id) and <key>.ownerpid (the capturing agent's
// pid), which is how a manifest left behind by a recycled pane is told apart
// from this run's.
//
// This file owns exactly that: which key's manifest belongs to this run, which
// rows may be listed, and how a row becomes a row. The variant table itself is
// media.go's (variantPath), and containment is allowedPath's, so the manifest
// half of the merge judges a file the same way the transcript half does.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// manifestLayout is aeye's own timestamp form: a numeric ±hhmm offset without
// the RFC 3339 colon (2026-12-11T13:05:02+0200). Real manifests carry both this
// and RFC 3339 with Z, so both are tried before falling back to mtime.
const manifestLayout = "2006-01-02T15:04:05-0700"

// diagramVariants is the fixed variant order of a diagram row: the raster pair
// first, then the vectors, each in dark → light order.
var diagramVariants = []string{"dark", "dark.svg", "light", "light.svg"}

// manifestRow is one line of a manifest. Fields the merge does not need are not
// declared, and ts/mtime stay raw so a numeric ts (or a string mtime) costs one
// row's timestamp instead of the whole line: a manifest is append-only output of
// an external tool, and a consumer that drops a line on a shape surprise loses
// the image it names.
type manifestRow struct {
	Type   string          `json:"type"`
	Path   string          `json:"path"`
	Source string          `json:"source"`
	TS     json.RawMessage `json:"ts"`
	Mtime  json.RawMessage `json:"mtime"`
	Name   string          `json:"name"`
	Vector string          `json:"vector"`
}

// manifestRows returns the manifest half of a run's listing: rows of the first
// key in o.IDs whose manifest exists and whose owner check passes. The search
// stops at that key, so a run with both a "<server>-<pane>" and a bare "<pane>"
// manifest reads the pane's current one and not the legacy one behind it.
//
// A key that has no manifest, or one another pane owns, is skipped and the next
// key is tried; when none is accepted the source contributes nothing, and the
// transcript source still does. A manifest that exists but cannot be read is
// logged (an absent one is the normal case) and skipped the same way: the
// gallery must never fail because a source is unreadable.
func manifestRows(o Options, rs []Root) []row {
	if o.ManifestDir == "" {
		return nil
	}
	for _, key := range o.IDs {
		if key == "" {
			continue
		}
		path := filepath.Join(o.ManifestDir, key+".jsonl")
		data, err := os.ReadFile(path) //nolint:gosec // the images dir comes from startup config and key from the run, never from a request path
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				// "no media" and "the manifest could not be read" stay
				// different things: one is quiet, the other is not.
				slog.Warn("media manifest unreadable", "path", path, "err", err)
			}
			continue // no manifest under this key, try the next
		}
		if !ownerOK(o.ManifestDir, key, o.Session) {
			continue // a recycled pane's manifest, try the next
		}
		return rowsFromManifest(data, path, rs)
	}
	return nil
}

// rowsFromManifest parses manifest bytes into rows. A blank or malformed line is
// skipped (aeye's contract: consumers tolerate unknown rows), as is a row whose
// type is not "image" and a row whose path may not be listed. manifestPath is
// the file the bytes came from, the last-resort timestamp of a row that carries
// none.
func rowsFromManifest(data []byte, manifestPath string, rs []Root) []row {
	rows := make([]row, 0, 8)
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m manifestRow
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			continue
		}
		if r, ok := rowFromManifest(m, manifestPath, rs); ok {
			rows = append(rows, r)
		}
	}
	return rows
}

// rowFromManifest turns one parsed manifest row into a row, or reports false
// when it may not be listed: a non-image row, a path that is not an image
// extension, or a path allowedPath refuses (missing, not a regular file, or
// outside every root). manifestPath is the manifest's own file, the timestamp
// fallback of a row with neither ts nor mtime.
func rowFromManifest(m manifestRow, manifestPath string, rs []Root) (row, bool) {
	if m.Type != "image" {
		return row{}, false
	}
	if m.Path == "" || !isImageExt(m.Path) {
		return row{}, false
	}
	ts := manifestTS(m, manifestPath)
	if m.Source == "d2" {
		return diagramRow(m, ts, rs)
	}
	resolved, _, ok := allowedPath(m.Path, rs)
	if !ok {
		return row{}, false
	}
	return row{
		Entry: Entry{
			ID:       mediaID(resolved),
			Name:     filepath.Base(resolved),
			Kind:     "image",
			Source:   m.Source,
			TS:       ts,
			Variants: []string{"dark"},
		},
		path: resolved,
	}, true
}

// diagramRow builds a diagram row from a d2 row: the row's name, and the
// variants whose files pass allowedPath. Every variant is resolved here and
// stored resolved, the light pair included: the light siblings are looked up
// from the resolved dark files, so a manifest whose dark path is a symlink (or
// otherwise spelled differently from where the render lives) still offers the
// light files sitting next to it, and a listed light variant is always a file
// that will be served.
//
// The resolved dark raster is required: a diagram with no thumbnail has no row
// (row.path is never empty, the invariant rowsFor's dedupe relies on), and the
// vectors are variants of it.
func diagramRow(m manifestRow, ts int64, rs []Root) (row, bool) {
	dark, _, ok := allowedPath(m.Path, rs)
	if !ok {
		return row{}, false
	}
	r := row{path: dark}
	if m.Vector != "" && isImageExt(m.Vector) {
		r.vector, _, _ = allowedPath(m.Vector, rs)
	}
	r.light = lightVariant(dark, rs)
	r.lightSVG = lightVariant(r.vector, rs)

	// A light variant is only a variant of a pair: lightVariant already refuses
	// a dark file whose name has no -dark. marker, so it is only ever set when
	// the dark sibling it is rewritten from is listed too.
	files := map[string]string{
		"dark":      r.path,
		"dark.svg":  r.vector,
		"light":     r.light,
		"light.svg": r.lightSVG,
	}
	variants := make([]string, 0, len(diagramVariants))
	for _, variant := range diagramVariants {
		if files[variant] != "" {
			variants = append(variants, variant)
		}
	}

	name := m.Name
	if name == "" {
		name = filepath.Base(m.Path)
	}
	r.Entry = Entry{
		ID:       mediaID(dark),
		Name:     name,
		Kind:     "diagram",
		Source:   m.Source,
		TS:       ts,
		Variants: variants,
	}
	return r, true
}

// lightVariant returns the resolved -light. sibling of a resolved dark file, or
// "" when the name has no -dark. marker, the rewritten name is not an image
// extension, or allowedPath refuses it (absent, or outside every root).
func lightVariant(dark string, rs []Root) string {
	light, ok := lightPath(dark)
	if !ok || !isImageExt(light) {
		return ""
	}
	resolved, _, ok := allowedPath(light, rs)
	if !ok {
		return ""
	}
	return resolved
}

// manifestTS is a row's timestamp in unix ms: its parsed ts, else its mtime
// (epoch seconds) scaled to ms, else the manifest file's own mtime. A row never
// lands at TS 0 unless there is nothing left to read, so it is not placed before
// the whole thread.
func manifestTS(m manifestRow, manifestPath string) int64 {
	if s, ok := rawString(m.TS); ok {
		for _, layout := range []string{time.RFC3339Nano, manifestLayout} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UnixMilli()
			}
		}
	}
	if secs, ok := rawFloat(m.Mtime); ok {
		return int64(secs * 1000)
	}
	if manifestPath != "" {
		if info, err := os.Stat(manifestPath); err == nil {
			return info.ModTime().UnixMilli()
		}
	}
	return 0
}

// ownerOK reports whether <dir>/<key>.jsonl belongs to session. An absent (or
// empty) .owner means nobody claimed it, and the session's own id matches it
// directly. Otherwise it is another pane's manifest — unless its .ownerpid names
// a process that is still running, which is aeye's owner_live rule: a nested
// agent appends its captures to the parent pane's manifest, and that manifest is
// legitimately the nested run's too.
func ownerOK(dir, key, session string) bool {
	owner := readTrimmed(filepath.Join(dir, key+".owner"))
	if owner == "" {
		return true
	}
	if session != "" && owner == session {
		return true
	}
	fields := strings.Fields(readTrimmed(filepath.Join(dir, key+".ownerpid")))
	if len(fields) == 0 {
		return false
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 {
		return false
	}
	return pidAlive(pid)
}

// pidAlive reports whether pid names a running process: signal 0 is delivered
// to nobody and only reports existence, so it is the cheapest liveness check
// there is. EPERM means the process exists and belongs to somebody else — which
// is still alive, and still the owner's.
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// readTrimmed reads a small sidecar file and returns its trimmed content; any
// error (absent, unreadable) is the empty string, which every caller treats as
// "nothing here".
func readTrimmed(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // a sidecar under the images dir houston resolved at startup, not a request path
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// isImageExt reports whether p's extension is one houston lists and serves
// (imageExts), compared case-insensitively.
func isImageExt(p string) bool {
	return slices.Contains(imageExts, strings.ToLower(strings.TrimPrefix(filepath.Ext(p), ".")))
}

// rawString decodes a raw JSON string; ok is false for anything else, including
// an absent field.
func rawString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// rawFloat decodes a raw JSON number, or a string holding one; ok is false for
// anything else, including an absent field.
func rawFloat(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return f, true
	}
	s, ok := rawString(raw)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, false
	}
	return f, true
}
