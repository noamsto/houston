package answer

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/noamsto/houston/internal/ansi"
)

var (
	choiceLine  = regexp.MustCompile("^❯[ \u00a0]\\d+\\.")
	placeholder = `Try "`
)

// PendingInput returns the text typed into the input box of a Claude Code or
// pi pane but not yet sent. The box sits between the last two full-width "─"
// rules (a named session's top rule counts too). Claude draws "❯ text" with
// continuation lines indented two spaces; pi draws the lines flush left.
// width is the pane's width in cells. The bool reports whether a box was
// recognised: false for no box or a dialog, true with "" for an empty box or
// claude's dim placeholder/suggestion.
func PendingInput(capture string, width int) (string, bool) {
	if _, dialog := dialogLines(capture, width); dialog {
		return "", false
	}
	if _, perm := PermissionPrompt(capture, width); perm {
		return "", false
	}
	noOSC := ansi.OSC8Pattern.ReplaceAllString(capture, "")
	rawLines := strings.Split(noOSC, "\n")
	lines := make([]string, len(rawLines))
	for i, l := range rawLines {
		lines[i] = ansi.Strip(l)
	}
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
	isClaude := box[0] == cursorMark || strings.HasPrefix(box[0], cursorMark+" ") || strings.HasPrefix(box[0], cursorMark+"\u00a0")
	if isClaude {
		if choiceLine.MatchString(box[0]) {
			return "", false
		}
		rest := strings.TrimPrefix(box[0], cursorMark)
		// Strip only one separator so an intentional leading space after "❯\u00a0" is preserved.
		if after, ok := strings.CutPrefix(rest, " "); ok {
			rest = after
		} else if after, ok := strings.CutPrefix(rest, "\u00a0"); ok {
			rest = after
		}
		box[0] = rest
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
	if isClaude && isDimClaudeBox(rawLines, top, bottom) {
		return "", true
	}
	return text, true
}

func applySGRDim(dim bool, seq string) bool {
	if len(seq) == 0 || seq[len(seq)-1] != 'm' {
		return dim
	}
	idx := strings.IndexByte(seq, '[')
	if idx < 0 {
		return dim
	}
	params := strings.Split(seq[idx+1:len(seq)-1], ";")
	for i := 0; i < len(params); i++ {
		switch params[i] {
		case "", "0", "22":
			dim = false
		case "2":
			dim = true
		case "38", "48", "58":
			// Skip extended color arguments so sub-parameters like "2" (RGB) are not treated as SGR dim.
			if i+1 < len(params) && params[i+1] == "5" {
				i += 2
			} else if i+1 < len(params) && params[i+1] == "2" {
				i += 4
			}
		}
	}
	return dim
}

func advanceSGRDim(dim bool, line string) bool {
	for _, seq := range ansi.Pattern.FindAllString(line, -1) {
		dim = applySGRDim(dim, seq)
	}
	return dim
}

func isDimClaudeBox(rawLines []string, top, bottom int) bool {
	dim := false
	for _, line := range rawLines[:top+1] {
		dim = advanceSGRDim(dim, line)
	}
	first := rawLines[top+1]
	before, rem, ok := strings.Cut(first, cursorMark)
	if !ok {
		return false
	}
	dim = advanceSGRDim(dim, before)
	for {
		loc := ansi.Pattern.FindStringIndex(rem)
		if loc == nil || loc[0] != 0 {
			break
		}
		dim = applySGRDim(dim, rem[:loc[1]])
		rem = rem[loc[1]:]
	}
	if after, ok := strings.CutPrefix(rem, " "); ok {
		rem = after
	} else if after, ok := strings.CutPrefix(rem, "\u00a0"); ok {
		rem = after
	}

	hasVisible := false
	scan := func(s string) bool {
		for s != "" {
			loc := ansi.Pattern.FindStringIndex(s)
			chunk := s
			if loc != nil {
				chunk = s[:loc[0]]
			}
			for _, r := range chunk {
				if !unicode.IsSpace(r) {
					hasVisible = true
					if !dim {
						return false
					}
				}
			}
			if loc == nil {
				break
			}
			dim = applySGRDim(dim, s[loc[0]:loc[1]])
			s = s[loc[1]:]
		}
		return true
	}
	if !scan(rem) {
		return false
	}
	for i := top + 2; i < bottom; i++ {
		if !scan(rawLines[i]) {
			return false
		}
	}
	return hasVisible
}

// busyLines is how many non-blank lines above the input box's top rule can
// hold the busy footer; older scrollback may merely quote it.
const busyLines = 4

// Busy reports whether the lines directly above the input box show claude's
// busy footer, which means a turn is running even when the hook state has not
// caught up. width is the pane's width in cells.
func Busy(capture string, width int) bool {
	return aboveBoxContains(capture, width, "esc to interrupt")
}

// QueuedHint reports whether claude shows its "Queued · ctrl+x ctrl+s to send
// now" hint directly above the input box: a message is queued behind a running
// turn and the chord would deliver it.
func QueuedHint(capture string, width int) bool {
	return aboveBoxContains(capture, width, "ctrl+x ctrl+s to send now")
}

// aboveBoxContains reports whether one of the busyLines non-blank lines above
// the input box's top rule contains needle; older scrollback may merely quote it.
func aboveBoxContains(capture string, width int, needle string) bool {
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
		if strings.Contains(lines[i], needle) {
			return true
		}
		seen++
	}
	return false
}
