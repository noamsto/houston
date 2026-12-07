// tmux/client.go
package tmux

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	rtmux "github.com/noamsto/tmux-remux/pkg/tmux"
)

// ErrPaneNotFound indicates tmux ran and confirmed the pane is gone, as
// opposed to tmux being unreachable or timing out.
var ErrPaneNotFound = errors.New("pane not found")

// ServerMismatch reports whether a and b are both known and disagree. An
// unknown side (empty) is never a mismatch.
func ServerMismatch(a, b string) bool { return a != "" && b != "" && a != b }

// StripTmuxEscapes removes tmux style directives like #[fg=color] from text.
func StripTmuxEscapes(s string) string { return rtmux.StripTmuxEscapes(s) }

// cmdTimeout is the maximum time any single tmux command is allowed to run.
const cmdTimeout = 5 * time.Second

type Session struct {
	Name         string    `json:"name"`
	Created      time.Time `json:"created"`
	Windows      int       `json:"windows"`
	Attached     bool      `json:"attached"`
	LastActivity time.Time `json:"last_activity"`
}

type Window struct {
	Index        int       `json:"index"`
	Name         string    `json:"name"`
	Active       bool      `json:"active"`
	Panes        int       `json:"panes"`
	LastActivity time.Time `json:"last_activity"` // window_activity timestamp
	Path         string    `json:"path"`          // pane_current_path from active pane
	Branch       string    `json:"branch"`        // git branch name derived from Path
}

type Pane struct {
	Session string `json:"session"`
	Window  int    `json:"window"`
	Index   int    `json:"index"`
	// ID is the tmux pane id, e.g. %307; when set, Target() addresses exactly
	// this pane.
	ID string `json:"-"`
	// Server is the pid of the tmux server that currently answers for ID, as
	// of this resolution. Internal only, like ID above.
	Server string `json:"-"`
}

type PaneInfo struct {
	Index   int    `json:"index"`
	Active  bool   `json:"active"`
	ID      string `json:"-"` // pane_id, e.g. %307
	Server  string `json:"-"` // pid of the tmux server that listed the pane
	Command string `json:"command"`
	Path    string `json:"path"`  // pane_current_path
	Title   string `json:"title"` // pane_title (can be set with nerd fonts)
}

func (p Pane) Target() string {
	if p.ID != "" {
		return p.ID
	}
	// If window/pane are default (0), just use session name
	// This lets tmux pick the active window/pane
	if p.Window == 0 && p.Index == 0 {
		return p.Session
	}
	return fmt.Sprintf("%s:%d.%d", p.Session, p.Window, p.Index)
}

// URLTarget returns a URL-safe version of Target() for use in URLs.
// Session names with / are encoded to %2F.
func (p Pane) URLTarget() string {
	target := p.Target()
	return strings.ReplaceAll(target, "/", "%2F")
}

type Client struct {
	tmuxPath string

	// sendLocks holds one *sync.Mutex per pane target; SendKeys keeps it across
	// its text, settle and Enter so concurrent text sends cannot interleave.
	// Single keys (SendSpecialKey) deliberately skip it.
	sendLocks sync.Map
}

func NewClient() *Client {
	return &Client{tmuxPath: "tmux"}
}

// output runs a tmux command with a timeout and returns its stdout. -u forces
// the client to treat its output as UTF-8: outside a UTF-8 locale tmux rewrites
// control characters in -F output to '_', corrupting the option separators. The
// client's locale — not the server's — governs this, and -u needs no locale
// database.
func (c *Client) output(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	argv := append([]string{"-u"}, args...)
	return exec.CommandContext(ctx, c.tmuxPath, argv...).Output() //nolint:gosec // tmuxPath is the resolved tmux binary; args are built by callers
}

// run runs a tmux command with a timeout, discarding output.
func (c *Client) run(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	return exec.CommandContext(ctx, c.tmuxPath, args...).Run() //nolint:gosec // tmuxPath is the resolved tmux binary; args are built by callers
}

// remux returns the tmux-remux client that owns the list/parse code. It is
// built per call so it always follows c.tmuxPath. UTF-8 mode and the timeout
// match output().
func (c *Client) remux() *rtmux.Client {
	return rtmux.NewClient(c.tmuxPath).SetUTF8(true).SetTimeout(cmdTimeout)
}

func sessionFromRow(r rtmux.SessionRow) Session {
	return Session{
		Name:         StripTmuxEscapes(r.Name),
		Created:      time.Unix(r.Created, 0),
		Windows:      r.Windows,
		Attached:     r.Attached == 1,
		LastActivity: time.Unix(r.LastActivity, 0),
	}
}

func windowFromRow(r rtmux.WindowRow) Window {
	return Window{
		Index:        r.Index,
		Name:         StripTmuxEscapes(r.Name),
		Active:       r.Active,
		Panes:        r.Panes,
		LastActivity: time.Unix(r.LastActivity, 0),
		Path:         r.Path,
	}
}

func paneInfoFromRow(r rtmux.PaneRow) PaneInfo {
	var server string // empty, as before, when tmux gave none
	if r.ServerPID != 0 {
		server = strconv.Itoa(r.ServerPID)
	}
	return PaneInfo{
		Index:   r.PaneIndex,
		Active:  r.Active,
		ID:      r.ID,
		Server:  server,
		Command: r.Command,
		Path:    r.Cwd,
		Title:   StripTmuxEscapes(r.Title),
	}
}

func (c *Client) ListSessions() ([]Session, error) {
	rows, err := c.remux().ListSessions(context.Background())
	if err != nil {
		return nil, err
	}
	var sessions []Session
	for _, r := range rows {
		sessions = append(sessions, sessionFromRow(r))
	}
	return sessions, nil
}

func (c *Client) ListWindows(session string) ([]Window, error) {
	// Run + ParseWindows rather than rtmux.Client.ListWindows: that lists every
	// window (-a) and reads decoration options once per window, none of which a
	// single session's listing needs.
	rc := c.remux()
	out, err := rc.Run(context.Background(), []string{"list-windows", "-t", session, "-F", rc.WindowFormat()})
	if err != nil {
		return nil, err
	}
	rows, err := rtmux.ParseWindows(out)
	if err != nil {
		return nil, err
	}

	var windows []Window
	var firstPath string // Use first window path to get worktrees
	for _, r := range rows {
		if firstPath == "" {
			firstPath = r.Path
		}
		windows = append(windows, windowFromRow(r))
	}

	// Get worktrees and populate branch names
	if firstPath != "" {
		worktrees, _ := GetWorktrees(firstPath)
		for i := range windows {
			windows[i].Branch = GetBranchForPath(windows[i].Path, worktrees)
		}
	}

	return windows, nil
}

func (c *Client) ListPanes(session string, window int) ([]PaneInfo, error) {
	rows, err := c.remux().ListPanes(context.Background())
	if err != nil {
		return nil, err
	}
	var panes []PaneInfo
	for _, r := range rows {
		if r.Session == session && r.WindowIndex == window {
			panes = append(panes, paneInfoFromRow(r))
		}
	}
	return panes, nil
}

// CaptureResult holds the captured pane output and detected mode
type CaptureResult struct {
	Output     string `json:"output"`
	CursorX    int    `json:"cursor_x"`     // 0-indexed cursor column in visible area
	CursorY    int    `json:"cursor_y"`     // 0-indexed cursor row in visible area
	PaneWidth  int    `json:"pane_width"`   // visible columns in the pane
	PaneHeight int    `json:"pane_height"`  // visible rows in the pane
	Mode       string `json:"mode"`         // "insert", "normal", or ""
	StatusLine string `json:"status_line"`  // Full status line with ANSI colors intact
	AltScreen  bool   `json:"alternate_on"` // the app is on the alternate screen
	MouseSGR   bool   `json:"mouse_on"`     // the app tracks the mouse and wants SGR encoding
	ModeKnown  bool   `json:"-"`            // AltScreen/MouseSGR were read; false when the query failed
}

func (c *Client) CapturePane(p Pane, lines int) (string, error) {
	result, err := c.CapturePaneWithMode(p, lines)
	if err != nil {
		return "", err
	}
	return result.Output, nil
}

// CapturePaneCursor captures the pane like CapturePane and also returns the
// cursor's 0-based column and row within the visible screen. One tmux
// invocation reads both, so the cursor cannot move between them.
func (c *Client) CapturePaneCursor(p Pane, lines int) (string, int, int, error) {
	out, err := c.output("display-message", "-t", p.Target(), "-p", "#{cursor_x},#{cursor_y}", ";",
		"capture-pane", "-t", p.Target(), "-p", "-e", "-N", "-S", fmt.Sprintf("-%d", lines))
	if err != nil {
		return "", 0, 0, fmt.Errorf("capture-pane failed: %w", err)
	}
	return splitCursorCapture(string(out))
}

// splitCursorCapture splits CapturePaneCursor's output: the cursor line, then
// the capture.
func splitCursorCapture(out string) (string, int, int, error) {
	first, capture, ok := strings.Cut(out, "\n")
	if !ok {
		return "", 0, 0, fmt.Errorf("capture-pane cursor: no newline in output")
	}
	xs, ys, ok := strings.Cut(first, ",")
	if !ok {
		return "", 0, 0, fmt.Errorf("capture-pane cursor %q: want x,y", first)
	}
	x, err := strconv.Atoi(xs)
	if err != nil {
		return "", 0, 0, fmt.Errorf("capture-pane cursor %q: %w", first, err)
	}
	y, err := strconv.Atoi(ys)
	if err != nil {
		return "", 0, 0, fmt.Errorf("capture-pane cursor %q: %w", first, err)
	}
	return strings.ReplaceAll(capture, "␛", "\x1b"), x, y, nil
}

// CapturePaneWidth captures the pane like CapturePane and also returns the
// pane's width in cells. One tmux invocation reads both, so the width and the
// content cannot disagree after a resize.
func (c *Client) CapturePaneWidth(p Pane, lines int) (string, int, error) {
	out, err := c.output("display-message", "-t", p.Target(), "-p", "#{pane_width}", ";",
		"capture-pane", "-t", p.Target(), "-p", "-e", "-N", "-S", fmt.Sprintf("-%d", lines))
	if err != nil {
		return "", 0, fmt.Errorf("capture-pane failed: %w", err)
	}
	return splitWidthCapture(string(out))
}

// splitWidthCapture splits CapturePaneWidth's output: the width line, then the
// capture.
func splitWidthCapture(out string) (string, int, error) {
	first, capture, ok := strings.Cut(out, "\n")
	if !ok {
		return "", 0, fmt.Errorf("capture-pane width: no newline in output")
	}
	width, err := strconv.Atoi(first)
	if err != nil {
		return "", 0, fmt.Errorf("capture-pane width %q: %w", first, err)
	}
	return strings.ReplaceAll(capture, "␛", "\x1b"), width, nil
}

func (c *Client) CapturePaneWithMode(p Pane, lines int) (CaptureResult, error) {
	out, err := c.output("capture-pane",
		"-t", p.Target(),
		"-p",
		"-e", // Include ANSI escape sequences (colors)
		"-N", // Preserve trailing blank lines (deterministic line count)
		"-S", fmt.Sprintf("-%d", lines))
	if err != nil {
		return CaptureResult{}, fmt.Errorf("capture-pane failed: %w", err)
	}

	raw := string(out)
	// Convert ESC symbol (␛, U+241B) to actual ESC character (\x1b) for ANSI processing
	raw = strings.ReplaceAll(raw, "␛", "\x1b")

	// Get cursor position and pane dimensions so seeds can sync xterm.js cursor
	var cursorX, cursorY, paneWidth, paneHeight int
	var altScreen, mouseSGR, modeKnown bool
	if cursorOut, err := c.output("display-message", "-t", p.Target(), "-p", "#{cursor_x},#{cursor_y},#{pane_width},#{pane_height},#{alternate_on},#{mouse_any_flag},#{mouse_sgr_flag}"); err == nil {
		parts := strings.Split(strings.TrimSpace(string(cursorOut)), ",")
		if len(parts) == 7 {
			modeKnown = true
			altScreen = parts[4] == "1"
			mouseSGR = parts[5] == "1" && parts[6] == "1"
			cursorX, _ = strconv.Atoi(parts[0])
			cursorY, _ = strconv.Atoi(parts[1])
			paneWidth, _ = strconv.Atoi(parts[2])
			paneHeight, _ = strconv.Atoi(parts[3])
		}
	}

	// Return raw output - agent-specific filtering done by caller
	return CaptureResult{
		Output:     raw,
		CursorX:    cursorX,
		CursorY:    cursorY,
		PaneWidth:  paneWidth,
		PaneHeight: paneHeight,
		Mode:       "", // Agent-specific; set by caller
		StatusLine: "", // Agent-specific; set by caller
		AltScreen:  altScreen,
		MouseSGR:   mouseSGR,
		ModeKnown:  modeKnown,
	}, nil
}

// GetPaneID returns the tmux pane ID (e.g. "%42") for a given pane target.
func (c *Client) GetPaneID(p Pane) (string, error) {
	out, err := c.output("display-message", "-t", p.Target(), "-p", "#{pane_id}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// goneServerStderrMarkers are the stderr substrings tmux is known to print
// on exit 1 when the pane/server it was asked about no longer exists:
// "can't find" (session/window/pane resolution failed on a live server),
// "No such file or directory" (the socket path itself is absent), and
// "no server running" (the socket file survives but its server has exited,
// e.g. last session ended, kill-server, or a crash).
var goneServerStderrMarkers = []string{
	"can't find",
	"No such file or directory",
	"no server running",
}

// IsGoneMessage reports whether msg — tmux's stderr, or an error carrying it
// — says the pane, window, session or server it was asked about no longer
// exists, as opposed to tmux being unreachable or failing some other way.
func IsGoneMessage(msg string) bool {
	for _, marker := range goneServerStderrMarkers {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// ResolvePane looks up a pane id's current session, window, index and the
// pid of the tmux server that resolved it. tmux reports a gone pane either by
// exiting 0 with every pane-specific field blank (a live server that doesn't
// know the id — #{pid} names the server itself, not the pane, so it stays
// populated even then) or by exiting 1 with one of goneServerStderrMarkers.
// Any other exit-1 failure, such as a protocol mismatch with an older
// running server or an unreadable socket, means tmux is unreachable and is
// returned with tmux's own message.
func (c *Client) ResolvePane(paneID string) (Pane, error) {
	out, err := c.output("display-message", "-t", paneID, "-p", "#{pid} #{window_index} #{pane_index} #{session_name}")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			if IsGoneMessage(string(exitErr.Stderr)) {
				return Pane{}, fmt.Errorf("%w: %s", ErrPaneNotFound, paneID)
			}
			return Pane{}, fmt.Errorf("tmux display-message: %w: %s", err, bytes.TrimSpace(exitErr.Stderr))
		}
		return Pane{}, err
	}
	// Session last, and only the newline trimmed: session names may contain
	// spaces.
	line := strings.TrimSuffix(string(out), "\n")
	parts := strings.SplitN(line, " ", 4)
	if len(parts) != 4 {
		return Pane{}, fmt.Errorf("unexpected display-message output for %s: %q", paneID, line)
	}
	if parts[1] == "" {
		// #{pid} (parts[0]) is always populated on a live server, so it can no
		// longer signal "gone" on its own; window_index blank is what a
		// server that doesn't know paneID leaves behind instead.
		return Pane{}, fmt.Errorf("%w: %s", ErrPaneNotFound, paneID)
	}
	window, err := strconv.Atoi(parts[1])
	if err != nil {
		return Pane{}, fmt.Errorf("unexpected window index for %s: %q", paneID, parts[1])
	}
	index, err := strconv.Atoi(parts[2])
	if err != nil {
		return Pane{}, fmt.Errorf("unexpected pane index for %s: %q", paneID, parts[2])
	}
	return Pane{ID: paneID, Session: parts[3], Window: window, Index: index, Server: parts[0]}, nil
}

// SendRawKeys sends literal text to a pane using hex encoding (-H).
// This safely passes any byte including control characters.
func (c *Client) SendRawKeys(p Pane, text string) error {
	var hexBytes strings.Builder
	for i := 0; i < len(text); i++ {
		if i > 0 {
			hexBytes.WriteByte(' ')
		}
		fmt.Fprintf(&hexBytes, "%02x", text[i])
	}
	return c.run("send-keys", "-t", p.Target(), "-H", hexBytes.String())
}

// sendChunkBytes keeps each send-keys argv well under tmux's ~16 KB
// "command too long" limit. The 50 MiB input body cap bounds how many
// spawns one SendKeys can make.
const sendChunkBytes = 8 << 10

// enterSettle separates the text from Enter: two back-to-back spawns reach a
// TUI agent as one burst, which it treats as a paste, so Enter would become a
// newline in its input box instead of submitting.
const enterSettle = 75 * time.Millisecond

// DeliveryPartialError wraps a cause after some of a send already reached tmux.
type DeliveryPartialError struct {
	Err error
}

func (e *DeliveryPartialError) Error() string {
	if e.Err == nil {
		return "partial send"
	}
	return "partial send: " + e.Err.Error()
}

func (e *DeliveryPartialError) Unwrap() error { return e.Err }

func (c *Client) SendKeys(ctx context.Context, p Pane, keys string, enter bool) error {
	mu, _ := c.sendLocks.LoadOrStore(p.Target(), new(sync.Mutex))
	lock := mu.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	delivered := 0
	if strings.ContainsAny(keys, "\r\n") {
		// Agent TUIs drop typed LF bytes; a bracketed paste carries the breaks.
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.pasteText(ctx, p, keys); err != nil {
			return err
		}
		delivered++
	} else {
		for _, chunk := range splitSendChunks(keys) {
			if err := ctx.Err(); err != nil {
				return failSend(delivered, err)
			}
			// "--" stops tmux parsing text such as "-l" or "-1 x" as flags.
			if err := c.run("send-keys", "-t", p.Target(), "-l", "--", escapeTrailingSemicolon(chunk)); err != nil {
				return failSend(delivered, err)
			}
			delivered++
		}
	}

	if enter {
		return c.sendEnter(ctx, p, keys != "", delivered)
	}
	return nil
}

// SendPasted delivers text as one bracketed paste, so an agent TUI inserts it
// verbatim instead of interpreting each typed key (a leading "I" is a command
// in a vim-style composer's normal mode). Locking, the Enter settle and
// partial-delivery errors match SendKeys.
func (c *Client) SendPasted(ctx context.Context, p Pane, text string, enter bool) error {
	mu, _ := c.sendLocks.LoadOrStore(p.Target(), new(sync.Mutex))
	lock := mu.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	delivered := 0
	if text != "" {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.pasteText(ctx, p, text); err != nil {
			return err
		}
		delivered++
	}
	if enter {
		return c.sendEnter(ctx, p, text != "", delivered)
	}
	return nil
}

// failSend marks an error partial once some of a send already reached tmux.
func failSend(delivered int, err error) error {
	if delivered == 0 {
		return err
	}
	return &DeliveryPartialError{Err: err}
}

// sendEnter sends Enter as its own key, after enterSettle when text preceded it.
func (c *Client) sendEnter(ctx context.Context, p Pane, settle bool, delivered int) error {
	if settle {
		timer := time.NewTimer(enterSettle)
		select {
		case <-ctx.Done():
			timer.Stop()
			return failSend(delivered, ctx.Err())
		case <-timer.C:
		}
	} else if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.run("send-keys", "-t", p.Target(), "Enter"); err != nil {
		return failSend(delivered, err)
	}
	return nil
}

// pasteText delivers text as a bracketed paste through a private tmux buffer.
// The text travels on load-buffer's stdin, never in argv. A paste that fails
// after the buffer loaded may have reached the pane, so only a load failure is
// a clean error.
func (c *Client) pasteText(ctx context.Context, p Pane, text string) error {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	buf := "houston-" + hex.EncodeToString(rnd[:])

	// tmux turns each LF into the CR a terminal paste sends; CRLF would double.
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if err := c.runStdin(ctx, text, "load-buffer", "-b", buf, "-"); err != nil {
		// A timeout can fire after tmux accepted the buffer.
		_ = c.runStdin(context.WithoutCancel(ctx), "", "delete-buffer", "-b", buf)
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = c.runStdin(context.WithoutCancel(ctx), "", "delete-buffer", "-b", buf)
		return err
	}
	if err := c.runStdin(ctx, "", "paste-buffer", "-p", "-d", "-b", buf, "-t", p.Target()); err != nil {
		// -d only deletes after a successful paste.
		_ = c.runStdin(context.WithoutCancel(ctx), "", "delete-buffer", "-b", buf)
		return &DeliveryPartialError{Err: err}
	}
	return nil
}

// runStdin runs a tmux command feeding stdin, bounded by cmdTimeout and ctx.
func (c *Client) runStdin(ctx context.Context, stdin string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.tmuxPath, args...) //nolint:gosec // tmuxPath is the resolved tmux binary; args are built by callers
	cmd.Stdin = strings.NewReader(stdin)
	return cmd.Run()
}

// splitSendChunks cuts s into pieces of at most sendChunkBytes, never inside a rune.
func splitSendChunks(s string) []string {
	var chunks []string
	for len(s) > sendChunkBytes {
		n := sendChunkBytes
		for i := 0; i < utf8.UTFMax-1 && !utf8.RuneStart(s[n]); i++ {
			n--
		}
		chunks = append(chunks, s[:n])
		s = s[n:]
	}
	if s != "" {
		chunks = append(chunks, s)
	}
	return chunks
}

// escapeTrailingSemicolon protects an argv element ending in ";" from tmux
// treating it as a command separator and dropping it; tmux turns a trailing
// `\;` back into ";".
func escapeTrailingSemicolon(chunk string) string {
	if !strings.HasSuffix(chunk, ";") {
		return chunk
	}
	return chunk[:len(chunk)-1] + `\;`
}

func (c *Client) SendSpecialKey(p Pane, key string) error {
	return c.run("send-keys", "-t", p.Target(), key)
}

// GetPaneLocation finds the window and pane index for a given pane ID
// Returns window index, pane index, and error
func (c *Client) GetPaneLocation(session string, paneID int) (int, int, error) {
	out, err := c.output("list-panes", "-s", "-t", session, "-F",
		"#{pane_id}|#{window_index}|#{pane_index}")
	if err != nil {
		return 0, 0, err
	}

	target := fmt.Sprintf("%%%d", paneID)
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			continue
		}
		if parts[0] == target {
			winIdx, _ := strconv.Atoi(parts[1])
			paneIdx, _ := strconv.Atoi(parts[2])
			return winIdx, paneIdx, nil
		}
	}

	return 0, 0, fmt.Errorf("pane %%%d not found", paneID)
}

// ResizePane resizes a pane by the given adjustment in lines/columns.
// direction: "U" (up), "D" (down), "L" (left), "R" (right)
// adjustment: number of lines/columns to resize by (default 5)
func (c *Client) ResizePane(p Pane, direction string, adjustment int) error {
	if adjustment <= 0 {
		adjustment = 5
	}
	return c.run("resize-pane", "-t", p.Target(), "-"+direction, strconv.Itoa(adjustment))
}

// ZoomPane toggles zoom on a pane (maximizes/restores).
func (c *Client) ZoomPane(p Pane) error {
	return c.run("resize-pane", "-t", p.Target(), "-Z")
}

// IsZoomed returns whether the pane's window is currently in zoomed state.
func (c *Client) IsZoomed(p Pane) (bool, error) {
	out, err := c.output("display-message", "-t", p.Target(), "-p", "#{window_zoomed_flag}")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) == "1", nil
}

// PaneInMode reports whether the pane is in a mode such as copy mode, which
// takes the keys sent to it instead of the program.
func (c *Client) PaneInMode(p Pane) (bool, error) {
	out, err := c.output("display-message", "-t", p.Target(), "-p", "#{pane_in_mode}")
	if err != nil {
		return false, err
	}
	return parsePaneInMode(string(out)), nil
}

// parsePaneInMode reads #{pane_in_mode}, a count of stacked modes (view-mode
// under copy-mode reports 2). An unreadable value counts as in mode so the
// caller refuses to type rather than send keys a mode would swallow.
func parsePaneInMode(s string) bool {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return err != nil || n > 0
}

// ScrollState is what decides whether forwarded scroll input may reach a pane.
type ScrollState struct {
	AltScreen bool // the app is on the alternate screen
	MouseSGR  bool // the app tracks the mouse and wants SGR encoding
	InMode    bool // a mode such as copy mode takes the pane's keys
}

// PaneScrollState reads the pane's scroll-relevant state in one tmux call, so
// the flags cannot disagree with each other.
func (c *Client) PaneScrollState(p Pane) (ScrollState, error) {
	out, err := c.output("display-message", "-t", p.Target(), "-p", "#{alternate_on},#{mouse_any_flag},#{mouse_sgr_flag},#{pane_in_mode}")
	if err != nil {
		return ScrollState{}, err
	}
	return parseScrollState(string(out))
}

// parseScrollState reads PaneScrollState's format. MouseSGR needs both mouse
// flags, as in CapturePaneWithMode.
func parseScrollState(s string) (ScrollState, error) {
	parts := strings.Split(strings.TrimSpace(s), ",")
	if len(parts) != 4 {
		return ScrollState{}, fmt.Errorf("scroll state %q: want 4 fields", s)
	}
	return ScrollState{
		AltScreen: parts[0] == "1",
		MouseSGR:  parts[1] == "1" && parts[2] == "1",
		InMode:    parsePaneInMode(parts[3]),
	}, nil
}

// WindowPaneCount returns the number of panes in the pane's window.
func (c *Client) WindowPaneCount(p Pane) (int, error) {
	out, err := c.output("display-message", "-t", p.Target(), "-p", "#{window_panes}")
	if err != nil {
		return 0, err
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n, nil
}

// ForceRedraw sends SIGWINCH to the pane's foreground process by resizing
// to the current dimensions. This forces TUI apps to redraw.
func (c *Client) ForceRedraw(p Pane) error {
	w, h, err := c.GetPaneSize(p)
	if err != nil {
		return err
	}
	return c.run("resize-pane", "-t", p.Target(), "-x", strconv.Itoa(w), "-y", strconv.Itoa(h))
}

// GetPaneSize returns the width and height of a pane.
func (c *Client) GetPaneSize(p Pane) (width, height int, err error) {
	out, err := c.output("display-message", "-t", p.Target(), "-p", "#{pane_width}x#{pane_height}")
	if err != nil {
		return 0, 0, err
	}
	parts := strings.Split(strings.TrimSpace(string(out)), "x")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("unexpected output format: %s", string(out))
	}
	width, _ = strconv.Atoi(parts[0])
	height, _ = strconv.Atoi(parts[1])
	return width, height, nil
}

// Worktree represents a git worktree with its path and branch
type Worktree struct {
	Path   string
	Branch string
}

// GetWorktrees returns all git worktrees for a repository.
// The path should be any directory within the git repo.
// Returns a map of absolute path -> branch name.
func GetWorktrees(path string) (map[string]string, error) {
	if path == "" {
		return nil, nil
	}

	cmd := exec.Command("git", "-C", path, "worktree", "list", "--porcelain")
	out, err := cmd.Output()
	if err != nil {
		// Not a git repo or no worktrees
		return nil, nil //nolint:nilerr // absence of worktrees is not an error for callers
	}

	result := make(map[string]string)
	var currentPath string

	for line := range strings.SplitSeq(string(out), "\n") {
		if after, ok := strings.CutPrefix(line, "worktree "); ok {
			currentPath = after
		} else if strings.HasPrefix(line, "branch ") {
			branch := strings.TrimPrefix(line, "branch refs/heads/")
			if currentPath != "" {
				result[currentPath] = branch
			}
		}
	}

	return result, nil
}

// GetBranchForPath returns the git branch for a specific path.
// First tries worktree matching, then falls back to git branch command.
func GetBranchForPath(path string, worktrees map[string]string) string {
	if path == "" {
		return ""
	}

	// Try exact match first
	if branch, ok := worktrees[path]; ok {
		return branch
	}

	// Try to find if path is under a worktree
	for wtPath, branch := range worktrees {
		if strings.HasPrefix(path, wtPath+"/") || path == wtPath {
			return branch
		}
	}

	// Fallback: run git branch --show-current
	cmd := exec.Command("git", "-C", path, "branch", "--show-current")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(out))
}

// GetWindowSize returns the width and height of a tmux window.
func (c *Client) GetWindowSize(session string, window int) (width, height int, err error) {
	target := fmt.Sprintf("%s:%d", session, window)
	out, err := c.output("display-message", "-t", target, "-p", "#{window_width}x#{window_height}")
	if err != nil {
		return 0, 0, err
	}
	parts := strings.Split(strings.TrimSpace(string(out)), "x")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("unexpected output format: %s", string(out))
	}
	width, _ = strconv.Atoi(parts[0])
	height, _ = strconv.Atoi(parts[1])
	return width, height, nil
}

// ResizeWindow sets the absolute width and height of a tmux window.
// This works even when resize-pane is capped by the window dimensions.
func (c *Client) ResizeWindow(session string, window int, cols, rows int) error {
	target := fmt.Sprintf("%s:%d", session, window)
	return c.run("resize-window", "-t", target, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows))
}
