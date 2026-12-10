package speech

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

	for _, part := range []int{len(parts), len(parts) + 3, -1} {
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

	clip, err := n.Clip(context.Background(), short, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if clip.Parts != 1 {
		t.Fatalf("Parts = %d, want 1", clip.Parts)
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
		if !again.NotModified || again.WAV != nil || again.ETag != clip.ETag || again.Parts != 1 {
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
	if grown.Parts != 2 {
		t.Fatalf("grown Parts = %d, want 2", grown.Parts)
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

	clip, err := n.Clip(context.Background(), text, MaxParts-1, "")
	if err != nil {
		t.Fatal(err)
	}
	if clip.Parts != MaxParts || !clip.Truncated {
		t.Fatalf("Parts %d, Truncated %v; want %d, true", clip.Parts, clip.Truncated, MaxParts)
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

func TestClipUpstreamError(t *testing.T) {
	up := newFakeUpstream(t, http.StatusBadRequest, `{"error":{"message":"bad"}}`)
	n := newTestNarrator(t, up, "Kore")
	_, err := n.Clip(context.Background(), "Hello.", 0, "")
	if ue := upstreamErr(t, err); ue.Timeout {
		t.Fatalf("err = %v, want a non-timeout UpstreamError", err)
	}
}
