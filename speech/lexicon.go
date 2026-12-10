package speech

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Terms are ASCII. Longest term first, so NixOS wins over nix.
type entry struct {
	term   string
	spoken string
}

// Lexicon rewrites known terms in spoken text. A nil Lexicon applies the
// built-in table.
type Lexicon struct {
	entries []entry
}

var builtinLexicon = func() Lexicon {
	l := Lexicon{entries: []entry{
		{"tp-g6", "tee pee gee six"},
		{"tmux", "tee mux"},
		{"nix", "nicks"},
		{"NixOS", "nicks O S"},
		{"halo", "hay-low"},
		{"mbp", "M B P"},
		{"PR", "P R"},
		{"CI", "C I"},
		{"repo", "reepo"},
	}}
	l.order()
	return l
}()

func (l Lexicon) clone() *Lexicon {
	cp := &Lexicon{entries: make([]entry, len(l.entries))}
	copy(cp.entries, l.entries)
	return cp
}

func (l *Lexicon) order() {
	sort.SliceStable(l.entries, func(i, j int) bool {
		return len(l.entries[i].term) > len(l.entries[j].term)
	})
}

func (l *Lexicon) upsert(term, spoken string) {
	for i, e := range l.entries {
		if strings.EqualFold(e.term, term) {
			l.entries[i] = entry{term: term, spoken: spoken}
			l.order()
			return
		}
	}
	l.entries = append(l.entries, entry{term: term, spoken: spoken})
	l.order()
}

// LoadPronunciations reads `term = spoken` lines over the built-in table.
// An empty path returns that table and does not read a file.
func LoadPronunciations(path string) (*Lexicon, error) {
	l := builtinLexicon.clone()
	if path == "" {
		return l, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: the operator names the pronunciations file
	if err != nil {
		return nil, err
	}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		term, spoken, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("pronunciations file %s:%d: missing '='", path, i+1)
		}
		term = strings.TrimSpace(term)
		spoken = strings.TrimSpace(spoken)
		if term == "" {
			return nil, fmt.Errorf("pronunciations file %s:%d: empty term", path, i+1)
		}
		if spoken == "" {
			return nil, fmt.Errorf("pronunciations file %s:%d: empty spoken form", path, i+1)
		}
		l.upsert(term, spoken)
	}
	return l, nil
}

// tokenEdge reports whether r may sit against a matched term. A letter,
// digit, underscore, or slash binds the term into a larger word or path.
func tokenEdge(r rune) bool {
	if r == '/' || r == '_' {
		return false
	}
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

// Apply rewrites whole tokens. Spoken spellings are not scanned again.
func (l *Lexicon) Apply(s string) string {
	if l == nil {
		l = &builtinLexicon
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if spoken, n, ok := l.matchAt(s, i); ok {
			b.WriteString(spoken)
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

func (l *Lexicon) matchAt(s string, i int) (string, int, bool) {
	if i > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:i])
		if !tokenEdge(r) {
			return "", 0, false
		}
	}
	for _, e := range l.entries {
		n := len(e.term)
		if n == 0 || i+n > len(s) || !strings.EqualFold(s[i:i+n], e.term) {
			continue
		}
		if i+n < len(s) {
			r, _ := utf8.DecodeRuneInString(s[i+n:])
			if !tokenEdge(r) {
				continue
			}
		}
		return e.spoken, n, true
	}
	return "", 0, false
}
