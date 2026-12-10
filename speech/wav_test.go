package speech

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func riff(payload []byte) []byte {
	b := append([]byte("RIFF\x00\x00\x00\x00WAVE"), payload...)
	return b
}

func TestAsWAV(t *testing.T) {
	t.Run("wav passes through", func(t *testing.T) {
		in := riff([]byte("fmt data"))
		got, err := asWAV("audio/wav", in)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, in) {
			t.Fatalf("bytes changed")
		}
	})

	t.Run("wav without a header is rejected", func(t *testing.T) {
		if _, err := asWAV("audio/wav", []byte("nope")); err == nil {
			t.Fatal("want an error")
		}
	})

	pcm := bytes.Repeat([]byte{1, 2, 3, 4}, 100)

	for _, mime := range []string{"audio/l16", "audio/L16;rate=24000", " Audio/L16 ; codec=pcm; rate=24000"} {
		t.Run("l16 "+mime, func(t *testing.T) {
			got, err := asWAV(mime, pcm)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 44+len(pcm) {
				t.Fatalf("len = %d, want %d", len(got), 44+len(pcm))
			}
			le := binary.LittleEndian
			checks := []struct {
				name string
				got  any
				want any
			}{
				{"riff", string(got[0:4]), "RIFF"},
				{"riff size", le.Uint32(got[4:8]), uint32(36 + len(pcm))},
				{"wave", string(got[8:12]), "WAVE"},
				{"fmt", string(got[12:16]), "fmt "},
				{"fmt size", le.Uint32(got[16:20]), uint32(16)},
				{"format", le.Uint16(got[20:22]), uint16(1)},
				{"channels", le.Uint16(got[22:24]), uint16(1)},
				{"rate", le.Uint32(got[24:28]), uint32(24000)},
				{"byte rate", le.Uint32(got[28:32]), uint32(48000)},
				{"block align", le.Uint16(got[32:34]), uint16(2)},
				{"bits", le.Uint16(got[34:36]), uint16(16)},
				{"data", string(got[36:40]), "data"},
				{"data size", le.Uint32(got[40:44]), uint32(len(pcm))},
			}
			for _, c := range checks {
				if c.got != c.want {
					t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
				}
			}
			if !bytes.Equal(got[44:], pcm) {
				t.Error("pcm payload changed")
			}
		})
	}

	t.Run("other types are rejected", func(t *testing.T) {
		if _, err := asWAV("audio/mpeg", []byte("x")); err == nil {
			t.Fatal("want an error")
		}
	})
}
