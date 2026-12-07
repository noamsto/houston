package tmux

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// rawPaneScript stands in for an agent composer: bracketed paste is on, text
// inside paste brackets is inserted, a bare "I" outside them is a command and
// is swallowed, and Enter writes the buffer to the file named by $1.
const rawPaneScript = `
import os, sys, termios, tty
out = sys.argv[1]
fd = sys.stdin.fileno()
tty.setraw(fd)
sys.stdout.write("\x1b[?2004h")
sys.stdout.flush()
open(out + ".ready", "w").close()
buf = b""
data = b""
inpaste = False
while True:
    b = os.read(fd, 65536)
    if not b:
        break
    data += b
    while data:
        if data.startswith(b"\x1b[200~"):
            inpaste = True; data = data[6:]; continue
        if data.startswith(b"\x1b[201~"):
            inpaste = False; data = data[6:]; continue
        if b"\x1b[200~".startswith(data) or b"\x1b[201~".startswith(data):
            break
        c = data[:1]; data = data[1:]
        if c == b"\r" and not inpaste:
            with open(out + ".tmp", "wb") as f:
                f.write(buf)
            os.rename(out + ".tmp", out)
            buf = b""
            continue
        if c == b"I" and not inpaste:
            continue
        buf += c
`

func rawPaneClient(t *testing.T) (*Client, Pane, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	realTmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not found")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	// A socket path is capped near 100 bytes, too short for t.TempDir().
	sockDir, err := os.MkdirTemp("", "hx")
	if err != nil {
		t.Skip("no short temp dir for a tmux socket")
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	bin := t.TempDir()
	wrapper := "#!" + bash + "\nunset TMUX\nexec '" + realTmux + "' -S '" + sockDir + "/s' -f /dev/null \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(bin, "raw.py")
	if err := os.WriteFile(script, []byte(rawPaneScript), 0o644); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(bin, "received")
	c := &Client{tmuxPath: filepath.Join(bin, "tmux")}
	if err := c.run("new-session", "-d", "-s", "raw", "-x", "80", "-y", "24", "--", py, script, outFile); err != nil {
		t.Fatalf("start private tmux: %v", err)
	}
	t.Cleanup(func() { _ = c.run("kill-server") })
	out, err := c.output("display-message", "-t", "raw", "-p", "#{pane_id}")
	if err != nil {
		t.Fatalf("pane id: %v", err)
	}
	// paste-buffer -p only brackets once the pane has enabled it.
	pane := Pane{Session: "raw", ID: strings.TrimSpace(string(out))}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(outFile + ".ready"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stand-in composer never became ready")
		}
		time.Sleep(25 * time.Millisecond)
	}
	return c, pane, outFile
}

func waitReceived(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil {
			_ = os.Remove(path)
			return string(b)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("pane never received an Enter")
	return ""
}

// TestSendPastedKeepsLeadingCommandKey proves, against a real tmux pane, that
// typed text starting with a key the composer treats as a command loses it
// while a bracketed paste does not.
func TestSendPastedKeepsLeadingCommandKey(t *testing.T) {
	c, pane, outFile := rawPaneClient(t)
	ctx := context.Background()

	if err := c.SendKeys(ctx, pane, "Idk if this works", true); err != nil {
		t.Fatal(err)
	}
	if got := waitReceived(t, outFile); got != "dk if this works" {
		t.Fatalf("SendKeys delivered %q; the stand-in composer should have swallowed the leading I", got)
	}

	for _, text := range []string{
		"Idk if this works",
		"I",
		"ends with a semicolon;",
		"x; Idk",
		"עברית Ідея 日本語 😀",
		strings.Repeat("I long line ", 1500),
	} {
		if err := c.SendPasted(ctx, pane, text, true); err != nil {
			t.Fatalf("SendPasted(%.20q): %v", text, err)
		}
		if got := waitReceived(t, outFile); got != text {
			t.Errorf("SendPasted(%.20q) delivered %.40q (len %d, want %d)", text, got, len(got), len(text))
		}
	}
}
