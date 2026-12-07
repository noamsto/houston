package answer

import (
	"regexp"
	"strings"
)

var (
	choiceLine  = regexp.MustCompile(`^❯ \d+\.`)
	placeholder = `Try "`
)

// PendingInput returns the text typed into the input box of a Claude Code or
// pi pane but not yet sent. The box sits between the last two full-width "─"
// rules (a named session's top rule counts too). Claude draws "❯ text" with
// continuation lines indented two spaces; pi draws the lines flush left.
// width is the pane's width in cells. The bool reports whether a box was
// recognised: false for no box or a dialog, true with "" for an empty box or
// claude's dim placeholder.
func PendingInput(capture string, width int) (string, bool) {
	if _, dialog := dialogLines(capture, width); dialog {
		return "", false
	}
	if _, perm := PermissionPrompt(capture, width); perm {
		return "", false
	}
	lines := captureLines(capture)
	bottom := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if isAnchorRule(lines[i], width) {
			bottom = i
			break
		}
	}
	if bottom < 1 {
		return "", false
	}
	top := -1
	for i := bottom - 1; i >= 0; i-- {
		if isAnchorRule(lines[i], width) || isSessionRule(lines[i]) {
			top = i
			break
		}
	}
	if top < 0 {
		return "", false
	}
	box := make([]string, 0, bottom-top-1)
	for _, l := range lines[top+1 : bottom] {
		box = append(box, strings.TrimRight(l, " \t\r"))
	}
	if len(box) == 0 {
		return "", true
	}
	if box[0] == cursorMark || strings.HasPrefix(box[0], cursorMark+" ") {
		if choiceLine.MatchString(box[0]) {
			return "", false
		}
		box[0] = strings.TrimPrefix(strings.TrimPrefix(box[0], cursorMark), " ")
		for i := 1; i < len(box); i++ {
			box[i] = strings.TrimPrefix(box[i], "  ")
		}
	}
	for len(box) > 0 && box[len(box)-1] == "" {
		box = box[:len(box)-1]
	}
	text := strings.Join(box, "\n")
	if strings.TrimSpace(text) == "" || strings.HasPrefix(text, placeholder) {
		return "", true
	}
	return text, true
}

// busyLines is how many non-blank lines above the input box's top rule can
// hold the busy footer; older scrollback may merely quote it.
const busyLines = 4

// Busy reports whether the lines directly above the input box show claude's
// busy footer, which means a turn is running even when the hook state has not
// caught up. width is the pane's width in cells.
func Busy(capture string, width int) bool {
	lines := captureLines(capture)
	bottom := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if isAnchorRule(lines[i], width) {
			bottom = i
			break
		}
	}
	top := -1
	for i := bottom - 1; i >= 0; i-- {
		if isAnchorRule(lines[i], width) || isSessionRule(lines[i]) {
			top = i
			break
		}
	}
	seen := 0
	for i := top - 1; i >= 0 && seen < busyLines; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if strings.Contains(lines[i], "esc to interrupt") {
			return true
		}
		seen++
	}
	return false
}
