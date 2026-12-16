// Package stteval evaluates Hebrew speech-to-text backends on developer-dictation audio.
package stteval

import (
	"encoding/json"
	"fmt"
	"os"
)

// Manifest describes a synthetic evaluation corpus and its audio clips.
type Manifest struct {
	Version    int    `json:"version"`
	TTSModel   string `json:"tts_model"`
	TTSVoice   string `json:"tts_voice"`
	SampleRate int    `json:"sample_rate"`
	Clips      []Clip `json:"clips"`
}

// Clip describes a single evaluation audio file and its ground truth.
type Clip struct {
	ID        string   `json:"id"`
	File      string   `json:"file"`
	Text      string   `json:"text"`
	TechWords []string `json:"tech_words"`
	// HebrewTerms are Hebrew developer words the clip dictates, scored as exact
	// normalized tokens; empty for clips that carry only English terms.
	HebrewTerms []string `json:"hebrew_terms,omitempty"`
	Noisy       bool     `json:"noisy"`
	SourceID    string   `json:"source_id,omitempty"`
	// Noise names the background-noise type of a matrix clip; empty for clean
	// audio. SNRdB is its signal-to-noise ratio (0 is a valid level).
	Noise string  `json:"noise,omitempty"`
	SNRdB float64 `json:"snr_db,omitempty"`
}

// PromptSpec defines a prompt to synthesize into the evaluation corpus.
type PromptSpec struct {
	ID          string
	Text        string
	TechWords   []string
	HebrewTerms []string
}

// NoisyVariantIndices selects the DefaultPrompts indices that also receive car-noise variants.
var NoisyVariantIndices = []int{0, 5, 11}

// DefaultPrompts returns 15 realistic Hebrew developer dictation prompts with embedded English tech terms.
func DefaultPrompts() []PromptSpec {
	return []PromptSpec{
		{
			ID:        "p01",
			Text:      "תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק",
			TechWords: []string{"PR", "worker", "merge", "CI"},
		},
		{
			ID:        "p02",
			Text:      "תפתח חלון tmux חדש ותריץ את Houston על ה-branch הראשי",
			TechWords: []string{"tmux", "Houston", "branch"},
		},
		{
			ID:        "p03",
			Text:      "תעשה rebase ל-branch הזה מול main ותדחוף מחדש",
			TechWords: []string{"rebase", "branch", "main"},
		},
		{
			ID:        "p04",
			Text:      "תראה לי את ה-diff מה-commit האחרון לפני שנעשה review",
			TechWords: []string{"diff", "commit", "review"},
		},
		{
			ID:        "p05",
			Text:      "תנקה את ה-worktree הישן ותעביר את ה-worker למשימה הבאה",
			TechWords: []string{"worktree", "worker"},
		},
		{
			ID:        "p06",
			Text:      "תבדוק את ה-logs של ה-deploy בשרת NixOS ותגיד מה נכשל",
			TechWords: []string{"logs", "deploy", "NixOS"},
		},
		{
			ID:        "p07",
			Text:      "תעצור את ה-worker בחלון tmux ותשמור את ה-commit בצד",
			TechWords: []string{"worker", "tmux", "commit"},
		},
		{
			ID:        "p08",
			Text:      "תריץ review על ה-PR החדש ותבדוק למה ה-CI נפל",
			TechWords: []string{"review", "PR", "CI"},
		},
		{
			ID:        "p09",
			Text:      "תשווה את ה-diff בין שני ה-branch לפני שאנחנו עושים merge",
			TechWords: []string{"diff", "branch", "merge"},
		},
		{
			ID:        "p10",
			Text:      "תעדכן את ה-flake על NixOS ותבדוק שהשירות של Houston עולה",
			TechWords: []string{"flake", "NixOS", "Houston"},
		},
		{
			ID:        "p11",
			Text:      "תפתח worktree נקי לתיקון הבאג ותעשה commit קטן וברור",
			TechWords: []string{"worktree", "commit"},
		},
		{
			ID:        "p12",
			Text:      "תשלח את ה-logs מה-tmux לניתוח ותעשה rebase אם צריך",
			TechWords: []string{"logs", "tmux", "rebase"},
		},
		{
			ID:        "p13",
			Text:      "תחכה שה-CI יסיים לרוץ ואז תעשה merge ו-deploy אוטומטי",
			TechWords: []string{"CI", "merge", "deploy"},
		},
		{
			ID:        "p14",
			Text:      "תבדוק ב-Houston איזה worker תקוע ותאתחל לו את ה-tmux",
			TechWords: []string{"Houston", "worker", "tmux"},
		},
		{
			ID:        "p15",
			Text:      "תסגור את ה-PR אחרי ה-review ותמחק את ה-worktree מהדיסק",
			TechWords: []string{"PR", "review", "worktree"},
		},
	}
}

// SaveManifest writes a manifest JSON file to path.
func SaveManifest(path string, m *Manifest) error {
	if m == nil {
		return fmt.Errorf("stteval: nil manifest")
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("stteval: marshal manifest: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("stteval: write manifest %s: %w", path, err)
	}
	return nil
}

// LoadManifest reads and decodes a manifest JSON file from path.
func LoadManifest(path string) (*Manifest, error) {
	//nolint:gosec // G304: caller-supplied corpus path
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("stteval: read manifest %s: %w", path, err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("stteval: unmarshal manifest %s: %w", path, err)
	}
	return &m, nil
}
