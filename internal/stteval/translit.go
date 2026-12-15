package stteval

import (
	"slices"
	"strings"
)

// translitVariants maps each vocabulary term used in DefaultPrompts to the
// normalized Hebrew-letter spellings a transcriber plausibly writes for it.
// Variants are space-separated token sequences as NormalizeHebrew yields them.
var translitVariants = map[string][]string{
	"PR":       {"פי אר", "פיאר", "פי איי"},
	"worker":   {"וורקר", "ורקר", "וורקרים"},
	"merge":    {"מרג", "מרז", "מרג׳", "מרגי", "מירג"},
	"CI":       {"סי איי", "סיאיי", "סי אי", "סיי איי"},
	"tmux":     {"טי מקס", "טימקס", "טמוקס", "טי מאקס", "טיי מקס"},
	"Houston":  {"יוסטון", "וסטון", "אוסטון", "יוסטן"},
	"branch":   {"בראנץ", "ברנץ", "בראנץ׳", "בראנש"},
	"rebase":   {"ריבייס", "רביס", "ריביס", "ריבייז", "רי בייס"},
	"main":     {"מיין", "מאין", "מיין׳"},
	"diff":     {"דיף", "דיפ", "דיפף"},
	"commit":   {"קומיט", "קומיית", "קמיט", "קומט"},
	"review":   {"ריוויו", "רוויו", "ריביו", "ריוביו", "רי ויו"},
	"worktree": {"וורקטרי", "ורקטרי", "וורק טרי", "ורק טרי", "וורקטרי׳", "וורק טרה"},
	"logs":     {"לוגס", "לוגים", "לוג", "לוגז"},
	"deploy":   {"דיפלוי", "דפלוי", "דיפלוי׳", "דיפלוים"},
	"NixOS":    {"ניקס או אס", "ניקסאוס", "ניקס אוס", "נקס או אס", "ניקסOS"},
	"flake":    {"פלייק", "פלאק", "פלק", "פלייק׳"},
}

// translitPrefixes are single-letter Hebrew clitics that attach to a following
// word (the, in, to, and, that, from, like).
const translitPrefixes = "הבלושמכ"

// TolerantNormalize normalizes hyp and rewrites Hebrew-letter spellings of the
// vocabulary terms back to the Latin term, so a correct transliteration counts
// as a match. A leading clitic (ה, ב, ל, ...) is split off and kept.
func TolerantNormalize(hyp string) string {
	tokens := strings.Fields(NormalizeHebrew(hyp))

	type entry struct {
		term string
		seq  []string
	}
	var entries []entry
	for term, variants := range translitVariants {
		for _, v := range variants {
			if seq := strings.Fields(NormalizeHebrew(v)); len(seq) > 0 {
				entries = append(entries, entry{strings.ToLower(term), seq})
			}
		}
	}
	// Longest sequences first so "פי אר" wins over a shorter overlap; the full
	// tiebreak keeps the result independent of map iteration order.
	slices.SortFunc(entries, func(a, b entry) int {
		if d := len(b.seq) - len(a.seq); d != 0 {
			return d
		}
		if d := strings.Compare(a.term, b.term); d != 0 {
			return d
		}
		return slices.Compare(a.seq, b.seq)
	})

	var out []string
	for i := 0; i < len(tokens); {
		matched := false
		for _, e := range entries {
			if n, prefix, ok := matchSeq(tokens[i:], e.seq); ok {
				if prefix != "" {
					out = append(out, prefix)
				}
				out = append(out, e.term)
				i += n
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, tokens[i])
			i++
		}
	}
	return strings.Join(out, " ")
}

// matchSeq reports whether tokens starts with seq, optionally with a clitic
// letter glued to the first token, returning tokens consumed and the clitic.
func matchSeq(tokens, seq []string) (n int, prefix string, ok bool) {
	if len(tokens) < len(seq) {
		return 0, "", false
	}
	first := tokens[0]
	rest := tokens[1:len(seq)]
	if !slices.Equal(rest, seq[1:]) {
		return 0, "", false
	}
	if first == seq[0] {
		return len(seq), "", true
	}
	r := []rune(first)
	for k := 1; k <= 2 && k < len(r); k++ {
		if !strings.ContainsRune(translitPrefixes, r[k-1]) {
			break
		}
		if string(r[k:]) == seq[0] {
			return len(seq), string(r[:k]), true
		}
	}
	return 0, "", false
}

// CERTolerant is CER with correct transliterations of vocabulary terms in hyp
// treated as the Latin term.
func CERTolerant(ref, hyp string) (edits, refLen int) {
	nr := []rune(NormalizeHebrew(ref))
	nh := []rune(TolerantNormalize(hyp))
	return EditDistance(nr, nh), len(nr)
}
