package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noamsto/houston/media"
	"github.com/noamsto/houston/runs"
)

// mediaChat is one run's chat source that can also name its transcript: in
// production the hub answers both (hub.Hub.Transcript), and a media listing
// needs the transcript file and engine where the chat routes need the ring.
type mediaChat struct {
	*fakeChat
	engine string
	path   string
}

func (c *mediaChat) Transcript(sessionID string) (engine, path string, ok bool) {
	if c.path == "" || sessionID != chatSID {
		return "", "", false
	}
	return c.engine, c.path, true
}

// chatOnly is the same source without Transcript: a chat source that cannot
// name a transcript offers no media, so every media route is 404 "no chat".
type chatOnly struct{ *fakeChat }

// mediaFixture is one run's media world in a t.TempDir(): the aeye images dir
// with a d2 diagram's four renders and a manifest that names them, the run's
// worktree with an image the transcript reads and the manifest lists too, a
// dispatcher upload under the attach dir that the transcript names in a prompt,
// and the transcript itself.
//
// No fixture is committed: the repo never commits transcript content.
type mediaFixture struct {
	root       string
	mediaDir   string // <root>/images: the manifest dir, diagrams under it
	attachDir  string // <root>/attachments: the upload root
	worktree   string // <root>/wt: the run's worktree, a Read image lives here
	manifest   string // <mediaDir>/4242-7.jsonl
	transcript string
	darkPNG    string
	lightPNG   string
	darkSVG    string
	lightSVG   string
	shared     string // read by the transcript and listed by the manifest
	upload     string // named in a prompt, lived under the attach dir
}

// mediaPaneID/mediaServer are the manifest key's halves: aeye names a manifest
// "<tmux server pid>-<pane id without %>".
const (
	mediaServer = "4242"
	mediaPaneID = "%7"
)

func newMediaFixture(t *testing.T) *mediaFixture {
	t.Helper()
	root := t.TempDir()
	f := &mediaFixture{
		root:      root,
		mediaDir:  filepath.Join(root, "images"),
		attachDir: filepath.Join(root, "attachments"),
		worktree:  filepath.Join(root, "wt"),
	}
	diagrams := filepath.Join(f.mediaDir, "diagrams")
	const hash = "0123456789abcdef"
	f.darkPNG = writeMediaFile(t, filepath.Join(diagrams, hash+"-dark.png"), "dark-png-bytes")
	f.lightPNG = writeMediaFile(t, filepath.Join(diagrams, hash+"-light.png"), "light-png-bytes")
	f.darkSVG = writeMediaFile(t, filepath.Join(diagrams, hash+"-dark.svg"), `<svg xmlns="http://www.w3.org/2000/svg"><text>dark</text></svg>`)
	f.lightSVG = writeMediaFile(t, filepath.Join(diagrams, hash+"-light.svg"), `<svg xmlns="http://www.w3.org/2000/svg"><text>light</text></svg>`)
	f.shared = writeMediaFile(t, filepath.Join(f.worktree, "diagram.png"), "shared-png-bytes")
	f.upload = writeMediaFile(t, filepath.Join(f.attachDir, "dispatcher-1.png"), "upload-png-bytes")

	// The manifest owns the manifest key and lists the diagram's dark renders
	// plus the shared image, which the transcript reads as well.
	f.manifest = writeMediaJSONL(t, filepath.Join(f.mediaDir, mediaServer+"-"+strings.TrimPrefix(mediaPaneID, "%")+".jsonl"),
		map[string]any{
			"type": "image", "path": f.shared, "source": "Read",
			"ts": "2026-12-10T09:14:49.684Z",
		},
		map[string]any{
			"type": "image", "path": f.darkPNG, "source": "d2",
			"name": "pipeline", "vector": f.darkSVG,
			"ts": "2026-12-11T13:05:02+0200",
		},
	)
	writeMediaFile(t, filepath.Join(f.mediaDir, mediaServer+"-"+strings.TrimPrefix(mediaPaneID, "%")+".owner"), chatSID)

	// The transcript reads the shared image and names the upload in a prompt,
	// so both halves of the merge meet at the endpoint.
	f.transcript = writeMediaJSONL(t, filepath.Join(root, "claude.jsonl"),
		map[string]any{
			"type": "user", "uuid": "u-upload", "timestamp": "2026-12-10T10:00:00.000Z",
			"message": map[string]any{"role": "user", "content": "does " + f.upload + " look right?"},
		},
		map[string]any{
			"type": "assistant", "timestamp": "2026-12-10T10:00:05.000Z",
			"message": map[string]any{"id": "msg-read", "role": "assistant", "content": []any{
				map[string]any{"type": "tool_use", "id": "tool-read", "name": "Read", "input": map[string]any{"file_path": f.shared}},
			}},
		},
	)
	return f
}

// writeMediaFile writes one fixture file, creating its directory.
func writeMediaFile(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// writeMediaJSONL writes records as one JSON object per line — the shape the
// manifest and every engine transcript are read in.
func writeMediaJSONL(t *testing.T, path string, records ...map[string]any) string {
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
	return writeMediaFile(t, path, b.String())
}

// mediaDelta seeds the registry with one run of the fixture's worktree: a
// Claude Code pane run, so the manifest key candidates are the pane's and the
// session's.
func mediaDelta(session, worktree string) runs.Delta {
	return runs.Delta{Source: "hooks", Key: chatKey, Run: runs.Run{
		Agent: "claude", State: runs.StateRunning, Session: session, Worktree: worktree,
		Tmux: &runs.TmuxRef{Session: "h", PaneID: mediaPaneID, Server: mediaServer},
	}}
}

// newMediaServer wires a fixture into a Server the way New does: the media
// cache for the process lifetime, the images dir, the attach dir, and a chat
// source that names the transcript.
func newMediaServer(t *testing.T, f *mediaFixture, src chatSource) *Server {
	t.Helper()
	s := newReplyServer(t, nil, mediaDelta(chatSID, f.worktree))
	s.chat = src
	s.mediaDir = f.mediaDir
	s.attachDir = f.attachDir
	s.mediaCache = media.NewCache(5*time.Second, 32, time.Now)
	return s
}

// mediaChatSource is the fixture's transcript behind a chat source.
func mediaChatSource(t *testing.T, f *mediaFixture) chatSource {
	t.Helper()
	return &mediaChat{fakeChat: newFakeChat(1), engine: "claude", path: f.transcript}
}

// mediaPath is the listing route of the single seeded run, read back from the
// registry so the test never reimplements id derivation.
func mediaPath(t *testing.T, s *Server) string {
	t.Helper()
	snap := s.runs.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("registry holds %d listed runs, want 1", len(snap))
	}
	return "/api/runs/" + snap[0].ID + "/media"
}

func doMedia(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, replyRequest("GET", path, ""))
	return rec
}

// listMedia fetches the listing and fails unless it is 200.
func listMedia(t *testing.T, s *Server) ([]media.Entry, string) {
	t.Helper()
	path := mediaPath(t, s)
	rec := doMedia(t, s, path)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %q, want 200", path, rec.Code, rec.Body.String())
	}
	var body struct {
		Media []media.Entry `json:"media"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode listing: %v; body=%s", err, rec.Body)
	}
	return body.Media, rec.Body.String()
}

// entryNamed finds one entry of a listing by name.
func entryNamed(t *testing.T, entries []media.Entry, name string) media.Entry {
	t.Helper()
	for _, e := range entries {
		if e.Name == name {
			return e
		}
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	t.Fatalf("%q is not listed: %v", name, names)
	return media.Entry{}
}

func namesOf(entries []media.Entry) []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	return names
}

func TestMediaListEndpoint(t *testing.T) {
	f := newMediaFixture(t)
	s := newMediaServer(t, f, mediaChatSource(t, f))
	entries, body := listMedia(t, s)

	// Oldest first: the manifest's shared image (09:14), the upload the prompt
	// named (10:00), the diagram (13:05+0200).
	if got, want := namesOf(entries), []string{"diagram.png", "dispatcher-1.png", "pipeline"}; !slices.Equal(got, want) {
		t.Fatalf("listing = %v, want %v", got, want)
	}

	// The merge is visible: one entry per resolved path even though the manifest
	// and the transcript both name diagram.png, and the manifest's row keeps the
	// transcript's anchor (a manifest line carries none).
	shared := entryNamed(t, entries, "diagram.png")
	if shared.Kind != "image" || shared.Source != "Read" {
		t.Errorf("shared entry = %+v, want an image Read", shared)
	}
	if shared.Anchor == "" {
		t.Errorf("shared entry has no anchor; the transcript's contribution was lost")
	}
	if got, want := shared.Variants, []string{"dark"}; !slices.Equal(got, want) {
		t.Errorf("shared variants = %v, want %v", got, want)
	}
	upload := entryNamed(t, entries, "dispatcher-1.png")
	if upload.Source != "upload" {
		t.Errorf("upload source = %q, want upload", upload.Source)
	}

	// A diagram lists its four renders, in the fixed order.
	diagram := entryNamed(t, entries, "pipeline")
	if diagram.Kind != "diagram" {
		t.Errorf("diagram kind = %q", diagram.Kind)
	}
	if got, want := diagram.Variants, []string{"dark", "dark.svg", "light", "light.svg"}; !slices.Equal(got, want) {
		t.Errorf("diagram variants = %v, want %v", got, want)
	}

	// The wire carries no paths and no URLs: the client composes them from the
	// id it holds, so a peer run's id never leaks into a listing.
	for _, path := range []string{f.worktree, f.mediaDir, f.attachDir, f.darkPNG} {
		if strings.Contains(body, path) {
			t.Fatalf("listing body names %q: %s", path, body)
		}
	}
}

func TestMediaFileVariants(t *testing.T) {
	f := newMediaFixture(t)
	s := newMediaServer(t, f, mediaChatSource(t, f))
	entries, _ := listMedia(t, s)
	base := mediaPath(t, s)
	diagram := entryNamed(t, entries, "pipeline")

	cases := []struct {
		variant string
		file    string
		want    string
	}{
		{"dark", f.darkPNG, "dark-png-bytes"},
		{"light", f.lightPNG, "light-png-bytes"},
		{"dark.svg", f.darkSVG, `<svg xmlns="http://www.w3.org/2000/svg"><text>dark</text></svg>`},
		{"light.svg", f.lightSVG, `<svg xmlns="http://www.w3.org/2000/svg"><text>light</text></svg>`},
	}
	for _, tc := range cases {
		rec := doMedia(t, s, base+"/"+diagram.ID+"/"+tc.variant)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want 200", tc.variant, rec.Code, rec.Body.String())
		}
		if got := rec.Body.String(); got != tc.want {
			t.Errorf("%s bytes = %q, want %q (the %s file, not another variant)", tc.variant, got, tc.want, tc.variant)
		}
	}

	// The light variants serve the light files, never a silent fallback.
	rec := doMedia(t, s, base+"/"+diagram.ID+"/light")
	if rec.Body.String() == "dark-png-bytes" {
		t.Fatal("light served the dark render")
	}

	// Content types, the nosniff guard, and the SVG's inert policy.
	png := doMedia(t, s, base+"/"+diagram.ID+"/light")
	if ct := png.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("png Content-Type = %q", ct)
	}
	if got := png.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("png X-Content-Type-Options = %q, want nosniff", got)
	}
	if csp := png.Header().Get("Content-Security-Policy"); csp != "" {
		t.Errorf("png carries a CSP %q; only an svg needs one", csp)
	}

	svg := doMedia(t, s, base+"/"+diagram.ID+"/light.svg")
	if ct := svg.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("svg Content-Type = %q", ct)
	}
	if csp := svg.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("svg CSP = %q, want the inert policy", csp)
	}
	if got := svg.Header().Get("Content-Disposition"); got != "inline" {
		t.Errorf("svg Content-Disposition = %q, want inline", got)
	}

	// A content-addressed diagram render is immutable; anything else is short.
	if got := svg.Header().Get("Cache-Control"); got != mediaImmutableCache {
		t.Errorf("diagram Cache-Control = %q, want %q", got, mediaImmutableCache)
	}
	upload := entryNamed(t, entries, "dispatcher-1.png")
	other := doMedia(t, s, base+"/"+upload.ID+"/dark")
	if other.Code != http.StatusOK {
		t.Fatalf("upload = %d %q, want 200", other.Code, other.Body.String())
	}
	if got := other.Header().Get("Cache-Control"); got != mediaShortCache {
		t.Errorf("upload Cache-Control = %q, want %q", got, mediaShortCache)
	}
}

func TestMediaFileRefusals(t *testing.T) {
	f := newMediaFixture(t)
	s := newMediaServer(t, f, mediaChatSource(t, f))
	entries, _ := listMedia(t, s)
	base := mediaPath(t, s)
	shared := entryNamed(t, entries, "diagram.png")

	t.Run("unlisted id", func(t *testing.T) {
		rec := doMedia(t, s, base+"/deadbeefdeadbeef/dark")
		wantRefusal(t, rec, http.StatusNotFound, "no such media")
	})
	t.Run("unknown variant", func(t *testing.T) {
		rec := doMedia(t, s, base+"/"+shared.ID+"/huge")
		wantRefusal(t, rec, http.StatusNotFound, "no such media")
	})
	t.Run("a variant the entry does not list", func(t *testing.T) {
		// A plain image has no light render: the request is refused, never
		// answered with the dark file.
		rec := doMedia(t, s, base+"/"+shared.ID+"/light")
		wantRefusal(t, rec, http.StatusNotFound, "no such media")
	})

	t.Run("listed symlink escaping the roots", func(t *testing.T) {
		// The file was listed as a regular file inside the worktree; it is now
		// a symlink to a file outside every root. The id is still cached, so
		// the refusal proves the point-of-use check and not a stale listing.
		outside := writeMediaFile(t, filepath.Join(t.TempDir(), "outside.png"), "outside-bytes")
		if err := os.Remove(f.shared); err != nil {
			t.Fatalf("remove fixture image: %v", err)
		}
		if err := os.Symlink(outside, f.shared); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		rec := doMedia(t, s, base+"/"+shared.ID+"/dark")
		wantRefusal(t, rec, http.StatusNotFound, "no such media")
	})
}

func TestMediaRefusals(t *testing.T) {
	f := newMediaFixture(t)
	base := "/api/runs/"

	t.Run("no session", func(t *testing.T) {
		s := newReplyServer(t, nil, mediaDelta("", f.worktree))
		s.chat = mediaChatSource(t, f)
		s.mediaDir = f.mediaDir
		s.attachDir = f.attachDir
		s.mediaCache = media.NewCache(5*time.Second, 32, time.Now)
		path := mediaPath(t, s)
		wantRefusal(t, doMedia(t, s, path), http.StatusNotFound, "no chat")
		wantRefusal(t, doMedia(t, s, path+"/deadbeefdeadbeef/dark"), http.StatusNotFound, "no chat")
	})

	t.Run("chat source without a transcript", func(t *testing.T) {
		s := newMediaServer(t, f, &chatOnly{fakeChat: newFakeChat(1)})
		path := mediaPath(t, s)
		wantRefusal(t, doMedia(t, s, path), http.StatusNotFound, "no chat")
		wantRefusal(t, doMedia(t, s, path+"/deadbeefdeadbeef/dark"), http.StatusNotFound, "no chat")
	})

	t.Run("unknown run", func(t *testing.T) {
		s := newMediaServer(t, f, mediaChatSource(t, f))
		wantRefusal(t, doMedia(t, s, base+"nope/media"), http.StatusNotFound, "no such run")
	})

	t.Run("no run registry", func(t *testing.T) {
		s := &Server{}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", base+"x/media", nil)
		req.SetPathValue("id", "x")
		s.handleRunMedia(rec, req)
		wantRefusal(t, rec, http.StatusServiceUnavailable, "run registry not started")
	})
}

func TestMediaFileOverCap(t *testing.T) {
	f := newMediaFixture(t)
	big := filepath.Join(f.attachDir, "dispatcher-big.png")
	fh, err := os.OpenFile(big, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Sparse: the size is what the handler judges, the bytes are never read.
	if err := fh.Truncate(maxMediaFile + 1); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	if err := fh.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	// The manifest names it, so the listing admits it and only the size check
	// can refuse it.
	appendMediaManifest(t, f.manifest, map[string]any{
		"type": "image", "path": big, "source": "Read", "ts": "2026-12-10T11:00:00.000Z",
	})

	s := newMediaServer(t, f, mediaChatSource(t, f))
	entries, _ := listMedia(t, s)
	entry := entryNamed(t, entries, "dispatcher-big.png")
	rec := doMedia(t, s, mediaPath(t, s)+"/"+entry.ID+"/dark")
	wantRefusal(t, rec, http.StatusRequestEntityTooLarge, "media file too large")
}

// appendMediaManifest appends one row to a manifest, the way aeye appends a
// capture.
func appendMediaManifest(t *testing.T, path string, rec map[string]any) {
	t.Helper()
	line, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	fh, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open manifest: %v", err)
	}
	defer fh.Close()
	if _, err := fh.WriteString(string(line) + "\n"); err != nil {
		t.Fatalf("append manifest: %v", err)
	}
}

func TestMediaServedFromCache(t *testing.T) {
	f := newMediaFixture(t)
	s := newMediaServer(t, f, mediaChatSource(t, f))
	entries, _ := listMedia(t, s)
	diagram := entryNamed(t, entries, "pipeline")
	base := mediaPath(t, s)

	// One parse serves a gallery: the listing and every variant request after it
	// resolve out of the same rows.
	for _, variant := range []string{"dark", "light", "light.svg"} {
		if rec := doMedia(t, s, base+"/"+diagram.ID+"/"+variant); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want 200", variant, rec.Code, rec.Body.String())
		}
	}
	if rec := doMedia(t, s, base); rec.Code != http.StatusOK {
		t.Fatalf("second listing = %d", rec.Code)
	}

	hits, misses := s.mediaCache.Stats()
	if misses != 1 {
		t.Errorf("misses = %d, want 1 (the first listing builds the rows)", misses)
	}
	if hits != 4 {
		t.Errorf("hits = %d, want 4 (three variants and the second listing)", hits)
	}
}

func TestMediaWithoutCacheIsEmpty(t *testing.T) {
	// A Server built by hand (no NewServer) has no cache and no images dir: it
	// answers an empty listing instead of panicking, even though the transcript
	// would name an image.
	f := newMediaFixture(t)
	s := newReplyServer(t, nil, mediaDelta(chatSID, f.worktree))
	s.chat = mediaChatSource(t, f)
	s.attachDir = f.attachDir

	entries, body := listMedia(t, s)
	if len(entries) != 0 {
		t.Fatalf("listing = %v, want none without a cache", namesOf(entries))
	}
	if strings.TrimSpace(body) != `{"media":[]}` {
		t.Errorf("body = %s, want {\"media\":[]}", body)
	}

	// The file route refuses the same way, so a zero Server never opens a file.
	wantRefusal(t, doMedia(t, s, mediaPath(t, s)+"/deadbeefdeadbeef/dark"), http.StatusNotFound, "no such media")
}
