package speech

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxPartRunes bounds one part, so every upstream synthesis stays small.
	MaxPartRunes = 600
	// MaxParts bounds a reply to about three minutes of speech.
	MaxParts = 5

	maxSpokenCode  = 40
	codeSkipped    = "Code block skipped."
	truncationNote = "The rest of this reply is in the chat."
)

var (
	fenceRe     = regexp.MustCompile("^\\s{0,3}(```|~~~)")
	headingRe   = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)(?:\s+#+)?\s*$`)
	ruleRe      = regexp.MustCompile(`^\s*(?:(?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$`)
	listRe      = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+(?:\[[ xX]\]\s+)?(.*)$`)
	quoteRe     = regexp.MustCompile(`^\s*(?:>\s?)+`)
	separatorRe = regexp.MustCompile(`^[\s|:-]*-[\s|:-]*$`)

	commentRe  = regexp.MustCompile(`(?s)<!--.*?-->`)
	autolinkRe = regexp.MustCompile(`<(https?://[^\s<>]+)>`)
	imageRe    = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	linkRe     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	codeRe     = regexp.MustCompile("`+([^`]+)`+")
	urlRe      = regexp.MustCompile(`https?://[^\s<>)\]]+`)
	pathRe     = regexp.MustCompile(`[\w.~@+-]*(?:/[\w.~@+-]+){2,}/?`)
	uuidRe     = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	hexRe      = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	tagRe      = regexp.MustCompile(`</?[a-zA-Z][^<>]*>`)
	starsRe    = regexp.MustCompile(`\*+|~~`)
	underRe    = regexp.MustCompile(`(^|\W)_{1,3}([^_\s](?:[^_]*[^_\s])?)_{1,3}($|\W)`)
)

// Speakable reduces markdown to plain sentences a voice can read aloud, cut
// into parts of at most MaxPartRunes runes and at most MaxParts parts.
// truncated reports that the reply was longer and the last part says so.
// No part contains '<' or '>': transcript text must never reach the speech
// model as an inline audio tag. Text with nothing speakable returns no parts.
func Speakable(markdown string) (parts []string, truncated bool) {
	text := strings.Join(blocks(markdown), " ")
	parts = splitParts(text)
	if len(parts) <= MaxParts {
		return parts, false
	}
	parts = parts[:MaxParts]
	parts[MaxParts-1] = withTruncationNote(parts[MaxParts-1])
	return parts, true
}

// blocks walks the markdown line by line and returns its speakable pieces in
// order: one per paragraph, heading, list item, table and code block run.
func blocks(markdown string) []string {
	var (
		out        []string
		para       []string
		afterFence bool
	)
	emit := func(s string) {
		afterFence = false
		if s != "" {
			out = append(out, s)
		}
	}
	flush := func() {
		if len(para) > 0 {
			emit(inline(strings.Join(para, " ")))
			para = nil
		}
	}

	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if m := fenceRe.FindStringSubmatch(line); m != nil {
			flush()
			if !afterFence {
				emit(codeSkipped)
			}
			afterFence = true
			i = endOfFence(lines, i, m[1])
			continue
		}
		if trimmed == "" {
			flush()
			continue
		}
		if rows, end, ok := tableAt(lines, i); ok {
			flush()
			noun := " rows"
			if rows == 1 {
				noun = " row"
			}
			emit("A table with " + strconv.Itoa(rows) + noun + " is in the chat.")
			i = end
			continue
		}
		if m := headingRe.FindStringSubmatch(line); m != nil {
			flush()
			emit(sentence(inline(m[1])))
			continue
		}
		if ruleRe.MatchString(line) {
			flush()
			continue
		}
		if m := listRe.FindStringSubmatch(line); m != nil {
			flush()
			emit(sentence(inline(m[1])))
			continue
		}
		para = append(para, quoteRe.ReplaceAllString(line, ""))
	}
	flush()
	return out
}

// endOfFence returns the index of the line closing the fence opened at start,
// or the last line when it never closes.
func endOfFence(lines []string, start int, marker string) int {
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), marker) {
			return i
		}
	}
	return len(lines) - 1
}

// tableAt reports a GFM table starting at lines[i]: a header row with a pipe
// followed by a separator row. rows counts the body rows; end is the index of
// the table's last line.
func tableAt(lines []string, i int) (rows, end int, ok bool) {
	if i+1 >= len(lines) || !strings.Contains(lines[i], "|") {
		return 0, 0, false
	}
	sep := lines[i+1]
	if !strings.Contains(sep, "|") || !separatorRe.MatchString(sep) {
		return 0, 0, false
	}
	end = i + 1
	for end+1 < len(lines) && strings.Contains(lines[end+1], "|") {
		end++
		rows++
	}
	return rows, end, true
}

// sentence makes a heading or list item stand alone as a spoken sentence.
func sentence(s string) string {
	s = strings.TrimRight(s, " :;,")
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}

// inline turns the markup inside one block into plain words. Constructs that
// hide structure behind punctuation (links, code, urls) are resolved first so
// later rules see only their spoken form, and a clock time is spoken as words
// only once those are gone.
func inline(s string) string {
	s = commentRe.ReplaceAllString(s, " ")
	s = autolinkRe.ReplaceAllString(s, "$1")
	s = imageRe.ReplaceAllStringFunc(s, func(m string) string {
		if alt := strings.TrimSpace(imageRe.FindStringSubmatch(m)[1]); alt != "" {
			return alt
		}
		return "image"
	})
	s = linkRe.ReplaceAllString(s, "$1")
	s = codeRe.ReplaceAllStringFunc(s, func(m string) string {
		code := strings.TrimSpace(codeRe.FindStringSubmatch(m)[1])
		if utf8.RuneCountInString(code) <= maxSpokenCode {
			return code
		}
		return "some code"
	})
	s = urlRe.ReplaceAllStringFunc(s, spokenURL)
	s = pathRe.ReplaceAllStringFunc(s, lastSegment)
	s = speakClocks(s)
	s = uuidRe.ReplaceAllString(s, "an id")
	s = hexRe.ReplaceAllStringFunc(s, func(m string) string {
		if strings.IndexFunc(m, unicode.IsDigit) >= 0 && strings.IndexFunc(m, unicode.IsLetter) >= 0 {
			return "a hash"
		}
		return m
	})
	s = tagRe.ReplaceAllString(s, " ")
	s = starsRe.ReplaceAllString(s, "")
	for range 2 {
		s = underRe.ReplaceAllString(s, "$1$2$3")
	}
	s = strings.NewReplacer("<", "", ">", "", "`", "").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func spokenURL(m string) string {
	body := strings.TrimRight(m, ".,;:!?'\"")
	tail := m[len(body):]
	u, err := url.Parse(body)
	if err != nil || u.Hostname() == "" {
		return "a link" + tail
	}
	return "a link to " + u.Hostname() + tail
}

func lastSegment(m string) string {
	segs := strings.Split(strings.TrimRight(m, "/"), "/")
	return segs[len(segs)-1]
}

// splitParts packs whole sentences into parts of at most MaxPartRunes runes.
// A sentence that cannot fit alone is hard-split.
func splitParts(text string) []string {
	var (
		parts []string
		cur   string
	)
	for _, s := range sentences(text) {
		if cur != "" && utf8.RuneCountInString(cur)+1+utf8.RuneCountInString(s) <= MaxPartRunes {
			cur += " " + s
			continue
		}
		if cur != "" {
			parts = append(parts, cur)
		}
		r := []rune(s)
		for len(r) > MaxPartRunes {
			var head []rune
			head, r = cutAt(r, MaxPartRunes)
			parts = append(parts, string(head))
		}
		cur = string(r)
	}
	if cur != "" {
		parts = append(parts, cur)
	}
	return parts
}

// sentences cuts text after each '.', '!' or '?' that ends a word.
func sentences(text string) []string {
	var out []string
	r := []rune(text)
	start := 0
	for i, c := range r {
		if (c != '.' && c != '!' && c != '?') || (i+1 < len(r) && !unicode.IsSpace(r[i+1])) {
			continue
		}
		if s := strings.TrimSpace(string(r[start : i+1])); s != "" {
			out = append(out, s)
		}
		start = i + 1
	}
	if s := strings.TrimSpace(string(r[start:])); s != "" {
		out = append(out, s)
	}
	return out
}

// cutAt splits r into a head of at most limit runes and the rest. It cuts at
// the last whitespace within the bound, or exactly at the bound when there is
// none; the whitespace it cuts at is dropped.
func cutAt(r []rune, limit int) (head, rest []rune) {
	if len(r) <= limit {
		return r, nil
	}
	for i := limit; i > 0; i-- {
		if unicode.IsSpace(r[i]) {
			return r[:i], []rune(strings.TrimLeftFunc(string(r[i:]), unicode.IsSpace))
		}
	}
	return r[:limit], r[limit:]
}

// withTruncationNote appends the closing note, trimming the part to make room.
func withTruncationNote(part string) string {
	room := MaxPartRunes - utf8.RuneCountInString(truncationNote) - 1
	head, _ := cutAt([]rune(part), room)
	return strings.TrimSpace(string(head)) + " " + truncationNote
}
