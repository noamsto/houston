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
// no sentence boundary fits under partRamp[0], the head is cut inside a
// sentence and the two halves still carry every word of p.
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
			// partRamp[0]+1 runes: rune partRamp[0] is a space and the last rune is its own
			// token, so the cut drops the space and leaves a one-rune tail.
			name: "one-rune tail after the cut",
			p:    strings.Repeat("a", partRamp[0]-1) + " b",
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
