package answer

import (
	"os"
	"path/filepath"
	"strings"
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
		{"claude-suggestion", "", true},
		{"claude-typed-styled", "fix the flaky test", true},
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

func TestQueuedHint(t *testing.T) {
	for name, want := range map[string]bool{
		"claude-queued":          true,
		"claude-busy":            false,
		"claude-empty":           false,
		"queued-only-scrollback": false,
	} {
		b, err := os.ReadFile(filepath.Join("testdata", "pending", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		if got := QueuedHint(string(b), fixtureWidth); got != want {
			t.Errorf("QueuedHint(%s) = %v, want %v", name, got, want)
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

func TestPendingInputStyled(t *testing.T) {
	rule := strings.Repeat("─", fixtureWidth)
	tests := []struct {
		name, top, body, want string
		ok                    bool
	}{
		{
			name: "multiline dim suggestion carried",
			body: "\x1b[39m❯\u00a0\x1b[2mfirst suggested line\n  second suggested line\x1b[0m",
			want: "",
			ok:   true,
		},
		{
			name: "multiline dim suggestion repeated",
			body: "\x1b[39m❯\u00a0\x1b[2mfirst suggested line\x1b[0m\n  \x1b[2msecond suggested line\x1b[0m",
			want: "",
			ok:   true,
		},
		{
			name: "combined sgr dim and color",
			body: "\x1b[39m❯\u00a0\x1b[2;38;5;246mdeploy halo\x1b[0m",
			want: "",
			ok:   true,
		},
		{
			name: "reset then dim",
			body: "\x1b[39m❯\u00a0\x1b[0;2mdeploy halo\x1b[0m",
			want: "",
			ok:   true,
		},
		{
			name: "truecolor not dim",
			body: "\x1b[39m❯\u00a0\x1b[38;2;153;153;153mtyped grey\x1b[0m",
			want: "typed grey",
			ok:   true,
		},
		{
			name: "256-color index 2 not dim",
			body: "\x1b[39m❯\u00a0\x1b[38;5;2mtyped green\x1b[0m",
			want: "typed green",
			ok:   true,
		},
		{
			name: "dim reset sgr 22 before typed",
			body: "\x1b[39m❯\u00a0\x1b[2m\x1b[22mtyped after reset",
			want: "typed after reset",
			ok:   true,
		},
		{
			name: "dim reset sgr 0 before typed",
			body: "\x1b[39m❯\u00a0\x1b[2m\x1b[0mtyped after reset",
			want: "typed after reset",
			ok:   true,
		},
		{
			name: "mixed typed then dim",
			body: "\x1b[39m❯\u00a0typed\x1b[2m dim\x1b[0m",
			want: "typed dim",
			ok:   true,
		},
		{
			name: "mixed dim then typed",
			body: "\x1b[39m❯\u00a0\x1b[2mdim\x1b[22m typed",
			want: "dim typed",
			ok:   true,
		},
		{
			name: "named session dim suggestion",
			top:  strings.Repeat("─", 47) + " my-session ─",
			body: "\x1b[39m❯\u00a0\x1b[2mdeploy halo\x1b[0m",
			want: "",
			ok:   true,
		},
		{
			name: "empty real nbsp box",
			body: "\x1b[39m❯\u00a0   ",
			want: "",
			ok:   true,
		},
		{
			name: "leading space after nbsp preserved",
			body: "\x1b[39m❯\u00a0  indented",
			want: "  indented",
			ok:   true,
		},
		{
			name: "pi pane dim text stays typed",
			body: "\x1b[2mpi dim input\x1b[0m",
			want: "pi dim input",
			ok:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top := tt.top
			if top == "" {
				top = rule
			}
			capture := top + "\n" + tt.body + "\n" + rule + "\n"
			got, ok := PendingInput(capture, fixtureWidth)
			if got != tt.want || ok != tt.ok {
				t.Errorf("PendingInput = %q, %v; want %q, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}
