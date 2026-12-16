package server

import (
	"strings"

	"github.com/noamsto/houston/runs"
)

const (
	vocabPrefix = "Vocabulary: "
	// maxVocabBytes keeps the transcription prompt well inside the token
	// budget speech models give it.
	maxVocabBytes = 800
	maxBranchTerm = 60
	// hebrewHint steers code-switched dictation; it always fits because its
	// bytes are set aside before any term is added.
	hebrewHint = "Hebrew speech with English technical terms; write product and tool names in Latin script; prefer the software-development sense of ambiguous words."
)

// hebrewJargon lists Hebrew developer words Hebrew speech models mis-hear
// ("ייפרס" came back as "נטרף").
var hebrewJargon = []string{
	"נפרס", "ייפרס", "לפרוס", "פריסה", "מיזוג", "למזג", "מרג'נו", "ריפו",
	"וורקר", "באג", "קומיט", "ענף", "תור", "הרצה",
}

// glossary lists names the registry cannot supply but a developer dictates to
// an agent, so the model hears "tmux" rather than "T-mux".
var glossary = []string{
	"Claude Code", "Claude", "Sonnet", "Opus", "Haiku", "Fable", "Gemini", "Codex",
	"Cursor", "OpenCode", "Amp", "pi", "tmux", "houston", "hookyard", "crew",
	"dispatcher", "worktree", "Nix", "NixOS", "Hyprland", "Go", "TypeScript",
	"React", "Vite", "golangci-lint", "nilaway", "GitHub", "Tailscale", "voxtype",
	"agent-browser",
}

// buildVocabulary renders the transcription prompt from local runs only: a
// peer's names are another machine's data. Terms keep priority order (crew
// codenames, projects, glossary, branches, titles) and the first one that
// does not fit ends the list, so a cap never drops a term ahead of a kept one.
// The super agent's name leads: it is the word most often dictated. Hebrew
// jargon follows the codenames, and hebrewHint closes the prompt.
//
// titles adds the free-text task titles, which an outsider can influence (an
// issue title): see transcribeBackend.vocabTitles.
func buildVocabulary(rs []runs.Run, name string, titles bool) string {
	var codenames, projects, branches, taskTitles []string
	for _, r := range rs {
		if r.Host != "" {
			continue
		}
		if r.Crew != nil {
			codenames = append(codenames, r.Crew.Codename)
			taskTitles = append(taskTitles, r.Crew.Title)
		}
		if r.Issue != nil {
			taskTitles = append(taskTitles, r.Issue.Title)
		}
		projects = append(projects, r.Project)
		if len(r.Branch) <= maxBranchTerm {
			branches = append(branches, r.Branch)
		}
	}

	var b strings.Builder
	b.WriteString(vocabPrefix)
	size := len(vocabPrefix) + len(".") + len(" ") + len(hebrewHint)
	seen := map[string]bool{}
	first := true
	groups := [][]string{{name}, codenames, hebrewJargon, projects, glossary, branches}
	if titles {
		groups = append(groups, taskTitles)
	}
	for _, group := range groups {
		for _, term := range group {
			term = strings.Join(strings.Fields(term), " ")
			key := strings.ToLower(term)
			if term == "" || seen[key] {
				continue
			}
			add := len(term)
			if !first {
				add += len(", ")
			}
			if size+add > maxVocabBytes {
				return closeVocabulary(&b)
			}
			if !first {
				b.WriteString(", ")
			}
			b.WriteString(term)
			seen[key] = true
			first = false
			size += add
		}
	}
	return closeVocabulary(&b)
}

func closeVocabulary(b *strings.Builder) string {
	b.WriteString(". ")
	b.WriteString(hebrewHint)
	return b.String()
}
