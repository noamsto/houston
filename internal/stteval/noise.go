package stteval

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
)

type wavLayout struct {
	sampleRate int
	dataOffset int
	dataSize   int
}

func parsePCM16MonoWAV(wavData []byte) (wavLayout, error) {
	if len(wavData) < 12 || string(wavData[0:4]) != "RIFF" || string(wavData[8:12]) != "WAVE" {
		return wavLayout{}, fmt.Errorf("stteval: invalid RIFF/WAVE header")
	}

	var layout wavLayout
	var gotFmt, gotData bool

	offset := 12
	for offset+8 <= len(wavData) {
		chunkID := string(wavData[offset : offset+4])
		chunkSize := int(binary.LittleEndian.Uint32(wavData[offset+4 : offset+8]))
		payloadStart := offset + 8
		payloadEnd := payloadStart + chunkSize
		if payloadEnd > len(wavData) {
			return wavLayout{}, fmt.Errorf("stteval: truncated %q chunk", chunkID)
		}

		switch chunkID {
		case "fmt ":
			if chunkSize < 16 {
				return wavLayout{}, fmt.Errorf("stteval: fmt chunk too small (%d bytes)", chunkSize)
			}
			audioFormat := binary.LittleEndian.Uint16(wavData[payloadStart : payloadStart+2])
			channels := binary.LittleEndian.Uint16(wavData[payloadStart+2 : payloadStart+4])
			sampleRate := binary.LittleEndian.Uint32(wavData[payloadStart+4 : payloadStart+8])
			bitsPerSample := binary.LittleEndian.Uint16(wavData[payloadStart+14 : payloadStart+16])
			if audioFormat != 1 || channels != 1 || bitsPerSample != 16 || sampleRate == 0 {
				return wavLayout{}, fmt.Errorf("stteval: unsupported WAV format (pcm=%d ch=%d bits=%d rate=%d)", audioFormat, channels, bitsPerSample, sampleRate)
			}
			layout.sampleRate = int(sampleRate)
			gotFmt = true
		case "data":
			if chunkSize%2 != 0 {
				return wavLayout{}, fmt.Errorf("stteval: odd 16-bit PCM data size %d", chunkSize)
			}
			layout.dataOffset = payloadStart
			layout.dataSize = chunkSize
			gotData = true
		}

		offset = payloadEnd + (chunkSize & 1)
	}

	if !gotFmt || !gotData {
		return wavLayout{}, fmt.Errorf("stteval: missing fmt or data chunk (fmt=%v data=%v)", gotFmt, gotData)
	}
	return layout, nil
}

// NoiseType names a synthetic background-noise generator.
type NoiseType string

// Supported noise types for the noise-robustness matrix.
const (
	NoiseCar    NoiseType = "car"
	NoiseBabble NoiseType = "babble"
	NoiseWind   NoiseType = "wind"
)

// NoiseTypes lists the noise types in matrix order.
var NoiseTypes = []NoiseType{NoiseCar, NoiseBabble, NoiseWind}

// SNRLevels lists the matrix signal-to-noise ratios in dB, mildest first.
var SNRLevels = []float64{10, 5, 0}

func newRNG(seed int64) *rand.Rand {
	//nolint:gosec // G115: bit-pattern conversion for deterministic PRNG seed
	s0 := uint64(seed)
	return rand.New(rand.NewPCG(s0, s0^0x9e3779b97f4a7c15)) //nolint:gosec // G404: deterministic synthetic test noise
}

func decodePCM16(wavData []byte, layout wavLayout) []float64 {
	n := layout.dataSize / 2
	out := make([]float64, n)
	for i := range n {
		pos := layout.dataOffset + i*2
		out[i] = float64(int16(binary.LittleEndian.Uint16(wavData[pos : pos+2]))) //nolint:gosec // G115: two's complement PCM16 decode
	}
	return out
}

func rmsOf(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	var sum float64
	for _, v := range x {
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(x)))
}

// mixAtSNR scales noise to the requested SNR against the signal RMS and adds
// it to the PCM payload of wavData. gen receives the sample rate and length.
func mixAtSNR(wavData []byte, snrDB float64, gen func(sampleRate, n int) ([]float64, error)) ([]byte, error) {
	if math.IsNaN(snrDB) || math.IsInf(snrDB, 0) {
		return nil, fmt.Errorf("stteval: invalid SNR %v", snrDB)
	}
	layout, err := parsePCM16MonoWAV(wavData)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(wavData)
	numSamples := layout.dataSize / 2
	if numSamples == 0 {
		return out, nil
	}

	samples := decodePCM16(wavData, layout)
	noise, err := gen(layout.sampleRate, numSamples)
	if err != nil {
		return nil, err
	}

	// Guard zero-RMS silence with a small fixed amplitude floor (~ -44 dBFS).
	if len(noise) != numSamples {
		return nil, fmt.Errorf("stteval: noise generator returned %d samples, want %d", len(noise), numSamples)
	}

	refRMS := rmsOf(samples)
	if refRMS == 0 {
		refRMS = 200.0
	}
	targetNoiseRMS := refRMS / math.Pow(10, snrDB/20.0)
	scale := 0.0
	if noiseRMS := rmsOf(noise); noiseRMS > 0 {
		scale = targetNoiseRMS / noiseRMS
	}

	for i := range numSamples {
		mixed := math.Round(samples[i] + noise[i]*scale)
		if mixed > 32767 {
			mixed = 32767
		} else if mixed < -32768 {
			mixed = -32768
		}
		pos := layout.dataOffset + i*2
		binary.LittleEndian.PutUint16(out[pos:pos+2], uint16(int16(mixed))) //nolint:gosec // G115: clamped to [-32768, 32767]
	}
	return out, nil
}

// MixCarNoise overlays deterministic synthetic car-cabin noise (low-pass brown
// noise plus 80 Hz and 160 Hz engine rumble) onto a 16-bit mono PCM WAV at the
// requested SNR in dB.
func MixCarNoise(wavData []byte, snrDB float64, seed int64) ([]byte, error) {
	return mixAtSNR(wavData, snrDB, func(sampleRate, n int) ([]float64, error) {
		rng := newRNG(seed)
		noise := make([]float64, n)
		var brown, lp float64
		sr := float64(sampleRate)
		for i := range n {
			white := rng.Float64()*2 - 1
			brown = 0.98*brown + 0.15*white
			lp = 0.85*lp + 0.15*brown
			t := float64(i) / sr
			rumble := 0.35*math.Sin(2*math.Pi*80*t) + 0.20*math.Sin(2*math.Pi*160*t)
			noise[i] = lp + rumble
		}
		return noise, nil
	})
}

// MixWindNoise overlays deterministic broadband wind/street noise: band-limited
// noise whose level swells and fades with slow gusts (amplitude modulation).
func MixWindNoise(wavData []byte, snrDB float64, seed int64) ([]byte, error) {
	return mixAtSNR(wavData, snrDB, func(sampleRate, n int) ([]float64, error) {
		rng := newRNG(seed)
		sr := float64(sampleRate)
		// Three incommensurate gust rhythms with random phases, 0.15-0.6 Hz.
		phase := [3]float64{rng.Float64() * 2 * math.Pi, rng.Float64() * 2 * math.Pi, rng.Float64() * 2 * math.Pi}
		freq := [3]float64{0.15, 0.37, 0.61}
		noise := make([]float64, n)
		var lp1, lp2 float64
		for i := range n {
			white := rng.Float64()*2 - 1
			// Two cascaded one-pole low-passes keep the noise broadband but roll
			// off the harshest highs.
			lp1 += 0.45 * (white - lp1)
			lp2 += 0.45 * (lp1 - lp2)
			t := float64(i) / sr
			var g float64
			for k := range freq {
				g += math.Sin(2*math.Pi*freq[k]*t + phase[k])
			}
			// Map the gust sum (-3..3) to an envelope of 0.1..1.
			env := 0.55 + 0.45*g/3
			noise[i] = lp2 * env
		}
		return noise, nil
	})
}

// MixBabbleNoise overlays deterministic babble: the PCM of other speech clips
// summed at random offsets and looped to the clip length, as cafe or office
// background talk. At least one background clip is required.
func MixBabbleNoise(wavData []byte, background [][]byte, snrDB float64, seed int64) ([]byte, error) {
	if len(background) == 0 {
		return nil, errors.New("stteval: babble noise needs at least one background clip")
	}
	tracks := make([][]float64, 0, len(background))
	for i, bg := range background {
		layout, err := parsePCM16MonoWAV(bg)
		if err != nil {
			return nil, fmt.Errorf("stteval: background clip %d: %w", i, err)
		}
		if x := decodePCM16(bg, layout); len(x) > 0 {
			tracks = append(tracks, x)
		}
	}
	if len(tracks) == 0 {
		return nil, errors.New("stteval: babble background clips are empty")
	}
	return mixAtSNR(wavData, snrDB, func(_, n int) ([]float64, error) {
		rng := newRNG(seed)
		noise := make([]float64, n)
		for _, track := range tracks {
			// Equalize talkers so a loud clip does not dominate the babble.
			g := 0.0
			if r := rmsOf(track); r > 0 {
				g = 1000 / r
			}
			off := rng.IntN(len(track))
			for i := range n {
				noise[i] += track[(off+i)%len(track)] * g
			}
		}
		return noise, nil
	})
}

// MixNoise dispatches to the generator for typ. background is used by babble only.
func MixNoise(typ NoiseType, wavData []byte, background [][]byte, snrDB float64, seed int64) ([]byte, error) {
	switch typ {
	case NoiseCar:
		return MixCarNoise(wavData, snrDB, seed)
	case NoiseBabble:
		return MixBabbleNoise(wavData, background, snrDB, seed)
	case NoiseWind:
		return MixWindNoise(wavData, snrDB, seed)
	default:
		return nil, fmt.Errorf("stteval: unknown noise type %q", typ)
	}
}
