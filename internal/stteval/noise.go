package stteval

import (
	"encoding/binary"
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

// MixCarNoise overlays deterministic synthetic car-cabin noise (low-pass brown
// noise plus 80 Hz and 160 Hz engine rumble) onto a 16-bit mono PCM WAV at the
// requested SNR in dB.
func MixCarNoise(wavData []byte, snrDB float64, seed int64) ([]byte, error) {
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

	samples := make([]float64, numSamples)
	var signalSumSq float64
	for i := range numSamples {
		pos := layout.dataOffset + i*2
		s := float64(int16(binary.LittleEndian.Uint16(wavData[pos : pos+2]))) //nolint:gosec // G115: two's complement PCM16 decode
		samples[i] = s
		signalSumSq += s * s
	}
	signalRMS := math.Sqrt(signalSumSq / float64(numSamples))

	//nolint:gosec // G115: bit-pattern conversion for deterministic PRNG seed
	s0 := uint64(seed)
	rng := rand.New(rand.NewPCG(s0, s0^0x9e3779b97f4a7c15)) //nolint:gosec // G404: deterministic synthetic test noise

	noise := make([]float64, numSamples)
	var brown, lp, noiseSumSq float64
	sr := float64(layout.sampleRate)
	for i := range numSamples {
		white := rng.Float64()*2 - 1
		brown = 0.98*brown + 0.15*white
		lp = 0.85*lp + 0.15*brown
		t := float64(i) / sr
		rumble := 0.35*math.Sin(2*math.Pi*80*t) + 0.20*math.Sin(2*math.Pi*160*t)
		n := lp + rumble
		noise[i] = n
		noiseSumSq += n * n
	}
	noiseRMS := math.Sqrt(noiseSumSq / float64(numSamples))

	// Guard zero-RMS silence with a small fixed amplitude floor (~ -44 dBFS).
	refRMS := signalRMS
	if refRMS == 0 {
		refRMS = 200.0
	}
	targetNoiseRMS := refRMS / math.Pow(10, snrDB/20.0)
	scale := 0.0
	if noiseRMS > 0 {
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
