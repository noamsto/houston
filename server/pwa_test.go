package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// uiFile is a path inside the repo's ui/ tree, reached from this package's
// directory the way the other server tests load repo fixtures (see
// runs_crewaction_test.go: "../crewview/testdata/overview.ndjson").
func uiFile(rel string) string { return filepath.Join("..", "ui", rel) }

// TestPWAWebmanifestContentType proves SPAHandler serves a .webmanifest file as
// application/manifest+json whatever the host's mime table says, and that the
// SPA fallback for a client-side route still serves index.html.
func TestPWAWebmanifestContentType(t *testing.T) {
	uiFS := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><html><body>spa</body></html>")},
		"manifest.webmanifest": {Data: []byte(`{"name":"houston"}`)},
	}

	t.Run("manifest content type", func(t *testing.T) {
		// A nil auth gate is safe: setCookie is a no-op on a nil gate, and a
		// non-loopback peer never reaches it at all.
		h := SPAHandler(uiFS, nil)

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("manifest status %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/manifest+json") {
			t.Fatalf("manifest Content-Type %q, want application/manifest+json; the browser ignores the manifest otherwise", got)
		}
		if got := rec.Body.String(); got != `{"name":"houston"}` {
			t.Fatalf("manifest body %q, want the indexed file's content", got)
		}
	})

	t.Run("mime table is overridden", func(t *testing.T) {
		// The extension is known on this host's mime table (a system
		// /etc/mime.types may carry it), so the check above could pass without
		// SPAHandler doing anything. Mis-register the extension to prove the
		// handler sets the header itself rather than inheriting the table.
		original := mime.TypeByExtension(".webmanifest")
		if err := mime.AddExtensionType(".webmanifest", "application/octet-stream"); err != nil {
			t.Fatalf("mis-register .webmanifest: %v", err)
		}
		t.Cleanup(func() {
			// The mime table is process-global; put the host's entry back so no
			// other test in this package sees the stub. An empty result means
			// the host had no entry to restore.
			if original != "" {
				if err := mime.AddExtensionType(".webmanifest", original); err != nil {
					t.Errorf("restore .webmanifest mime entry: %v", err)
				}
			}
		})

		rec := httptest.NewRecorder()
		SPAHandler(uiFS, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))

		if got := rec.Header().Get("Content-Type"); got != "application/manifest+json" {
			t.Fatalf("manifest Content-Type %q with a misleading mime table, want application/manifest+json", got)
		}
	})

	t.Run("spa fallback", func(t *testing.T) {
		// The client-side routing fallback must be undisturbed by the content-type
		// special case: an unknown path is served index.html.
		rec := httptest.NewRecorder()
		SPAHandler(uiFS, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/fleet/some-run/chat", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("SPA fallback status %d, want 200", rec.Code)
		}
		if got := rec.Body.String(); !strings.Contains(got, "spa") {
			t.Fatalf("SPA fallback body %q, want index.html", got)
		}
		if got := rec.Header().Get("Content-Type"); strings.HasPrefix(got, "application/manifest+json") {
			t.Fatalf("SPA fallback got the manifest content type %q", got)
		}
	})
}

// TestPWAAssets asserts the installable-PWA assets the ui/ tree ships: the
// manifest's fields, every icon it declares (present on disk, a real PNG, at
// the declared size), the service worker's notification-only shape, and the
// index.html meta tags and links iOS and Chrome read.
func TestPWAAssets(t *testing.T) {
	t.Run("manifest", func(t *testing.T) {
		b, err := os.ReadFile(uiFile("public/manifest.webmanifest"))
		if err != nil {
			t.Fatalf("read manifest: %v", err)
		}
		var m struct {
			Name            string `json:"name"`
			ShortName       string `json:"short_name"`
			StartURL        string `json:"start_url"`
			Scope           string `json:"scope"`
			Display         string `json:"display"`
			BackgroundColor string `json:"background_color"`
			ThemeColor      string `json:"theme_color"`
			Icons           []struct {
				Src     string `json:"src"`
				Sizes   string `json:"sizes"`
				Type    string `json:"type"`
				Purpose string `json:"purpose"`
			} `json:"icons"`
		}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("manifest is not JSON: %v", err)
		}

		want := []struct{ field, got, want string }{
			{"name", m.Name, "houston"},
			{"short_name", m.ShortName, "houston"},
			{"start_url", m.StartURL, "/#/fleet"},
			{"scope", m.Scope, "/"},
			{"display", m.Display, "standalone"},
		}
		for _, w := range want {
			if w.got != w.want {
				t.Errorf("manifest %s = %q, want %q", w.field, w.got, w.want)
			}
		}
		if m.BackgroundColor == "" {
			t.Error("manifest background_color is empty; the splash screen would be white")
		}
		if m.ThemeColor == "" {
			t.Error("manifest theme_color is empty")
		}

		if len(m.Icons) < 3 {
			t.Fatalf("manifest declares %d icons, want at least 3 (192, 512, maskable 512)", len(m.Icons))
		}
		anySmall, anyLarge, maskable := false, false, false
		for _, icon := range m.Icons {
			if icon.Type != "image/png" {
				t.Errorf("icon %q type %q, want image/png", icon.Src, icon.Type)
			}
			want, err := parseIconSizes(icon.Sizes)
			if err != nil {
				t.Errorf("icon %q sizes %q: %v", icon.Src, icon.Sizes, err)
				continue
			}

			// The manifest's src is a web path rooted at public/.
			file := uiFile(filepath.Join("public", strings.TrimPrefix(icon.Src, "/")))
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Errorf("icon %q: %v", icon.Src, err)
				continue
			}
			cfg, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Errorf("icon %q does not decode as image/png: %v", icon.Src, err)
				continue
			}
			if got := cfg.Bounds().Dx(); got != want {
				t.Errorf("icon %q is %dpx wide, manifest declares %d", icon.Src, got, want)
			}
			if got := cfg.Bounds().Dy(); got != want {
				t.Errorf("icon %q is %dpx tall, manifest declares %d", icon.Src, got, want)
			}

			switch {
			case icon.Purpose == "maskable" && want == 512:
				maskable = true
			case want == 192:
				anySmall = true
			case want == 512:
				anyLarge = true
			}
		}
		if !anySmall || !anyLarge || !maskable {
			t.Errorf("manifest icons cover 192=%v 512=%v maskable512=%v, want all three", anySmall, anyLarge, maskable)
		}

		// The apple-touch-icon is linked from index.html, not declared here; it
		// must still be a 180px PNG on disk.
		apple := uiFile("public/icons/apple-touch-icon.png")
		raw, err := os.ReadFile(apple)
		if err != nil {
			t.Fatalf("apple-touch-icon: %v", err)
		}
		cfg, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("apple-touch-icon does not decode as image/png: %v", err)
		}
		if cfg.Bounds().Dx() != 180 || cfg.Bounds().Dy() != 180 {
			t.Errorf("apple-touch-icon is %dx%d, want 180x180", cfg.Bounds().Dx(), cfg.Bounds().Dy())
		}
	})

	t.Run("service worker", func(t *testing.T) {
		b, err := os.ReadFile(uiFile("public/sw.js"))
		if err != nil {
			t.Fatalf("read sw.js: %v", err)
		}
		sw := string(b)
		for _, want := range []string{"install", "activate", "push", "notificationclick", "skipWaiting", "clients.claim", "showNotification"} {
			if !strings.Contains(sw, want) {
				t.Errorf("sw.js does not mention %q", want)
			}
		}
		// A fetch handler is the documented non-goal: the worker exists for push
		// only, so it must never join the request path.
		for _, bad := range []string{"'fetch'", `"fetch"`, "onfetch"} {
			if strings.Contains(sw, bad) {
				t.Errorf("sw.js registers a fetch listener (%q found); it must stay notification-only", bad)
			}
		}
	})

	t.Run("index.html", func(t *testing.T) {
		b, err := os.ReadFile(uiFile("index.html"))
		if err != nil {
			t.Fatalf("read index.html: %v", err)
		}
		html := string(b)

		for _, want := range []string{
			`<link rel="manifest" href="/manifest.webmanifest"`,
			`rel="apple-touch-icon"`,
			`name="theme-color"`,
			`name="apple-mobile-web-app-capable"`,
			`name="apple-mobile-web-app-title"`,
			`name="apple-mobile-web-app-status-bar-style"`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("index.html is missing %s", want)
			}
		}
		// black, not black-translucent: content under the status bar would need
		// safe-area insets the app does not set.
		if !strings.Contains(html, `name="apple-mobile-web-app-status-bar-style" content="black"`) {
			t.Errorf("index.html status bar style is not black")
		}
		if !strings.Contains(html, `name="theme-color" content="#`) {
			t.Errorf("index.html theme-color has no colour value")
		}

		// A linked asset that is not on disk is a broken install.
		for _, link := range []string{"/manifest.webmanifest", "/icons/apple-touch-icon.png"} {
			if _, err := os.Stat(uiFile(filepath.Join("public", strings.TrimPrefix(link, "/")))); err != nil {
				t.Errorf("index.html links %s: %v", link, err)
			}
		}
	})
}

// parseIconSizes decodes a manifest sizes entry ("192x192") into its width; the
// assets are square, so one number is enough to compare both dimensions.
func parseIconSizes(sizes string) (int, error) {
	w, h, ok := strings.Cut(sizes, "x")
	if !ok {
		return 0, fmt.Errorf("no 'x' separator")
	}
	var n, m int
	if _, err := fmt.Sscanf(w, "%d", &n); err != nil {
		return 0, err
	}
	if _, err := fmt.Sscanf(h, "%d", &m); err != nil {
		return 0, err
	}
	if n != m {
		return 0, fmt.Errorf("not square (%d != %d)", n, m)
	}
	return n, nil
}
