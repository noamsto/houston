package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// TestPWACacheHeaders proves SPAHandler sends the cache policy the installable
// app depends on: the HTML shell, the manifest and the service worker are
// revalidated on every load, so a home-screen app picks up a deploy on its next
// open, while Vite's content-hashed /assets/ files are immutable. Any other
// file keeps the default (no Cache-Control at all), so a hand-placed asset such
// as a favicon is not pinned for a year.
func TestPWACacheHeaders(t *testing.T) {
	const cacheNoCache = "no-cache"
	const cacheImmutable = "public, max-age=31536000, immutable"

	uiFS := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><html><body>spa</body></html>")},
		"manifest.webmanifest": {Data: []byte(`{"name":"houston"}`)},
		"sw.js":                {Data: []byte("self.addEventListener('install', () => self.skipWaiting());")},
		"assets/index-abc123.js": {
			Data: []byte("console.log('houston');"),
		},
		"assets/index-abc123.css": {
			Data: []byte("body{background:#0d0d0d}"),
		},
		"logo.svg": {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
	}

	// A nil auth gate is safe: setCookie is a no-op on a nil gate, and no client
	// in this test comes from a loopback address.
	h := SPAHandler(uiFS, nil)

	get := func(t *testing.T, path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	t.Run("shell is no-cache", func(t *testing.T) {
		// The root serves index.html; without a cache header Safari caches it
		// heuristically and the home-screen app shows the previous deploy.
		rec := get(t, "/")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET / status %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != cacheNoCache {
			t.Errorf("GET / Cache-Control = %q, want %q", got, cacheNoCache)
		}
		if !strings.Contains(rec.Body.String(), "spa") {
			t.Errorf("GET / body %q, want index.html", rec.Body.String())
		}
	})

	t.Run("manifest is no-cache", func(t *testing.T) {
		rec := get(t, "/manifest.webmanifest")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /manifest.webmanifest status %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != cacheNoCache {
			t.Errorf("manifest Cache-Control = %q, want %q", got, cacheNoCache)
		}
		// The content type is set by the same handler branch; the cache header
		// must not disturb it.
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/manifest+json") {
			t.Errorf("manifest Content-Type = %q, want application/manifest+json", got)
		}
	})

	t.Run("service worker is no-cache", func(t *testing.T) {
		// A cached sw.js pins the worker: browsers check it for updates, but a
		// stale one never lets the new shell through.
		rec := get(t, "/sw.js")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /sw.js status %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != cacheNoCache {
			t.Errorf("sw.js Cache-Control = %q, want %q", got, cacheNoCache)
		}
	})

	t.Run("hashed assets are immutable", func(t *testing.T) {
		for _, path := range []string{"/assets/index-abc123.js", "/assets/index-abc123.css"} {
			rec := get(t, path)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status %d, want 200", path, rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != cacheImmutable {
				t.Errorf("%s Cache-Control = %q, want %q", path, got, cacheImmutable)
			}
		}
	})

	t.Run("other files keep no cache header", func(t *testing.T) {
		rec := get(t, "/logo.svg")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /logo.svg status %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "" {
			t.Errorf("logo.svg Cache-Control = %q, want no header", got)
		}
	})

	t.Run("spa fallback is no-cache", func(t *testing.T) {
		rec := get(t, "/some/unknown/route")
		if rec.Code != http.StatusOK {
			t.Fatalf("SPA fallback status %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != cacheNoCache {
			t.Errorf("SPA fallback Cache-Control = %q, want %q", got, cacheNoCache)
		}
		if got, want := rec.Body.String(), string(uiFS["index.html"].Data); got != want {
			t.Errorf("SPA fallback body %q, want index.html %q", got, want)
		}
	})
}
