package speech

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLexiconApply(t *testing.T) {
	l, err := LoadPronunciations("")
	if err != nil {
		t.Fatal(err)
	}
	if l == nil {
		t.Fatal("empty path returned a nil lexicon")
	}
	tests := []struct {
		in, want string
	}{
		{"NIX", "nicks"},
		{"Nix", "nicks"},
		{"tmux", "tee mux"},
		{"The host tmux runs NixOS.", "The host tee mux runs nicks O S."},
		{"open a PR.", "open a P R."},
		{"tp-g6", "tee pee gee six"},
		{"pr", "P R"},
		{"halo", "hay-low"},
		{"mbp", "M B P"},
		{"CI", "C I"},
		{"repo", "reepo"},
		{"nixpkgs", "nixpkgs"},
		{"repository", "repository"},
		{"PRIME", "PRIME"},
		{"xtp-g6", "xtp-g6"},
		{"NixOS", "nicks O S"},
		{"/nix/store", "/nix/store"},
		{"foo/nix/bar", "foo/nix/bar"},
		{"nix/store", "nix/store"},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			if got := l.Apply(tc.in); got != tc.want {
				t.Fatalf("Apply(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	var none *Lexicon
	if got := none.Apply("Nix"); got != "nicks" {
		t.Fatalf("nil lexicon Apply(%q) = %q, want %q", "Nix", got, "nicks")
	}
}

func TestLexiconFileOverrides(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pronunciations")
	body := "nix = nicks-custom\n\nwidget = widge it\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := LoadPronunciations(path)
	if err != nil {
		t.Fatal(err)
	}
	if l == nil {
		t.Fatal("nil lexicon")
	}
	if got := l.Apply("nix"); got != "nicks-custom" {
		t.Fatalf("Apply(%q) = %q, want %q", "nix", got, "nicks-custom")
	}
	if got := l.Apply("tmux"); got != "tee mux" {
		t.Fatalf("Apply(%q) = %q, want the built-in", "tmux", got)
	}
	if got := l.Apply("widget"); got != "widge it" {
		t.Fatalf("Apply(%q) = %q, want the file term", "widget", got)
	}

	later := filepath.Join(dir, "later")
	if err := os.WriteFile(later, []byte("nix = first\nnix = second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	over, err := LoadPronunciations(later)
	if err != nil {
		t.Fatal(err)
	}
	if got := over.Apply("nix"); got != "second" {
		t.Fatalf("Apply(%q) = %q, want the later line", "nix", got)
	}
}

func TestLexiconFileErrors(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	if _, err := LoadPronunciations(missing); err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("missing file: err = %v, want the path", err)
	}

	tests := []struct {
		name, body, needle string
	}{
		{"no equals", "ok = fine\nnot a pair\n", ":2:"},
		{"blank then junk", "\nnot a pair\n", ":2:"},
		{"empty spoken", "nix =\n", ":1:"},
		{"empty term", "= nicks\n", ":1:"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "pronunciations")
			if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := LoadPronunciations(path)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.needle) {
				t.Fatalf("error %q, want %q", err, tc.needle)
			}
			if !strings.Contains(err.Error(), path) {
				t.Fatalf("error %q, want the path", err)
			}
		})
	}
}
