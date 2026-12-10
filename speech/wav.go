package speech

import (
	"encoding/binary"
	"fmt"
	"math"
	"mime"
	"strings"
)

const (
	pcmRate     = 24000
	pcmChannels = 1
	pcmBits     = 16
	wavHeader   = 44
)

// asWAV returns data as a WAV file. A WAV payload is checked for its RIFF
// header and returned as is; raw 16-bit PCM (audio/L16, 24 kHz mono whatever
// the rate parameter says) gets a header. Any other type is an error.
func asWAV(mimeType string, data []byte) ([]byte, error) {
	base, _, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return nil, fmt.Errorf("unsupported audio type %q", mimeType)
	}
	switch strings.ToLower(base) {
	case "audio/wav", "audio/x-wav", "audio/wave":
		if !isWAV(data) {
			return nil, fmt.Errorf("audio is not a WAV file")
		}
		return data, nil
	case "audio/l16":
		return wrapPCM(data)
	}
	return nil, fmt.Errorf("unsupported audio type %q", mimeType)
}

func isWAV(b []byte) bool {
	return len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

func wrapPCM(pcm []byte) ([]byte, error) {
	size := len(pcm)
	if size > math.MaxUint32-wavHeader {
		return nil, fmt.Errorf("audio too large for a WAV file")
	}
	n := uint32(size)
	blockAlign := uint16(pcmChannels * pcmBits / 8)
	le := binary.LittleEndian

	out := make([]byte, wavHeader, wavHeader+len(pcm))
	copy(out[0:], "RIFF")
	le.PutUint32(out[4:], n+wavHeader-8)
	copy(out[8:], "WAVEfmt ")
	le.PutUint32(out[16:], 16)
	le.PutUint16(out[20:], 1)
	le.PutUint16(out[22:], pcmChannels)
	le.PutUint32(out[24:], pcmRate)
	le.PutUint32(out[28:], pcmRate*uint32(blockAlign))
	le.PutUint16(out[32:], blockAlign)
	le.PutUint16(out[34:], pcmBits)
	copy(out[36:], "data")
	le.PutUint32(out[40:], n)
	return append(out, pcm...), nil
}
