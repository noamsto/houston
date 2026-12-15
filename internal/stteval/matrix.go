package stteval

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Speaker synthesizes text to a 16-bit mono PCM WAV.
type Speaker interface {
	Speak(ctx context.Context, model, voice, text string) ([]byte, error)
}

// babbleBackgroundCount is how many other prompts are summed into each babble clip.
const babbleBackgroundCount = 3

// MatrixClipID names a matrix clip, e.g. "p03-babble-5db"; clean clips keep the prompt ID.
func MatrixClipID(promptID string, typ NoiseType, snrDB float64) string {
	if typ == "" {
		return promptID
	}
	return fmt.Sprintf("%s-%s-%gdb", promptID, typ, snrDB)
}

// GenerateNoiseMatrix writes, for every default prompt, a clean clip plus each
// NoiseTypes × SNRLevels variant into dir, reusing clean WAVs already there
// (TTS runs only for missing prompts), and saves manifest.json. Noise is seeded
// from the prompt index, noise type and SNR, so reruns reproduce the audio.
func GenerateNoiseMatrix(ctx context.Context, dir string, g Speaker, ttsModel, ttsVoice string) (*Manifest, error) {
	if g == nil {
		return nil, errors.New("stteval: nil speaker")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301: corpus directory uses standard 0755 permissions
		return nil, fmt.Errorf("stteval: create corpus dir %s: %w", dir, err)
	}

	prompts := DefaultPrompts()
	cleanWAVs := make([][]byte, len(prompts))
	for i, spec := range prompts {
		path := filepath.Join(dir, spec.ID+".wav")
		wav, err := os.ReadFile(path) //nolint:gosec // G304: caller-supplied corpus dir
		switch {
		case err == nil:
		case errors.Is(err, os.ErrNotExist):
			if wav, err = g.Speak(ctx, ttsModel, ttsVoice, spec.Text); err != nil {
				return nil, fmt.Errorf("stteval: synthesize %s: %w", spec.ID, err)
			}
			if err := os.WriteFile(path, wav, 0o600); err != nil {
				return nil, fmt.Errorf("stteval: write %s: %w", path, err)
			}
		default:
			return nil, fmt.Errorf("stteval: read %s: %w", path, err)
		}
		cleanWAVs[i] = wav
	}

	sampleRate := 24000
	if layout, err := parsePCM16MonoWAV(cleanWAVs[0]); err == nil {
		sampleRate = layout.sampleRate
	}

	var clips []Clip
	for i, spec := range prompts {
		clips = append(clips, Clip{
			ID: spec.ID, File: spec.ID + ".wav", Text: spec.Text,
			TechWords: slices.Clone(spec.TechWords),
		})
		for ti, typ := range NoiseTypes {
			var background [][]byte
			if typ == NoiseBabble {
				for k := 1; k <= babbleBackgroundCount; k++ {
					background = append(background, cleanWAVs[(i+k*4)%len(prompts)])
				}
			}
			for si, snr := range SNRLevels {
				id := MatrixClipID(spec.ID, typ, snr)
				file := id + ".wav"
				seed := int64(i*100 + ti*10 + si + 1)
				noisy, err := MixNoise(typ, cleanWAVs[i], background, snr, seed)
				if err != nil {
					return nil, fmt.Errorf("stteval: mix %s: %w", id, err)
				}
				if err := os.WriteFile(filepath.Join(dir, file), noisy, 0o600); err != nil {
					return nil, fmt.Errorf("stteval: write %s: %w", file, err)
				}
				clips = append(clips, Clip{
					ID: id, File: file, Text: spec.Text,
					TechWords: slices.Clone(spec.TechWords),
					Noisy:     true, SourceID: spec.ID, Noise: string(typ), SNRdB: snr,
				})
			}
		}
	}

	m := &Manifest{Version: 2, TTSModel: ttsModel, TTSVoice: ttsVoice, SampleRate: sampleRate, Clips: clips}
	if err := SaveManifest(filepath.Join(dir, "manifest.json"), m); err != nil {
		return nil, err
	}
	return m, nil
}
