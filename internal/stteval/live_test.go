package stteval

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type fakeLiveClientMsg struct {
	Setup *struct {
		Model                   string          `json:"model"`
		SystemInstruction       json.RawMessage `json:"systemInstruction"`
		InputAudioTranscription json.RawMessage `json:"inputAudioTranscription"`
		GenerationConfig        *struct {
			ResponseModalities []string        `json:"responseModalities"`
			MaxOutputTokens    json.RawMessage `json:"maxOutputTokens"`
		} `json:"generationConfig"`
	} `json:"setup"`
	RealtimeInput *struct {
		Audio *struct {
			MimeType string `json:"mimeType"`
			Data     string `json:"data"`
		} `json:"audio"`
		AudioStreamEnd bool `json:"audioStreamEnd"`
	} `json:"realtimeInput"`
}

func wsTestURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http")
}

func TestValidateLiveURL(t *testing.T) {
	valid := []string{
		DefaultGeminiLiveURL,
		"wss://example.com/ws",
		"ws://127.0.0.1:8080/ws",
		"ws://localhost:8080/ws",
	}
	for _, raw := range valid {
		if err := ValidateLiveURL(raw); err != nil {
			t.Errorf("ValidateLiveURL(%q) = %v, want nil", raw, err)
		}
	}

	invalid := []string{
		"ws://example.com/ws",
		"https://generativelanguage.googleapis.com/ws",
		"wss://user:pass@example.com/ws",
		"",
	}
	for _, raw := range invalid {
		if err := ValidateLiveURL(raw); err == nil {
			t.Errorf("ValidateLiveURL(%q) = nil, want error", raw)
		}
	}
}

func TestResamplePCM16Mono(t *testing.T) {
	t.Run("16 kHz passthrough returns exact raw PCM bytes", func(t *testing.T) {
		wav16k := buildTestWAV(16000, 160, func(i int) int16 {
			return int16(i*100 - 8000)
		})
		got, err := ResamplePCM16Mono(wav16k, 16000)
		if err != nil {
			t.Fatalf("ResamplePCM16Mono(16k) error = %v", err)
		}
		if !bytes.Equal(got, wav16k[44:]) {
			t.Fatalf("passthrough PCM mismatch: got %d bytes, want %d bytes", len(got), len(wav16k[44:]))
		}
	})

	t.Run("24 kHz constant DC level to 16 kHz", func(t *testing.T) {
		const dc int16 = 4321
		wav24k := buildTestWAV(24000, 2400, func(int) int16 { return dc })
		got, err := ResamplePCM16Mono(wav24k, 16000)
		if err != nil {
			t.Fatalf("ResamplePCM16Mono(24k DC) error = %v", err)
		}
		if len(got) != 1600*2 {
			t.Fatalf("len(got) = %d bytes, want %d", len(got), 1600*2)
		}
		for i := range 1600 {
			sample := int16(binary.LittleEndian.Uint16(got[i*2 : i*2+2]))
			if sample != dc {
				t.Fatalf("sample[%d] = %d, want %d", i, sample, dc)
			}
		}
	})

	t.Run("24 kHz linear ramp to 16 kHz", func(t *testing.T) {
		wav24k := buildTestWAV(24000, 2400, func(i int) int16 {
			return int16(i * 10)
		})
		got, err := ResamplePCM16Mono(wav24k, 16000)
		if err != nil {
			t.Fatalf("ResamplePCM16Mono(24k ramp) error = %v", err)
		}
		if len(got) != 1600*2 {
			t.Fatalf("len(got) = %d bytes, want %d", len(got), 1600*2)
		}
		for i := range 1600 {
			sample := int16(binary.LittleEndian.Uint16(got[i*2 : i*2+2]))
			want := int16(math.Round(float64(i) * 1.5 * 10))
			diff := int(sample) - int(want)
			if diff < -2 || diff > 2 {
				t.Fatalf("sample[%d] = %d, want %d (tolerance +-2)", i, sample, want)
			}
		}
	})

	t.Run("invalid WAV returns error", func(t *testing.T) {
		for _, bad := range [][]byte{nil, []byte("not a wav"), make([]byte, 20)} {
			if _, err := ResamplePCM16Mono(bad, 16000); err == nil {
				t.Errorf("ResamplePCM16Mono(%q) = nil error, want non-nil", string(bad))
			}
		}
	})
}

func TestLiveBackendTranscribe(t *testing.T) {
	const testKey = "secret-live-key"
	const testModel = "test-live-model"
	const testVocab = "PR, tmux"

	wav24k := buildTestWAV(24000, 4800, func(i int) int16 {
		return int16(i % 1000)
	})
	wantPCM, err := ResamplePCM16Mono(wav24k, 16000)
	if err != nil {
		t.Fatalf("ResamplePCM16Mono setup error = %v", err)
	}

	var (
		mu             sync.Mutex
		gotHeaderKey   string
		gotSetupModel  string
		gotHasInTrans  bool
		gotModalities  []string
		gotHasMaxOut   bool
		gotSysInstr    string
		gotMimeTypes   []string
		gotReceivedPCM []byte
		gotAudioEnd    bool
	)

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotHeaderKey = r.Header.Get("x-goog-api-key")
		mu.Unlock()

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade error: %v", err)
			return
		}
		defer conn.Close()

		var setupMsg fakeLiveClientMsg
		if err := conn.ReadJSON(&setupMsg); err != nil {
			t.Errorf("read setup msg: %v", err)
			return
		}
		if setupMsg.Setup == nil {
			t.Errorf("first message missing setup field")
			return
		}

		mu.Lock()
		gotSetupModel = setupMsg.Setup.Model
		gotHasInTrans = len(setupMsg.Setup.InputAudioTranscription) > 0 && string(setupMsg.Setup.InputAudioTranscription) != "null"
		if setupMsg.Setup.GenerationConfig != nil {
			gotModalities = slices.Clone(setupMsg.Setup.GenerationConfig.ResponseModalities)
			gotHasMaxOut = len(setupMsg.Setup.GenerationConfig.MaxOutputTokens) > 0
		}
		gotSysInstr = string(setupMsg.Setup.SystemInstruction)
		mu.Unlock()

		if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
			t.Errorf("write setupComplete: %v", err)
			return
		}

		chunksSeen := 0
		for {
			var msg fakeLiveClientMsg
			if err := conn.ReadJSON(&msg); err != nil {
				t.Errorf("read realtimeInput msg: %v", err)
				return
			}
			if msg.RealtimeInput == nil {
				continue
			}
			if msg.RealtimeInput.Audio != nil {
				rawPCM, err := base64.StdEncoding.DecodeString(msg.RealtimeInput.Audio.Data)
				if err != nil {
					t.Errorf("decode audio base64: %v", err)
					return
				}
				mu.Lock()
				gotMimeTypes = append(gotMimeTypes, msg.RealtimeInput.Audio.MimeType)
				gotReceivedPCM = append(gotReceivedPCM, rawPCM...)
				mu.Unlock()

				chunksSeen++
				if chunksSeen == 1 {
					if err := conn.WriteJSON(map[string]any{
						"serverContent": map[string]any{
							"inputTranscription": map[string]any{"text": "תבדוק את "},
						},
					}); err != nil {
						t.Errorf("write first inputTranscription: %v", err)
						return
					}
					if err := conn.WriteJSON(map[string]any{
						"serverContent": map[string]any{
							"modelTurn": map[string]any{
								"parts": []map[string]any{{"text": "ignored model reply"}},
							},
							"outputTranscription": map[string]any{"text": "ignored output"},
						},
					}); err != nil {
						t.Errorf("write ignored modelTurn: %v", err)
						return
					}
				}
			}
			if msg.RealtimeInput.AudioStreamEnd {
				mu.Lock()
				gotAudioEnd = true
				mu.Unlock()
				break
			}
		}

		time.Sleep(15 * time.Millisecond)
		if err := conn.WriteJSON(map[string]any{
			"serverContent": map[string]any{
				"inputTranscription": map[string]any{"text": "ה-PR"},
			},
		}); err != nil {
			t.Errorf("write final inputTranscription: %v", err)
			return
		}
		if err := conn.WriteJSON(map[string]any{
			"serverContent": map[string]any{"turnComplete": true},
		}); err != nil {
			t.Errorf("write turnComplete: %v", err)
			return
		}

		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				break
			}
		}
	}))
	defer srv.Close()

	b, err := NewLiveBackend(wsTestURL(srv.URL), testKey, testModel, testVocab, 5*time.Second)
	if err != nil {
		t.Fatalf("NewLiveBackend error = %v", err)
	}
	b.chunkDuration = 2 * time.Millisecond
	b.postStopIdle = 200 * time.Millisecond

	res, err := b.Transcribe(context.Background(), wav24k, "audio/wav")
	if err != nil {
		t.Fatalf("Transcribe error = %v", err)
	}

	if res.Text != "תבדוק את ה-PR" {
		t.Errorf("res.Text = %q, want %q", res.Text, "תבדוק את ה-PR")
	}
	if res.Setup <= 0 {
		t.Errorf("res.Setup = %v, want > 0", res.Setup)
	}
	if res.AfterStop < 10*time.Millisecond {
		t.Errorf("res.AfterStop = %v, want >= 10ms", res.AfterStop)
	}
	if res.Total <= 0 {
		t.Errorf("res.Total = %v, want > 0", res.Total)
	}
	if b.Name() != "live:"+testModel {
		t.Errorf("Name() = %q, want %q", b.Name(), "live:"+testModel)
	}
	if b.Model() != testModel {
		t.Errorf("Model() = %q, want %q", b.Model(), testModel)
	}
	if b.Kind() != "live" {
		t.Errorf("Kind() = %q, want %q", b.Kind(), "live")
	}
	if b.Thinking() != "" {
		t.Errorf("Thinking() = %q, want empty", b.Thinking())
	}
	if b.NoThinkingLatched() {
		t.Error("NoThinkingLatched() = true, want false")
	}

	mu.Lock()
	defer mu.Unlock()
	if gotHeaderKey != testKey {
		t.Errorf("x-goog-api-key = %q, want %q", gotHeaderKey, testKey)
	}
	if gotSetupModel != "models/"+testModel {
		t.Errorf("setup.model = %q, want %q", gotSetupModel, "models/"+testModel)
	}
	if !gotHasInTrans {
		t.Error("setup.inputAudioTranscription missing")
	}
	if !slices.Equal(gotModalities, []string{"TEXT"}) {
		t.Errorf("setup.generationConfig.responseModalities = %v, want [TEXT]", gotModalities)
	}
	if gotHasMaxOut {
		t.Error("setup.generationConfig.maxOutputTokens must not be set")
	}
	if !strings.Contains(gotSysInstr, testVocab) {
		t.Errorf("setup.systemInstruction = %s, want to contain %q", gotSysInstr, testVocab)
	}
	if !gotAudioEnd {
		t.Error("server did not observe realtimeInput.audioStreamEnd == true")
	}
	if len(gotMimeTypes) == 0 {
		t.Fatal("server received zero audio chunks")
	}
	for i, mt := range gotMimeTypes {
		if mt != "audio/pcm;rate=16000" {
			t.Errorf("chunk[%d] mimeType = %q, want %q", i, mt, "audio/pcm;rate=16000")
		}
	}
	if !bytes.Equal(gotReceivedPCM, wantPCM) {
		t.Errorf("received PCM mismatch (got %d bytes, want %d bytes)", len(gotReceivedPCM), len(wantPCM))
	}
}

func TestLiveBackendModalityFallback(t *testing.T) {
	wav24k := buildTestWAV(24000, 2400, func(i int) int16 { return int16(i) })

	var (
		mu            sync.Mutex
		connCount     atomic.Int32
		sawModalities [][]string
	)

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade error: %v", err)
			return
		}
		defer conn.Close()

		n := connCount.Add(1)

		var setupMsg fakeLiveClientMsg
		if err := conn.ReadJSON(&setupMsg); err != nil {
			t.Errorf("conn %d read setup: %v", n, err)
			return
		}
		var mods []string
		if setupMsg.Setup != nil && setupMsg.Setup.GenerationConfig != nil {
			mods = slices.Clone(setupMsg.Setup.GenerationConfig.ResponseModalities)
		}
		mu.Lock()
		sawModalities = append(sawModalities, mods)
		mu.Unlock()

		if n == 1 {
			closeMsg := websocket.FormatCloseMessage(1007, "Cannot extract voices from a non-audio request")
			_ = conn.WriteControl(websocket.CloseMessage, closeMsg, time.Now().Add(time.Second))
			return
		}

		if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
			t.Errorf("conn %d write setupComplete: %v", n, err)
			return
		}

		for {
			var msg fakeLiveClientMsg
			if err := conn.ReadJSON(&msg); err != nil {
				t.Errorf("conn %d read realtimeInput: %v", n, err)
				return
			}
			if msg.RealtimeInput != nil && msg.RealtimeInput.AudioStreamEnd {
				break
			}
		}

		if err := conn.WriteJSON(map[string]any{
			"serverContent": map[string]any{
				"inputTranscription": map[string]any{"text": "שלום"},
				"turnComplete":       true,
			},
		}); err != nil {
			t.Errorf("conn %d write transcript: %v", n, err)
			return
		}

		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				break
			}
		}
	}))
	defer srv.Close()

	b, err := NewLiveBackend(wsTestURL(srv.URL), "key", "test-live-model", "", 5*time.Second)
	if err != nil {
		t.Fatalf("NewLiveBackend error = %v", err)
	}
	b.chunkDuration = 2 * time.Millisecond
	b.postStopIdle = 200 * time.Millisecond

	res1, err := b.Transcribe(context.Background(), wav24k, "audio/wav")
	if err != nil {
		t.Fatalf("first Transcribe error = %v", err)
	}
	if res1.Text != "שלום" {
		t.Errorf("res1.Text = %q, want %q", res1.Text, "שלום")
	}
	if got := connCount.Load(); got != 2 {
		t.Errorf("connections after first Transcribe = %d, want 2", got)
	}

	res2, err := b.Transcribe(context.Background(), wav24k, "audio/wav")
	if err != nil {
		t.Fatalf("second Transcribe error = %v", err)
	}
	if res2.Text != "שלום" {
		t.Errorf("res2.Text = %q, want %q", res2.Text, "שלום")
	}
	if got := connCount.Load(); got != 3 {
		t.Errorf("total connections after second Transcribe = %d, want 3 (only 1 for second call)", got)
	}

	mu.Lock()
	defer mu.Unlock()
	wantMods := [][]string{{"TEXT"}, {"AUDIO"}, {"AUDIO"}}
	if len(sawModalities) != len(wantMods) {
		t.Fatalf("sawModalities = %v, want %v", sawModalities, wantMods)
	}
	for i := range wantMods {
		if !slices.Equal(sawModalities[i], wantMods[i]) {
			t.Errorf("conn %d responseModalities = %v, want %v", i+1, sawModalities[i], wantMods[i])
		}
	}
}

func TestLiveBackendMidStreamTurnComplete(t *testing.T) {
	// 500 ms WAV guarantees multiple chunks before audioStreamEnd.
	wav24k := buildTestWAV(24000, 12000, func(i int) int16 { return int16(i % 500) })

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade error: %v", err)
			return
		}
		defer conn.Close()

		var setupMsg fakeLiveClientMsg
		if err := conn.ReadJSON(&setupMsg); err != nil {
			t.Errorf("read setup: %v", err)
			return
		}
		if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
			t.Errorf("write setupComplete: %v", err)
			return
		}

		chunks := 0
		for {
			var msg fakeLiveClientMsg
			if err := conn.ReadJSON(&msg); err != nil {
				t.Errorf("read realtimeInput: %v", err)
				return
			}
			if msg.RealtimeInput == nil {
				continue
			}
			if msg.RealtimeInput.Audio != nil {
				chunks++
				if chunks == 1 {
					if err := conn.WriteJSON(map[string]any{
						"serverContent": map[string]any{
							"inputTranscription": map[string]any{"text": "חלק ראשון "},
							"turnComplete":       true,
						},
					}); err != nil {
						t.Errorf("write early turnComplete: %v", err)
						return
					}
				}
			}
			if msg.RealtimeInput.AudioStreamEnd {
				break
			}
		}

		if err := conn.WriteJSON(map[string]any{
			"serverContent": map[string]any{
				"inputTranscription": map[string]any{"text": "חלק שני"},
				"turnComplete":       true,
			},
		}); err != nil {
			t.Errorf("write second transcript: %v", err)
			return
		}

		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				break
			}
		}
	}))
	defer srv.Close()

	b, err := NewLiveBackend(wsTestURL(srv.URL), "key", "test-live-model", "", 5*time.Second)
	if err != nil {
		t.Fatalf("NewLiveBackend error = %v", err)
	}
	b.chunkDuration = 2 * time.Millisecond
	b.postStopIdle = 200 * time.Millisecond

	res, err := b.Transcribe(context.Background(), wav24k, "audio/wav")
	if err != nil {
		t.Fatalf("Transcribe error = %v", err)
	}
	if res.Text != "חלק ראשון חלק שני" {
		t.Errorf("res.Text = %q, want %q", res.Text, "חלק ראשון חלק שני")
	}
}

func TestLiveBackendPostStopIdleAfterPriorTurnComplete(t *testing.T) {
	wav24k := buildTestWAV(24000, 12000, func(i int) int16 { return int16(i % 500) })

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade error: %v", err)
			return
		}
		defer conn.Close()

		var setupMsg fakeLiveClientMsg
		if err := conn.ReadJSON(&setupMsg); err != nil {
			t.Errorf("read setup: %v", err)
			return
		}
		if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
			t.Errorf("write setupComplete: %v", err)
			return
		}

		chunks := 0
		for {
			var msg fakeLiveClientMsg
			if err := conn.ReadJSON(&msg); err != nil {
				t.Errorf("read realtimeInput: %v", err)
				return
			}
			if msg.RealtimeInput == nil {
				continue
			}
			if msg.RealtimeInput.Audio != nil {
				chunks++
				if chunks == 1 {
					if err := conn.WriteJSON(map[string]any{
						"serverContent": map[string]any{
							"inputTranscription": map[string]any{"text": "טקסט מוקדם"},
							"turnComplete":       true,
						},
					}); err != nil {
						t.Errorf("write pre-stop turnComplete: %v", err)
						return
					}
				}
			}
			if msg.RealtimeInput.AudioStreamEnd {
				break
			}
		}

		// Send nothing after audioStreamEnd; keep connection open until client closes.
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				break
			}
		}
	}))
	defer srv.Close()

	b, err := NewLiveBackend(wsTestURL(srv.URL), "key", "test-live-model", "", 5*time.Second)
	if err != nil {
		t.Fatalf("NewLiveBackend error = %v", err)
	}
	b.chunkDuration = 2 * time.Millisecond
	b.postStopIdle = 150 * time.Millisecond

	start := time.Now()
	res, err := b.Transcribe(context.Background(), wav24k, "audio/wav")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Transcribe error = %v", err)
	}
	if res.Text != "טקסט מוקדם" {
		t.Errorf("res.Text = %q, want %q", res.Text, "טקסט מוקדם")
	}
	if elapsed >= time.Second {
		t.Errorf("Transcribe took %v, want < 1s via postStopIdle", elapsed)
	}
}

func TestLiveBackendPostStopIdleWithoutTurnComplete(t *testing.T) {
	wav24k := buildTestWAV(24000, 12000, func(i int) int16 { return int16(i % 500) })

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade error: %v", err)
			return
		}
		defer conn.Close()

		var setupMsg fakeLiveClientMsg
		if err := conn.ReadJSON(&setupMsg); err != nil {
			t.Errorf("read setup: %v", err)
			return
		}
		if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
			t.Errorf("write setupComplete: %v", err)
			return
		}

		for {
			var msg fakeLiveClientMsg
			if err := conn.ReadJSON(&msg); err != nil {
				t.Errorf("read realtimeInput: %v", err)
				return
			}
			if msg.RealtimeInput != nil && msg.RealtimeInput.AudioStreamEnd {
				break
			}
		}

		// Send two post-stop transcription chunks spaced inside postStopIdle,
		// omitting turnComplete entirely so the idle timer must both refresh
		// and eventually finish cleanly.
		for _, chunk := range []string{"שלום ", "עולם"} {
			time.Sleep(25 * time.Millisecond)
			if err := conn.WriteJSON(map[string]any{
				"serverContent": map[string]any{
					"inputTranscription": map[string]any{"text": chunk},
				},
			}); err != nil {
				t.Errorf("write inputTranscription %q: %v", chunk, err)
				return
			}
		}

		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				break
			}
		}
	}))
	defer srv.Close()

	b, err := NewLiveBackend(wsTestURL(srv.URL), "key", "test-live-model", "", 5*time.Second)
	if err != nil {
		t.Fatalf("NewLiveBackend error = %v", err)
	}
	b.chunkDuration = 2 * time.Millisecond
	b.postStopIdle = 150 * time.Millisecond

	start := time.Now()
	res, err := b.Transcribe(context.Background(), wav24k, "audio/wav")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Transcribe error = %v", err)
	}
	if res.Text != "שלום עולם" {
		t.Errorf("res.Text = %q, want %q", res.Text, "שלום עולם")
	}
	if elapsed >= time.Second {
		t.Errorf("Transcribe took %v, want < 1s via postStopIdle", elapsed)
	}
}

func TestLiveBackendErrors(t *testing.T) {
	wav24k := buildTestWAV(24000, 2400, func(i int) int16 { return int16(i) })

	t.Run("handshake HTTP 403 redacts API key", func(t *testing.T) {
		const secretKey = "secret-live-handshake-key"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"forbidden for key ` + secretKey + `"}}`))
		}))
		defer srv.Close()

		b, err := NewLiveBackend(wsTestURL(srv.URL), secretKey, "test-live-model", "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewLiveBackend error = %v", err)
		}
		_, err = b.Transcribe(context.Background(), wav24k, "audio/wav")
		if err == nil {
			t.Fatal("expected error for HTTP 403 handshake")
		}
		if strings.Contains(err.Error(), secretKey) {
			t.Fatalf("error leaked secret key: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "[redacted]") {
			t.Errorf("error missing [redacted] marker: %q", err.Error())
		}
	})

	t.Run("server close error mid-session returns error", func(t *testing.T) {
		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				t.Errorf("upgrade error: %v", err)
				return
			}
			defer conn.Close()

			var setupMsg fakeLiveClientMsg
			if err := conn.ReadJSON(&setupMsg); err != nil {
				t.Errorf("read setup: %v", err)
				return
			}
			if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
				t.Errorf("write setupComplete: %v", err)
				return
			}

			var msg fakeLiveClientMsg
			if err := conn.ReadJSON(&msg); err != nil {
				t.Errorf("read first chunk: %v", err)
				return
			}
			closeMsg := websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "upstream session failed")
			_ = conn.WriteControl(websocket.CloseMessage, closeMsg, time.Now().Add(time.Second))
		}))
		defer srv.Close()

		b, err := NewLiveBackend(wsTestURL(srv.URL), "key", "test-live-model", "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewLiveBackend error = %v", err)
		}
		b.chunkDuration = 2 * time.Millisecond
		b.postStopIdle = 200 * time.Millisecond

		_, err = b.Transcribe(context.Background(), wav24k, "audio/wav")
		if err == nil {
			t.Fatal("expected error when server closes mid-session")
		}
	})
}

func TestLiveBackendPostStopClose(t *testing.T) {
	wav24k := buildTestWAV(24000, 2400, func(i int) int16 { return int16(i) })

	cases := []struct {
		name       string
		transcript string
		closeCode  int
		wantErr    bool
		wantText   string
	}{
		{
			name:       "normal closure with prior content succeeds",
			transcript: "שלום",
			closeCode:  websocket.CloseNormalClosure,
			wantText:   "שלום",
		},
		{
			name:      "normal closure without content returns error",
			closeCode: websocket.CloseNormalClosure,
			wantErr:   true,
		},
		{
			name:       "going away with prior content returns error",
			transcript: "שלום",
			closeCode:  websocket.CloseGoingAway,
			wantErr:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Errorf("upgrade error: %v", err)
					return
				}
				defer conn.Close()

				var setupMsg fakeLiveClientMsg
				if err := conn.ReadJSON(&setupMsg); err != nil {
					t.Errorf("read setup: %v", err)
					return
				}
				if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
					t.Errorf("write setupComplete: %v", err)
					return
				}

				for {
					var msg fakeLiveClientMsg
					if err := conn.ReadJSON(&msg); err != nil {
						t.Errorf("read realtimeInput: %v", err)
						return
					}
					if msg.RealtimeInput != nil && msg.RealtimeInput.AudioStreamEnd {
						break
					}
				}

				if tc.transcript != "" {
					if err := conn.WriteJSON(map[string]any{
						"serverContent": map[string]any{
							"inputTranscription": map[string]any{"text": tc.transcript},
						},
					}); err != nil {
						t.Errorf("write inputTranscription: %v", err)
						return
					}
				}

				closeMsg := websocket.FormatCloseMessage(tc.closeCode, "")
				_ = conn.WriteControl(websocket.CloseMessage, closeMsg, time.Now().Add(time.Second))
				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						break
					}
				}
			}))
			defer srv.Close()

			b, err := NewLiveBackend(wsTestURL(srv.URL), "key", "test-live-model", "", 5*time.Second)
			if err != nil {
				t.Fatalf("NewLiveBackend error = %v", err)
			}
			b.chunkDuration = 2 * time.Millisecond
			b.postStopIdle = 200 * time.Millisecond

			res, err := b.Transcribe(context.Background(), wav24k, "audio/wav")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got result %+v", res)
				}
				return
			}
			if err != nil {
				t.Fatalf("Transcribe error = %v", err)
			}
			if res.Text != tc.wantText {
				t.Errorf("res.Text = %q, want %q", res.Text, tc.wantText)
			}
		})
	}
}

func TestLiveBackendDoubleSetupFailureDoesNotLatchAudio(t *testing.T) {
	wav24k := buildTestWAV(24000, 2400, func(i int) int16 { return int16(i) })

	var (
		mu            sync.Mutex
		connCount     atomic.Int32
		sawModalities [][]string
	)

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade error: %v", err)
			return
		}
		defer conn.Close()

		n := connCount.Add(1)
		var setupMsg fakeLiveClientMsg
		if err := conn.ReadJSON(&setupMsg); err != nil {
			t.Errorf("conn %d read setup: %v", n, err)
			return
		}
		var mods []string
		if setupMsg.Setup != nil && setupMsg.Setup.GenerationConfig != nil {
			mods = slices.Clone(setupMsg.Setup.GenerationConfig.ResponseModalities)
		}
		mu.Lock()
		sawModalities = append(sawModalities, mods)
		mu.Unlock()

		closeMsg := websocket.FormatCloseMessage(1007, "setup rejected")
		_ = conn.WriteControl(websocket.CloseMessage, closeMsg, time.Now().Add(time.Second))
	}))
	defer srv.Close()

	b, err := NewLiveBackend(wsTestURL(srv.URL), "key", "test-live-model", "", 5*time.Second)
	if err != nil {
		t.Fatalf("NewLiveBackend error = %v", err)
	}
	b.chunkDuration = 2 * time.Millisecond
	b.postStopIdle = 200 * time.Millisecond

	if _, err := b.Transcribe(context.Background(), wav24k, "audio/wav"); err == nil {
		t.Fatal("expected error when both TEXT and AUDIO setup fail")
	}
	if b.useAudioModality.Load() {
		t.Error("useAudioModality.Load() = true, want false after failed AUDIO retry")
	}
	if got := connCount.Load(); got != 2 {
		t.Errorf("connections = %d, want 2", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sawModalities) != 2 ||
		!slices.Equal(sawModalities[0], []string{"TEXT"}) ||
		!slices.Equal(sawModalities[1], []string{"AUDIO"}) {
		t.Errorf("observed modalities = %v, want [[TEXT] [AUDIO]]", sawModalities)
	}
}
