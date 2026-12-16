package speech

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const wantNote = "The rest of this reply is in the chat."

func TestSpeakable(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"fenced code", "Before.\n```go\nx := 1\n```\nAfter.", []string{"Before. Code block skipped. After."}},
		{"adjacent fences collapse", "```\na\n```\n\n```\nb\n```", []string{"Code block skipped."}},
		{"table", "| a | b |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |\n| 5 | 6 |", []string{"A table with 3 rows is in the chat."}},
		{"one-row table", "| a | b |\n|---|---|\n| 1 | 2 |", []string{"A table with 1 row is in the chat."}},
		{"link", "See [the docs](https://x.io/d) now.", []string{"See the docs now."}},
		{"image", "![diagram](a.png) and ![](b.png)", []string{"diagram and image"}},
		{"bare url", "Open https://github.com/a/b.", []string{"Open a link to github.com."}},
		{"short inline code", "Run `go test` now", []string{"Run go test now"}},
		{"long inline code", "Use `" + strings.Repeat("x", 41) + "` ok", []string{"Use some code ok"}},
		{"inline code at the limit", "Use `" + strings.Repeat("x", 40) + "` ok", []string{"Use " + strings.Repeat("x", 40) + " ok"}},
		{"path", "Edit server/speech/cache.go please", []string{"Edit cache.go please"}},
		{"absolute path", "Look in /home/x/notes/", []string{"Look in notes"}},
		{"one separator stays", "Use and/or here", []string{"Use and/or here"}},
		{"uuid", "Run 123e4567-e89b-12d3-a456-426614174000 done", []string{"Run an id done"}},
		{"hash", "commit 95a7792f554c landed", []string{"commit a hash landed"}},
		{"digits only stay", "build 12345678 ok", []string{"build 12345678 ok"}},
		{"letters only stay", "the word deadbeef stays", []string{"the word deadbeef stays"}},
		{"short numbers", "See #415 in 2026", []string{"See #415 in 2026"}},
		{"heading", "# Title\n\nBody text.", []string{"Title. Body text."}},
		{"heading with closing hashes", "## Plan ##\nGo.", []string{"Plan. Go."}},
		{"emphasis", "**bold** and _em_ and ~~gone~~ and *it*", []string{"bold and em and gone and it"}},
		{"snake case stays", "call my_func_name now", []string{"call my_func_name now"}},
		{"quote", "> quoted words", []string{"quoted words"}},
		{"lists", "- one\n- two:\n1. three\n2) four!", []string{"one. two. three. four!"}},
		{"task list", "- [x] done\n- [ ] todo", []string{"done. todo."}},
		{"rule", "a\n\n---\n\nb", []string{"a b"}},
		{"rule without blank lines", "a\n***\nb", []string{"a b"}},
		{"angle tag", "Hi <laugh> there", []string{"Hi there"}},
		{"html", "<b>x</b>", []string{"x"}},
		{"html comment", "a<!-- hidden <laugh> -->b", []string{"a b"}},
		{"stray angles", "a < b > c", []string{"a b c"}},
		{"autolink", "Go to <https://example.org/x> now", []string{"Go to a link to example.org now"}},
		{"whitespace", "a   b\n\n\n c\t d", []string{"a b c d"}},
		{"paragraph lines join", "one\ntwo", []string{"one two"}},
		{"empty", "", nil},
		{"blank", " \n\t\n", nil},
		{"markup only", "---\n\n***\n\n<br>", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, truncated := Speakable(c.in)
			if truncated {
				t.Error("truncated = true")
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("Speakable(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func runes(s string) int { return utf8.RuneCountInString(s) }

func TestSpeakableParts(t *testing.T) {
	in := strings.TrimSpace(strings.Repeat("The quick brown fox jumps over the lazy dog. ", 34))
	if runes(in) < 1500 {
		t.Fatalf("fixture is %d runes", runes(in))
	}
	parts, truncated := Speakable(in)
	if truncated {
		t.Error("truncated = true")
	}
	if len(parts) < 3 {
		t.Fatalf("got %d parts, want at least 3", len(parts))
	}
	for i, p := range parts {
		if n := runes(p); n > MaxPartRunes {
			t.Errorf("part %d has %d runes", i, n)
		}
		if !strings.HasSuffix(p, ".") {
			t.Errorf("part %d does not end at a sentence end: %q", i, p)
		}
	}
	if got := strings.Join(parts, " "); got != in {
		t.Errorf("words changed:\n got %q\nwant %q", got, in)
	}
}

func TestSpeakableLongSentence(t *testing.T) {
	t.Run("splits at whitespace", func(t *testing.T) {
		in := strings.TrimSpace(strings.Repeat("word ", 280))
		parts, truncated := Speakable(in)
		if truncated {
			t.Error("truncated = true")
		}
		if len(parts) < 3 {
			t.Fatalf("got %d parts", len(parts))
		}
		for i, p := range parts {
			if n := runes(p); n > MaxPartRunes {
				t.Errorf("part %d has %d runes", i, n)
			}
			if strings.HasPrefix(p, " ") || strings.HasSuffix(p, " ") {
				t.Errorf("part %d has edge whitespace", i)
			}
		}
		if got := strings.Join(parts, " "); got != in {
			t.Error("words changed")
		}
	})

	t.Run("splits at the bound without whitespace", func(t *testing.T) {
		in := strings.Repeat("a", 1400)
		parts, _ := Speakable(in)
		want := []string{strings.Repeat("a", 600), strings.Repeat("a", 600), strings.Repeat("a", 200)}
		if !slices.Equal(parts, want) {
			lens := make([]int, len(parts))
			for i, p := range parts {
				lens[i] = runes(p)
			}
			t.Errorf("part lengths = %v", lens)
		}
	})

	t.Run("counts runes not bytes", func(t *testing.T) {
		parts, _ := Speakable(strings.Repeat("ש", 700))
		if len(parts) != 2 || runes(parts[0]) != 600 {
			t.Errorf("got %d parts", len(parts))
		}
	})
}

func TestSpeakableTruncates(t *testing.T) {
	in := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 112)
	if runes(in) < 5000 {
		t.Fatalf("fixture is %d runes", runes(in))
	}
	parts, truncated := Speakable(in)
	if !truncated {
		t.Error("truncated = false")
	}
	if len(parts) != MaxParts {
		t.Fatalf("got %d parts, want %d", len(parts), MaxParts)
	}
	last := parts[len(parts)-1]
	if !strings.HasSuffix(last, wantNote) {
		t.Errorf("last part does not end with the note: %q", last)
	}
	for i, p := range parts {
		if n := runes(p); n > MaxPartRunes {
			t.Errorf("part %d has %d runes", i, n)
		}
	}
	for i, p := range parts[:len(parts)-1] {
		if strings.Contains(p, wantNote) {
			t.Errorf("part %d carries the note", i)
		}
	}
}

func TestSpeakableTruncatesFullLastPart(t *testing.T) {
	in := strings.Repeat("a", 600*MaxParts+10)
	parts, truncated := Speakable(in)
	if !truncated || len(parts) != MaxParts {
		t.Fatalf("truncated=%v parts=%d", truncated, len(parts))
	}
	last := parts[len(parts)-1]
	if !strings.HasSuffix(last, wantNote) || runes(last) > MaxPartRunes {
		t.Errorf("last part = %d runes, ends %q", runes(last), last[max(0, len(last)-20):])
	}
}

func TestSpeakableExactlyMaxPartsIsNotTruncated(t *testing.T) {
	in := strings.Repeat("a", 600*MaxParts)
	parts, truncated := Speakable(in)
	if truncated || len(parts) != MaxParts {
		t.Errorf("truncated=%v parts=%d", truncated, len(parts))
	}
}

func TestSpeakableNoAngleBrackets(t *testing.T) {
	inputs := []string{
		"<laugh> <whisper>hello</whisper> <",
		">> a > b < c <<d>>",
		"`<b>` and `a<b>c` and ```\n<x>\n```",
		"[<i>link</i>](<https://x.io/a>) ![<alt>](u)",
		"# <h1>\n- <li>\n> <q>\n| <a> | <b> |\n|---|---|\n| <1> | 2 |",
		"<!-- <laugh> --> <a href=\"x>y\">t</a> <<script>>",
		"<https://example.org/<b>> and <not closed",
		strings.Repeat("<a>x</a> ", 400),
	}
	for _, in := range inputs {
		parts, _ := Speakable(in)
		for i, p := range parts {
			if strings.ContainsAny(p, "<>") {
				t.Errorf("Speakable(%q) part %d keeps an angle bracket: %q", in, i, p)
			}
		}
	}
}

func TestSpeakableClockTimes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"hebrew quarter to", "נפגשים ב-14:45", []string{"נפגשים ב-רבע לשלוש בצהריים"}},
		{"english half past", "at 09:30", []string{"at half past nine in the morning"}},
		{"hebrew minutes past", "הפגישה ב-16:20", []string{"הפגישה ב-ארבע ועשרים אחר הצהריים"}},
		{"english minutes to", "23:40", []string{"twenty to twelve at night"}},
		{"minutes after midnight", "00:05", []string{"five past twelve at night"}},
		{"noon", "12:00", []string{"twelve at noon"}},
		{"hebrew noon", "בשעה 12:00", []string{"בשעה שתים עשרה בצהריים"}},
		{"quarter past", "08:15", []string{"a quarter past eight in the morning"}},
		{"quarter to", "11:45", []string{"a quarter to twelve in the morning"}},
		{"hour at night", "23:00", []string{"eleven at night"}},
		{"utc suffix", "05:20Z", []string{"twenty past five in the morning UTC"}},
		{"utc word", "05:20 UTC", []string{"twenty past five in the morning UTC"}},
		{"seconds dropped", "14:45:30", []string{"a quarter to three in the early afternoon"}},
		{"three digit seconds stay", "1:23:456", []string{"1:23:456"}},
		{"four field number stays", "00:11:22:33", []string{"00:11:22:33"}},
		{"glued pm time", "3:30pm", []string{"half past three in the afternoon"}},
		{"spaced pm time", "3:30 PM", []string{"half past three in the afternoon"}},
		{"am time", "10:30 am", []string{"half past ten in the morning"}},
		{"midnight am", "12:30 AM", []string{"half past twelve at night"}},
		{"noon pm", "12:30 PM", []string{"half past twelve at noon"}},
		{"hebrew quarter past", "בשעה 08:15", []string{"בשעה שמונה ורבע בבוקר"}},
		{"hebrew morning", "בשעה 10:30 AM", []string{"בשעה עשר וחצי בבוקר"}},
		{"hebrew evening", "בשעה 19:30", []string{"בשעה שבע וחצי בערב"}},
		{"hebrew night", "בשעה 03:15", []string{"בשעה שלוש ורבע בלילה"}},
		{"pm evening", "6:30 PM", []string{"half past six in the evening"}},
		{"afternoon boundary", "5:30 PM", []string{"half past five in the afternoon"}},
		{"evening hour", "18:30", []string{"half past six in the evening"}},
		{"hebrew evening hour", "בשעה 18:30", []string{"בשעה שש וחצי בערב"}},
		{"hebrew prefix letter", "ב14:45", []string{"ברבע לשלוש בצהריים"}},
		{"one digit hour", "at 9:05", []string{"at five past nine in the morning"}},
		{"two times", "from 14:45 to 16:20", []string{"from a quarter to three in the early afternoon to twenty past four in the afternoon"}},
		{"ratio stays", "ratio 3:1", []string{"ratio 3:1"}},
		{"long ratio stays", "1:2:3", []string{"1:2:3"}},
		{"version stays", "v10:5", []string{"v10:5"}},
		{"two digit version stays", "v10:50", []string{"v10:50"}},
		{"iso timestamp stays", "2026-12-01T10:30:00Z", []string{"2026-12-01T10:30:00Z"}},
		{"file line stays", "see a.go:12", []string{"see a.go:12"}},
		{"hour out of range stays", "24:00", []string{"24:00"}},
		{"minute out of range stays", "12:60", []string{"12:60"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, truncated := Speakable(c.in)
			if truncated {
				t.Error("truncated = true")
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("Speakable(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
