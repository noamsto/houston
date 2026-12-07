package answer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPendingInput(t *testing.T) {
	tests := []struct {
		name, want string
		ok         bool
	}{
		{"claude-empty", "", true},
		{"claude-single", "fix the flaky test", true},
		{"claude-multi", "first line\nsecond line\n\nfourth line", true},
		{"claude-named", "hello there", true},
		{"claude-placeholder", "", true},
		{"claude-permission", "", false},
		{"claude-question", "", false},
		{"pi-empty", "", true},
		{"pi-single", "fix the flaky test", true},
		{"pi-multi", "first line\n  indented second\n\nfourth line", true},
		{"scrollback", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", "pending", tt.name+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			got, ok := PendingInput(string(b), fixtureWidth)
			if got != tt.want || ok != tt.ok {
				t.Errorf("PendingInput = %q, %v; want %q, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestBusy(t *testing.T) {
	for name, want := range map[string]bool{
		"claude-busy":          true,
		"claude-single":        false,
		"busy-only-scrollback": false,
	} {
		b, err := os.ReadFile(filepath.Join("testdata", "pending", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		if got := Busy(string(b), fixtureWidth); got != want {
			t.Errorf("Busy(%s) = %v, want %v", name, got, want)
		}
	}
}

func TestPendingInputNarrowPane(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "pending", "claude-single.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := PendingInput(string(b), fixtureWidth+1); ok || got != "" {
		t.Errorf("wider pane than the rules matched %q", got)
	}
}
