package stteval

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func speechLikeWAV(freq float64, n int) []byte {
	return buildTestWAV(24000, n, func(i int) int16 {
		env := 0.6 + 0.4*math.Sin(2*math.Pi*3*float64(i)/24000)
		return int16(9000 * env * math.Sin(2*math.Pi*freq*float64(i)/24000))
	})
}

func TestMixCarNoisePinned(t *testing.T) {
	out, err := MixCarNoise(speechLikeWAV(440, 24000), 10, 42)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out)
	const want = "4d7a2325e32620f618d5e1a0e5510b28de438b14b1b456f6fd794d5832aec163"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("car noise output changed: sha256 = %s", got)
	}
}

func measuredSNR(t *testing.T, clean, noisy []byte) float64 {
	t.Helper()
	lc, err := parsePCM16MonoWAV(clean)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := parsePCM16MonoWAV(noisy)
	if err != nil {
		t.Fatal(err)
	}
	c, n := decodePCM16(clean, lc), decodePCM16(noisy, ln)
	diff := make([]float64, len(c))
	for i := range c {
		diff[i] = n[i] - c[i]
	}
	return 20 * math.Log10(rmsOf(c)/rmsOf(diff))
}

func TestMixNoiseTypes(t *testing.T) {
	clean := speechLikeWAV(440, 48000)
	background := [][]byte{speechLikeWAV(310, 30000), speechLikeWAV(620, 20000)}

	for _, typ := range NoiseTypes {
		for _, snr := range SNRLevels {
			a, err := MixNoise(typ, clean, background, snr, 7)
			if err != nil {
				t.Fatalf("%s %v dB: %v", typ, snr, err)
			}
			b, err := MixNoise(typ, clean, background, snr, 7)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(a, b) {
				t.Errorf("%s %v dB: not deterministic for a fixed seed", typ, snr)
			}
			if bytes.Equal(a, clean) {
				t.Errorf("%s %v dB: output equals clean input", typ, snr)
			}
			if got := measuredSNR(t, clean, a); math.Abs(got-snr) > 0.5 {
				t.Errorf("%s: measured SNR %.2f dB, want %v ±0.5", typ, got, snr)
			}
		}
		other, err := MixNoise(typ, clean, background, 5, 8)
		if err != nil {
			t.Fatal(err)
		}
		same, _ := MixNoise(typ, clean, background, 5, 7)
		if bytes.Equal(other, same) {
			t.Errorf("%s: seeds 7 and 8 produced identical audio", typ)
		}
	}
}

func TestMixWindNoiseHasGusts(t *testing.T) {
	// Loudness must vary across the clip: compare windowed RMS of the noise alone.
	silent := buildTestWAV(24000, 24000*20, func(int) int16 { return 0 })
	out, err := MixWindNoise(silent, 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	layout, _ := parsePCM16MonoWAV(out)
	x := decodePCM16(out, layout)
	lo, hi := math.Inf(1), 0.0
	for i := 0; i+24000 <= len(x); i += 24000 {
		r := rmsOf(x[i : i+24000])
		lo, hi = math.Min(lo, r), math.Max(hi, r)
	}
	if hi/lo < 1.5 {
		t.Errorf("wind gust depth hi/lo = %.2f, want >= 1.5", hi/lo)
	}
}

func TestMixNoiseErrors(t *testing.T) {
	clean := speechLikeWAV(440, 2400)
	if _, err := MixNoise("rain", clean, nil, 5, 1); err == nil {
		t.Error("unknown noise type: want error")
	}
	if _, err := MixBabbleNoise(clean, nil, 5, 1); err == nil {
		t.Error("babble without background: want error")
	}
}

type fakeSpeaker struct{ calls int }

func (f *fakeSpeaker) Speak(_ context.Context, _, _, text string) ([]byte, error) {
	f.calls++
	return speechLikeWAV(200+float64(len(text)), 24000), nil
}

func TestGenerateNoiseMatrix(t *testing.T) {
	dir := t.TempDir()
	sp := &fakeSpeaker{}
	m, err := GenerateNoiseMatrix(context.Background(), dir, sp, "tts", "voice")
	if err != nil {
		t.Fatal(err)
	}
	if want := 15 * (1 + len(NoiseTypes)*len(SNRLevels)); len(m.Clips) != want {
		t.Fatalf("clips = %d, want %d", len(m.Clips), want)
	}
	byID := map[string]Clip{}
	for _, c := range m.Clips {
		byID[c.ID] = c
		if _, err := os.Stat(filepath.Join(dir, c.File)); err != nil {
			t.Errorf("missing audio for %s: %v", c.ID, err)
		}
	}
	if c := byID["p03-babble-0db"]; c.Noise != "babble" || c.SNRdB != 0 || !c.Noisy || c.SourceID != "p03" {
		t.Errorf("p03-babble-0db = %+v", c)
	}
	if c := byID["p03"]; c.Noise != "" || c.Noisy {
		t.Errorf("clean clip tagged noisy: %+v", c)
	}

	// A rerun reuses the clean audio and reproduces the noisy audio exactly.
	before, _ := os.ReadFile(filepath.Join(dir, "p07-wind-5db.wav"))
	if _, err := GenerateNoiseMatrix(context.Background(), dir, sp, "tts", "voice"); err != nil {
		t.Fatal(err)
	}
	if sp.calls != 15 {
		t.Errorf("TTS calls = %d, want 15 (rerun must reuse clean WAVs)", sp.calls)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "p07-wind-5db.wav"))
	if !bytes.Equal(before, after) {
		t.Error("noisy audio changed between runs")
	}
}

func TestTolerantNormalize(t *testing.T) {
	cases := []struct{ hyp, want string }{
		{"תבדוק את ה-PR של הוורקר", "תבדוק את ה pr של ה worker"},
		{"תעשה מרג׳ אם ה-סי איי ירוק", "תעשה merge אם ה ci ירוק"},
		{"הלוגים של הדיפלוי", "ה logs של ה deploy"},
		{"תעשה merge", "תעשה merge"},
		{"תבדוק את מהקומיט", "תבדוק את מה commit"},
		{"תעשה שהסי איי", "תעשה שה ci"},
	}
	for _, tc := range cases {
		if got := TolerantNormalize(tc.hyp); got != tc.want {
			t.Errorf("TolerantNormalize(%q) = %q, want %q", tc.hyp, got, tc.want)
		}
	}
	ref := "תבדוק את ה-worker"
	strict, _ := CER(ref, "תבדוק את הוורקר")
	tol, n := CERTolerant(ref, "תבדוק את הוורקר")
	if tol != 0 || strict == 0 || n == 0 {
		t.Errorf("strict=%d tol=%d len=%d, want tol 0 and strict > 0", strict, tol, n)
	}
}

func TestFormatNoiseReport(t *testing.T) {
	r := ClipResult{ID: "p01", Ref: "תבדוק worker", Hyp: "תבדוק וורקר", TechHits: 0, TechHitsTol: 1, TechTotal: 1, Noise: "car", SNRdB: 5}
	clean := ClipResult{ID: "p01c", Ref: "תבדוק worker", Hyp: "תבדוק worker", TechHits: 1, TechHitsTol: 1, TechTotal: 1}
	out := FormatNoiseReport([]BackendSummary{
		{Name: "a", Succeeded: 2, Results: []ClipResult{r, clean}},
		{Name: "b", Succeeded: 0, Results: []ClipResult{{ID: "x", Err: "HTTP 404"}}},
	})
	for _, want := range []string{"car 5dB", "transliteration share", "`b`: HTTP 404", "0/1", "1/1"} {
		if !strings.Contains(strings.ToLower(out), strings.ToLower(want)) {
			t.Errorf("report missing %q", want)
		}
	}
}

func TestTolerantNormalizeStable(t *testing.T) {
	hyp := "תבדוק את הוסטון ולוגים של הדיפלוי עם מרג׳ ופי אר"
	first := TolerantNormalize(hyp)
	for range 50 {
		if got := TolerantNormalize(hyp); got != first {
			t.Fatalf("TolerantNormalize not stable: %q vs %q", got, first)
		}
	}
	if !strings.Contains(first, "ה houston") {
		t.Errorf("clitic ה lost: %q", first)
	}
}
