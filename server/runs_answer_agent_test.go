package server

import "testing"

func TestIsClaudeAgent(t *testing.T) {
	for agent, want := range map[string]bool{
		"claude": true, "claude-code": true,
		"pi": false, "codex": false, "cursor": false, "node": false, "": false,
	} {
		if got := isClaudeAgent(agent); got != want {
			t.Errorf("isClaudeAgent(%q) = %v, want %v", agent, got, want)
		}
	}
}
