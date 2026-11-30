package agents

import (
	"testing"
)

func TestDetectFromCommand(t *testing.T) {
	tests := []struct {
		command string
		want    AgentType
	}{
		{"claude", AgentClaudeCode},
		{"claude-code", AgentClaudeCode},
		{"/nix/store/.../bin/claude", AgentClaudeCode},
		{"amp", AgentAmp},
		{"amp-cli", AgentAmp},
		{"bash", AgentGeneric},
		{"zsh", AgentGeneric},
		{"node", AgentGeneric},
		{"vim", AgentGeneric},
		{"", AgentGeneric},
	}

	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			got := detectFromCommand(tt.command)
			if got != tt.want {
				t.Errorf("detectFromCommand(%q) = %v, want %v", tt.command, got, tt.want)
			}
		})
	}
}

func TestGetAgentPanicsOnEmptyRegistry(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("GetAgent on an empty registry did not panic")
		}
	}()
	NewRegistry().GetAgent(AgentGeneric)
}

// The UI compares the pane's agent field against this literal.
func TestAgentClaudeCodeWireValue(t *testing.T) {
	if AgentClaudeCode != "claude-code" {
		t.Fatalf("AgentClaudeCode = %q, UI expects claude-code", AgentClaudeCode)
	}
}
