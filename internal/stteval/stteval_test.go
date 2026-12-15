package stteval

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/noamsto/houston/speech"
)

func TestNormalizeHebrew(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "strips niqqud and hebrew punctuation",
			in:   "שָׁלוֹם\u05BEעוֹלָם\u05F3 גֵּרְשַׁיִם\u05F4!",
			want: "שלום עולם גרשים",
		},
		{
			name: "intra-word hyphen maqaf and en-dash become spaces",
			in:   "תבדוק את ה-PR ואת ה\u05BECI וה\u2013worker",
			want: "תבדוק את ה pr ואת ה ci וה worker",
		},
		{
			name: "hyphen vs space equivalence",
			in:   "ה-PR",
			want: NormalizeHebrew("ה PR"),
		},
		{
			name: "strips punctuation lowercases latin and collapses whitespace",
			in:   `  "Houston,   deploy (PR #12): OK?!"  `,
			want: "houston deploy pr 12 ok",
		},
		{
			name: "preserves hebrew letters and digits",
			in:   "אבגדהוזחטיכלמנסעפצקרשת 0123456789",
			want: "אבגדהוזחטיכלמנסעפצקרשת 0123456789",
		},
		{
			name: "empty and whitespace only",
			in:   "   \t\n  ",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := NormalizeHebrew(tt.in)
			if got != tt.want {
				t.Errorf("NormalizeHebrew(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCERAndWER(t *testing.T) {
	t.Run("exact match", func(t *testing.T) {
		edits, refLen := CER("שלום Houston!", "שלום houston")
		if edits != 0 || refLen == 0 {
			t.Errorf("CER exact = (%d, %d), want (0, >0)", edits, refLen)
		}
		wEdits, wRefLen := WER("שלום Houston!", "שלום houston")
		if wEdits != 0 || wRefLen != 2 {
			t.Errorf("WER exact = (%d, %d), want (0, 2)", wEdits, wRefLen)
		}
	})

	t.Run("substitution insertion deletion", func(t *testing.T) {
		// "שלום עולם" -> "שלום עולמ" (1 char substitution)
		edits, refLen := CER("שלום עולם", "שלום עולמ")
		if edits != 1 || refLen != 9 {
			t.Errorf("CER sub = (%d, %d), want (1, 9)", edits, refLen)
		}

		// Word substitution, insertion, deletion
		// ref: 4 words, hyp inserts "ci" and "חדש" -> 2 word edits
		wEdits, wRefLen := WER("תבדוק את ה-PR", "תבדוק ה-PR")
		if wEdits != 1 || wRefLen != 4 {
			t.Errorf("WER del = (%d, %d), want (1, 4)", wEdits, wRefLen)
		}

		wEdits, wRefLen = WER("תבדוק את ה-PR", "תבדוק את ה-PR עכשיו")
		if wEdits != 1 || wRefLen != 4 {
			t.Errorf("WER ins = (%d, %d), want (1, 4)", wEdits, wRefLen)
		}

		wEdits, wRefLen = WER("תבדוק את ה-PR", "תבדוק את ה-CI")
		if wEdits != 1 || wRefLen != 4 {
			t.Errorf("WER sub = (%d, %d), want (1, 4)", wEdits, wRefLen)
		}
	})

	t.Run("empty reference guard", func(t *testing.T) {
		edits, refLen := CER("", "שלום")
		if refLen != 0 || edits != 4 {
			t.Errorf("CER empty ref = (%d, %d), want (4, 0)", edits, refLen)
		}
		wEdits, wRefLen := WER("", "שלום עולם")
		if wRefLen != 0 || wEdits != 2 {
			t.Errorf("WER empty ref = (%d, %d), want (2, 0)", wEdits, wRefLen)
		}
		edits0, refLen0 := CER("", "")
		if edits0 != 0 || refLen0 != 0 {
			t.Errorf("CER both empty = (%d, %d), want (0, 0)", edits0, refLen0)
		}
	})

	t.Run("mixed hebrew and english", func(t *testing.T) {
		ref := "תעשה merge ל-branch של worker"
		hyp := "תעשה merge ל branch של worker"
		edits, _ := CER(ref, hyp)
		wEdits, wRefLen := WER(ref, hyp)
		if edits != 0 || wEdits != 0 || wRefLen != 6 {
			t.Errorf("mixed CER=%d WER=(%d,%d), want CER=0 WER=(0,6)", edits, wEdits, wRefLen)
		}
	})
}

func TestPercentile(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if got := Percentile(nil, 50); got != 0 {
			t.Errorf("Percentile(nil, 50) = %v, want 0", got)
		}
	})

	t.Run("single element", func(t *testing.T) {
		in := []time.Duration{250 * time.Millisecond}
		if got := Percentile(in, 50); got != 250*time.Millisecond {
			t.Errorf("p50 = %v, want 250ms", got)
		}
		if got := Percentile(in, 90); got != 250*time.Millisecond {
			t.Errorf("p90 = %v, want 250ms", got)
		}
	})

	t.Run("10 elements unsorted without mutating input", func(t *testing.T) {
		in := []time.Duration{
			900 * time.Millisecond,
			100 * time.Millisecond,
			500 * time.Millisecond,
			300 * time.Millisecond,
			1000 * time.Millisecond,
			200 * time.Millisecond,
			800 * time.Millisecond,
			400 * time.Millisecond,
			700 * time.Millisecond,
			600 * time.Millisecond,
		}
		orig := slices.Clone(in)

		if got := Percentile(in, 50); got != 500*time.Millisecond {
			t.Errorf("p50(10) = %v, want 500ms", got)
		}
		if got := Percentile(in, 90); got != 900*time.Millisecond {
			t.Errorf("p90(10) = %v, want 900ms", got)
		}
		if !slices.Equal(in, orig) {
			t.Errorf("Percentile mutated input slice: got %v, want %v", in, orig)
		}
	})

	t.Run("18 elements sorted and unsorted", func(t *testing.T) {
		sorted := make([]time.Duration, 18)
		for i := range sorted {
			sorted[i] = time.Duration(i+1) * 100 * time.Millisecond
		}
		unsorted := slices.Clone(sorted)
		slices.Reverse(unsorted)

		if got := Percentile(sorted, 50); got != 900*time.Millisecond {
			t.Errorf("p50(18 sorted) = %v, want 900ms", got)
		}
		if got := Percentile(unsorted, 50); got != 900*time.Millisecond {
			t.Errorf("p50(18 unsorted) = %v, want 900ms", got)
		}
		if got := Percentile(sorted, 90); got != 1700*time.Millisecond {
			t.Errorf("p90(18 sorted) = %v, want 1700ms", got)
		}
		if got := Percentile(unsorted, 90); got != 1700*time.Millisecond {
			t.Errorf("p90(18 unsorted) = %v, want 1700ms", got)
		}
	})
}

func TestTechWordMatches(t *testing.T) {
	t.Run("matches prefixed forms and exact tokens without substring false positives", func(t *testing.T) {
		hyp := "תבדוק את ה-PR ואת ה-CI בבקשה"
		hits, missed := MatchTechWords(hyp, []string{"PR", "CI", "worker"})
		if hits != 2 {
			t.Errorf("hits = %d, want 2", hits)
		}
		if !slices.Equal(missed, []string{"worker"}) {
			t.Errorf("missed = %v, want [worker]", missed)
		}
	})

	t.Run("no substring false positive inside unrelated words", func(t *testing.T) {
		hyp := "print special circle"
		hits, missed := MatchTechWords(hyp, []string{"PR", "CI"})
		if hits != 0 {
			t.Errorf("hits = %d, want 0 (substring false positive)", hits)
		}
		if !slices.Equal(missed, []string{"PR", "CI"}) {
			t.Errorf("missed = %v, want [PR CI]", missed)
		}
	})

	t.Run("multi-word terms match adjacent tokens", func(t *testing.T) {
		hyp := "תפתח את Claude Code על ה-worktree"
		hits, missed := MatchTechWords(hyp, []string{"Claude Code", "worktree"})
		if hits != 2 || len(missed) != 0 {
			t.Errorf("multi-word = (%d, %v), want (2, [])", hits, missed)
		}

		// Non-adjacent tokens must not match
		hypSplit := "Claude וגם Code"
		hits2, missed2 := MatchTechWords(hypSplit, []string{"Claude Code"})
		if hits2 != 0 || !slices.Equal(missed2, []string{"Claude Code"}) {
			t.Errorf("split multi-word = (%d, %v), want (0, [Claude Code])", hits2, missed2)
		}
	})
}

func buildTestWAV(sampleRate, numSamples int, fill func(i int) int16) []byte {
	dataSize := numSamples * 2
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1) // mono
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)  // block align
	binary.LittleEndian.PutUint16(buf[34:36], 16) // bits per sample
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	for i := range numSamples {
		binary.LittleEndian.PutUint16(buf[44+i*2:44+i*2+2], uint16(fill(i)))
	}
	return buf
}

func TestMixCarNoise(t *testing.T) {
	const sampleRate = 24000
	const numSamples = 2400 // 100ms

	sineWAV := buildTestWAV(sampleRate, numSamples, func(i int) int16 {
		phase := 2 * math.Pi * 440 * float64(i) / float64(sampleRate)
		return int16(12000 * math.Sin(phase))
	})

	noisy1, err := MixCarNoise(sineWAV, 10, 42)
	if err != nil {
		t.Fatalf("MixCarNoise(sine) error = %v", err)
	}
	if len(noisy1) != len(sineWAV) {
		t.Fatalf("len(noisy1) = %d, want %d", len(noisy1), len(sineWAV))
	}
	if string(noisy1[0:4]) != "RIFF" || string(noisy1[8:12]) != "WAVE" {
		t.Fatalf("invalid RIFF/WAVE header")
	}
	if bytes.Equal(noisy1[44:], sineWAV[44:]) {
		t.Fatalf("noisy samples identical to clean input")
	}

	// Deterministic for same seed.
	noisy2, err := MixCarNoise(sineWAV, 10, 42)
	if err != nil {
		t.Fatalf("MixCarNoise(sine, repeat) error = %v", err)
	}
	if !bytes.Equal(noisy1, noisy2) {
		t.Fatalf("MixCarNoise not deterministic for identical seed")
	}

	// Zero-RMS silence WAV must not panic or produce NaN/Inf.
	silentWAV := buildTestWAV(sampleRate, numSamples, func(int) int16 { return 0 })
	noisySilent, err := MixCarNoise(silentWAV, 10, 42)
	if err != nil {
		t.Fatalf("MixCarNoise(silence) error = %v", err)
	}
	if len(noisySilent) != len(silentWAV) {
		t.Fatalf("len(noisySilent) = %d, want %d", len(noisySilent), len(silentWAV))
	}
	if string(noisySilent[0:4]) != "RIFF" || string(noisySilent[8:12]) != "WAVE" {
		t.Fatalf("invalid RIFF/WAVE header on silence output")
	}

	for _, badSNR := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := MixCarNoise(sineWAV, badSNR, 42); err == nil {
			t.Errorf("MixCarNoise(snr=%v) = nil error, want non-nil", badSNR)
		}
	}
}

func TestManifestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.json")

	want := &Manifest{
		Version:    1,
		TTSModel:   "gemini-2.5-flash-preview-tts",
		TTSVoice:   "Kore",
		SampleRate: 24000,
		Clips: []Clip{
			{
				ID:        "p01",
				File:      "p01.wav",
				Text:      "תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק",
				TechWords: []string{"PR", "worker", "merge", "CI"},
				Noisy:     false,
			},
			{
				ID:        "p01-noisy",
				File:      "p01-noisy.wav",
				Text:      "תבדוק את ה-PR של ה-worker ותעשה merge אם ה-CI ירוק",
				TechWords: []string{"PR", "worker", "merge", "CI"},
				Noisy:     true,
				SourceID:  "p01",
			},
		},
	}

	if err := SaveManifest(path, want); err != nil {
		t.Fatalf("SaveManifest error = %v", err)
	}

	got, err := LoadManifest(path)
	if err != nil {
		t.Fatalf("LoadManifest error = %v", err)
	}

	if got.Version != want.Version || got.TTSModel != want.TTSModel || got.TTSVoice != want.TTSVoice || got.SampleRate != want.SampleRate {
		t.Fatalf("header mismatch: got %+v, want %+v", got, want)
	}
	if len(got.Clips) != len(want.Clips) {
		t.Fatalf("len(Clips) = %d, want %d", len(got.Clips), len(want.Clips))
	}
	for i := range want.Clips {
		wc, gc := want.Clips[i], got.Clips[i]
		if gc.ID != wc.ID || gc.File != wc.File || gc.Text != wc.Text || gc.Noisy != wc.Noisy || gc.SourceID != wc.SourceID || !slices.Equal(gc.TechWords, wc.TechWords) {
			t.Errorf("clip[%d] mismatch: got %+v, want %+v", i, gc, wc)
		}
	}
}

func TestOpenAIBackend(t *testing.T) {
	t.Run("rejects non-loopback http URL", func(t *testing.T) {
		if _, err := NewOpenAIBackend("http://example.com/v1/audio/transcriptions", "whisper-1", "secret-key", "", 5*time.Second); err == nil {
			t.Fatal("expected error for non-loopback http URL")
		}
		if _, err := NewOpenAIBackend("http://user@127.0.0.1:8080/v1/audio/transcriptions", "whisper-1", "secret-key", "", 5*time.Second); err == nil {
			t.Fatal("expected error for URL with userinfo")
		}
	})

	t.Run("multipart upload and transcript response", func(t *testing.T) {
		var gotAuth string
		var gotModel, gotPrompt, gotFilename string
		var gotFile []byte
		clipBytes := buildTestWAV(16000, 160, func(i int) int16 { return int16(i) })

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("method = %s, want POST", r.Method)
			}
			gotAuth = r.Header.Get("Authorization")
			mr, err := r.MultipartReader()
			if err != nil {
				t.Fatalf("MultipartReader error = %v", err)
			}
			for {
				part, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("NextPart error = %v", err)
				}
				data, err := io.ReadAll(part)
				if err != nil {
					t.Fatalf("ReadAll part error = %v", err)
				}
				switch part.FormName() {
				case "model":
					gotModel = string(data)
				case "prompt":
					gotPrompt = string(data)
				case "file":
					gotFilename = part.FileName()
					gotFile = data
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"שלום PR"}`))
		}))
		defer srv.Close()

		b, err := NewOpenAIBackend(srv.URL, "whisper-large-v3", "test-openai-key", DefaultVocabPrompt, 5*time.Second)
		if err != nil {
			t.Fatalf("NewOpenAIBackend error = %v", err)
		}
		if b.Name() != "openai:whisper-large-v3" {
			t.Errorf("Name() = %q, want %q", b.Name(), "openai:whisper-large-v3")
		}
		if b.Model() != "whisper-large-v3" {
			t.Errorf("Model() = %q, want %q", b.Model(), "whisper-large-v3")
		}
		if b.Thinking() != "" {
			t.Errorf("Thinking() = %q, want empty", b.Thinking())
		}
		if b.NoThinkingLatched() {
			t.Error("NoThinkingLatched() = true, want false")
		}

		res, err := b.Transcribe(context.Background(), clipBytes, "audio/wav")
		if err != nil {
			t.Fatalf("Transcribe error = %v", err)
		}
		if res.Text != "שלום PR" {
			t.Errorf("Text = %q, want %q", res.Text, "שלום PR")
		}
		if res.Total <= 0 || res.Upstream <= 0 {
			t.Errorf("expected positive latencies, got Total=%v Upstream=%v", res.Total, res.Upstream)
		}
		if gotAuth != "Bearer test-openai-key" {
			t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer test-openai-key")
		}
		if gotModel != "whisper-large-v3" {
			t.Errorf("form model = %q, want %q", gotModel, "whisper-large-v3")
		}
		if gotPrompt != DefaultVocabPrompt {
			t.Errorf("form prompt = %q, want %q", gotPrompt, DefaultVocabPrompt)
		}
		if gotFilename != "clip.wav" {
			t.Errorf("form file name = %q, want %q", gotFilename, "clip.wav")
		}
		if !bytes.Equal(gotFile, clipBytes) {
			t.Errorf("uploaded file bytes mismatch (got %d, want %d)", len(gotFile), len(clipBytes))
		}
	})

	t.Run("redacts api key in error body", func(t *testing.T) {
		const secretKey = "sk-super-secret-openai-key"
		clipBytes := buildTestWAV(16000, 160, func(i int) int16 { return int16(i) })

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid token ` + secretKey + ` supplied"}}`))
		}))
		defer srv.Close()

		b, err := NewOpenAIBackend(srv.URL, "whisper-1", secretKey, "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewOpenAIBackend error = %v", err)
		}
		_, err = b.Transcribe(context.Background(), clipBytes, "audio/wav")
		if err == nil {
			t.Fatal("expected error for HTTP 401")
		}
		if strings.Contains(err.Error(), secretKey) {
			t.Fatalf("error leaked secret key: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "[redacted]") {
			t.Errorf("error missing [redacted] marker: %q", err.Error())
		}
		if got := redactKey("prefix "+secretKey+" suffix", secretKey); got != "prefix [redacted] suffix" {
			t.Errorf("redactKey = %q", got)
		}
		if got := upstreamErrorMessage([]byte(`{"error":{"message":"bad `+secretKey+`"}}`), secretKey); strings.Contains(got, secretKey) || !strings.Contains(got, "[redacted]") {
			t.Errorf("upstreamErrorMessage = %q", got)
		}
	})

	t.Run("rejects 3xx redirect without following", func(t *testing.T) {
		clipBytes := buildTestWAV(16000, 160, func(i int) int16 { return int16(i) })
		var targetCalled atomic.Bool

		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			targetCalled.Store(true)
			_, _ = w.Write([]byte(`{"text":"should not follow"}`))
		}))
		defer target.Close()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusFound)
		}))
		defer srv.Close()

		b, err := NewOpenAIBackend(srv.URL, "whisper-1", "key", "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewOpenAIBackend error = %v", err)
		}
		_, err = b.Transcribe(context.Background(), clipBytes, "audio/wav")
		if err == nil {
			t.Fatal("expected error for HTTP 302 redirect")
		}
		if targetCalled.Load() {
			t.Fatal("redirect target was called; CheckRedirect should block 3xx")
		}
	})

	t.Run("rejects missing text field", func(t *testing.T) {
		clipBytes := buildTestWAV(16000, 160, func(i int) int16 { return int16(i) })
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}))
		defer srv.Close()

		b, err := NewOpenAIBackend(srv.URL, "whisper-1", "key", "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewOpenAIBackend error = %v", err)
		}
		_, err = b.Transcribe(context.Background(), clipBytes, "audio/wav")
		if err == nil || !strings.Contains(err.Error(), "no text field") {
			t.Fatalf("err = %v, want error mentioning no text field", err)
		}
	})

	t.Run("rejects oversized response", func(t *testing.T) {
		clipBytes := buildTestWAV(16000, 160, func(i int) int16 { return int16(i) })
		oversized := bytes.Repeat([]byte("a"), maxTranscribeResponse+16)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(oversized)
		}))
		defer srv.Close()

		b, err := NewOpenAIBackend(srv.URL, "whisper-1", "key", "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewOpenAIBackend error = %v", err)
		}
		_, err = b.Transcribe(context.Background(), clipBytes, "audio/wav")
		if err == nil || !strings.Contains(err.Error(), "too large") {
			t.Fatalf("err = %v, want error mentioning too large", err)
		}
	})

	t.Run("times out on slow endpoint", func(t *testing.T) {
		clipBytes := buildTestWAV(16000, 160, func(i int) int16 { return int16(i) })
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			<-unblock
			_, _ = w.Write([]byte(`{"text":"late"}`))
		}))
		defer func() {
			close(unblock)
			srv.Close()
		}()

		b, err := NewOpenAIBackend(srv.URL, "whisper-1", "key", "", 25*time.Millisecond)
		if err != nil {
			t.Fatalf("NewOpenAIBackend error = %v", err)
		}
		_, err = b.Transcribe(context.Background(), clipBytes, "audio/wav")
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("err = %v, want timeout error", err)
		}
	})
}

func TestGeminiBackend(t *testing.T) {
	clipBytes := buildTestWAV(24000, 240, func(i int) int16 { return int16(i * 10) })
	wantB64 := base64.StdEncoding.EncodeToString(clipBytes)

	t.Run("verifies request payload and name", func(t *testing.T) {
		var gotKey string
		var gotReq struct {
			Model            string `json:"model"`
			System           string `json:"system_instruction"`
			GenerationConfig *struct {
				ThinkingLevel string `json:"thinking_level"`
			} `json:"generation_config"`
			Input []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Data     string `json:"data"`
				MimeType string `json:"mime_type"`
			} `json:"input"`
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("method = %s, want POST", r.Method)
			}
			gotKey = r.Header.Get("x-goog-api-key")
			if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"תבדוק את ה-PR"}]}]}`))
		}))
		defer srv.Close()

		b, err := NewGeminiBackend(srv.URL, "gem-key", "gemini-4-hydrogen", "low", DefaultVocabPrompt, 5*time.Second)
		if err != nil {
			t.Fatalf("NewGeminiBackend error = %v", err)
		}
		if b.Name() != "gemini:gemini-4-hydrogen:low" {
			t.Errorf("Name() = %q, want %q", b.Name(), "gemini:gemini-4-hydrogen:low")
		}
		if b.Model() != "gemini-4-hydrogen" {
			t.Errorf("Model() = %q, want %q", b.Model(), "gemini-4-hydrogen")
		}
		if b.Thinking() != "low" {
			t.Errorf("Thinking() = %q, want %q", b.Thinking(), "low")
		}

		bNoThink, err := NewGeminiBackend(srv.URL, "gem-key", "gemini-4-hydrogen", "", "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewGeminiBackend(no thinking) error = %v", err)
		}
		if bNoThink.Name() != "gemini:gemini-4-hydrogen" {
			t.Errorf("Name() without thinking = %q, want %q", bNoThink.Name(), "gemini:gemini-4-hydrogen")
		}

		res, err := b.Transcribe(context.Background(), clipBytes, "audio/wav")
		if err != nil {
			t.Fatalf("Transcribe error = %v", err)
		}
		if res.Text != "תבדוק את ה-PR" {
			t.Errorf("Text = %q, want %q", res.Text, "תבדוק את ה-PR")
		}
		if res.Total <= 0 || res.Upstream <= 0 {
			t.Errorf("expected positive latencies, got Total=%v Upstream=%v", res.Total, res.Upstream)
		}
		if gotKey != "gem-key" {
			t.Errorf("x-goog-api-key = %q, want %q", gotKey, "gem-key")
		}
		if gotReq.Model != "gemini-4-hydrogen" {
			t.Errorf("request model = %q, want %q", gotReq.Model, "gemini-4-hydrogen")
		}
		if gotReq.System == "" {
			t.Error("expected non-empty system_instruction")
		}
		if gotReq.GenerationConfig == nil || gotReq.GenerationConfig.ThinkingLevel != "low" {
			t.Errorf("thinking_level = %+v, want low", gotReq.GenerationConfig)
		}
		var gotAudio bool
		for _, in := range gotReq.Input {
			if in.Type == "audio" && in.MimeType == "audio/wav" && in.Data == wantB64 {
				gotAudio = true
			}
		}
		if !gotAudio {
			t.Errorf("audio base64 input not found or mismatched in %+v", gotReq.Input)
		}
		if b.NoThinkingLatched() {
			t.Error("NoThinkingLatched() = true, want false on normal 200")
		}
	})

	t.Run("retries HTTP 400 without thinking_level and latches noThinking", func(t *testing.T) {
		var calls atomic.Int32
		var sawThinking []string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				GenerationConfig *struct {
					ThinkingLevel string `json:"thinking_level"`
				} `json:"generation_config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			level := ""
			if req.GenerationConfig != nil {
				level = req.GenerationConfig.ThinkingLevel
			}
			sawThinking = append(sawThinking, level)
			n := calls.Add(1)
			if n == 1 && level != "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"thinking_level is not supported"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"שלום"}]}]}`))
		}))
		defer srv.Close()

		b, err := NewGeminiBackend(srv.URL, "gem-key", "gemini-2.5-flash", "low", "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewGeminiBackend error = %v", err)
		}

		res, err := b.Transcribe(context.Background(), clipBytes, "audio/wav")
		if err != nil {
			t.Fatalf("first Transcribe error = %v", err)
		}
		if res.Text != "שלום" {
			t.Errorf("Text = %q, want %q", res.Text, "שלום")
		}
		if !b.NoThinkingLatched() {
			t.Fatal("NoThinkingLatched() = false, want true after 400 fallback")
		}

		// Second call must omit thinking_level immediately without hitting 400.
		if _, err := b.Transcribe(context.Background(), clipBytes, "audio/wav"); err != nil {
			t.Fatalf("second Transcribe error = %v", err)
		}
		wantLevels := []string{"low", "", ""}
		if !slices.Equal(sawThinking, wantLevels) {
			t.Errorf("observed thinking levels = %v, want %v", sawThinking, wantLevels)
		}
	})

	t.Run("double 400 returns error without latching noThinking", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"bad request"}}`))
		}))
		defer srv.Close()

		b, err := NewGeminiBackend(srv.URL, "gem-key", "gemini-2.5-flash", "low", "", 5*time.Second)
		if err != nil {
			t.Fatalf("NewGeminiBackend error = %v", err)
		}
		if _, err := b.Transcribe(context.Background(), clipBytes, "audio/wav"); err == nil {
			t.Fatal("expected error when both initial and retry return 400")
		}
		if calls.Load() != 2 {
			t.Errorf("calls = %d, want 2 (initial + retry)", calls.Load())
		}
		if b.NoThinkingLatched() {
			t.Fatal("NoThinkingLatched() = true, want false when retry also fails")
		}
	})
}

func TestListGeminiModels(t *testing.T) {
	var pages int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/v1beta/models" {
			t.Errorf("path = %q, want /v1beta/models", r.URL.Path)
		}
		if gotKey := r.Header.Get("x-goog-api-key"); gotKey != "models-key" {
			t.Errorf("x-goog-api-key = %q, want %q", gotKey, "models-key")
		}
		if gotSize := r.URL.Query().Get("pageSize"); gotSize != "1000" {
			t.Errorf("pageSize = %q, want 1000", gotSize)
		}
		pages++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("pageToken") {
		case "":
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-flash","displayName":"Gemini 2.5 Flash","supportedGenerationMethods":["generateContent"]}],"nextPageToken":"p2"}`))
		case "p2":
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro","supportedGenerationMethods":["generateContent","countTokens"]}]}`))
		default:
			t.Fatalf("unexpected pageToken %q", r.URL.Query().Get("pageToken"))
		}
	}))
	defer srv.Close()

	models, err := ListGeminiModels(context.Background(), srv.URL, "models-key")
	if err != nil {
		t.Fatalf("ListGeminiModels error = %v", err)
	}
	if pages != 2 {
		t.Errorf("pages fetched = %d, want 2", pages)
	}
	if len(models) != 2 {
		t.Fatalf("len(models) = %d, want 2", len(models))
	}
	if models[0].Name != "models/gemini-2.5-flash" || models[0].DisplayName != "Gemini 2.5 Flash" {
		t.Errorf("models[0] = %+v", models[0])
	}
	if models[1].Name != "models/gemini-2.5-pro" || !slices.Equal(models[1].SupportedGenerationMethods, []string{"generateContent", "countTokens"}) {
		t.Errorf("models[1] = %+v", models[1])
	}
}

func TestGenerateCorpus(t *testing.T) {
	tinyWAV := buildTestWAV(24000, 2400, func(i int) int16 {
		phase := 2 * math.Pi * 440 * float64(i) / 24000.0
		return int16(10000 * math.Sin(phase))
	})
	tinyWAVB64 := base64.StdEncoding.EncodeToString(tinyWAV)

	var ttsCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ttsCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"status": "completed",
			"steps": []any{
				map[string]any{
					"type": "model_output",
					"content": []any{
						map[string]any{
							"type":      "audio",
							"mime_type": "audio/wav",
							"data":      tinyWAVB64,
						},
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	g := speech.NewGemini(srv.URL, "tts-key", 5*time.Second)
	dir := filepath.Join(t.TempDir(), "corpus")

	m, err := GenerateCorpus(context.Background(), dir, g, "gemini-2.5-flash-preview-tts", "Kore", 10)
	if err != nil {
		t.Fatalf("GenerateCorpus error = %v", err)
	}
	if got := ttsCalls.Load(); got != 15 {
		t.Fatalf("TTS calls = %d, want 15", got)
	}
	if len(m.Clips) != 18 {
		t.Fatalf("len(m.Clips) = %d, want 18 (15 clean + 3 noisy)", len(m.Clips))
	}
	var cleanCount, noisyCount int
	for _, c := range m.Clips {
		if c.Noisy {
			noisyCount++
		} else {
			cleanCount++
		}
		info, err := os.Stat(filepath.Join(dir, c.File))
		if err != nil {
			t.Fatalf("missing clip file %s: %v", c.File, err)
		}
		if info.Size() <= 44 {
			t.Errorf("clip %s too small (%d bytes)", c.File, info.Size())
		}
	}
	if cleanCount != 15 || noisyCount != 3 {
		t.Errorf("counts = (%d clean, %d noisy), want (15, 3)", cleanCount, noisyCount)
	}

	loaded, err := LoadManifest(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatalf("LoadManifest error = %v", err)
	}
	if len(loaded.Clips) != 18 {
		t.Fatalf("loaded len(Clips) = %d, want 18", len(loaded.Clips))
	}

	// Remove one noisy WAV and re-run: must make zero new TTS calls and still regenerate the noisy WAV from disk.
	var firstNoisy string
	for _, c := range m.Clips {
		if c.Noisy {
			firstNoisy = c.File
			break
		}
	}
	if err := os.Remove(filepath.Join(dir, firstNoisy)); err != nil {
		t.Fatalf("remove noisy WAV: %v", err)
	}

	ttsCalls.Store(0)
	m2, err := GenerateCorpus(context.Background(), dir, g, "gemini-2.5-flash-preview-tts", "Kore", 10)
	if err != nil {
		t.Fatalf("GenerateCorpus re-run error = %v", err)
	}
	if got := ttsCalls.Load(); got != 0 {
		t.Errorf("re-run TTS calls = %d, want 0", got)
	}
	if len(m2.Clips) != 18 {
		t.Errorf("re-run len(Clips) = %d, want 18", len(m2.Clips))
	}
	if _, err := os.Stat(filepath.Join(dir, firstNoisy)); err != nil {
		t.Errorf("expected noisy WAV %s to be regenerated from clean disk file: %v", firstNoisy, err)
	}
}

type stubEvalBackend struct {
	name      string
	model     string
	thinking  string
	kind      string
	noThink   bool
	calls     int
	warmup    int
	failAfter int
}

func (s *stubEvalBackend) Name() string     { return s.name }
func (s *stubEvalBackend) Model() string    { return s.model }
func (s *stubEvalBackend) Thinking() string { return s.thinking }
func (s *stubEvalBackend) Kind() string {
	if s.kind != "" {
		return s.kind
	}
	return "batch"
}
func (s *stubEvalBackend) NoThinkingLatched() bool { return s.noThink }

func (s *stubEvalBackend) Transcribe(_ context.Context, _ []byte, _ string) (TranscribeResult, error) {
	s.calls++
	if s.calls <= s.warmup {
		// Huge warmup latency to verify warmup is excluded from P50/P90.
		return TranscribeResult{Text: "warmup", Total: 10 * time.Second}, nil
	}
	evalIdx := s.calls - s.warmup
	if evalIdx >= s.failAfter {
		return TranscribeResult{}, errors.New("upstream 500")
	}
	if evalIdx == 1 {
		return TranscribeResult{
			Text:     "תבדוק את ה-PR של ה-worker",
			Encode:   2 * time.Millisecond,
			Upstream: 98 * time.Millisecond,
			Total:    100 * time.Millisecond,
		}, nil
	}
	return TranscribeResult{
		Text:     "תעשה merge אם ה-CI ירוק",
		Encode:   4 * time.Millisecond,
		Upstream: 196 * time.Millisecond,
		Total:    200 * time.Millisecond,
	}, nil
}

func TestEvaluate(t *testing.T) {
	dir := t.TempDir()
	wav := buildTestWAV(24000, 240, func(i int) int16 { return int16(i) })
	for _, name := range []string{"c1.wav", "c2.wav", "c3.wav"} {
		if err := os.WriteFile(filepath.Join(dir, name), wav, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	m := &Manifest{
		Version: 1,
		Clips: []Clip{
			{
				ID:        "c1",
				File:      "c1.wav",
				Text:      "תבדוק את ה-PR של ה-worker",
				TechWords: []string{"PR", "worker"},
				Noisy:     false,
			},
			{
				ID:        "c2",
				File:      "c2.wav",
				Text:      "תעשה merge אם ה-XXX ירוק",
				TechWords: []string{"merge", "CI"},
				Noisy:     true,
				SourceID:  "c1",
			},
			{
				ID:        "c3",
				File:      "c3.wav",
				Text:      "לא ירוץ בהצלחה",
				TechWords: []string{"Houston"},
				Noisy:     false,
			},
		},
	}

	stub := &stubEvalBackend{
		name:      "gemini:test-model:low",
		model:     "test-model",
		thinking:  "low",
		noThink:   true,
		warmup:    2,
		failAfter: 3,
	}

	summaries, err := Evaluate(context.Background(), dir, m, []Backend{stub}, 2)
	if err != nil {
		t.Fatalf("Evaluate error = %v", err)
	}
	if len(summaries) != 1 {
		t.Fatalf("len(summaries) = %d, want 1", len(summaries))
	}
	sum := summaries[0]
	if stub.calls != 5 {
		t.Errorf("backend calls = %d, want 5 (2 warmup + 3 clips)", stub.calls)
	}
	if sum.TotalClips != 3 || sum.Succeeded != 2 || sum.CleanSucceeded != 1 || sum.NoisySucceeded != 1 || sum.Errors != 1 || sum.WarmupErrors != 0 {
		t.Errorf("counts = (total=%d ok=%d clean=%d noisy=%d err=%d warmupErr=%d), want (3, 2, 1, 1, 1, 0)",
			sum.TotalClips, sum.Succeeded, sum.CleanSucceeded, sum.NoisySucceeded, sum.Errors, sum.WarmupErrors)
	}
	if !sum.NoThinkingLatched {
		t.Error("NoThinkingLatched = false, want true")
	}
	// Latencies of succeeded clips are 100ms and 200ms (10s warmup excluded).
	if sum.P50 != 100*time.Millisecond || sum.P90 != 200*time.Millisecond {
		t.Errorf("latencies (P50=%v, P90=%v), want (100ms, 200ms)", sum.P50, sum.P90)
	}
	// Clean clip c1: "תבדוק את ה pr של ה worker" (25 runes, 7 words), 0 edits.
	// Noisy clip c2: "תעשה merge אם ה xxx ירוק" (24 runes, 6 words) vs "תעשה merge אם ה ci ירוק" -> 3 char edits, 1 word edit.
	assertFloatClose(t, "CleanCER", sum.CleanCER, 0)
	assertFloatClose(t, "NoisyCER", sum.NoisyCER, 3.0/24.0)
	assertFloatClose(t, "CER", sum.CER, 3.0/49.0)
	assertFloatClose(t, "WER", sum.WER, 1.0/13.0)
	// Succeeded clips have 2+2=4 tech words; all 4 match in hypothesis ("PR", "worker", "merge", "CI").
	// Failed clip c3's "Houston" must not be included in TechTotal.
	if sum.TechHits != 4 || sum.TechTotal != 4 {
		t.Errorf("tech words = %d/%d, want 4/4", sum.TechHits, sum.TechTotal)
	}
	if len(sum.Results) != 3 || sum.Results[2].Err == "" {
		t.Errorf("Results[2] error not recorded: %+v", sum.Results)
	}

	md := FormatMarkdown(summaries)
	for _, wantSub := range []string{
		"| Backend | Clips (ok/total) | Median (p50) | p90 | CER (all / clean / noisy) | WER | English Tech Words |",
		"gemini:test-model:low",
		"2/3",
		"100ms",
		"200ms",
		"4/4 (100%)",
	} {
		if !strings.Contains(md, wantSub) {
			t.Errorf("FormatMarkdown missing %q:\n%s", wantSub, md)
		}
	}
}

func assertFloatClose(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %.12f, want %.12f", name, got, want)
	}
}

type funcEvalBackend struct {
	name       string
	kind       string
	transcribe func(ctx context.Context, clip []byte, mediaType string) (TranscribeResult, error)
}

func (f *funcEvalBackend) Name() string     { return f.name }
func (f *funcEvalBackend) Model() string    { return "test-model" }
func (f *funcEvalBackend) Thinking() string { return "" }
func (f *funcEvalBackend) Kind() string {
	if f.kind != "" {
		return f.kind
	}
	return "batch"
}
func (f *funcEvalBackend) NoThinkingLatched() bool { return false }
func (f *funcEvalBackend) Transcribe(ctx context.Context, clip []byte, mediaType string) (TranscribeResult, error) {
	return f.transcribe(ctx, clip, mediaType)
}

func TestEvaluateEdgeCases(t *testing.T) {
	wav := buildTestWAV(24000, 240, func(i int) int16 { return int16(i) })

	t.Run("parent ctx cancellation aborts immediately", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{"c1.wav", "c2.wav", "c3.wav"} {
			if err := os.WriteFile(filepath.Join(dir, name), wav, 0o600); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
		m := &Manifest{
			Version: 1,
			Clips: []Clip{
				{ID: "c1", File: "c1.wav", Text: "שלום"},
				{ID: "c2", File: "c2.wav", Text: "שלום"},
				{ID: "c3", File: "c3.wav", Text: "שלום"},
			},
		}

		ctx, cancel := context.WithCancel(context.Background())
		var calls int
		b := &funcEvalBackend{
			name: "cancel-backend",
			transcribe: func(ctx context.Context, _ []byte, _ string) (TranscribeResult, error) {
				calls++
				cancel()
				return TranscribeResult{}, ctx.Err()
			},
		}

		_, err := Evaluate(ctx, dir, m, []Backend{b}, 0)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Evaluate err = %v, want context.Canceled", err)
		}
		if calls != 1 {
			t.Errorf("Transcribe calls = %d, want 1 (must abort immediately on cancellation)", calls)
		}

		// Pre-canceled context during warmup also aborts before calling Transcribe.
		var warmupCalls int
		bw := &funcEvalBackend{
			name: "warmup-cancel",
			transcribe: func(context.Context, []byte, string) (TranscribeResult, error) {
				warmupCalls++
				return TranscribeResult{}, nil
			},
		}
		_, err = Evaluate(ctx, dir, m, []Backend{bw}, 2)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Evaluate(warmup, canceled) err = %v, want context.Canceled", err)
		}
		if warmupCalls != 0 {
			t.Errorf("warmup Transcribe calls = %d, want 0", warmupCalls)
		}
	})

	t.Run("path traversal clip rejected by os.OpenRoot", func(t *testing.T) {
		parent := t.TempDir()
		dir := filepath.Join(parent, "corpus")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(parent, "secret.wav"), wav, 0o600); err != nil {
			t.Fatalf("write secret.wav: %v", err)
		}
		m := &Manifest{
			Version: 1,
			Clips: []Clip{
				{ID: "escape", File: "../secret.wav", Text: "שלום"},
			},
		}

		var calls int
		b := &funcEvalBackend{
			name: "traversal-backend",
			transcribe: func(context.Context, []byte, string) (TranscribeResult, error) {
				calls++
				return TranscribeResult{Text: "שלום", Total: time.Millisecond}, nil
			},
		}

		summaries, err := Evaluate(context.Background(), dir, m, []Backend{b}, 0)
		if err != nil {
			t.Fatalf("Evaluate error = %v", err)
		}
		if calls != 0 {
			t.Errorf("Transcribe calls = %d, want 0 (path traversal must be blocked)", calls)
		}
		if len(summaries) != 1 || summaries[0].Succeeded != 0 || summaries[0].Errors != 1 || summaries[0].Results[0].Err == "" {
			t.Errorf("unexpected summary for blocked path traversal: %+v", summaries)
		}

		// Warmup read also rejects path traversal.
		if _, err := Evaluate(context.Background(), dir, m, []Backend{b}, 1); err == nil {
			t.Fatal("expected Evaluate with warmup=1 to reject path-traversal warmup clip")
		}
	})

	t.Run("warmup failure increments WarmupErrors", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "c1.wav"), wav, 0o600); err != nil {
			t.Fatalf("write c1.wav: %v", err)
		}
		m := &Manifest{
			Version: 1,
			Clips:   []Clip{{ID: "c1", File: "c1.wav", Text: "שלום"}},
		}

		var calls int
		b := &funcEvalBackend{
			name: "warmup-fail-backend",
			transcribe: func(context.Context, []byte, string) (TranscribeResult, error) {
				calls++
				if calls <= 2 {
					return TranscribeResult{}, errors.New("warmup transient 503")
				}
				return TranscribeResult{Text: "שלום", Total: 50 * time.Millisecond}, nil
			},
		}

		summaries, err := Evaluate(context.Background(), dir, m, []Backend{b}, 2)
		if err != nil {
			t.Fatalf("Evaluate error = %v", err)
		}
		if len(summaries) != 1 {
			t.Fatalf("len(summaries) = %d, want 1", len(summaries))
		}
		sum := summaries[0]
		if sum.WarmupErrors != 2 {
			t.Errorf("WarmupErrors = %d, want 2", sum.WarmupErrors)
		}
		if sum.Succeeded != 1 || sum.Errors != 0 {
			t.Errorf("Succeeded=%d Errors=%d, want 1, 0", sum.Succeeded, sum.Errors)
		}
	})
}

func TestFormatMarkdownMissingData(t *testing.T) {
	md := FormatMarkdown([]BackendSummary{
		{
			Name:       "all-failed",
			TotalClips: 3,
			Succeeded:  0,
			Errors:     3,
		},
		{
			Name:           "clean-only",
			TotalClips:     2,
			Succeeded:      2,
			CleanSucceeded: 2,
			NoisySucceeded: 0,
			P50:            120 * time.Millisecond,
			P90:            180 * time.Millisecond,
			CER:            0.05,
			CleanCER:       0.05,
			WER:            0.10,
			TechHits:       1,
			TechTotal:      2,
		},
		{
			Name:           "noisy-only",
			TotalClips:     1,
			Succeeded:      1,
			CleanSucceeded: 0,
			NoisySucceeded: 1,
			P50:            200 * time.Millisecond,
			P90:            200 * time.Millisecond,
			CER:            0.15,
			NoisyCER:       0.15,
			WER:            0.20,
		},
	})

	for _, wantRow := range []string{
		"| all-failed | 0/3 | — | — | — / — / — | — | — |",
		"| clean-only | 2/2 | 120ms | 180ms | 5.0% / 5.0% / — | 10.0% | 1/2 (50%) |",
		"| noisy-only | 1/1 | 200ms | 200ms | 15.0% / — / 15.0% | 20.0% | 0/0 |",
	} {
		if !strings.Contains(md, wantRow) {
			t.Errorf("FormatMarkdown missing row %q:\n%s", wantRow, md)
		}
	}
}

func TestEvaluateAndFormatMarkdownLive(t *testing.T) {
	dir := t.TempDir()
	wav := buildTestWAV(24000, 240, func(i int) int16 { return int16(i) })
	for _, name := range []string{"c1.wav", "c2.wav", "c3.wav"} {
		if err := os.WriteFile(filepath.Join(dir, name), wav, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	m := &Manifest{
		Version: 1,
		Clips: []Clip{
			{ID: "c1", File: "c1.wav", Text: "שלום PR", TechWords: []string{"PR"}, Noisy: false},
			{ID: "c2", File: "c2.wav", Text: "תעשה merge", TechWords: []string{"merge"}, Noisy: true},
			{ID: "c3", File: "c3.wav", Text: "בדיקה", Noisy: false},
		},
	}

	var liveCalls int
	liveBackend := &funcEvalBackend{
		name: "gemini-live:test",
		kind: "live",
		transcribe: func(_ context.Context, _ []byte, _ string) (TranscribeResult, error) {
			liveCalls++
			switch liveCalls {
			case 1:
				return TranscribeResult{
					Text:      "שלום ה-PR!",
					Total:     400 * time.Millisecond,
					Setup:     100 * time.Millisecond,
					AfterStop: 150 * time.Millisecond,
				}, nil
			case 2:
				return TranscribeResult{
					Text:      "תעשה Merge",
					Total:     600 * time.Millisecond,
					Setup:     200 * time.Millisecond,
					AfterStop: 300 * time.Millisecond,
				}, nil
			default:
				return TranscribeResult{
					Text:      "בדיקה",
					Total:     500 * time.Millisecond,
					Setup:     120 * time.Millisecond,
					AfterStop: 200 * time.Millisecond,
				}, nil
			}
		},
	}

	batchBackend := &funcEvalBackend{
		name: "gemini:batch",
		kind: "batch",
		transcribe: func(_ context.Context, _ []byte, _ string) (TranscribeResult, error) {
			return TranscribeResult{
				Text:      "שלום PR",
				Total:     250 * time.Millisecond,
				Setup:     99 * time.Millisecond,
				AfterStop: 88 * time.Millisecond,
			}, nil
		},
	}

	failedBackend := &funcEvalBackend{
		name: "failed-live",
		kind: "live",
		transcribe: func(_ context.Context, _ []byte, _ string) (TranscribeResult, error) {
			return TranscribeResult{}, errors.New("boom")
		},
	}

	summaries, err := Evaluate(context.Background(), dir, m, []Backend{liveBackend, batchBackend, failedBackend}, 0)
	if err != nil {
		t.Fatalf("Evaluate error = %v", err)
	}
	if len(summaries) != 3 {
		t.Fatalf("len(summaries) = %d, want 3", len(summaries))
	}

	liveSum := summaries[0]
	if liveSum.Kind != "live" {
		t.Errorf("liveSum.Kind = %q, want %q", liveSum.Kind, "live")
	}
	// AfterStop values: 150ms, 200ms, 300ms -> p50=200ms, p90=300ms.
	// Setup values: 100ms, 120ms, 200ms -> p50=120ms.
	if liveSum.AfterStopP50 != 200*time.Millisecond || liveSum.AfterStopP90 != 300*time.Millisecond {
		t.Errorf("live AfterStop percentiles = (%v, %v), want (200ms, 300ms)", liveSum.AfterStopP50, liveSum.AfterStopP90)
	}
	if liveSum.SetupP50 != 120*time.Millisecond {
		t.Errorf("live SetupP50 = %v, want 120ms", liveSum.SetupP50)
	}
	if liveSum.Results[0].NormHyp != "שלום ה pr" {
		t.Errorf("Results[0].NormHyp = %q, want %q", liveSum.Results[0].NormHyp, "שלום ה pr")
	}
	if liveSum.Results[0].Setup != 100*time.Millisecond || liveSum.Results[0].AfterStop != 150*time.Millisecond {
		t.Errorf("Results[0] timing = (Setup=%v, AfterStop=%v), want (100ms, 150ms)", liveSum.Results[0].Setup, liveSum.Results[0].AfterStop)
	}

	batchSum := summaries[1]
	if batchSum.Kind != "batch" {
		t.Errorf("batchSum.Kind = %q, want %q", batchSum.Kind, "batch")
	}
	if batchSum.AfterStopP50 != 0 || batchSum.AfterStopP90 != 0 || batchSum.SetupP50 != 0 {
		t.Errorf("batch percentiles = (%v, %v, %v), want all zero", batchSum.AfterStopP50, batchSum.AfterStopP90, batchSum.SetupP50)
	}
	if batchSum.Results[0].NormHyp != "שלום pr" {
		t.Errorf("batch Results[0].NormHyp = %q, want %q", batchSum.Results[0].NormHyp, "שלום pr")
	}

	md := FormatMarkdown(summaries)
	for _, wantSub := range []string{
		"| Backend | Clips (ok/total) | Median (p50) | p90 | After-Stop (p50 / p90) | Setup (p50) | CER (all / clean / noisy) | WER | English Tech Words |",
		"| --- | --- | --- | --- | --- | --- | --- | --- | --- |",
		"| gemini-live:test | 3/3 | 500ms | 600ms | 200ms / 300ms | 120ms |",
		"| gemini:batch | 3/3 | 250ms | 250ms | — | — |",
		"| failed-live | 0/3 | — | — | — / — | — | — / — / — | — | — |",
	} {
		if !strings.Contains(md, wantSub) {
			t.Errorf("FormatMarkdown missing %q:\n%s", wantSub, md)
		}
	}
}
