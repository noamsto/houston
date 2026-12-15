package stteval

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/noamsto/houston/speech"
)

const (
	// DefaultGeminiLiveURL is the WebSocket endpoint for Gemini's BidiGenerateContent Live API.
	DefaultGeminiLiveURL = "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"

	liveTargetSampleRate     = 16000
	liveChunkBytes           = 3200 // 100 ms of 16 kHz 16-bit mono PCM
	liveDefaultChunkDuration = 100 * time.Millisecond
	liveDefaultPostStopIdle  = 3 * time.Second
	liveSystemBase           = "You are listening to speech for transcription only. Do not respond or speak; output at most a single period if required."
)

type setupCloseError struct {
	err error
}

func (e *setupCloseError) Error() string { return e.err.Error() }
func (e *setupCloseError) Unwrap() error { return e.err }

// ValidateLiveURL accepts wss for any host and ws only for loopback hosts,
// rejecting non-WebSocket schemes and embedded URL credentials.
func ValidateLiveURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("live URL: not an absolute URL")
	}
	if u.User != nil {
		return errors.New("live URL: credentials in the URL are not allowed")
	}
	switch u.Scheme {
	case "wss":
		return nil
	case "ws":
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil
		}
		return errors.New("live URL: ws is allowed only to a loopback host, use wss")
	default:
		return errors.New("live URL: scheme must be ws or wss")
	}
}

// ResamplePCM16Mono extracts 16-bit little-endian mono PCM from wavData and
// linearly resamples it to targetRate Hz.
func ResamplePCM16Mono(wavData []byte, targetRate int) ([]byte, error) {
	if targetRate <= 0 {
		return nil, fmt.Errorf("stteval: invalid target sample rate %d", targetRate)
	}
	layout, err := parsePCM16MonoWAV(wavData)
	if err != nil {
		return nil, err
	}

	rawPCM := wavData[layout.dataOffset : layout.dataOffset+layout.dataSize]
	if layout.sampleRate == targetRate {
		return slices.Clone(rawPCM), nil
	}

	inSamples := layout.dataSize / 2
	if inSamples == 0 {
		return []byte{}, nil
	}

	samples := make([]float64, inSamples)
	for i := range inSamples {
		pos := layout.dataOffset + i*2
		samples[i] = float64(int16(binary.LittleEndian.Uint16(wavData[pos : pos+2]))) //nolint:gosec // G115: two's complement PCM16 decode
	}

	outSamples := int(math.Round(float64(inSamples) * float64(targetRate) / float64(layout.sampleRate)))
	if outSamples <= 0 {
		return []byte{}, nil
	}

	out := make([]byte, outSamples*2)
	ratio := float64(layout.sampleRate) / float64(targetRate)
	for i := range outSamples {
		srcPos := float64(i) * ratio
		idx := int(srcPos)
		var val float64
		if idx >= inSamples-1 {
			val = samples[inSamples-1]
		} else {
			frac := srcPos - float64(idx)
			val = samples[idx]*(1-frac) + samples[idx+1]*frac
		}

		rounded := math.Round(val)
		if rounded > 32767 {
			rounded = 32767
		} else if rounded < -32768 {
			rounded = -32768
		}
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(rounded))) //nolint:gosec // G115: clamped to [-32768, 32767]
	}
	return out, nil
}

// LiveBackend transcribes audio clips over Gemini's BidiGenerateContent WebSocket API.
type LiveBackend struct {
	url              string
	key              string
	model            string
	vocab            string
	timeout          time.Duration
	chunkDuration    time.Duration
	postStopIdle     time.Duration
	useAudioModality atomic.Bool
}

// NewLiveBackend constructs a LiveBackend after validating rawURL and model.
func NewLiveBackend(rawURL, key, model, vocab string, timeout time.Duration) (*LiveBackend, error) {
	if err := ValidateLiveURL(rawURL); err != nil {
		return nil, err
	}
	if model == "" {
		return nil, errors.New("stteval: live model is required")
	}
	if timeout <= 0 {
		timeout = speech.DefaultTimeout
	}
	return &LiveBackend{
		url:           rawURL,
		key:           key,
		model:         model,
		vocab:         vocab,
		timeout:       timeout,
		chunkDuration: liveDefaultChunkDuration,
		postStopIdle:  liveDefaultPostStopIdle,
	}, nil
}

func (b *LiveBackend) Name() string { return "live:" + b.model }

func (b *LiveBackend) Model() string { return b.model }

func (b *LiveBackend) Thinking() string { return "" }

func (b *LiveBackend) NoThinkingLatched() bool { return false }

func (b *LiveBackend) Kind() string { return "live" }

type liveSetupMsg struct {
	Setup liveSetupBody `json:"setup"`
}

type liveSetupBody struct {
	Model                   string                `json:"model"`
	GenerationConfig        liveGenerationConfig  `json:"generationConfig"`
	SystemInstruction       liveSystemInstruction `json:"systemInstruction"`
	InputAudioTranscription *liveInputAudioConfig `json:"inputAudioTranscription"`
}

type liveGenerationConfig struct {
	ResponseModalities []string `json:"responseModalities"`
}

type liveSystemInstruction struct {
	Parts []liveTextPart `json:"parts"`
}

type liveTextPart struct {
	Text string `json:"text"`
}

type liveInputAudioConfig struct{}

type liveAudioInputMsg struct {
	RealtimeInput liveAudioInputBody `json:"realtimeInput"`
}

type liveAudioInputBody struct {
	Audio *liveAudioBlob `json:"audio,omitempty"`
}

type liveAudioBlob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type liveAudioEndMsg struct {
	RealtimeInput liveAudioEndBody `json:"realtimeInput"`
}

type liveAudioEndBody struct {
	AudioStreamEnd bool `json:"audioStreamEnd"`
}

type liveServerFrame struct {
	SetupComplete *json.RawMessage `json:"setupComplete"`
	ServerContent *struct {
		InputTranscription *struct {
			Text string `json:"text"`
		} `json:"inputTranscription"`
		TurnComplete       bool `json:"turnComplete"`
		GenerationComplete bool `json:"generationComplete"`
	} `json:"serverContent"`
}

// Transcribe resamples clip to 16 kHz mono PCM, streams it over WebSocket, and
// retries once with AUDIO response modality if the server rejects TEXT during setup.
func (b *LiveBackend) Transcribe(ctx context.Context, clip []byte, _ string) (TranscribeResult, error) {
	totalStart := time.Now()
	encodeStart := time.Now()
	pcm, err := ResamplePCM16Mono(clip, liveTargetSampleRate)
	if err != nil {
		return TranscribeResult{}, err
	}
	encode := time.Since(encodeStart)

	reqCtx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()

	useAudio := b.useAudioModality.Load()
	res, err := b.transcribeOnce(reqCtx, pcm, useAudio)
	var setupErr *setupCloseError
	if !useAudio && errors.As(err, &setupErr) && reqCtx.Err() == nil {
		res, err = b.transcribeOnce(reqCtx, pcm, true)
		if err == nil {
			b.useAudioModality.Store(true)
		}
	}
	if err != nil {
		return TranscribeResult{}, err
	}

	res.Encode = encode
	res.Total = time.Since(totalStart)
	return res, nil
}

func (b *LiveBackend) transcribeOnce(reqCtx context.Context, pcm []byte, useAudio bool) (TranscribeResult, error) {
	dialStart := time.Now()
	headers := http.Header{}
	if b.key != "" {
		headers.Set("x-goog-api-key", b.key)
	}
	dialer := websocket.Dialer{}
	conn, resp, err := dialer.DialContext(reqCtx, b.url, headers)
	if resp != nil && resp.Body != nil {
		if err != nil {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxTranscribeResponse))
			_ = resp.Body.Close()
			msg := fmt.Sprintf("stteval: live dial returned HTTP %d", resp.StatusCode)
			if detail := upstreamErrorMessage(raw, b.key); detail != "" {
				msg += ": " + detail
			} else {
				msg += ": " + redactKey(err.Error(), b.key)
			}
			return TranscribeResult{}, errors.New(redactKey(msg, b.key))
		}
		_ = resp.Body.Close()
	}
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("stteval: live dial failed: %s", redactKey(err.Error(), b.key))
	}

	stopCancel := context.AfterFunc(reqCtx, func() { _ = conn.Close() })
	defer stopCancel()

	readerDone := make(chan struct{})
	var readerErr error
	defer func() {
		_ = conn.Close()
		<-readerDone
	}()

	if err := b.sendSetup(conn, useAudio); err != nil {
		close(readerDone)
		return TranscribeResult{}, err
	}

	setupDur, err := b.waitSetupComplete(reqCtx, conn)
	if err != nil {
		close(readerDone)
		return TranscribeResult{}, err
	}

	var (
		mu                sync.Mutex
		streamEnded       bool
		priorTurnComplete bool
		lastTranscriptAt  time.Time
		transcript        strings.Builder
	)

	go func() {
		defer close(readerDone)
		for {
			_, raw, readErr := conn.ReadMessage()
			if readErr != nil {
				mu.Lock()
				ended := streamEnded
				hasContent := priorTurnComplete || transcript.Len() > 0
				mu.Unlock()

				var netErr net.Error
				if ended && hasContent && errors.As(readErr, &netErr) && netErr.Timeout() {
					return
				}
				if ended && hasContent && websocket.IsCloseError(readErr, websocket.CloseNormalClosure) {
					return
				}
				if reqCtx.Err() != nil {
					readerErr = reqCtx.Err()
					return
				}
				readerErr = fmt.Errorf("stteval: live read failed: %s", redactKey(readErr.Error(), b.key))
				return
			}

			var frame liveServerFrame
			if unmarshalErr := json.Unmarshal(raw, &frame); unmarshalErr != nil {
				readerErr = fmt.Errorf("stteval: decode live frame: %s", redactKey(unmarshalErr.Error(), b.key))
				return
			}
			if frame.ServerContent == nil {
				continue
			}

			sc := frame.ServerContent
			if sc.InputTranscription != nil && sc.InputTranscription.Text != "" {
				mu.Lock()
				transcript.WriteString(sc.InputTranscription.Text)
				lastTranscriptAt = time.Now()
				ended := streamEnded
				mu.Unlock()
				if ended {
					_ = conn.SetReadDeadline(time.Now().Add(b.postStopIdle))
				}
			}
			if sc.TurnComplete || sc.GenerationComplete {
				mu.Lock()
				ended := streamEnded
				if !ended {
					priorTurnComplete = true
				}
				mu.Unlock()
				if ended {
					return
				}
			}
		}
	}()

	lastChunkSentAt, err := b.streamAudio(reqCtx, conn, pcm, readerDone, &readerErr)
	if err != nil {
		return TranscribeResult{}, err
	}

	mu.Lock()
	streamEnded = true
	mu.Unlock()

	if err := conn.WriteJSON(liveAudioEndMsg{RealtimeInput: liveAudioEndBody{AudioStreamEnd: true}}); err != nil {
		select {
		case <-readerDone:
		case <-time.After(100 * time.Millisecond):
			_ = conn.Close()
			<-readerDone
		}
		if readerErr != nil {
			return TranscribeResult{}, readerErr
		}
		return TranscribeResult{}, fmt.Errorf("stteval: write audioStreamEnd: %s", redactKey(err.Error(), b.key))
	}

	mu.Lock()
	hasPriorContent := priorTurnComplete || transcript.Len() > 0
	mu.Unlock()
	if hasPriorContent {
		_ = conn.SetReadDeadline(time.Now().Add(b.postStopIdle))
	}

	<-readerDone
	if readerErr != nil {
		return TranscribeResult{}, readerErr
	}

	doneAt := time.Now()
	mu.Lock()
	text := strings.TrimSpace(transcript.String())
	lastAt := lastTranscriptAt
	mu.Unlock()

	var afterStop time.Duration
	if !lastAt.IsZero() {
		afterStop = max(0, lastAt.Sub(lastChunkSentAt))
	} else {
		afterStop = max(0, doneAt.Sub(lastChunkSentAt))
	}

	return TranscribeResult{
		Text:      text,
		Upstream:  time.Since(dialStart),
		Setup:     setupDur,
		AfterStop: afterStop,
	}, nil
}

func (b *LiveBackend) sendSetup(conn *websocket.Conn, useAudio bool) error {
	model := b.model
	if !strings.HasPrefix(model, "models/") {
		model = "models/" + model
	}
	modality := "TEXT"
	if useAudio {
		modality = "AUDIO"
	}
	sysText := liveSystemBase
	if b.vocab != "" {
		sysText += "\n" + b.vocab
	}

	msg := liveSetupMsg{
		Setup: liveSetupBody{
			Model: model,
			GenerationConfig: liveGenerationConfig{
				ResponseModalities: []string{modality},
			},
			SystemInstruction: liveSystemInstruction{
				Parts: []liveTextPart{{Text: sysText}},
			},
			InputAudioTranscription: &liveInputAudioConfig{},
		},
	}
	if err := conn.WriteJSON(msg); err != nil {
		return fmt.Errorf("stteval: write live setup: %s", redactKey(err.Error(), b.key))
	}
	return nil
}

func (b *LiveBackend) waitSetupComplete(reqCtx context.Context, conn *websocket.Conn) (time.Duration, error) {
	start := time.Now()
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			if reqCtx.Err() != nil {
				return 0, reqCtx.Err()
			}
			return 0, &setupCloseError{
				err: fmt.Errorf("stteval: live setup closed: %s", redactKey(err.Error(), b.key)),
			}
		}
		var frame liveServerFrame
		if err := json.Unmarshal(raw, &frame); err != nil {
			return 0, fmt.Errorf("stteval: decode live setup response: %s", redactKey(err.Error(), b.key))
		}
		if frame.SetupComplete != nil {
			return time.Since(start), nil
		}
	}
}

func (b *LiveBackend) streamAudio(reqCtx context.Context, conn *websocket.Conn, pcm []byte, readerDone <-chan struct{}, readerErr *error) (time.Time, error) {
	streamStart := time.Now()
	chunkIdx := 0
	for offset := 0; offset < len(pcm); offset += liveChunkBytes {
		end := min(offset+liveChunkBytes, len(pcm))
		msg := liveAudioInputMsg{
			RealtimeInput: liveAudioInputBody{
				Audio: &liveAudioBlob{
					MimeType: "audio/pcm;rate=16000",
					Data:     base64.StdEncoding.EncodeToString(pcm[offset:end]),
				},
			},
		}
		if err := conn.WriteJSON(msg); err != nil {
			select {
			case <-readerDone:
			case <-time.After(100 * time.Millisecond):
				_ = conn.Close()
				<-readerDone
			}
			if *readerErr != nil {
				return time.Time{}, *readerErr
			}
			return time.Time{}, fmt.Errorf("stteval: write live audio chunk: %s", redactKey(err.Error(), b.key))
		}

		if end < len(pcm) && b.chunkDuration > 0 {
			wait := time.Until(streamStart.Add(time.Duration(chunkIdx+1) * b.chunkDuration))
			if wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-timer.C:
				case <-reqCtx.Done():
					timer.Stop()
					return time.Time{}, reqCtx.Err()
				case <-readerDone:
					timer.Stop()
					if *readerErr != nil {
						return time.Time{}, *readerErr
					}
					return time.Time{}, errors.New("stteval: live connection closed mid-stream")
				}
			}
		}
		chunkIdx++
	}
	return time.Now(), nil
}
