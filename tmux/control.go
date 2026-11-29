package tmux

import (
	"strconv"
	"strings"

	"github.com/noamsto/tmux-og/controlmode"
)

// ControlEventType represents a parsed control mode line type.
type ControlEventType int

const (
	EventOutput ControlEventType = iota
	EventBegin
	EventEnd
	EventError
	EventWindowAdd
	EventWindowClose
	EventWindowRenamed
	EventSessionChanged
	EventSessionsChanged
	EventPaneModeChanged
	EventPause          // %pause %N — pane output paused (flow control)
	EventContinue       // %continue %N — pane output resumed
	EventExtendedOutput // %extended-output %N delay : data (flow control variant of %output)
	EventData           // non-notification line (command response body, etc.)
)

// ControlEvent is a parsed control mode line.
type ControlEvent struct {
	Type      ControlEventType
	PaneID    string // e.g. "%42"
	WindowID  string // e.g. "@1"
	CmdNumber int    // from %begin/%end/%error
	Data      string // unescaped output, window name, etc.
}

// controlModeIntroducer is the DCS sequence tmux emits on entering control
// mode. It is glued to the front of the stream's very first line, which is the
// %begin of the block answering the attach command itself.
const controlModeIntroducer = "\x1bP1000p"

// parseControlLine parses a single line from tmux control mode stdout.
//
// The module classifies by verb alone, while houston only recognises a
// notification followed by a space (except %sessions-changed), so a bare
// "%end" or "%output" stays data.
func parseControlLine(line string) ControlEvent {
	line = strings.TrimPrefix(line, controlModeIntroducer)
	data := ControlEvent{Type: EventData, Data: line}
	if strings.HasPrefix(line, "%sessions-changed") {
		return ControlEvent{Type: EventSessionsChanged}
	}
	verb, _, ok := strings.Cut(line, " ")
	if !ok {
		return data
	}
	l := controlmode.ParseLine(line)
	//nolint:exhaustive // kinds houston has no event for fall through to EventData
	switch l.Kind {
	case controlmode.Output:
		t := EventOutput
		if verb == "%extended-output" {
			t = EventExtendedOutput
		}
		return ControlEvent{Type: t, PaneID: l.Pane, Data: string(l.Data)}
	case controlmode.Begin, controlmode.End, controlmode.Error:
		t := EventBegin
		//nolint:exhaustive // Begin is the default; only End and Error differ
		switch l.Kind {
		case controlmode.End:
			t = EventEnd
		case controlmode.Error:
			t = EventError
		}
		var cmdNum int
		if len(l.Args) >= 2 {
			cmdNum, _ = strconv.Atoi(l.Args[1])
		}
		return ControlEvent{Type: t, CmdNumber: cmdNum}
	case controlmode.WindowAdd, controlmode.WindowClose:
		t := EventWindowAdd
		if l.Kind == controlmode.WindowClose {
			t = EventWindowClose
		}
		return ControlEvent{Type: t, WindowID: firstArg(l)}
	case controlmode.WindowRenamed:
		return ControlEvent{Type: EventWindowRenamed, WindowID: firstArg(l), Data: string(l.Data)}
	case controlmode.SessionChanged:
		return ControlEvent{Type: EventSessionChanged, Data: string(l.Data)}
	case controlmode.Pause, controlmode.Continue:
		// This pane ID ends up in a tmux command string (ControlClient.expireGap's
		// refresh-client -A), where ';' separates commands — quoting alone can't
		// neutralize a field that itself contains a quote. A field that isn't
		// shaped like a pane ID isn't a pause/continue notification at all.
		paneID := firstArg(l)
		if !isPaneID(paneID) {
			return data
		}
		if l.Kind == controlmode.Pause {
			return ControlEvent{Type: EventPause, PaneID: paneID}
		}
		return ControlEvent{Type: EventContinue, PaneID: paneID}
	case controlmode.Other:
		if verb == "%pane-mode-changed" {
			f := strings.Fields(line)
			var paneID string
			if len(f) >= 2 {
				paneID = f[1]
			}
			return ControlEvent{Type: EventPaneModeChanged, PaneID: paneID}
		}
	}
	return data
}

func firstArg(l controlmode.Line) string {
	if len(l.Args) == 0 {
		return ""
	}
	return l.Args[0]
}

// isPaneID reports whether s has tmux's pane-ID shape: '%' followed by one or
// more digits.
func isPaneID(s string) bool {
	if len(s) < 2 || s[0] != '%' {
		return false
	}
	for _, c := range s[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
