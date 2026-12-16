package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/noamsto/houston/mode"
	"github.com/noamsto/houston/runs"
)

const (
	transcribeToken = "transcribe-secret"
	transcribeKey   = "sk-test-transcribe-key"
	transcribeCode  = "falcon-zz"
)

func TestVocabularyHasEverySource(t *testing.T) {
	got := buildVocabulary([]runs.Run{{
		Project: "houston-proj",
		Branch:  "feat/420-dictation",
		Crew:    &runs.CrewRef{Codename: transcribeCode, Title: "Dictation through a gemini endpoint"},
		Issue:   &runs.IssueRef{ID: "#9", Title: "Issue title seven"},
	}}, "", true)
	for _, want := range []string{
		"Vocabulary: ", transcribeCode, "houston-proj", "Claude Code", "tmux",
		"feat/420-dictation", "Dictation through a gemini endpoint", "Issue title seven",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("vocabulary %q lacks %q", got, want)
		}
	}
	if !strings.HasSuffix(got, ".") {
		t.Errorf("vocabulary %q does not end with a period", got)
	}
}

func TestVocabularyWithoutTitles(t *testing.T) {
	got := buildVocabulary([]runs.Run{{
		Project: "houston-proj",
		Branch:  "feat/420-dictation",
		Crew:    &runs.CrewRef{Codename: transcribeCode, Title: "Dictation through a gemini endpoint"},
		Issue:   &runs.IssueRef{ID: "#9", Title: "Issue title seven"},
	}}, "Nova", false)
	for _, want := range []string{"Vocabulary: Nova, ", transcribeCode, "houston-proj", "Claude Code", "feat/420-dictation"} {
		if !strings.Contains(got, want) {
			t.Errorf("vocabulary %q lacks %q", got, want)
		}
	}
	for _, bad := range []string{"Dictation through a gemini endpoint", "Issue title seven"} {
		if strings.Contains(got, bad) {
			t.Errorf("vocabulary %q carries the title %q", got, bad)
		}
	}
}

func TestVocabularyPriorityOrder(t *testing.T) {
	got := buildVocabulary([]runs.Run{{
		Project: "projname",
		Branch:  "branchname",
		Crew:    &runs.CrewRef{Codename: "codename", Title: "titlename"},
	}}, "", true)
	at := func(s string) int { return strings.Index(got, s) }
	order := []string{"codename", "projname", "Claude Code", "branchname", "titlename"}
	for i := 1; i < len(order); i++ {
		if at(order[i-1]) < 0 || at(order[i-1]) > at(order[i]) {
			t.Fatalf("%q must precede %q in %q", order[i-1], order[i], got)
		}
	}
}

func TestVocabularyDedupesCaseInsensitively(t *testing.T) {
	got := buildVocabulary([]runs.Run{
		{Project: "Houston", Crew: &runs.CrewRef{Codename: "Falcon"}},
		{Project: "HOUSTON", Crew: &runs.CrewRef{Codename: "falcon"}},
	}, "", true)
	for _, term := range []string{"falcon", "houston"} {
		if n := strings.Count(strings.ToLower(got), term); n != 1 {
			t.Errorf("%q appears %d times in %q, want 1", term, n, got)
		}
	}
}

func TestVocabularyLeadsWithName(t *testing.T) {
	got := buildVocabulary(nil, "Nova", true)
	if !strings.HasPrefix(got, "Vocabulary: Nova, ") {
		t.Errorf("vocabulary %q does not start with the name", got)
	}
}

func TestVocabularyNameIsNotRepeated(t *testing.T) {
	got := buildVocabulary([]runs.Run{{Project: "NOVA", Crew: &runs.CrewRef{Codename: "nova"}}}, "Nova", true)
	if n := strings.Count(strings.ToLower(got), "nova"); n != 1 {
		t.Errorf("nova appears %d times in %q, want 1", n, got)
	}
	if !strings.HasPrefix(got, "Vocabulary: Nova, ") {
		t.Errorf("vocabulary %q does not start with the name", got)
	}
}

func TestVocabularyCapKeepsHigherPriorityTerms(t *testing.T) {
	var rs []runs.Run
	for i := range 200 {
		rs = append(rs, runs.Run{
			Crew:   &runs.CrewRef{Codename: "codename-" + strings.Repeat("x", 10) + string(rune('a'+i%26)) + string(rune('a'+i/26))},
			Branch: "branch-" + string(rune('a'+i%26)) + string(rune('a'+i/26)),
		})
	}
	got := buildVocabulary(rs, "", true)
	if len(got) > 800 {
		t.Fatalf("vocabulary is %d bytes, cap is 800", len(got))
	}
	if !strings.Contains(got, "codename-xxxxxxxxxxaa") {
		t.Errorf("first codename dropped: %q", got)
	}
	if strings.Contains(got, "Claude Code") || strings.Contains(got, "branch-") {
		t.Errorf("lower-priority terms displaced codenames: %q", got)
	}
}

func TestVocabularySkipsPeerRunsAndLongBranches(t *testing.T) {
	long := strings.Repeat("b", 61)
	got := buildVocabulary([]runs.Run{
		{Host: "peer-a", Project: "peerproj", Crew: &runs.CrewRef{Codename: "peercode", Title: "peer title"}},
		{Branch: long, Crew: &runs.CrewRef{Title: "ok title"}},
	}, "", true)
	for _, bad := range []string{"peerproj", "peercode", "peer title", long} {
		if strings.Contains(got, bad) {
			t.Errorf("vocabulary %q must not contain %q", got, bad)
		}
	}
	if !strings.Contains(got, "ok title") {
		t.Errorf("local title missing from %q", got)
	}
}

// fakeEndpoint records the multipart request it receives.
type fakeEndpoint struct {
	file     []byte
	filename string
	model    string
	prompt   string
	auth     string
	path     string
	hits     atomic.Int32
}

func (f *fakeEndpoint) record(t *testing.T, r *http.Request) {
	t.Helper()
	f.hits.Add(1)
	f.auth = r.Header.Get("Authorization")
	f.path = r.URL.Path
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		t.Errorf("upstream content type %q", r.Header.Get("Content-Type"))
		return
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if err != nil {
			return
		}
		b, _ := io.ReadAll(p)
		switch p.FormName() {
		case "file":
			f.file, f.filename = b, p.FileName()
		case "model":
			f.model = string(b)
		case "prompt":
			f.prompt = string(b)
		}
	}
}

func newTranscribeServer(t *testing.T, upstream string, key string, deltas ...runs.Delta) *Server {
	t.Helper()
	s := newReplyServer(t, nil, deltas...)
	s.auth.token = transcribeToken
	s.transcribe = newTranscriber(upstream, "whisper-test", key)
	return s
}

func transcribeRequest(method, ctype, body string) *http.Request {
	req := httptest.NewRequest(method, "http://"+replyHost+"/api/transcribe", strings.NewReader(body))
	req.Host = replyHost
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.AddCookie(&http.Cookie{Name: authCookie, Value: transcribeToken})
	return req
}

func serve(s *Server, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestTranscribeForwardsClipAndVocabulary(t *testing.T) {
	fake := &fakeEndpoint{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.record(t, r)
		_, _ = io.WriteString(w, `{"text":"hello houston"}`)
	}))
	defer up.Close()
	delta := crewDelta(func(r *runs.Run) {
		r.Project = "vocab-proj"
		r.Crew.Codename = transcribeCode
		r.Crew.Title = "Seeded crew title"
	})
	s := newTranscribeServer(t, up.URL+"/v1/audio/transcriptions", transcribeKey, delta)

	clip := "RIFFfakeaudiobytes\x00\x01"
	rec := serve(s, transcribeRequest("POST", "audio/webm;codecs=opus", clip))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Text != "hello houston" {
		t.Fatalf("body %q (%v)", rec.Body, err)
	}
	if string(fake.file) != clip {
		t.Errorf("upstream file %q, want %q", fake.file, clip)
	}
	if fake.filename != "clip.webm" {
		t.Errorf("upstream filename %q, want clip.webm", fake.filename)
	}
	if fake.model != "whisper-test" {
		t.Errorf("upstream model %q", fake.model)
	}
	for _, want := range []string{transcribeCode, "vocab-proj", "Claude Code", "Seeded crew title"} {
		if !strings.Contains(fake.prompt, want) {
			t.Errorf("upstream prompt %q lacks %q", fake.prompt, want)
		}
	}
	if fake.auth != "Bearer "+transcribeKey {
		t.Errorf("upstream Authorization %q", fake.auth)
	}
	if fake.path != "/v1/audio/transcriptions" {
		t.Errorf("upstream path %q", fake.path)
	}
}

func TestTranscribeSendsNoAuthorizationWithoutKey(t *testing.T) {
	fake := &fakeEndpoint{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.record(t, r)
		_, _ = io.WriteString(w, `{"text":"x"}`)
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, "")
	if rec := serve(s, transcribeRequest("POST", "audio/ogg", "abc")); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if fake.auth != "" {
		t.Errorf("Authorization %q sent without a key", fake.auth)
	}
	if fake.filename != "clip.ogg" {
		t.Errorf("filename %q", fake.filename)
	}
}

func TestTranscribeFilenameExtensions(t *testing.T) {
	for ctype, want := range map[string]string{
		"audio/webm": ".webm", "audio/mp4": ".m4a", "audio/ogg": ".ogg", "audio/mpeg": ".mp3",
		"audio/wav": ".wav", "audio/x-wav": ".wav", "audio/flac": ".audio",
	} {
		if got := audioExt(ctype); got != want {
			t.Errorf("audioExt(%q) = %q, want %q", ctype, got, want)
		}
	}
}

func TestTranscribeUpstreamErrorBecomes502WithMessage(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"quota"}}`)
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, "")
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d", rec.Code)
	}
	for _, want := range []string{"transcription endpoint returned HTTP 500", "quota"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("body %q lacks %q", rec.Body, want)
		}
	}
}

func TestTranscribeUpstreamErrorRedactsKey(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		msg := "Incorrect API key provided: " + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": msg}})
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, transcribeKey)
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), transcribeKey) {
		t.Errorf("body leaks the key: %q", rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "[redacted]") {
		t.Errorf("body %q lacks the redaction marker", rec.Body)
	}
}

func TestTranscribeRedactsKeyStraddlingTheCap(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		msg := strings.Repeat("x", maxUpstreamMessage-10) + " " + transcribeKey
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": msg}})
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, transcribeKey)
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d", rec.Code)
	}
	for _, leak := range []string{transcribeKey, transcribeKey[:8]} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("body leaks %q: %q", leak, rec.Body)
		}
	}
}

func TestTranscribeReplyWithoutTextFieldIs502(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, "")
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "returned no text field") {
		t.Errorf("body %q", rec.Body)
	}
}

func TestTranscribeExplicitEmptyTextIs200(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"text":""}`)
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, "")
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var out struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Text == nil || *out.Text != "" {
		t.Errorf("body %q (%v)", rec.Body, err)
	}
}

func TestTranscribeUpstreamErrorMessageIsCapped(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"`+strings.Repeat("é", 500)+`"}}`)
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, "")
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if n := len([]rune(strings.SplitN(rec.Body.String(), ": ", 2)[1])); n > 201 {
		t.Errorf("message is %d runes, cap is 200", n)
	}
}

func TestTranscribeUnreachableUpstreamIs502(t *testing.T) {
	up := httptest.NewServer(http.NotFoundHandler())
	url := up.URL
	up.Close()
	s := newTranscribeServer(t, url, "")
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "transcription endpoint unreachable") {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
}

func TestTranscribeSlowUpstreamIs504(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// The server only notices a client hang-up once the body is consumed.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, "")
	s.transcribe.(*transcriber).timeout = 50 * time.Millisecond
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
}

func TestTranscribeDoesNotFollowRedirects(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		targetHits.Add(1)
	}))
	defer target.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, transcribeKey)
	rec := serve(s, transcribeRequest("POST", "audio/webm", "abc"))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "returned HTTP 302") {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
	if n := targetHits.Load(); n != 0 {
		t.Errorf("redirect target contacted %d times", n)
	}
}

func TestTranscribeRejectsBadRequests(t *testing.T) {
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer up.Close()
	s := newTranscribeServer(t, up.URL, "")

	for _, tc := range []struct {
		name, ctype, body string
		want              int
	}{
		{"not audio", "text/plain", "abc", http.StatusUnsupportedMediaType},
		{"no content type", "", "abc", http.StatusUnsupportedMediaType},
		{"empty", "audio/webm", "", http.StatusBadRequest},
		{"oversize", "audio/webm", strings.Repeat("a", maxTranscribeClip+1), http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := serve(s, transcribeRequest("POST", tc.ctype, tc.body)); rec.Code != tc.want {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
		})
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("upstream contacted %d times for rejected requests", n)
	}
}

// transcribeLines returns the "transcribe" lines logged after the first
// len(before) bytes of out, each as its key/value pairs.
func transcribeLines(before, out string) []map[string]string {
	since, ok := strings.CutPrefix(out, before)
	if !ok {
		return nil
	}
	var lines []map[string]string
	for line := range strings.SplitSeq(since, "\n") {
		if !strings.Contains(line, "msg=transcribe") {
			continue
		}
		fields := map[string]string{}
		for tok := range strings.FieldsSeq(line) {
			k, v, ok := strings.Cut(tok, "=")
			if ok {
				fields[k] = strings.Trim(v, `"`)
			}
		}
		lines = append(lines, fields)
	}
	return lines
}

func TestTranscribeLogsTiming(t *testing.T) {
	const (
		clip       = "RIFFdictation-clip-bytes\x00\x01"
		transcript = "open the fleet view"
	)

	var buf lockedBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	type wantLine struct {
		backend string
		status  int
		bytes   int
		runes   int
		encode  bool // the encode stage must be a non-zero duration
		retried bool
	}
	check := func(t *testing.T, before string, want wantLine) {
		t.Helper()
		lines := transcribeLines(before, buf.String())
		if len(lines) != 1 {
			t.Fatalf("got %d transcribe lines for one request, want 1: %q", len(lines), buf.String())
		}
		line := lines[0]
		for _, key := range []string{"backend", "bytes", "recv", "prompt", "encode", "upstream", "total", "status", "runes", "retried"} {
			if v, ok := line[key]; !ok || v == "" {
				t.Errorf("line has no %s: %q", key, line)
			}
		}
		for key, wantVal := range map[string]string{
			"backend": want.backend,
			"bytes":   strconv.Itoa(want.bytes),
			"status":  strconv.Itoa(want.status),
			"runes":   strconv.Itoa(want.runes),
			"retried": strconv.FormatBool(want.retried),
		} {
			if got := line[key]; got != wantVal {
				t.Errorf("line %s = %q, want %q", key, got, wantVal)
			}
		}
		d := map[string]time.Duration{}
		for _, key := range []string{"recv", "prompt", "encode", "upstream", "total"} {
			v, err := time.ParseDuration(line[key])
			if err != nil {
				t.Errorf("line %s = %q, want a duration (%v)", key, line[key], err)
			}
			d[key] = v
		}
		if want.encode && d["encode"] <= 0 {
			t.Errorf("line encode = %q, want a non-zero duration", line["encode"])
		}
		if d["total"] < d["recv"]+d["prompt"]+d["upstream"] {
			t.Errorf("total %q is below recv %q + prompt %q + upstream %q",
				line["total"], line["recv"], line["prompt"], line["upstream"])
		}
		for _, leak := range []string{clip, transcript, transcribeKey, geminiTestKey} {
			if strings.Contains(buf.String(), leak) {
				t.Errorf("log carries %q: %q", leak, buf.String())
			}
		}
	}

	t.Run("openai", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"text":"`+transcript+`"}`)
		}))
		defer up.Close()
		s := newTranscribeServer(t, up.URL+"/v1/audio/transcriptions", transcribeKey)
		before := buf.String()
		if rec := serve(s, transcribeRequest("POST", "audio/webm", clip)); rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		check(t, before, wantLine{
			backend: "openai", status: http.StatusOK,
			bytes: len(clip), runes: utf8.RuneCountInString(transcript), encode: true,
		})
	})

	t.Run("gemini", func(t *testing.T) {
		up := &geminiUpstream{reply: transcript}
		srv := httptest.NewServer(up)
		defer srv.Close()
		s := newGeminiTranscribeServer(t, srv.URL, time.Second)
		before := buf.String()
		if rec := serve(s, transcribeRequest("POST", "audio/webm", clip)); rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		check(t, before, wantLine{
			backend: "gemini", status: http.StatusOK,
			bytes: len(clip), runes: utf8.RuneCountInString(transcript), encode: true,
		})
	})

	t.Run("gemini thinking rejected", func(t *testing.T) {
		up := &thinkingUpstream{reject: func(b string) bool { return strings.Contains(b, "thinking_level") }}
		srv := httptest.NewServer(up)
		defer srv.Close()
		s := newReplyServer(t, nil)
		s.auth.token = transcribeToken
		s.transcribe = newThinkingBackend(t, srv.URL, "low")
		before := buf.String()
		if rec := serve(s, transcribeRequest("POST", "audio/webm", clip)); rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		check(t, before, wantLine{
			backend: "gemini", status: http.StatusOK,
			bytes: len(clip), runes: utf8.RuneCountInString("hello"), encode: true, retried: true,
		})
	})

	t.Run("openai upstream error", func(t *testing.T) {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"quota"}}`)
		}))
		defer up.Close()
		s := newTranscribeServer(t, up.URL, transcribeKey)
		before := buf.String()
		if rec := serve(s, transcribeRequest("POST", "audio/webm", clip)); rec.Code != http.StatusBadGateway {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		check(t, before, wantLine{backend: "openai", status: http.StatusBadGateway, bytes: len(clip)})
	})

	t.Run("gemini upstream error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"quota"}}`)
		}))
		defer srv.Close()
		s := newGeminiTranscribeServer(t, srv.URL, time.Second)
		before := buf.String()
		if rec := serve(s, transcribeRequest("POST", "audio/webm", clip)); rec.Code != http.StatusBadGateway {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		check(t, before, wantLine{backend: "gemini", status: http.StatusBadGateway, bytes: len(clip)})
	})

	t.Run("rejected", func(t *testing.T) {
		s := newTranscribeServer(t, "http://127.0.0.1:1", "")
		before := buf.String()
		if rec := serve(s, transcribeRequest("POST", "text/plain", clip)); rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		check(t, before, wantLine{backend: "openai", status: http.StatusUnsupportedMediaType})
	})
}

func TestTranscribeUnconfigured(t *testing.T) {
	s := newReplyServer(t, nil)
	s.auth.token = transcribeToken
	if rec := serve(s, transcribeRequest("POST", "audio/webm", "abc")); rec.Code != http.StatusNotFound {
		t.Errorf("POST status %d, want 404", rec.Code)
	}
	rec := serve(s, transcribeRequest("GET", "", ""))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":false}` {
		t.Errorf("GET status %d body %q", rec.Code, rec.Body)
	}
}

func TestTranscribeInfoEnabledInBothModes(t *testing.T) {
	for _, m := range []mode.Mode{mode.Dispatcher, mode.Tmux} {
		t.Run(string(m), func(t *testing.T) {
			s := newTranscribeServer(t, "http://127.0.0.1:1", "")
			s.mode = m
			rec := serve(s, transcribeRequest("GET", "", ""))
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":true}` {
				t.Errorf("status %d body %q", rec.Code, rec.Body)
			}
		})
	}
}

func TestTranscribeRouteIsBehindTheTokenGate(t *testing.T) {
	s := newTranscribeServer(t, "http://127.0.0.1:1", "")
	req := transcribeRequest("GET", "", "")
	req.Header.Del("Cookie")
	if rec := serve(s, req); rec.Code != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", rec.Code)
	}
}

func TestNewValidatesTranscribeURL(t *testing.T) {
	for _, tc := range []struct {
		url string
		ok  bool
	}{
		{"", true},
		{"http://127.0.0.1:8080/v1/audio/transcriptions", true},
		{"http://localhost:8080/x", true},
		{"http://127.5.5.5/x", true},
		{"http://[::1]:8080/x", true},
		{"https://api.example.com/v1/audio/transcriptions", true},
		{"https://127.0.0.1:8443/x", true},
		{"http://api.example.com/x", false},
		{"http://192.168.1.5/x", false},
		{"https://user:pw@api.example.com/x", false},
		{"http://user@127.0.0.1/x", false},
		{"ftp://127.0.0.1/x", false},
		{"/just/a/path", false},
		{"https://", false},
	} {
		t.Run(tc.url, func(t *testing.T) {
			cfg := Config{StatusDir: t.TempDir(), Mode: mode.Tmux, TranscribeURL: tc.url, TranscribeKey: transcribeKey}
			if tc.ok {
				s := newFullServer(t, cfg)
				if (s.transcribe != nil) != (tc.url != "") {
					t.Errorf("transcribe configured = %v for %q", s.transcribe != nil, tc.url)
				}
				return
			}
			s, err := New(cfg)
			if err == nil {
				_ = s.Close()
				t.Fatalf("New accepted %q", tc.url)
			}
			if strings.Contains(err.Error(), transcribeKey) || strings.Contains(err.Error(), "pw") {
				t.Errorf("error leaks credentials: %v", err)
			}
		})
	}
}

func TestLoadTranscribeKey(t *testing.T) {
	file := func(content string) string {
		p := filepath.Join(t.TempDir(), "key")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("file wins over env, trimmed", func(t *testing.T) {
		got, err := LoadTranscribeKey(file("  from-file\n"), "from-env")
		if err != nil || got != "from-file" {
			t.Errorf("got %q, %v", got, err)
		}
	})
	t.Run("env used without a file", func(t *testing.T) {
		got, err := LoadTranscribeKey("", " from-env \n")
		if err != nil || got != "from-env" {
			t.Errorf("got %q, %v", got, err)
		}
	})
	t.Run("neither", func(t *testing.T) {
		got, err := LoadTranscribeKey("", "")
		if err != nil || got != "" {
			t.Errorf("got %q, %v", got, err)
		}
	})
	t.Run("unreadable file errors without the path contents", func(t *testing.T) {
		if _, err := LoadTranscribeKey(filepath.Join(t.TempDir(), "missing"), "from-env"); err == nil {
			t.Error("missing file accepted; env must not mask it")
		}
	})
	t.Run("empty file errors", func(t *testing.T) {
		if _, err := LoadTranscribeKey(file(" \n"), "from-env"); err == nil {
			t.Error("empty file accepted")
		}
	})
	t.Run("whitespace or control characters in the key error", func(t *testing.T) {
		for name, tc := range map[string]struct{ path, env string }{
			"file newline": {file("abc\ndef\n"), ""},
			"file space":   {file("abc def"), ""},
			"env newline":  {"", "abc\ndef"},
			"env space":    {"", "abc def"},
			"env control":  {"", "abc\x00def"},
		} {
			got, err := LoadTranscribeKey(tc.path, tc.env)
			if err == nil {
				t.Errorf("%s: accepted %q", name, got)
				continue
			}
			if strings.Contains(err.Error(), "abc") || strings.Contains(err.Error(), "def") {
				t.Errorf("%s: error leaks the key: %v", name, err)
			}
		}
	})
	t.Run("oversize file errors", func(t *testing.T) {
		secret := strings.Repeat("k", 5<<10)
		_, err := LoadTranscribeKey(file(secret), "")
		if err == nil {
			t.Fatal("oversize file accepted")
		}
		if strings.Contains(err.Error(), "kkkk") {
			t.Errorf("error leaks the key: %v", err)
		}
	})
}

func TestCheckSuperName(t *testing.T) {
	for in, want := range map[string]string{"Garage": "Garage", "  Nova  ": "Nova", strings.Repeat("é", 32): strings.Repeat("é", 32)} {
		got, err := CheckSuperName(in)
		if err != nil || got != want {
			t.Errorf("CheckSuperName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for name, in := range map[string]string{
		"empty":        "",
		"blank":        "  \t ",
		"too long":     strings.Repeat("é", 33),
		"newline":      "No\nva",
		"nul":          "No\x00va",
		"inner escape": "No\x1bva",
	} {
		if got, err := CheckSuperName(in); err == nil {
			t.Errorf("%s: accepted %q", name, got)
		}
	}
}

func TestCheckVoiceGender(t *testing.T) {
	for _, tc := range []struct{ flag, voice, want string }{
		{"", "Sulafat", "f"},
		{"", "Puck", "m"},
		{"", "Nobody", ""},
		{"", "", ""},
		{"f", "Puck", "f"},
		{"m", "Sulafat", "m"},
	} {
		got, err := CheckVoiceGender(tc.flag, tc.voice)
		if err != nil || got != tc.want {
			t.Errorf("CheckVoiceGender(%q, %q) = %q, %v; want %q", tc.flag, tc.voice, got, err, tc.want)
		}
	}
	for _, flag := range []string{"F", "x", " f", "f ", "m\n"} {
		if got, err := CheckVoiceGender(flag, "Sulafat"); err == nil {
			t.Errorf("CheckVoiceGender(%q) = %q; want an error", flag, got)
		}
	}
}

func TestLoadGeminiKey(t *testing.T) {
	file := func(content string) string {
		p := filepath.Join(t.TempDir(), "key")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	if got, err := LoadGeminiKey(file("  from-file\n"), "from-other"); err != nil || got != "from-file" {
		t.Errorf("file: got %q, %v", got, err)
	}
	if got, err := LoadGeminiKey("", " from-other \n"); err != nil || got != "from-other" {
		t.Errorf("fallback: got %q, %v", got, err)
	}
	for name, tc := range map[string]struct{ path, fallback, want string }{
		"unreadable": {filepath.Join(t.TempDir(), "missing"), "from-other", "gemini key file unreadable"},
		"empty":      {file(" \n"), "", "gemini key file empty"},
		"oversize":   {file(strings.Repeat("k", 5<<10)), "", "gemini key file larger than 4 KiB"},
		"whitespace": {file("abc def"), "", "gemini key contains whitespace or control characters"},
	} {
		_, err := LoadGeminiKey(tc.path, tc.fallback)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: error %v, want %q", name, err, tc.want)
		}
	}
}

func TestVocabularyCarriesHebrewJargonAndHint(t *testing.T) {
	got := buildVocabulary(nil, "Nova", true)
	for _, term := range hebrewJargon {
		if !strings.Contains(got, term) {
			t.Errorf("vocabulary lacks Hebrew term %q: %q", term, got)
		}
	}
	if !strings.HasSuffix(got, hebrewHint) {
		t.Errorf("vocabulary does not end with the hint: %q", got)
	}
	if len(got) > maxVocabBytes {
		t.Errorf("vocabulary is %d bytes, cap is %d", len(got), maxVocabBytes)
	}
}

func TestVocabularyHebrewTermsFollowCodenames(t *testing.T) {
	got := buildVocabulary([]runs.Run{{Project: "proj", Crew: &runs.CrewRef{Codename: "falcon"}}}, "Nova", true)
	nova, falcon, jargon, proj := strings.Index(got, "Nova"), strings.Index(got, "falcon"), strings.Index(got, hebrewJargon[0]), strings.Index(got, "proj")
	if nova >= falcon || falcon >= jargon || jargon >= proj {
		t.Errorf("want name < codename < Hebrew jargon < project in %q", got)
	}
}

func TestVocabularyHintSurvivesTheCap(t *testing.T) {
	var rs []runs.Run
	for i := range 200 {
		rs = append(rs, runs.Run{Crew: &runs.CrewRef{Codename: "codename-" + strings.Repeat("x", 10) + string(rune('a'+i%26)) + string(rune('a'+i/26))}})
	}
	got := buildVocabulary(rs, "Nova", true)
	if len(got) > maxVocabBytes || !strings.HasSuffix(got, hebrewHint) {
		t.Errorf("capped vocabulary is %d bytes and ends %q", len(got), got[max(0, len(got)-40):])
	}
}
