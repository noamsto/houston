package speech

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func newTestNarrator(t *testing.T, up *fakeUpstream, voice string) *Narrator {
	t.Helper()
	g := NewGemini(up.url(), testKey, 5*time.Second)
	c := NewCache(filepath.Join(t.TempDir(), "speech-cache"), 1<<20, 5*time.Second)
	n := NewNarrator(g, c, "test-tts-model", voice)
	t.Cleanup(n.Close)
	return n
}

func newSpeechUpstream(t *testing.T) *fakeUpstream {
	t.Helper()
	return newFakeUpstream(t, http.StatusOK, audioResponse(audioBlock("audio/wav", riffClip())))
}

// prose returns n sentences of 18 runes each (counting the joining space),
// so 33 of them fill one part.
func prose(n int) string {
	s := make([]string, n)
	for i := range s {
		s[i] = fmt.Sprintf("The value is %03d.", i)
	}
	return strings.Join(s, " ")
}

// spokenText is the text the last upstream request asked to synthesise.
func spokenText(t *testing.T, up *fakeUpstream) string {
	t.Helper()
	input, _ := up.last(t).body["input"].([]any)
	if len(input) == 0 {
		t.Fatal("request has no input")
	}
	first, _ := input[0].(map[string]any)
	content, _ := first["content"].([]any)
	if len(content) == 0 {
		t.Fatal("request input has no content")
	}
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)
	return text
}

func TestClipCachesByContent(t *testing.T) {
	up := newSpeechUpstream(t)
	dir := t.TempDir()
	g := NewGemini(up.url(), testKey, 5*time.Second)
	c := NewCache(dir, 1<<20, 5*time.Second)
	n := NewNarrator(g, c, "test-tts-model", "Kore")
	t.Cleanup(n.Close)

	for range 2 {
		clip, err := n.Clip(context.Background(), "Hello there.", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if string(clip.WAV) != string(riffClip()) || clip.NotModified {
			t.Fatalf("clip = %d bytes, NotModified %v", len(clip.WAV), clip.NotModified)
		}
	}
	if got := up.count(); got != 1 {
		t.Fatalf("upstream calls = %d, want 1", got)
	}

	other := NewNarrator(g, c, "test-tts-model", "Puck")
	if _, err := other.Clip(context.Background(), "Hello there.", 0, ""); err != nil {
		t.Fatal(err)
	}
	if got := up.count(); got != 2 {
		t.Fatalf("upstream calls after a voice change = %d, want 2", got)
	}
}

func TestClipParts(t *testing.T) {
	up := newSpeechUpstream(t)
	n := newTestNarrator(t, up, "Kore")
	text := prose(80)

	first, err := n.Clip(context.Background(), text, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Parts < 3 {
		t.Fatalf("Parts = %d, want ≥ 3", first.Parts)
	}
	if got := up.count(); got != 1 {
		t.Fatalf("upstream calls after part 0 = %d, want 1", got)
	}
	text0 := spokenText(t, up)

	second, err := n.Clip(context.Background(), text, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := up.count(); got != 2 {
		t.Fatalf("upstream calls after part 1 = %d, want 2", got)
	}
	if text1 := spokenText(t, up); text1 == text0 || text1 == "" {
		t.Fatalf("part 1 text %q equals part 0", text1)
	}
	if second.Parts != first.Parts || second.ETag == first.ETag {
		t.Fatalf("part 1: Parts %d (want %d), ETag %s (part 0 %s)", second.Parts, first.Parts, second.ETag, first.ETag)
	}
}

func TestClipNoSuchPart(t *testing.T) {
	up := newSpeechUpstream(t)
	n := newTestNarrator(t, up, "Kore")
	text := prose(80)
	parts, _ := Speakable(text)

	for _, part := range []int{len(parts) + 2, len(parts) + 3, -1} {
		if _, err := n.Clip(context.Background(), text, part, ""); !errors.Is(err, ErrNoSuchPart) {
			t.Fatalf("part %d: err = %v, want ErrNoSuchPart", part, err)
		}
	}
	if got := up.count(); got != 0 {
		t.Fatalf("upstream calls = %d, want 0", got)
	}
}

func TestClipNothingToSay(t *testing.T) {
	up := newSpeechUpstream(t)
	n := newTestNarrator(t, up, "Kore")
	for _, text := range []string{"", "---\n\n**  **", "<b></b>"} {
		if _, err := n.Clip(context.Background(), text, 0, ""); !errors.Is(err, ErrNothingToSay) {
			t.Fatalf("Clip(%q) err = %v, want ErrNothingToSay", text, err)
		}
	}
	if got := up.count(); got != 0 {
		t.Fatalf("upstream calls = %d, want 0", got)
	}
}

func TestClipETag(t *testing.T) {
	up := newSpeechUpstream(t)
	n := newTestNarrator(t, up, "Kore")
	short := prose(33)
	parts, _ := Speakable(short)

	clip, err := n.Clip(context.Background(), short, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := len(parts) + len(partRamp); clip.Parts != want {
		t.Fatalf("Parts = %d, want %d", clip.Parts, want)
	}
	if len(clip.ETag) != 34 || !strings.HasPrefix(clip.ETag, `"`) || !strings.HasSuffix(clip.ETag, `"`) {
		t.Fatalf("ETag = %s, want a quoted 32-char string", clip.ETag)
	}
	calls := up.count()

	for _, inm := range []string{clip.ETag, "W/" + clip.ETag} {
		again, err := n.Clip(context.Background(), short, 0, inm)
		if err != nil {
			t.Fatal(err)
		}
		if !again.NotModified || again.WAV != nil || again.ETag != clip.ETag || again.Parts != clip.Parts {
			t.Fatalf("If-None-Match %s: NotModified %v, %d bytes, ETag %s, Parts %d",
				inm, again.NotModified, len(again.WAV), again.ETag, again.Parts)
		}
	}
	if got := up.count(); got != calls {
		t.Fatalf("a matching If-None-Match reached upstream (%d calls, want %d)", got, calls)
	}

	stale, err := n.Clip(context.Background(), short, 0, `"0123456789abcdef0123456789abcdef"`)
	if err != nil || stale.NotModified || stale.WAV == nil {
		t.Fatalf("a non-matching If-None-Match: NotModified %v, %d bytes, %v", stale.NotModified, len(stale.WAV), err)
	}

	grown, err := n.Clip(context.Background(), prose(40), 0, clip.ETag)
	if err != nil {
		t.Fatal(err)
	}
	grownParts, _ := Speakable(prose(40))
	if want := len(grownParts) + len(partRamp); grown.Parts != want {
		t.Fatalf("grown Parts = %d, want %d", grown.Parts, want)
	}
	if grown.NotModified || grown.ETag == clip.ETag {
		t.Fatalf("the ETag did not change when Parts grew: %s", grown.ETag)
	}
	if got := up.count(); got != calls {
		t.Fatalf("part 0 with unchanged words was synthesised again (%d calls, want %d)", got, calls)
	}

	other := newTestNarrator(t, up, "Puck")
	byVoice, err := other.Clip(context.Background(), short, 0, clip.ETag)
	if err != nil {
		t.Fatal(err)
	}
	if byVoice.NotModified || byVoice.ETag == clip.ETag {
		t.Fatalf("the ETag did not change with the voice: %s", byVoice.ETag)
	}
}

func TestClipTruncated(t *testing.T) {
	up := newSpeechUpstream(t)
	n := newTestNarrator(t, up, "Kore")
	text := prose(300)
	parts, _ := Speakable(text)

	// The served count is len(partRamp) higher than Speakable's: the last served
	// index is len(parts)+1, the truncated Speakable part with its note.
	clip, err := n.Clip(context.Background(), text, len(parts)+1, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := len(parts) + len(partRamp); clip.Parts != want || !clip.Truncated {
		t.Fatalf("Parts %d, Truncated %v; want %d, true", clip.Parts, clip.Truncated, want)
	}
	if !strings.HasSuffix(spokenText(t, up), wantNote) {
		t.Fatalf("the last part does not end with the truncation note: %q", spokenText(t, up))
	}

	short, err := n.Clip(context.Background(), "Just this.", 0, "")
	if err != nil || short.Truncated {
		t.Fatalf("a short reply: Truncated %v, %v", short.Truncated, err)
	}
}

func TestClipLexiconRewritesSpokenText(t *testing.T) {
	text := "use nix today."
	parts, _ := Speakable(text)

	up := newSpeechUpstream(t)
	builtin := newTestNarrator(t, up, "Kore")
	clip, err := builtin.Clip(context.Background(), text, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if clip.Parts != len(parts) {
		t.Fatalf("Parts = %d, want %d", clip.Parts, len(parts))
	}
	if got := spokenText(t, up); got != "use nicks today." {
		t.Fatalf("spoken = %q, want %q", got, "use nicks today.")
	}
	again, err := builtin.Clip(context.Background(), text, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if again.ETag != clip.ETag {
		t.Fatalf("second ETag %s, want %s", again.ETag, clip.ETag)
	}

	path := filepath.Join(t.TempDir(), "pronunciations")
	if err := os.WriteFile(path, []byte("nix = nicks-custom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lex, err := LoadPronunciations(path)
	if err != nil {
		t.Fatal(err)
	}
	upCustom := newSpeechUpstream(t)
	custom := newTestNarrator(t, upCustom, "Kore")
	custom.SetLexicon(lex)
	over, err := custom.Clip(context.Background(), text, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if over.Parts != len(parts) {
		t.Fatalf("override Parts = %d, want %d", over.Parts, len(parts))
	}
	if got := spokenText(t, upCustom); got != "use nicks-custom today." {
		t.Fatalf("spoken = %q, want %q", got, "use nicks-custom today.")
	}
	if over.ETag == clip.ETag {
		t.Fatalf("ETag %s did not change with the lexicon", over.ETag)
	}
	overAgain, err := custom.Clip(context.Background(), text, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if overAgain.ETag != over.ETag {
		t.Fatalf("second override ETag %s, want %s", overAgain.ETag, over.ETag)
	}
}

func TestClipFirstPartIsShort(t *testing.T) {
	up := newSpeechUpstream(t)
	n := newTestNarrator(t, up, "Kore")
	text := prose(80)
	parts, _ := Speakable(text)

	first, err := n.Clip(context.Background(), text, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := utf8.RuneCountInString(spokenText(t, up)); got > partRamp[0] {
		t.Fatalf("the first part speaks %d runes, want ≤ %d", got, partRamp[0])
	}
	if want := len(parts) + len(partRamp); first.Parts != want {
		t.Fatalf("Parts = %d, want %d (Speakable gives %d)", first.Parts, want, len(parts))
	}

	walk := make([]string, 0, first.Parts)
	for p := 0; p < first.Parts; p++ {
		if _, err := n.Clip(context.Background(), text, p, ""); err != nil {
			t.Fatalf("part %d: %v", p, err)
		}
		walk = append(walk, spokenText(t, up))
		if p < len(partRamp) {
			if got := utf8.RuneCountInString(walk[p]); got > partRamp[p] {
				t.Fatalf("part %d speaks %d runes, want ≤ %d", p, got, partRamp[p])
			}
		}
	}
	got := strings.Join(strings.Fields(strings.Join(walk, " ")), " ")
	want := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	if got != want {
		t.Fatalf("served parts joined = %q, want %q", got, want)
	}
}

func TestClipServesPartZeroWithoutLaterParts(t *testing.T) {
	var (
		mu     sync.Mutex
		count  int
		spoken []string
	)
	release := make(chan struct{})
	body := `{"steps":[{"type":"model_output","content":[{"type":"audio",` +
		`"mime_type":"audio/wav","data":"` + base64.StdEncoding.EncodeToString(riffClip()) + `"}]}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Input []struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"input"`
		}
		_ = json.Unmarshal(raw, &req)
		var sent string
		if len(req.Input) > 0 && len(req.Input[0].Content) > 0 {
			sent = req.Input[0].Content[0].Text
		}
		mu.Lock()
		count++
		n := count
		spoken = append(spoken, sent)
		mu.Unlock()
		if n > 1 {
			// Part 0 must not wait on a later part; block a second call so the
			// test fails on the call count rather than on slow synthesis.
			<-release
			return
		}
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	g := NewGemini(srv.URL, "test-key-123-abcdefghij", 2*time.Second)
	c := NewCache(filepath.Join(t.TempDir(), "speech-cache"), 1<<20, 2*time.Second)
	n := NewNarrator(g, c, "test-tts-model", "Kore")
	t.Cleanup(n.Close)
	t.Cleanup(func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()
	clip, err := n.Clip(ctx, prose(80), 0, "")
	if err != nil {
		t.Fatalf("Clip(part 0) = %v", err)
	}
	if len(clip.WAV) == 0 {
		t.Fatal("Clip(part 0) returned no WAV")
	}
	if clip.Parts <= 1 {
		t.Fatalf("Parts = %d, want > 1", clip.Parts)
	}

	mu.Lock()
	calls := count
	first := ""
	if len(spoken) > 0 {
		first = spoken[0]
	}
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("upstream calls = %d, want 1", calls)
	}
	if first == "" {
		t.Fatal("the upstream request carried no text")
	}
	if got := utf8.RuneCountInString(first); got > partRamp[0] {
		t.Fatalf("the first part speaks %d runes, want ≤ %d", got, partRamp[0])
	}
}

// TestSplitFirstPart pins the hard-cut fallback of the first-part split: when
// no sentence or clause boundary fits, the head is cut inside a sentence and
// the two halves still carry every word of p.
func TestSplitFirstPart(t *testing.T) {
	tests := []struct {
		name string
		p    string
		ok   bool // splitFirstPart's verdict; partsFor must keep p whole when false
	}{
		{
			// One 601-rune token with no spaces: no sentence boundary, no
			// whitespace to cut at, so the head is exactly partRamp[0].
			name: "one long token",
			p:    strings.Repeat("x", 601),
			ok:   true,
		},
		{
			// Exceeds maxFirstSentenceRunes with no sentence or clause boundary, so it
			// falls back to a hard cut.
			name: "long unpunctuated sentence",
			p:    strings.Repeat("a", maxFirstSentenceRunes-1) + " b",
			ok:   true,
		},
		{
			// One 590-rune sentence that cannot fit under the cap: hard cut.
			name: "long sentence",
			p:    strings.Repeat("a", 585) + " bcd.",
			ok:   true,
		},
		{
			// At the first cap: nothing to split.
			name: "exactly at the cap",
			p:    strings.Repeat("b", partRamp[0]),
			ok:   false,
		},
		{
			// Well under the first cap: nothing to split.
			name: "short",
			p:    strings.Repeat("c", 40),
			ok:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := utf8.RuneCountInString(tt.p); got > 0 && tt.ok && got <= partRamp[0] {
				t.Fatalf("the fixture is %d runes, too short to force a split", got)
			}
			head, tail, ok := splitFirstPart(tt.p, partRamp[0])
			if ok != tt.ok {
				t.Fatalf("splitFirstPart(%d runes) ok = %v, want %v (head %q, tail %q)",
					utf8.RuneCountInString(tt.p), ok, tt.ok, head, tail)
			}
			if !ok {
				// partsFor keeps a part 0 that does not split as one part.
				parts, _ := partsFor(tt.p)
				if len(parts) != 1 {
					t.Fatalf("partsFor(%d runes) = %d parts, want 1", utf8.RuneCountInString(tt.p), len(parts))
				}
				if got := utf8.RuneCountInString(parts[0]); got > partRamp[0] {
					t.Fatalf("the single part is %d runes, want ≤ %d", got, partRamp[0])
				}
				if got, want := strings.Join(strings.Fields(parts[0]), " "), strings.Join(strings.Fields(tt.p), " "); got != want {
					t.Fatalf("the single part reads %q, want %q", got, want)
				}
				return
			}
			if got := utf8.RuneCountInString(head); got > partRamp[0] {
				t.Fatalf("head = %d runes, want ≤ %d", got, partRamp[0])
			}
			if head == "" || tail == "" {
				t.Fatalf("head %q, tail %q; want both non-empty", head, tail)
			}
			// Content is preserved either way: a cut inside a token concatenates
			// back to p exactly, a cut at whitespace drops that one space (or
			// inserts the join space), so its words must match p's.
			words := strings.Join(strings.Fields(head+" "+tail), " ")
			if want := strings.Join(strings.Fields(tt.p), " "); words != want && head+tail != tt.p {
				t.Fatalf("head + tail read %q (%d + %d runes), want the words of p: %q",
					words, utf8.RuneCountInString(head), utf8.RuneCountInString(tail), want)
			}
		})
	}
}

func TestClipUpstreamError(t *testing.T) {
	up := newFakeUpstream(t, http.StatusBadRequest, `{"error":{"message":"bad"}}`)
	n := newTestNarrator(t, up, "Kore")
	_, err := n.Clip(context.Background(), "Hello.", 0, "")
	if ue := upstreamErr(t, err); ue.Timeout {
		t.Fatalf("err = %v, want a non-timeout UpstreamError", err)
	}
}

func TestPartsForRamp(t *testing.T) {
	lens := func(parts []string) []int {
		out := make([]int, len(parts))
		for i, p := range parts {
			out[i] = utf8.RuneCountInString(p)
		}
		return out
	}
	words := func(parts []string) string { return strings.Join(strings.Fields(strings.Join(parts, " ")), " ") }

	t.Run("long first part ramps", func(t *testing.T) {
		text := prose(80)
		base, _ := Speakable(text)
		parts, _ := partsFor(text)
		if len(parts) != len(base)+len(partRamp) {
			t.Fatalf("got %d parts %v, want %d", len(parts), lens(parts), len(base)+len(partRamp))
		}
		for i, limit := range partRamp {
			if got := utf8.RuneCountInString(parts[i]); got > limit {
				t.Fatalf("part %d = %d runes, want ≤ %d", i, got, limit)
			}
		}
		if got, want := words(parts), words(base); got != want {
			t.Fatalf("words changed: %q, want %q", got, want)
		}
	})

	t.Run("medium reply is one head and a remainder", func(t *testing.T) {
		text := strings.TrimSpace(strings.Repeat("Alpha beta gamma delta. ", 11))
		if got := utf8.RuneCountInString(text); got < 250 || got > partRamp[0]+partRamp[1] {
			t.Fatalf("fixture is %d runes, want about 250", got)
		}
		parts, _ := partsFor(text)
		if len(parts) != 2 {
			t.Fatalf("got %d parts %v, want 2", len(parts), lens(parts))
		}
		if h, r := utf8.RuneCountInString(parts[0]), utf8.RuneCountInString(parts[1]); h > partRamp[0] || r > partRamp[1] {
			t.Fatalf("lengths %d, %d; want ≤ %d, ≤ %d", h, r, partRamp[0], partRamp[1])
		}
		if got, want := words(parts), words([]string{text}); got != want {
			t.Fatalf("words changed: %q, want %q", got, want)
		}
	})

	t.Run("short reply stays whole", func(t *testing.T) {
		parts, _ := partsFor(strings.Repeat("c", partRamp[0]))
		if len(parts) != 1 {
			t.Fatalf("got %d parts, want 1", len(parts))
		}
	})
}

func TestSplitFirstPartBoundaries(t *testing.T) {
	joinWords := func(parts []string) string {
		return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	}
	checkWords := func(t *testing.T, text string, parts []string) {
		t.Helper()
		base, _ := Speakable(text)
		if got, want := joinWords(parts), joinWords(base); got != want {
			t.Fatalf("joined words = %q, want %q", got, want)
		}
	}
	checkClipPart0 := func(t *testing.T, text, wantPart0 string, wantParts int) {
		t.Helper()
		up := newSpeechUpstream(t)
		n := newTestNarrator(t, up, "Kore")
		clip, err := n.Clip(context.Background(), text, 0, "")
		if err != nil {
			t.Fatalf("Clip(0) = %v", err)
		}
		if clip.Parts != wantParts {
			t.Fatalf("Clip(0).Parts = %d, want %d", clip.Parts, wantParts)
		}
		if got := spokenText(t, up); got != wantPart0 {
			t.Fatalf("Clip(0) spoke %q, want %q", got, wantPart0)
		}
	}

	t.Run("long Hebrew first sentence kept intact", func(t *testing.T) {
		s1 := strings.Repeat("מילה ", 20) + "ארוכה, " + strings.Repeat("דוגמה ", 16) + "בסוף."
		s2 := "עכשיו אפשר להמשיך לשלב הבא בתוכנית."
		if n := utf8.RuneCountInString(s1); n <= 180 || n > 280 {
			t.Fatalf("fixture s1 = %d runes, want (180, 280]", n)
		}
		text := s1 + " " + s2

		head, tail, ok := splitFirstPart(text, 180)
		if !ok || head != s1 || tail != s2 {
			t.Fatalf("splitFirstPart = (%q, %q, %v), want (%q, %q, true)", head, tail, ok, s1, s2)
		}

		parts, _ := partsFor(text)
		if len(parts) != 2 || parts[0] != s1 || parts[1] != s2 {
			t.Fatalf("partsFor = %q, want [%q %q]", parts, s1, s2)
		}
		checkWords(t, text, parts)
		checkClipPart0(t, text, s1, 2)
	})

	t.Run("single sentence between 180 and 280 runes stays whole", func(t *testing.T) {
		s := strings.Repeat("מילה ", 42) + "בסוף."
		if n := utf8.RuneCountInString(s); n <= 180 || n > 280 {
			t.Fatalf("fixture s = %d runes, want (180, 280]", n)
		}

		if head, tail, ok := splitFirstPart(s, 180); ok {
			t.Fatalf("splitFirstPart = (%q, %q, true), want ok=false", head, tail)
		}
		parts, _ := partsFor(s)
		if len(parts) != 1 || parts[0] != s {
			t.Fatalf("partsFor = %q, want [%q]", parts, s)
		}
		checkWords(t, s, parts)
		checkClipPart0(t, s, s, 1)
	})

	t.Run("short first sentence packs with second sentence within 280 runes", func(t *testing.T) {
		s1 := "זהו משפט פתיחה קצר מאוד לבדיקת האריזה כעת."
		s2 := strings.Repeat("מילה ", 32) + "בסוף."
		s3 := strings.Repeat("מילה ", 20) + "לסיום."
		if n1 := utf8.RuneCountInString(s1); n1 >= 90 {
			t.Fatalf("fixture s1 = %d runes, want < 90", n1)
		}
		combined := s1 + " " + s2
		if nc := utf8.RuneCountInString(combined); nc <= 180 || nc > 280 {
			t.Fatalf("fixture combined = %d runes, want (180, 280]", nc)
		}

		if head, tail, ok := splitFirstPart(combined, 180); ok {
			t.Fatalf("splitFirstPart(two sentences) = (%q, %q, true), want ok=false", head, tail)
		}
		partsTwo, _ := partsFor(combined)
		if len(partsTwo) != 1 || partsTwo[0] != combined {
			t.Fatalf("partsFor(two sentences) = %q, want [%q]", partsTwo, combined)
		}
		checkWords(t, combined, partsTwo)

		three := combined + " " + s3
		head, tail, ok := splitFirstPart(three, 180)
		if !ok || head != combined || tail != s3 {
			t.Fatalf("splitFirstPart(three sentences) = (%q, %q, %v), want (%q, %q, true)", head, tail, ok, combined, s3)
		}
		partsThree, _ := partsFor(three)
		if len(partsThree) != 2 || partsThree[0] != combined || partsThree[1] != s3 {
			t.Fatalf("partsFor(three sentences) = %q, want [%q %q]", partsThree, combined, s3)
		}
		checkWords(t, three, partsThree)
		checkClipPart0(t, three, combined, 2)
	})

	t.Run("very long sentence cuts at clause boundaries", func(t *testing.T) {
		for _, punct := range []string{",", ";", ":", "—", "–"} {
			t.Run("punct_"+punct, func(t *testing.T) {
				prefix := strings.Repeat("alpha ", 18) + "clause" + punct
				suffix := strings.Repeat("beta ", 45) + "end."
				if np := utf8.RuneCountInString(prefix); np < 60 || np > 180 {
					t.Fatalf("fixture prefix = %d runes, want [60, 180]", np)
				}
				text := prefix + " " + suffix
				if nt := utf8.RuneCountInString(text); nt <= 280 {
					t.Fatalf("fixture text = %d runes, want > 280", nt)
				}

				head, tail, ok := splitFirstPart(text, 180)
				if !ok || head != prefix || tail != suffix {
					t.Fatalf("splitFirstPart = (%q, %q, %v), want (%q, %q, true)", head, tail, ok, prefix, suffix)
				}
				parts, _ := partsFor(text)
				if len(parts) < 2 || parts[0] != prefix {
					t.Fatalf("partsFor = %q, want parts[0] == %q", parts, prefix)
				}
				checkWords(t, text, parts)
				checkClipPart0(t, text, prefix, len(parts))
			})
		}

		t.Run("ignores early comma below 60 runes", func(t *testing.T) {
			prefix := "כן, " + strings.Repeat("מילה ", 18) + "כאן,"
			suffix := strings.Repeat("דוגמה ", 40) + "בסוף."
			if np := utf8.RuneCountInString(prefix); np < 60 || np > 180 {
				t.Fatalf("fixture prefix = %d runes, want [60, 180]", np)
			}
			text := prefix + " " + suffix
			if nt := utf8.RuneCountInString(text); nt <= 280 {
				t.Fatalf("fixture text = %d runes, want > 280", nt)
			}

			head, tail, ok := splitFirstPart(text, 180)
			if !ok || head != prefix || tail != suffix {
				t.Fatalf("splitFirstPart = (%q, %q, %v), want (%q, %q, true)", head, tail, ok, prefix, suffix)
			}
			parts, _ := partsFor(text)
			if len(parts) < 2 || parts[0] != prefix {
				t.Fatalf("partsFor = %q, want parts[0] == %q", parts, prefix)
			}
			checkWords(t, text, parts)
			checkClipPart0(t, text, prefix, len(parts))
		})

		t.Run("forward scan finds comma between 180 and 280 runes", func(t *testing.T) {
			prefix := strings.Repeat("alpha ", 36) + "pause,"
			suffix := strings.Repeat("beta ", 24) + "end."
			if np := utf8.RuneCountInString(prefix); np <= 180 || np > 280 {
				t.Fatalf("fixture prefix = %d runes, want (180, 280]", np)
			}
			text := prefix + " " + suffix
			if nt := utf8.RuneCountInString(text); nt <= 280 {
				t.Fatalf("fixture text = %d runes, want > 280", nt)
			}

			head, tail, ok := splitFirstPart(text, 180)
			if !ok || head != prefix || tail != suffix {
				t.Fatalf("splitFirstPart = (%q, %q, %v), want (%q, %q, true)", head, tail, ok, prefix, suffix)
			}
			parts, _ := partsFor(text)
			if len(parts) < 2 || parts[0] != prefix {
				t.Fatalf("partsFor = %q, want parts[0] == %q", parts, prefix)
			}
			checkWords(t, text, parts)
			checkClipPart0(t, text, prefix, len(parts))
		})
	})

	t.Run("number comma and clock colon are not clause boundaries", func(t *testing.T) {
		prefix := strings.Repeat("alpha ", 14) + "here,"
		suffix := "count 1,000 at 14:30 " + strings.Repeat("beta ", 46) + "end."
		if np := utf8.RuneCountInString(prefix); np < 60 || np > 180 {
			t.Fatalf("fixture prefix = %d runes, want [60, 180]", np)
		}
		textWithEarlierClause := prefix + " " + suffix
		head, tail, ok := splitFirstPart(textWithEarlierClause, 180)
		if !ok || head != prefix || tail != suffix {
			t.Fatalf("splitFirstPart with 1,000 and 14:30 = (%q, %q, %v), want (%q, %q, true)", head, tail, ok, prefix, suffix)
		}

		noClauseText := strings.Repeat("alpha ", 18) + "total 1,000 at 14:30 " + strings.Repeat("beta ", 44) + "end."
		if nt := utf8.RuneCountInString(noClauseText); nt <= 280 {
			t.Fatalf("fixture noClauseText = %d runes, want > 280", nt)
		}
		head, tail, ok = splitFirstPart(noClauseText, 180)
		if !ok {
			t.Fatal("splitFirstPart(noClauseText) ok = false, want true")
		}
		if strings.HasSuffix(head, "1,") || strings.HasSuffix(head, "14:") {
			t.Fatalf("cut inside number or clock time: head=%q", head)
		}
		if got := joinWords([]string{head, tail}); !strings.Contains(got, "1,000") || !strings.Contains(got, "14:30") {
			t.Fatalf("lost token across split: %q", got)
		}

		numberText := strings.Repeat("alpha ", 18) + "total 1,000 items " + strings.Repeat("beta ", 44) + "end."
		parts, _ := partsFor(numberText)
		if len(parts) < 2 || strings.HasSuffix(parts[0], "1,") {
			t.Fatalf("partsFor(numberText) cut inside 1,000: %q", parts)
		}
		checkWords(t, numberText, parts)
		checkClipPart0(t, numberText, parts[0], len(parts))
	})
}
