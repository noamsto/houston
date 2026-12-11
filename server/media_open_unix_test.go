//go:build unix

package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestMediaOpenJudgesTheDescriptor: media.Resolve judges the path, but the
// handler then opens it again, and the descriptor is what gets served. A file
// swapped for a symlink leaving the roots, or for a FIFO, between that
// judgement and the open must be refused by the open itself — a symlink is
// never followed (O_NOFOLLOW) and a FIFO never waits for a writer (O_NONBLOCK).
// A swap of an intermediate directory of the listed path, which no open flag
// can refuse, is refused because the descriptor's identity is not the one
// media.Resolve admitted (os.SameFile).
//
// The test seam replaces the file at exactly that instant, which is the window
// the open's own flags and checks close.
func TestMediaOpenJudgesTheDescriptor(t *testing.T) {
	// swapErr is written by the seam and read once the request is answered; the
	// seam runs on the handler's goroutine, so it reports its own failure here
	// rather than through t.Fatal.
	var swapErr error

	// swap sets one server's seam to replace the listed file once, the first
	// time the handler is about to open it, and clears the seam so every later
	// request is ordinary. The seam is a Server field — nil in everything New
	// builds — so a test server cannot leak it into another test's requests.
	swap := func(s *Server, replace func(path string) error) {
		s.mediaBeforeOpen = func(path string) {
			s.mediaBeforeOpen = nil
			swapErr = replace(path)
		}
	}

	// fileRoute is the fixture's listed "diagram.png" behind a server, and the
	// file route that serves it.
	fileRoute := func(t *testing.T) (*Server, string) {
		t.Helper()
		swapErr = nil
		f := newMediaFixture(t)
		s := newMediaServer(t, f, mediaChatSource(t, f))
		entries, _ := listMedia(t, s)
		shared := entryNamed(t, entries, "diagram.png")
		return s, mediaPath(t, s) + "/" + shared.ID + "/dark"
	}

	t.Run("swapped for a symlink leaving the roots", func(t *testing.T) {
		outside := writeMediaFile(t, filepath.Join(t.TempDir(), "outside.png"), "outside-bytes")

		s, path := fileRoute(t)
		swap(s, func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Symlink(outside, path)
		})

		rec := doMedia(t, s, path)
		if swapErr != nil {
			t.Fatalf("swap the listed file: %v", swapErr)
		}
		wantRefusal(t, rec, http.StatusNotFound, "no such media")
	})

	t.Run("swapped for a FIFO", func(t *testing.T) {
		s, path := fileRoute(t)
		swap(s, func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return syscall.Mkfifo(path, 0o644)
		})

		// A plain os.Open on a FIFO blocks until a writer appears; this open is
		// non-blocking, so the request answers at once rather than pinning the
		// handler goroutine. Nothing ever writes to the FIFO, so the timeout
		// below is the proof of "quickly": a blocking open could only hang.
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- doMedia(t, s, path) }()
		select {
		case rec := <-done:
			if swapErr != nil {
				t.Fatalf("swap the listed file: %v", swapErr)
			}
			wantRefusal(t, rec, http.StatusNotFound, "no such media")
		case <-time.After(5 * time.Second):
			t.Fatal("a FIFO at a listed path blocked the media handler")
		}
	})

	// The window O_NOFOLLOW cannot close: the final component is untouched and
	// still a regular file, but an intermediate directory of the path Resolve
	// resolved is replaced by a symlink leaving the roots. The open then follows
	// that symlink and would serve the outside file; only the identity check
	// (os.SameFile against the FileInfo Resolve admitted) refuses it.
	t.Run("intermediate directory swapped for a symlink leaving the roots", func(t *testing.T) {
		swapErr = nil
		f := newMediaFixture(t)
		s := newMediaServer(t, f, mediaChatSource(t, f))
		entries, _ := listMedia(t, s)
		diagram := entryNamed(t, entries, "pipeline")
		route := mediaPath(t, s) + "/" + diagram.ID + "/dark"

		// The outside directory holds a file of the same base name, so the
		// swapped-in directory resolves the very path that was judged while the
		// bytes belong to an inode outside every root.
		outsideDir := filepath.Join(t.TempDir(), "elsewhere")
		writeMediaFile(t, filepath.Join(outsideDir, filepath.Base(f.darkPNG)), "outside-bytes")

		swap(s, func(path string) error {
			dir := filepath.Dir(path) // <mediaDir>/diagrams
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			return os.Symlink(outsideDir, dir)
		})

		rec := doMedia(t, s, route)
		if swapErr != nil {
			t.Fatalf("swap the listed file's directory: %v", swapErr)
		}
		wantRefusal(t, rec, http.StatusNotFound, "no such media")
	})
}
