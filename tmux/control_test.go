package tmux

import "testing"

func TestParseControlLine(t *testing.T) {
	tests := []struct {
		name string
		line string
		want ControlEvent
	}{
		{
			"pane output",
			`%output %42 hello\015\012`,
			ControlEvent{Type: EventOutput, PaneID: "%42", Data: "hello\r\n"},
		},
		{
			"begin block",
			"%begin 1578920019 258 0",
			ControlEvent{Type: EventBegin, CmdNumber: 258},
		},
		{
			"begin block behind the control-mode introducer",
			"\x1bP1000p%begin 1789033623 812527 0",
			ControlEvent{Type: EventBegin, CmdNumber: 812527},
		},
		{
			"end block",
			"%end 1578920019 258 0",
			ControlEvent{Type: EventEnd, CmdNumber: 258},
		},
		{
			"error block",
			"%error 1578920019 258 0",
			ControlEvent{Type: EventError, CmdNumber: 258},
		},
		{
			"window renamed",
			"%window-renamed @1 vim",
			ControlEvent{Type: EventWindowRenamed, WindowID: "@1", Data: "vim"},
		},
		{
			"sessions changed",
			"%sessions-changed",
			ControlEvent{Type: EventSessionsChanged},
		},
		{
			"session changed",
			"%session-changed $1 mysession",
			ControlEvent{Type: EventSessionChanged, Data: "mysession"},
		},
		{
			"window add",
			"%window-add @5",
			ControlEvent{Type: EventWindowAdd, WindowID: "@5"},
		},
		{
			"window close",
			"%window-close @5",
			ControlEvent{Type: EventWindowClose, WindowID: "@5"},
		},
		{
			"pane mode changed",
			"%pane-mode-changed %3",
			ControlEvent{Type: EventPaneModeChanged, PaneID: "%3"},
		},
		{
			"unknown line",
			"some random output",
			ControlEvent{Type: EventData, Data: "some random output"},
		},
		{
			"pause with trailing field",
			"%pause %0 junk",
			ControlEvent{Type: EventPause, PaneID: "%0"},
		},
		{
			"pause with a quoted pane id is not a notification",
			"%pause %0';kill-server;'x",
			ControlEvent{Type: EventData, Data: "%pause %0';kill-server;'x"},
		},
		{
			"continue with an embedded command is not a notification",
			"%continue %0;kill-server",
			ControlEvent{Type: EventData, Data: "%continue %0;kill-server"},
		},
		{
			"pause multi-digit pane id",
			"%pause %12",
			ControlEvent{Type: EventPause, PaneID: "%12"},
		},
		{
			"pause with a non-numeric pane id is not a notification",
			"%pause abc",
			ControlEvent{Type: EventData, Data: "%pause abc"},
		},
		{
			"continue",
			"%continue %3",
			ControlEvent{Type: EventContinue, PaneID: "%3"},
		},
		{
			"introducer on a begin keeps the command number",
			"\x1bP1000p%begin 1789033623 812527 0",
			ControlEvent{Type: EventBegin, CmdNumber: 812527},
		},
		{
			"bare pause is not a notification",
			"%pause",
			ControlEvent{Type: EventData, Data: "%pause"},
		},
		{
			"pause with a trailing space but no id",
			"%pause ",
			ControlEvent{Type: EventData, Data: "%pause "},
		},
		{
			"bare continue is not a notification",
			"%continue",
			ControlEvent{Type: EventData, Data: "%continue"},
		},
		{
			"sessions changed with a trailing field",
			"%sessions-changed extra",
			ControlEvent{Type: EventSessionsChanged},
		},
		{
			"extended output is distinct from output",
			`%extended-output %0 1234 : hi\015\012`,
			ControlEvent{Type: EventExtendedOutput, PaneID: "%0", Data: "hi\r\n"},
		},
		{
			"extended output without a separator keeps the pane only",
			"%extended-output %0 1234",
			ControlEvent{Type: EventExtendedOutput, PaneID: "%0"},
		},
		{
			"output without data keeps the pane only",
			"%output %42",
			ControlEvent{Type: EventOutput, PaneID: "%42"},
		},
		{
			"window renamed without a name keeps the id only",
			"%window-renamed @1",
			ControlEvent{Type: EventWindowRenamed, WindowID: "@1"},
		},
		{
			"exit stays raw data",
			"%exit server exited",
			ControlEvent{Type: EventData, Data: "%exit server exited"},
		},
		{
			"layout change stays raw data",
			"%layout-change @1 abcd,80x24,0,0,0",
			ControlEvent{Type: EventData, Data: "%layout-change @1 abcd,80x24,0,0,0"},
		},
		{
			"block number is the command number, not the time",
			"%end 1578920019 7 1",
			ControlEvent{Type: EventEnd, CmdNumber: 7},
		},
		{
			"malformed begin number is zero",
			"%begin 1578920019 abc 0",
			ControlEvent{Type: EventBegin},
		},
		{
			"begin without a command number is zero",
			"%begin 1578920019",
			ControlEvent{Type: EventBegin},
		},
		{
			"error with malformed number is zero",
			"%error 1578920019 x 0",
			ControlEvent{Type: EventError},
		},
		{
			"bare begin is data",
			"%begin",
			ControlEvent{Type: EventData, Data: "%begin"},
		},
		{
			"bare end is data",
			"%end",
			ControlEvent{Type: EventData, Data: "%end"},
		},
		{
			"bare error is data",
			"%error",
			ControlEvent{Type: EventData, Data: "%error"},
		},
		{
			"bare output is data",
			"%output",
			ControlEvent{Type: EventData, Data: "%output"},
		},
		{
			"bare extended output is data",
			"%extended-output",
			ControlEvent{Type: EventData, Data: "%extended-output"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseControlLine(tt.line)
			if got.Type != tt.want.Type {
				t.Errorf("Type = %v, want %v", got.Type, tt.want.Type)
			}
			if got.PaneID != tt.want.PaneID {
				t.Errorf("PaneID = %q, want %q", got.PaneID, tt.want.PaneID)
			}
			if got.WindowID != tt.want.WindowID {
				t.Errorf("WindowID = %q, want %q", got.WindowID, tt.want.WindowID)
			}
			if got.Data != tt.want.Data {
				t.Errorf("Data = %q, want %q", got.Data, tt.want.Data)
			}
			if got.CmdNumber != tt.want.CmdNumber {
				t.Errorf("CmdNumber = %d, want %d", got.CmdNumber, tt.want.CmdNumber)
			}
		})
	}
}
