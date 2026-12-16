package stteval

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noamsto/houston/speech"
)

func TestHebrewPromptsAreScoreable(t *testing.T) {
	prompts := HebrewPrompts()
	if len(prompts) < 10 {
		t.Fatalf("len(HebrewPrompts) = %d, want at least 10", len(prompts))
	}
	seen := map[string]bool{}
	for _, p := range prompts {
		if seen[p.ID] {
			t.Errorf("duplicate id %s", p.ID)
		}
		seen[p.ID] = true
		if len(p.HebrewTerms) == 0 {
			t.Errorf("%s has no Hebrew terms", p.ID)
		}
		// The reference text must score 100% against itself.
		if hits, missed := MatchTechWords(p.Text, p.HebrewTerms); hits != len(p.HebrewTerms) {
			t.Errorf("%s: terms %v missing from its own text", p.ID, missed)
		}
		if hits, missed := MatchTechWords(p.Text, p.TechWords); hits != len(p.TechWords) {
			t.Errorf("%s: tech words %v missing from its own text", p.ID, missed)
		}
	}
	for _, i := range HebrewNoisyIndices {
		if i >= len(prompts) {
			t.Errorf("noisy index %d out of range", i)
		}
	}
	if len(HebrewNoisyIndices) != 2 {
		t.Errorf("noisy clips = %d, want 2", len(HebrewNoisyIndices))
	}
}

func TestHebrewVocabPromptCarriesJargonAndInstruction(t *testing.T) {
	if !strings.HasPrefix(HebrewVocabPrompt, DefaultVocabPrompt) {
		t.Error("Hebrew prompt must extend the default vocabulary")
	}
	for _, term := range []string{"נפרס", "ייפרס", "מיזוג", "ריפו", "וורקר", "קומיט", "ענף", "תור"} {
		if !strings.Contains(HebrewVocabPrompt, term) {
			t.Errorf("Hebrew prompt lacks %q", term)
		}
	}
	if !strings.Contains(HebrewVocabPrompt, "write product and tool names in Latin script") {
		t.Error("Hebrew prompt lacks the code-switching instruction")
	}
}

func TestFormatMarkdownAddsHebrewColumn(t *testing.T) {
	s := BackendSummary{
		Name: "gemini:x", TotalClips: 2, Succeeded: 2, CleanSucceeded: 2,
		TechHits: 1, TechTotal: 2, HebrewHits: 3, HebrewTotal: 4,
	}
	md := FormatMarkdown([]BackendSummary{s})
	if !strings.Contains(md, "Hebrew Jargon") || !strings.Contains(md, "3/4 (75%)") {
		t.Errorf("markdown lacks the Hebrew column:\n%s", md)
	}
	s.HebrewTotal = 0
	if strings.Contains(FormatMarkdown([]BackendSummary{s}), "Hebrew Jargon") {
		t.Error("round-1..3 summaries must keep the old table")
	}
}

type fixedTextBackend struct{ stubEvalBackend }

func (*fixedTextBackend) Transcribe(context.Context, []byte, string) (TranscribeResult, error) {
	return TranscribeResult{Text: "הוורקר נפרץ", Total: time.Millisecond}, nil
}

func TestEvaluateCountsHebrewTerms(t *testing.T) {
	dir := t.TempDir()
	wav := buildTestWAV(24000, 240, func(i int) int16 { return int16(i) })
	if err := os.WriteFile(filepath.Join(dir, "c1.wav"), wav, 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manifest{Clips: []Clip{{
		ID: "c1", File: "c1.wav", Text: "הוורקר נפרס", HebrewTerms: []string{"הוורקר", "נפרס"},
	}}}
	b := &fixedTextBackend{stubEvalBackend{name: "gemini:t", model: "t"}}
	sums, err := Evaluate(t.Context(), dir, m, []Backend{b}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := sums[0]; got.HebrewHits != 1 || got.HebrewTotal != 2 {
		t.Errorf("hebrew = %d/%d, want 1/2", got.HebrewHits, got.HebrewTotal)
	}
	if got := sums[0].Results[0]; got.HebrewHits != 1 || got.HebrewTotal != 2 {
		t.Errorf("clip hebrew = %d/%d, want 1/2", got.HebrewHits, got.HebrewTotal)
	}
}

func TestAppendHebrewClipsIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	wav := buildTestWAV(24000, 2400, func(i int) int16 { return int16(i % 200) })
	for _, p := range HebrewPrompts() {
		if err := os.WriteFile(filepath.Join(dir, p.ID+".wav"), wav, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := &Manifest{Version: 1, Clips: []Clip{{ID: "p01", File: "p01.wav", Text: "x"}}}
	if err := SaveManifest(filepath.Join(dir, "manifest.json"), base); err != nil {
		t.Fatal(err)
	}
	g := speech.NewGemini("http://127.0.0.1:1/unused", "k", time.Second)
	var m *Manifest
	for range 2 {
		var err error
		if m, err = AppendHebrewClips(t.Context(), dir, g, "tts", "voice", 10); err != nil {
			t.Fatal(err)
		}
	}
	if m == nil {
		t.Fatal("nil manifest")
	}
	want := 1 + len(HebrewPrompts()) + len(HebrewNoisyIndices)
	if len(m.Clips) != want || m.Clips[0].ID != "p01" {
		t.Fatalf("clips = %d (first %s), want %d starting with p01", len(m.Clips), m.Clips[0].ID, want)
	}
	noisy := 0
	for _, c := range m.Clips {
		if c.Noisy {
			noisy++
		}
	}
	if noisy != 2 {
		t.Errorf("noisy clips = %d, want 2", noisy)
	}
}
