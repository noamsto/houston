package speech

import (
	"os/exec"
	"strings"
	"testing"
)

// TestBoundaryStdlibOnly guards the one hard rule this package exists for:
// speech/ never imports the rest of houston (see doc.go). `go list -deps`
// from the package directory lists every transitive import; anything
// non-standard other than the package itself is a violation.
func TestBoundaryStdlibOnly(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}

	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}

	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		if line != "github.com/noamsto/houston/speech" {
			t.Fatalf("speech package depends on non-stdlib package %q", line)
		}
	}
}
