package stteval

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/noamsto/houston/speech"
)

// HebrewNoisyIndices selects the HebrewPrompts indices that also receive car-noise variants.
var HebrewNoisyIndices = []int{9, 10}

// HebrewPrompts returns round-4 prompts built around Hebrew developer verbs and
// nouns that Hebrew speech models mis-hear, phrased the way the owner talks to a dispatcher.
func HebrewPrompts() []PromptSpec {
	return []PromptSpec{
		{ID: "h01", Text: "תפרוס את Houston לשרת ותגיד לי כשהשירות נפרס",
			TechWords: []string{"Houston"}, HebrewTerms: []string{"תפרוס", "נפרס"}},
		{ID: "h02", Text: "הוורקר ייפרס את הגרסה מיד אחרי המיזוג של הענף",
			HebrewTerms: []string{"הוורקר", "ייפרס", "המיזוג", "הענף"}},
		{ID: "h03", Text: "תמזג את הענף הזה לראשי ואחרי המיזוג תמחק אותו",
			HebrewTerms: []string{"תמזג", "הענף", "המיזוג"}},
		{ID: "h04", Text: "אני רוצה למזג את הקומיט הזה, מרג'נו כבר?",
			HebrewTerms: []string{"למזג", "הקומיט", "מרג'נו"}},
		{ID: "h05", Text: "יש באג בריפו של Garage, תפתח וורקר חדש שיתקן אותו",
			TechWords: []string{"Garage"}, HebrewTerms: []string{"באג", "בריפו", "וורקר"}},
		{ID: "h06", Text: "הפריסה נכשלה בהרצה השנייה, תבדוק את התור של הוורקרים",
			HebrewTerms: []string{"הפריסה", "בהרצה", "התור", "הוורקרים"}},
		{ID: "h07", Text: "תעשה קומיט לענף ותפרוס אותו בלי להריץ שוב את הבדיקות",
			HebrewTerms: []string{"קומיט", "לענף", "ותפרוס", "להריץ"}},
		{ID: "h08", Text: "הריפו הזה נפרס אתמול, למה הפריסה האחרונה נתקעה בתור",
			HebrewTerms: []string{"הריפו", "נפרס", "הפריסה", "בתור"}},
		{ID: "h09", Text: "תבקש מ-Houston לפרוס את הוורקר ולהריץ את הבדיקות מחדש",
			TechWords: []string{"Houston"}, HebrewTerms: []string{"לפרוס", "הוורקר", "ולהריץ"}},
		{ID: "h10", Text: "הבאג נפתר בקומיט האחרון, תמזג ותפרוס",
			HebrewTerms: []string{"הבאג", "בקומיט", "תמזג", "ותפרוס"}},
		{ID: "h11", Text: "ההרצה של הוורקר נכשלה ב-Garage, תחזיר את הענף לתור",
			TechWords: []string{"Garage"}, HebrewTerms: []string{"ההרצה", "הוורקר", "הענף", "לתור"}},
		{ID: "h12", Text: "תפתח ריפו חדש, תעשה קומיט ראשון ותפרוס אותו מחר בבוקר",
			HebrewTerms: []string{"ריפו", "קומיט", "ותפרוס"}},
		{ID: "h13", Text: "תבדוק אם הוורקר נפרס כבר, ואם לא תריץ את הפריסה שוב",
			HebrewTerms: []string{"הוורקר", "נפרס", "הפריסה"}},
	}
}

// AppendHebrewClips synthesizes HebrewPrompts into dir (reusing WAVs already
// there) and appends them, with car-noise variants of HebrewNoisyIndices, to
// the manifest.json already in dir.
func AppendHebrewClips(ctx context.Context, dir string, g *speech.Gemini, ttsModel, ttsVoice string, snrDB float64) (*Manifest, error) {
	if g == nil {
		return nil, errors.New("stteval: nil gemini client")
	}
	manifestPath := filepath.Join(dir, "manifest.json")
	m, err := LoadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	prompts := HebrewPrompts()
	ours := make(map[string]bool, 2*len(prompts))
	for _, spec := range prompts {
		ours[spec.ID], ours[spec.ID+"-noisy"] = true, true
	}
	m.Clips = slices.DeleteFunc(m.Clips, func(c Clip) bool { return ours[c.ID] })

	for idx, spec := range prompts {
		cleanFile := spec.ID + ".wav"
		cleanPath := filepath.Join(dir, cleanFile)
		wav, err := os.ReadFile(cleanPath) //nolint:gosec // G304: caller-supplied corpus dir
		switch {
		case err == nil:
		case errors.Is(err, os.ErrNotExist):
			if wav, err = g.Speak(ctx, ttsModel, ttsVoice, spec.Text); err != nil {
				return nil, fmt.Errorf("stteval: synthesize %s: %w", spec.ID, err)
			}
			if err := os.WriteFile(cleanPath, wav, 0o600); err != nil { //nolint:gosec // G703: caller-supplied corpus directory with fixed prompt IDs
				return nil, fmt.Errorf("stteval: write %s: %w", cleanPath, err)
			}
		default:
			return nil, fmt.Errorf("stteval: read %s: %w", cleanPath, err)
		}
		m.Clips = append(m.Clips, Clip{
			ID: spec.ID, File: cleanFile, Text: spec.Text,
			TechWords: slices.Clone(spec.TechWords), HebrewTerms: slices.Clone(spec.HebrewTerms),
		})
		if !slices.Contains(HebrewNoisyIndices, idx) {
			continue
		}
		noisyFile := spec.ID + "-noisy.wav"
		noisyPath := filepath.Join(dir, noisyFile)
		if _, err := os.Stat(noisyPath); errors.Is(err, os.ErrNotExist) {
			noisy, err := MixCarNoise(wav, snrDB, int64(100+idx))
			if err != nil {
				return nil, fmt.Errorf("stteval: mix car noise for %s: %w", spec.ID, err)
			}
			if err := os.WriteFile(noisyPath, noisy, 0o600); err != nil { //nolint:gosec // G703: caller-supplied corpus directory with fixed prompt IDs
				return nil, fmt.Errorf("stteval: write %s: %w", noisyPath, err)
			}
		} else if err != nil {
			return nil, fmt.Errorf("stteval: stat %s: %w", noisyPath, err)
		}
		m.Clips = append(m.Clips, Clip{
			ID: spec.ID + "-noisy", File: noisyFile, Text: spec.Text,
			TechWords: slices.Clone(spec.TechWords), HebrewTerms: slices.Clone(spec.HebrewTerms),
			Noisy: true, SourceID: spec.ID,
		})
	}
	if err := SaveManifest(manifestPath, m); err != nil {
		return nil, err
	}
	return m, nil
}
