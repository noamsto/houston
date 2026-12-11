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
// transcript source still does.
func manifestRows(o Options, rs []Root) []row {
	if o.ManifestDir == "" {
		return nil
	}
	for _, key := range o.IDs {
		if key == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(o.ManifestDir, key+".jsonl")) //nolint:gosec // the images dir comes from startup config and key from the run, never from a request path
		if err != nil {
			continue // no manifest under this key, try the next
		}
		if !ownerOK(o.ManifestDir, key, o.Session) {
			continue // a recycled pane's manifest, try the next
		}
		return rowsFromManifest(data, rs)
	}
	return nil
}

// rowsFromManifest parses manifest bytes into rows. A blank or malformed line is
// skipped (aeye's contract: consumers tolerate unknown rows), as is a row whose
// type is not "image" and a row whose path may not be listed.
func rowsFromManifest(data []byte, rs []Root) []row {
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
		if r, ok := rowFromManifest(m, rs); ok {
			rows = append(rows, r)
		}
	}
	return rows
}

// rowFromManifest turns one parsed manifest row into a row, or reports false
// when it may not be listed: a non-image row, a path that is not an image
// extension, or a path allowedPath refuses (missing, not a regular file, or
// outside every root).
func rowFromManifest(m manifestRow, rs []Root) (row, bool) {
	if m.Type != "image" {
		return row{}, false
	}
	if m.Path == "" || !isImageExt(m.Path) {
		return row{}, false
	}
	ts := manifestTS(m)
	if m.Source == "d2" {
		return diagramRow(m, ts, rs)
	}
	resolved, ok := allowedPath(m.Path, rs)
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
// variants whose files pass allowedPath. The stored path and vector are the
// resolved dark files, so LightPath's rewrites land in the same (resolved)
// directory the dark file was admitted from.
func diagramRow(m manifestRow, ts int64, rs []Root) (row, bool) {
	probe := row{Entry: Entry{Variants: diagramVariants}, path: m.Path, vector: m.Vector}
	files := make(map[string]string, len(diagramVariants))
	for _, variant := range diagramVariants {
		p, ok := variantPath(probe, variant)
		if !ok || !isImageExt(p) {
			continue
		}
		resolved, ok := allowedPath(p, rs)
		if !ok {
			continue
		}
		files[variant] = resolved
	}
	// A light variant is only a variant of a pair: without its dark sibling
	// there is no file the table could rewrite, and no name to list.
	if _, ok := files["dark"]; !ok {
		delete(files, "light")
	}
	if _, ok := files["dark.svg"]; !ok {
		delete(files, "light.svg")
	}
	if len(files) == 0 {
		return row{}, false
	}

	variants := make([]string, 0, len(files))
	for _, variant := range diagramVariants {
		if _, ok := files[variant]; ok {
			variants = append(variants, variant)
		}
	}
	name := m.Name
	if name == "" {
		name = filepath.Base(m.Path)
	}
	r := row{
		Entry: Entry{
			ID:       mediaID(files[variants[0]]),
			Name:     name,
			Kind:     "diagram",
			Source:   m.Source,
			TS:       ts,
			Variants: variants,
		},
		path:   files["dark"],
		vector: files["dark.svg"],
	}
	return r, true
}

// manifestTS is a row's timestamp in unix ms: its parsed ts, else its mtime
// (epoch seconds) scaled to ms, so a row never lands at TS 0 and before the
// whole thread.
func manifestTS(m manifestRow) int64 {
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
