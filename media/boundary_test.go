package media

import (
	"os/exec"
	"strings"
	"testing"
)

// TestBoundaryStdlibOnly guards the rule this package exists for: media/ holds
// the whole serving policy and imports only the standard library plus houston's
// chat readers — never the server, the runs registry or anything else that could
// drag a request path into the judgement. `go list -deps` from the package
// directory lists every transitive import; anything non-standard other than
// those two packages is a violation.
func TestBoundaryStdlibOnly(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}

	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}

	allowed := map[string]bool{
		"github.com/noamsto/houston/media": true,
		"github.com/noamsto/houston/chat":  true,
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		if !allowed[line] {
			t.Fatalf("media package depends on non-stdlib package %q", line)
		}
	}
}
