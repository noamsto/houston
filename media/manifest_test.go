package media

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeManifest writes dir/<key>.jsonl holding lines, and returns its path. The
// lines are the file's content verbatim, one per line.
func writeManifest(t *testing.T, dir, key string, lines ...string) string {
	t.Helper()
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return writeFile(t, filepath.Join(dir, key+".jsonl"), b.String())
}

// writeSidecar writes dir/<key><suffix> (the .owner and .ownerpid files).
func writeSidecar(t *testing.T, dir, key, suffix, content string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, key+suffix), content)
}

// deadPID returns the pid of a process that has already exited, so a liveness
// check on it must say "not running". The process is spawned and reaped inside
// the test, so its pid is ours and never a live system process.
func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start a helper process: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Skipf("helper process did not exit cleanly: %v", err)
	}
	return pid
}

// imageRow is one manifest line for a raster image under the images dir.
func imageRow(path, source, ts string, mtime int64) string {
	return `{"type":"image","path":` + strconv.Quote(path) +
		`,"source":` + strconv.Quote(source) +
		`,"ts":` + strconv.Quote(ts) +
		`,"mtime":` + strconv.FormatInt(mtime, 10) + `}`
}

// diagRow is one manifest line for a d2 diagram render.
func diagRow(name, path, vector, ts string, mtime int64) string {
	return `{"type":"image","path":` + strconv.Quote(path) +
		`,"source":"d2","ts":` + strconv.Quote(ts) +
		`,"mtime":` + strconv.FormatInt(mtime, 10) +
		`,"name":` + strconv.Quote(name) +
		`,"vector":` + strconv.Quote(vector) + `}`
}

func TestManifestTS(t *testing.T) {
	dir := t.TempDir()
	offset := writeFile(t, filepath.Join(dir, "offset.png"), "png")
	nano := writeFile(t, filepath.Join(dir, "nano.png"), "png")
	fallback := writeFile(t, filepath.Join(dir, "fallback.png"), "png")

	writeManifest(t, dir, "pane",
		imageRow(offset, "Read", "2026-12-11T13:05:02+0200", 1700000000),
		imageRow(nano, "Read", "2026-12-10T09:14:49.684Z", 1700000000),
		imageRow(fallback, "Read", "not a timestamp", 1765000000),
	)

	rows := manifestRows(Options{ManifestDir: dir, IDs: []string{"pane"}}, []Root{{Path: dir}})
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3: %+v", len(rows), rows)
	}

	t.Run("numeric offset", func(t *testing.T) {
		want := time.Date(2026, 12, 11, 13, 5, 2, 0, time.FixedZone("", 2*60*60)).UnixMilli()
		if got := rows[0].TS; got != want {
			t.Fatalf("ts = %d, want %d (non-zero)", got, want)
		}
	})

	t.Run("fractional Z", func(t *testing.T) {
		want := time.Date(2026, 12, 10, 9, 14, 49, 684000000, time.UTC).UnixMilli()
		if got := rows[1].TS; got != want {
			t.Fatalf("ts = %d, want %d (non-zero)", got, want)
		}
	})

	t.Run("unparseable falls back to mtime", func(t *testing.T) {
		want := int64(1765000000) * 1000
		if got := rows[2].TS; got != want {
			t.Fatalf("ts = %d, want mtime*1000 = %d", got, want)
		}
	})

	t.Run("empty ts and no mtime", func(t *testing.T) {
		got := manifestTS(manifestRow{}, "")
		if got != 0 {
			t.Fatalf("ts = %d, want 0 with no manifest file to stat", got)
		}
	})

	t.Run("no ts and no mtime falls back to the manifest mtime", func(t *testing.T) {
		dir := t.TempDir()
		shot := writeFile(t, filepath.Join(dir, "shot.png"), "png")
		manifest := writeManifest(t, dir, "pane",
			`{"type":"image","path":`+strconv.Quote(shot)+`,"source":"Read","ts":""}`)
		stamp := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
		if err := os.Chtimes(manifest, stamp, stamp); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
		rows := manifestRows(Options{ManifestDir: dir, IDs: []string{"pane"}}, []Root{{Path: dir}})
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		if got, want := rows[0].TS, stamp.UnixMilli(); got != want {
			t.Fatalf("ts = %d, want the manifest's own mtime %d (never 0)", got, want)
		}
	})
}

func TestManifestOwner(t *testing.T) {
	dir := t.TempDir()
	shot := writeFile(t, filepath.Join(dir, "shot.png"), "png")
	line := imageRow(shot, "Read", "2026-12-11T13:05:02+0200", 0)
	rs := []Root{{Path: dir}}
	rows := func(ids ...string) []row {
		t.Helper()
		return manifestRows(Options{ManifestDir: dir, Session: "sess-1", IDs: ids}, rs)
	}

	t.Run("owner absent", func(t *testing.T) {
		writeManifest(t, dir, "k1", line)
		if got := rows("k1"); len(got) != 1 {
			t.Fatalf("an unowned manifest was refused: %d rows", len(got))
		}
	})

	t.Run("owner equal", func(t *testing.T) {
		writeManifest(t, dir, "k2", line)
		writeSidecar(t, dir, "k2", ".owner", "sess-1\n")
		if got := rows("k2"); len(got) != 1 {
			t.Fatalf("this session's own manifest was refused: %d rows", len(got))
		}
	})

	t.Run("owner other is live", func(t *testing.T) {
		writeManifest(t, dir, "k3", line)
		writeSidecar(t, dir, "k3", ".owner", "sess-2")
		writeSidecar(t, dir, "k3", ".ownerpid", strconv.Itoa(os.Getpid()))
		if got := rows("k3"); len(got) != 1 {
			t.Fatalf("a live owner's manifest was refused: %d rows", len(got))
		}
	})

	t.Run("owner other is dead", func(t *testing.T) {
		writeManifest(t, dir, "k4", line)
		writeSidecar(t, dir, "k4", ".owner", "sess-2")
		writeSidecar(t, dir, "k4", ".ownerpid", strconv.Itoa(deadPID(t)))
		if got := rows("k4"); len(got) != 0 {
			t.Fatalf("a recycled pane's manifest was accepted: %d rows", len(got))
		}
	})

	t.Run("owner other with no pid", func(t *testing.T) {
		writeManifest(t, dir, "k5", line)
		writeSidecar(t, dir, "k5", ".owner", "sess-2")
		if got := rows("k5"); len(got) != 0 {
			t.Fatalf("an owner without a pid was accepted: %d rows", len(got))
		}
	})

	t.Run("owner other with a garbage pid", func(t *testing.T) {
		writeManifest(t, dir, "k6", line)
		writeSidecar(t, dir, "k6", ".owner", "sess-2")
		writeSidecar(t, dir, "k6", ".ownerpid", "not-a-pid")
		if got := rows("k6"); len(got) != 0 {
			t.Fatalf("an unparseable pid was accepted: %d rows", len(got))
		}
	})

	t.Run("expected session absent", func(t *testing.T) {
		writeManifest(t, dir, "k7", line)
		writeSidecar(t, dir, "k7", ".owner", "sess-1")
		noSession := manifestRows(Options{ManifestDir: dir, IDs: []string{"k7"}}, rs)
		if len(noSession) != 0 {
			t.Fatalf("a named owner matched an unknown session: %d rows", len(noSession))
		}
	})

	t.Run("no manifest dir", func(t *testing.T) {
		if got := manifestRows(Options{IDs: []string{"k1"}}, rs); len(got) != 0 {
			t.Fatalf("an empty manifest dir produced %d rows", len(got))
		}
	})

	t.Run("no keys", func(t *testing.T) {
		if got := manifestRows(Options{ManifestDir: dir}, rs); len(got) != 0 {
			t.Fatalf("no keys produced %d rows", len(got))
		}
	})
}

func TestManifestRows(t *testing.T) {
	dir := t.TempDir()
	shot := writeFile(t, filepath.Join(dir, "shot.png"), "png")
	outside := writeFile(t, filepath.Join(t.TempDir(), "elsewhere.png"), "png")
	rs := []Root{{Path: dir}}

	writeManifest(t, dir, "pane",
		`{"type":"note","path":`+strconv.Quote(shot)+`,"ts":"2026-12-11T13:05:02+0200"}`,
		`{"type":"file","path":`+strconv.Quote(shot)+`,"ts":"2026-12-11T13:05:02+0200"}`,
		`not json at all`,
		``,
		`{"type":"image","path":`+strconv.Quote(outside)+`,"source":"Read","ts":"2026-12-11T13:05:02+0200"}`,
		`{"type":"image","path":`+strconv.Quote(filepath.Join(dir, "gone.png"))+`,"source":"Read","ts":"2026-12-11T13:05:02+0200"}`,
		`{"type":"image","path":`+strconv.Quote(writeFile(t, filepath.Join(dir, "notes.txt"), "txt"))+`,"source":"Read","ts":"2026-12-11T13:05:02+0200"}`,
		imageRow(shot, "Read", "2026-12-11T13:05:02+0200", 0),
	)
	rows := manifestRows(Options{ManifestDir: dir, IDs: []string{"pane"}}, rs)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want only the one image: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.Kind != "image" {
		t.Fatalf("kind = %q, want image", r.Kind)
	}
	if want := filepath.Base(shot); r.Name != want {
		t.Fatalf("name = %q, want %q", r.Name, want)
	}
	if want := eval(t, shot); r.path != want {
		t.Fatalf("path = %q, want resolved %q", r.path, want)
	}
	if want := mediaID(eval(t, shot)); r.ID != want {
		t.Fatalf("id = %q, want %q", r.ID, want)
	}
	if !slices.Equal(r.Variants, []string{"dark"}) {
		t.Fatalf("variants = %v, want [dark]", r.Variants)
	}
	if got, ok := variantPath(r, "dark"); !ok || got != eval(t, shot) {
		t.Fatalf("dark variant = %q, %v", got, ok)
	}
}

func TestManifestKeyOrder(t *testing.T) {
	dir := t.TempDir()
	newShot := writeFile(t, filepath.Join(dir, "new.png"), "png")
	oldShot := writeFile(t, filepath.Join(dir, "old.png"), "png")
	rs := []Root{{Path: dir}}
	newLine := imageRow(newShot, "Read", "2026-12-11T13:05:02+0200", 0)
	oldLine := imageRow(oldShot, "Read", "2026-12-11T13:05:02+0200", 0)

	t.Run("server-pane beats a bare pane", func(t *testing.T) {
		writeManifest(t, dir, "1234-5", newLine)
		writeManifest(t, dir, "5", oldLine)
		rows := manifestRows(Options{ManifestDir: dir, IDs: []string{"1234-5", "5"}}, rs)
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		if want := filepath.Base(newShot); rows[0].Name != want {
			t.Fatalf("name = %q, want %q from the first key", rows[0].Name, want)
		}
	})

	t.Run("missing key falls through", func(t *testing.T) {
		rows := manifestRows(Options{ManifestDir: dir, IDs: []string{"", "no-such", "5"}}, rs)
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		if want := filepath.Base(oldShot); rows[0].Name != want {
			t.Fatalf("name = %q, want %q from the second key", rows[0].Name, want)
		}
	})

	t.Run("a foreign key falls through", func(t *testing.T) {
		writeManifest(t, dir, "999-5", newLine)
		writeSidecar(t, dir, "999-5", ".owner", "sess-other")
		writeSidecar(t, dir, "999-5", ".ownerpid", strconv.Itoa(deadPID(t)))
		rows := manifestRows(Options{ManifestDir: dir, Session: "sess-1", IDs: []string{"999-5", "5"}}, rs)
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		if want := filepath.Base(oldShot); rows[0].Name != want {
			t.Fatalf("name = %q, want %q from the accepted key", rows[0].Name, want)
		}
	})
}

func TestManifestDiagram(t *testing.T) {
	dir := t.TempDir()
	diagrams := filepath.Join(dir, "diagrams")
	dark := writeFile(t, filepath.Join(diagrams, "ab12-dark.png"), "png")
	darkSVG := writeFile(t, filepath.Join(diagrams, "ab12-dark.svg"), "svg")
	rs := []Root{{Path: dir}}
	writeManifest(t, dir, "pane",
		diagRow("pipeline", dark, darkSVG, "2026-12-11T13:05:02+0200", 0),
	)

	rows := manifestRows(Options{ManifestDir: dir, IDs: []string{"pane"}}, rs)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	r := rows[0]
	if r.Kind != "diagram" {
		t.Fatalf("kind = %q, want diagram", r.Kind)
	}
	if r.Name != "pipeline" {
		t.Fatalf("name = %q, want the row's name", r.Name)
	}
	if r.Source != "d2" {
		t.Fatalf("source = %q, want d2", r.Source)
	}
	if !slices.Equal(r.Variants, []string{"dark", "dark.svg"}) {
		t.Fatalf("variants = %v, want [dark dark.svg] (no light pair on disk)", r.Variants)
	}
	if r.ID == "" || r.ID != mediaID(eval(t, dark)) {
		t.Fatalf("id = %q, want the dark file's id", r.ID)
	}
	for variant, want := range map[string]string{"dark": dark, "dark.svg": darkSVG} {
		got, ok := variantPath(r, variant)
		if !ok || got != eval(t, want) {
			t.Fatalf("variant %q = %q, %v; want %q", variant, got, ok, want)
		}
	}
	for _, variant := range []string{"light", "light.svg"} {
		if got, ok := variantPath(r, variant); ok {
			t.Fatalf("variant %q resolved to %q although no light file exists", variant, got)
		}
	}

	t.Run("full pair", func(t *testing.T) {
		dir := t.TempDir()
		light := writeFile(t, filepath.Join(dir, "ab12-light.png"), "png")
		lightSVG := writeFile(t, filepath.Join(dir, "ab12-light.svg"), "svg")
		dark := writeFile(t, filepath.Join(dir, "ab12-dark.png"), "png")
		darkSVG := writeFile(t, filepath.Join(dir, "ab12-dark.svg"), "svg")
		writeManifest(t, dir, "pane", diagRow("pipeline", dark, darkSVG, "2026-12-11T13:05:02+0200", 0))
		got := manifestRows(Options{ManifestDir: dir, IDs: []string{"pane"}}, []Root{{Path: dir}})
		if len(got) != 1 {
			t.Fatalf("got %d rows, want 1", len(got))
		}
		if !slices.Equal(got[0].Variants, []string{"dark", "dark.svg", "light", "light.svg"}) {
			t.Fatalf("variants = %v, want all four", got[0].Variants)
		}
		for variant, want := range map[string]string{"light": light, "light.svg": lightSVG} {
			p, ok := variantPath(got[0], variant)
			if !ok || p != eval(t, want) {
				t.Fatalf("variant %q = %q, %v; want %q", variant, p, ok, want)
			}
		}
	})

	t.Run("light pair resolved beside the resolved dark", func(t *testing.T) {
		dir := t.TempDir()
		renders := filepath.Join(dir, "renders")
		writeFile(t, filepath.Join(renders, "ef56-dark.png"), "png")
		writeFile(t, filepath.Join(renders, "ef56-dark.svg"), "svg")
		light := writeFile(t, filepath.Join(renders, "ef56-light.png"), "png")
		lightSVG := writeFile(t, filepath.Join(renders, "ef56-light.svg"), "svg")

		// aeye names the render through a symlink, and the light siblings exist
		// only next to the real file: they must be listed from the resolved dark
		// path, not from the name the manifest spelled.
		shots := filepath.Join(dir, "shots")
		if err := os.MkdirAll(shots, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		for _, name := range []string{"ef56-dark.png", "ef56-dark.svg"} {
			if err := os.Symlink(filepath.Join("..", "renders", name), filepath.Join(shots, name)); err != nil {
				t.Fatalf("symlink: %v", err)
			}
		}
		writeManifest(t, dir, "pane", diagRow("linked",
			filepath.Join(shots, "ef56-dark.png"),
			filepath.Join(shots, "ef56-dark.svg"),
			"2026-12-11T13:05:02+0200", 0))

		got := manifestRows(Options{ManifestDir: dir, IDs: []string{"pane"}}, []Root{{Path: dir}})
		if len(got) != 1 {
			t.Fatalf("got %d rows, want 1", len(got))
		}
		if !slices.Equal(got[0].Variants, []string{"dark", "dark.svg", "light", "light.svg"}) {
			t.Fatalf("variants = %v, want all four from the resolved dark path", got[0].Variants)
		}
		for variant, want := range map[string]string{"light": light, "light.svg": lightSVG} {
			p, ok := variantPath(got[0], variant)
			if !ok || p != eval(t, want) {
				t.Fatalf("variant %q = %q, %v; want the resolved sibling %q", variant, p, ok, want)
			}
		}

		// Every listed variant resolves to a file that exists: a listed light
		// variant is never one the serving step would 404.
		for _, variant := range got[0].Variants {
			p, ok := variantPath(got[0], variant)
			if !ok {
				t.Fatalf("listed variant %q has no file", variant)
			}
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("listed variant %q points at %q: %v", variant, p, err)
			}
		}
	})

	t.Run("refused dark raster drops the row", func(t *testing.T) {
		dir := t.TempDir()
		// The vector resolves but the dark png does not exist: with no raster
		// there is no thumbnail, so the whole row is dropped rather than listed
		// with an empty path.
		svg := writeFile(t, filepath.Join(dir, "cd34-dark.svg"), "svg")
		writeManifest(t, dir, "pane", diagRow("orphan",
			filepath.Join(dir, "cd34-dark.png"), svg, "2026-12-11T13:05:02+0200", 0))
		got := manifestRows(Options{ManifestDir: dir, IDs: []string{"pane"}}, []Root{{Path: dir}})
		if len(got) != 0 {
			t.Fatalf("a diagram without its dark raster was listed: %+v", got)
		}
	})
}
