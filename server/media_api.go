package server

// The media routes: a run's images and diagrams, listed as JSON and served as
// bytes. Both are offered only where Chat is — no transcript, no media — and
// both go through peerOr, because the files live on the peer that hosts the
// pane.
//
// The policy lives in the media package: it decides which paths are listed
// (inside an allowed root, a regular file) and which file a variant names. This
// file only names a run's inputs, marshals the listing and writes the bytes
// that media.Resolve named. The listing is what makes serving safe: a file
// request can only hit an entry that a listing for this run already produced,
// so no client-supplied path ever reaches the filesystem.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/noamsto/houston/media"
	"github.com/noamsto/houston/runs"
)

// transcriptSource is what the media routes need from the chat source: the file
// a session's chat reads and the engine whose reader parses it. It is a local
// seam — the hub answers it (hub.Hub.Transcript) and nothing else, so the
// chatSource interface the chat routes are written against stays as it is, and
// a chat source that cannot name a transcript (a test double, a future source)
// simply has no media.
type transcriptSource interface {
	Transcript(sessionID string) (engine, path string, ok bool)
}

const (
	// maxMediaFile caps one served media file. It is also the peer relay's
	// body cap, so a file over it is refused here — before a byte crosses to
	// the peer — with 413 rather than a truncated image.
	maxMediaFile = 16 << 20

	// mediaImmutableCache is the cache policy of a content-addressed diagram
	// render: a d2 render's name is its content hash, so it never changes.
	mediaImmutableCache = "private, max-age=31536000, immutable"
	// mediaShortCache is the policy of every other file (an upload, a
	// screenshot a tool read): the name is stable while the bytes are not.
	mediaShortCache = "private, max-age=60"
)

// mediaContentTypes is the extension → Content-Type allowlist of a served file.
// It mirrors media's image extensions; an extension outside it is not served,
// so a listed path can never arrive with a type the browser would interpret.
var mediaContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".bmp":  "image/bmp",
	".svg":  "image/svg+xml",
}

// mediaImagesDir is aeye's own images-dir rule, resolved once at startup:
// $AEYE_DIR/images, else $CLAUDE_STATUS_DIR/images, else
// /tmp/claude-status/images. It is read here and never per request, so a
// changed environment needs a restart; a path that does not exist simply
// yields no manifest entries (not an error).
func mediaImagesDir() string {
	base := os.Getenv("AEYE_DIR")
	if base == "" {
		base = os.Getenv("CLAUDE_STATUS_DIR")
	}
	if base == "" {
		base = "/tmp/claude-status"
	}
	return filepath.Join(base, "images")
}

// mediaList is the listing body. Entries carry no path and no URL: the client
// composes /api/runs/<the id it holds>/media/<entry.id>/<variant>, which is the
// only form that survives a peer run (the local shell's id is peer-NAME.<id>).
type mediaList struct {
	Media []media.Entry `json:"media"`
}

// mediaRun resolves a run to its media inputs, writing the refusal itself when
// there is none. It refuses exactly like chatRun — registered, known, and
// backed by a transcript — because media is offered wherever Chat is.
func (s *Server) mediaRun(w http.ResponseWriter, r *http.Request) (runs.Run, media.Options, bool) {
	id := r.PathValue("id")
	if s.runs == nil {
		mediaRefusal(w, id, http.StatusServiceUnavailable, "run registry not started")
		return runs.Run{}, media.Options{}, false
	}
	run, ok := s.findRun(id)
	if !ok {
		mediaRefusal(w, id, http.StatusNotFound, "no such run")
		return runs.Run{}, media.Options{}, false
	}
	src, ok := s.chat.(transcriptSource)
	if run.Session == "" || !ok {
		mediaRefusal(w, id, http.StatusNotFound, "no chat")
		return runs.Run{}, media.Options{}, false
	}
	return run, s.mediaOptions(run, src), true
}

// mediaOptions names one run's media inputs: the manifest keys its pane and
// session answer to, the session the .owner check compares, its worktree, the
// resolved images dir, and the roots houston's own uploads land in.
func (s *Server) mediaOptions(run runs.Run, src transcriptSource) media.Options {
	o := media.Options{
		IDs:         mediaIDs(run),
		Session:     run.Session,
		Worktree:    run.Worktree,
		ManifestDir: s.mediaDir,
		// The input route writes uploads to the literal /tmp (os.CreateTemp),
		// not to os.TempDir(); the base-name prefix keeps the root to
		// houston's own files. A dispatcher launch's images live under
		// attachDir, whole.
		UploadRoots: []media.Root{
			{Path: "/tmp", BasePrefix: "houston-"},
			{Path: s.attachDir},
		},
	}
	// A session the hub has no transcript for contributes nothing rather than
	// failing the listing: the manifest half still shows what the pane wrote.
	o.Engine, o.Transcript, _ = src.Transcript(run.Session)
	return o
}

// mediaIDs is the manifest key candidates of a run, in the order aeye tries
// them: "<server pid>-<pane id without %>" when the pane ran inside tmux, then
// the bare pane id (aeye's legacy form), then the engine session ids.
func mediaIDs(run runs.Run) []string {
	ids := make([]string, 0, 4)
	add := func(id string) {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if run.Tmux != nil {
		pane := strings.TrimPrefix(run.Tmux.PaneID, "%")
		if run.Tmux.Server != "" && pane != "" {
			add(run.Tmux.Server + "-" + pane)
		}
		add(pane)
	}
	add(run.Session)
	if run.CrewSession != run.Session {
		add(run.CrewSession)
	}
	return ids
}

// mediaRefusal logs and writes one refusal, the way chatRefusal does. The id is
// the request's own route segment, so it is quoted: slog would otherwise write a
// control character in it verbatim into the log line (gosec G706).
func mediaRefusal(w http.ResponseWriter, id string, code int, detail string) {
	slog.Info("run media refused", "id", strconv.Quote(id), "status", code, "outcome", detail)
	http.Error(w, detail, code)
}

// handleRunMedia lists a run's media, oldest first.
//
//	GET /api/runs/{id}/media → {"media":[...]}
func (s *Server) handleRunMedia(w http.ResponseWriter, r *http.Request) {
	run, o, ok := s.mediaRun(w, r)
	if !ok {
		return
	}
	entries, err := s.mediaEntries(o)
	if err != nil {
		slog.Warn("run media list", "id", run.ID, "err", err)
		http.Error(w, "media unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(mediaList{Media: entries})
}

// mediaEntries is the run's listing through the server's cache. A Server built
// without NewServer (a test literal) has no cache and therefore no media: it
// answers an empty listing rather than panicking, and the routes stay honest
// about a server that was never configured.
func (s *Server) mediaEntries(o media.Options) ([]media.Entry, error) {
	if s.mediaCache == nil {
		return []media.Entry{}, nil
	}
	entries, err := s.mediaCache.List(o)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []media.Entry{}
	}
	return entries, nil
}

// handleRunMediaFile serves one listed file.
//
//	GET /api/runs/{id}/media/{mediaId}/{variant} → the file's bytes
//
// The id must be one this run lists and the variant one that entry lists, so a
// request names a file the listing already admitted; the file is judged again
// at this point of use (media.Resolve re-checks root containment and the
// regular-file rule), so a path that has become a symlink leaving the roots
// since the listing is refused rather than opened.
//
// The open itself is judged too, and judged for identity: it refuses to follow
// a symlink (O_NOFOLLOW) and refuses to block on a FIFO (O_NONBLOCK), then
// re-checks the regular-file rule and the size cap on the file it actually
// opened — and compares that descriptor's stat with the os.FileInfo
// media.Resolve admitted (os.SameFile). Containment was decided on the path
// Resolve resolved, so a swap in the window before the open — of the final
// component, which the flags already refuse, or of an intermediate directory
// of the path, which they cannot — must not serve bytes from another inode:
// the file that is served is the very file that was admitted.
func (s *Server) handleRunMediaFile(w http.ResponseWriter, r *http.Request) {
	run, o, ok := s.mediaRun(w, r)
	if !ok {
		return
	}
	mediaID, variant := r.PathValue("mediaId"), r.PathValue("variant")
	if !mediaVariant(variant) {
		mediaRefusal(w, run.ID, http.StatusNotFound, "no such media")
		return
	}
	if s.mediaCache == nil {
		mediaRefusal(w, run.ID, http.StatusNotFound, "no such media")
		return
	}
	path, admitted, ok := s.mediaCache.Resolve(o, mediaID, variant)
	if !ok {
		mediaRefusal(w, run.ID, http.StatusNotFound, "no such media")
		return
	}
	ct := mediaContentTypes[strings.ToLower(filepath.Ext(path))]
	if ct == "" {
		mediaRefusal(w, run.ID, http.StatusNotFound, "no such media")
		return
	}

	// See the flags' comment: no symlink is followed and nothing can block.
	// An open that fails — including ELOOP, a symlink where the file was — is
	// the same refusal as an unlisted id.
	if s.mediaBeforeOpen != nil {
		s.mediaBeforeOpen(path) // test seam: swaps the file after Resolve judged it
	}
	f, err := os.OpenFile(path, os.O_RDONLY|mediaOpenFlags(), 0) //nolint:gosec // path is an entry media.Resolve admitted, never a request value
	if err != nil {
		mediaRefusal(w, run.ID, http.StatusNotFound, "no such media")
		return
	}
	defer f.Close()
	// The file that was opened is the one judged: a FIFO opened non-blocking
	// fails here, and so does a socket or a device.
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		mediaRefusal(w, run.ID, http.StatusNotFound, "no such media")
		return
	}
	// And it is the file media.Resolve admitted, not merely a regular file at
	// the same name: an intermediate directory of path swapped for a symlink
	// while the request was in flight opens another inode, which this refuses.
	if admitted == nil || !os.SameFile(admitted, info) {
		mediaRefusal(w, run.ID, http.StatusNotFound, "no such media")
		return
	}
	if info.Size() > maxMediaFile {
		mediaRefusal(w, run.ID, http.StatusRequestEntityTooLarge, "media file too large")
		return
	}

	h := w.Header()
	h.Set("Content-Type", ct)
	// The bytes are served on this origin: never let the browser re-type them,
	// and hold a script in an SVG to the policy the peer relay applies too.
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", s.mediaCacheControl(path))
	if ct == "image/svg+xml" {
		h.Set("Content-Disposition", "inline")
		h.Set("Content-Security-Policy", relayMediaSVGCSP)
	}
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

// mediaCacheControl is 1-year immutable for a content-addressed diagram render
// under <mediaDir>/diagrams/, and short-lived for everything else. Both sides
// are resolved, so a symlinked images dir (macOS /tmp → /private/tmp) still
// recognises its own diagrams.
func (s *Server) mediaCacheControl(path string) string {
	if s.mediaDir != "" {
		diagrams := filepath.Join(s.mediaDir, "diagrams")
		if resolved, err := filepath.EvalSymlinks(diagrams); err == nil {
			diagrams = resolved
		}
		if filepath.Dir(path) == diagrams {
			return mediaImmutableCache
		}
	}
	return mediaShortCache
}
