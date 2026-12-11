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
//
// The test seam replaces the file at exactly that instant, which is the window
// the open's own flags and checks close.
func TestMediaOpenJudgesTheDescriptor(t *testing.T) {
	// swapErr is written by the seam and read once the request is answered; the
	// seam runs on the handler's goroutine, so it reports its own failure here
	// rather than through t.Fatal.
	var swapErr error

	// swap replaces the listed file once, the first time the handler is about
	// to open it, and clears the seam so every later request is ordinary.
	swap := func(replace func(path string) error) {
		mediaBeforeOpen = func(path string) {
			mediaBeforeOpen = nil
			swapErr = replace(path)
		}
		t.Cleanup(func() { mediaBeforeOpen = nil })
	}

	// sharedFile is the fixture's listed "diagram.png" behind a server, and the
	// file route that serves it.
	sharedFile := func(t *testing.T) (*Server, string) {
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
		swap(func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Symlink(outside, path)
		})

		s, path := sharedFile(t)
		rec := doMedia(t, s, path)
		if swapErr != nil {
			t.Fatalf("swap the listed file: %v", swapErr)
		}
		wantRefusal(t, rec, http.StatusNotFound, "no such media")
	})

	t.Run("swapped for a FIFO", func(t *testing.T) {
		swap(func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return syscall.Mkfifo(path, 0o644)
		})

		s, path := sharedFile(t)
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
}
