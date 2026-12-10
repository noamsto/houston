//go:build tools

// Command fakegemini is a stand-in for Gemini's Interactions endpoint, for
// checking houston's voice features without a key or network. A request whose
// response_format asks for audio gets a short sine tone as a WAV; any other
// request gets a fixed transcript.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"time"
)

const (
	sampleRate = 24000
	toneHz     = 440
	toneSecs   = 0.6
	maxBody    = 16 << 20
)

type request struct {
	Format struct {
		Type string `json:"type"`
	} `json:"response_format"`
}

type block struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Data     string `json:"data,omitempty"`
}

type step struct {
	Type    string  `json:"type"`
	Content []block `json:"content"`
}

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	flag.Parse()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("PORT=%d\n", ln.Addr().(*net.TCPAddr).Port)

	wav := base64.StdEncoding.EncodeToString(sineWAV())
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1beta/interactions", func(w http.ResponseWriter, r *http.Request) {
		var req request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		out := block{Type: "text", Text: "status report please"}
		kind := "transcribe"
		if req.Format.Type == "audio" {
			out = block{Type: "audio", MimeType: "audio/wav", Data: wav}
			kind = "speech"
		}
		log.Printf("request: %s", kind)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"steps": []step{{Type: "model_output", Content: []block{out}}},
		})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.Serve(ln))
}

// sineWAV is toneSecs of a toneHz sine, 24 kHz mono s16le, in a WAV container.
func sineWAV() []byte {
	n := int(sampleRate * toneSecs)
	var buf bytes.Buffer
	le := func(v any) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	buf.WriteString("RIFF")
	le(uint32(36 + 2*n))
	buf.WriteString("WAVEfmt ")
	le(uint32(16))
	le(uint16(1)) // PCM
	le(uint16(1)) // mono
	le(uint32(sampleRate))
	le(uint32(sampleRate * 2))
	le(uint16(2))
	le(uint16(16))
	buf.WriteString("data")
	le(uint32(2 * n))
	for i := range n {
		le(int16(0.4 * math.MaxInt16 * math.Sin(2*math.Pi*toneHz*float64(i)/sampleRate)))
	}
	return buf.Bytes()
}
