package speech

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// clockRe finds a clock time: 1-2 hour digits, exactly 2 minute digits, an
// optional seconds field that is dropped, and an optional marker (Z, UTC, AM,
// PM, also dotted: a.m., p.m.). The guards keep it off a longer number
// ("123:45"), a ratio ("3:1"), a file:line reference ("a.go:12") and a token
// whose letters belong to its digits ("v10:50"); the leading one captures the
// character before the time, which the rewrite puts back. Only Latin letters
// are excluded, so a Hebrew prefix still attaches ("ב14:45" speaks as
// "ברבע לשלוש").
var clockRe = regexp.MustCompile(`(?i)(^|[^\p{Latin}\p{N}:])(\d{1,2}):(\d{2})(?::\d{2})?(?:\s?(Z|UTC|[AP]\.?M\.?))?\b`)

var (
	hebrewUnits  = [...]string{"", "אחת", "שתיים", "שלוש", "ארבע", "חמש", "שש", "שבע", "שמונה", "תשע", "עשר"}
	englishUnits = [...]string{"", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
		"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
)

// speakClocks rewrites each clock time in s into the words a person says for
// it. A sentence holding any Hebrew letter is spoken in Hebrew, anything else
// in English.
func speakClocks(s string) string {
	if !strings.Contains(s, ":") {
		return s
	}
	var b strings.Builder
	for i, sent := range sentences(s) {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(clockSentence(sent, isHebrew(sent)))
	}
	return b.String()
}

// isHebrew reports whether s holds any Hebrew letter.
func isHebrew(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Hebrew, r) }) >= 0
}

// clockSentence rewrites the clock times in one sentence.
func clockSentence(s string, hebrew bool) string {
	matches := clockRe.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		hours, minutes, ok := clockFields(s, m)
		if !ok || followsNumber(s, m[1]) {
			continue
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(s[m[2]:m[3]])
		b.WriteString(clockWords(hours, minutes, marker(s, m), hebrew))
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// clockFields reads the hour and minute groups of a match and rejects values
// that are not a clock time.
func clockFields(s string, m []int) (hours, minutes int, ok bool) {
	hours, err := strconv.Atoi(s[m[4]:m[5]])
	if err != nil {
		return 0, 0, false
	}
	minutes, err = strconv.Atoi(s[m[6]:m[7]])
	if err != nil || hours > 23 || minutes > 59 {
		return 0, 0, false
	}
	return hours, minutes, true
}

// followsNumber reports whether a match runs on into a longer number: a ':'
// or '.' followed by a digit ("00:11:22:33", "10:30:00.5"). A prose colon
// ("10:30: standup") or a full stop keeps the match.
func followsNumber(s string, end int) bool {
	return end+1 < len(s) && (s[end] == ':' || s[end] == '.') && s[end+1] >= '0' && s[end+1] <= '9'
}

// marker is the match's marker in upper case, or "" when it has none.
func marker(s string, m []int) string {
	if m[8] < 0 {
		return ""
	}
	return strings.ToUpper(strings.ReplaceAll(s[m[8]:m[9]], ".", ""))
}

// clockWords spells one time in 12-hour words. A Z/UTC marker is spoken as
// "UTC"; an AM/PM marker names the half of the day itself, and otherwise a
// period word is added only for the 24-hour hours that make it clear (13-23
// and 0-5).
func clockWords(hours, minutes int, meridian string, hebrew bool) string {
	this := hours % 12
	if this == 0 {
		this = 12
	}
	next := this + 1
	if next > 12 {
		next = 1
	}

	var phrase string
	switch {
	case minutes == 0:
		phrase = count(this, hebrew)
	case minutes == 15:
		if hebrew {
			phrase = count(this, hebrew) + " ורבע"
		} else {
			phrase = "a quarter past " + count(this, hebrew)
		}
	case minutes == 30:
		if hebrew {
			phrase = count(this, hebrew) + " וחצי"
		} else {
			phrase = "half past " + count(this, hebrew)
		}
	case minutes == 45:
		if hebrew {
			phrase = "רבע ל" + count(next, hebrew)
		} else {
			phrase = "a quarter to " + count(next, hebrew)
		}
	case minutes < 30:
		if hebrew {
			phrase = count(this, hebrew) + " ו" + count(minutes, hebrew)
		} else {
			phrase = count(minutes, hebrew) + " past " + count(this, hebrew)
		}
	default:
		left := 60 - minutes
		if hebrew {
			phrase = count(left, hebrew) + " ל" + count(next, hebrew)
		} else {
			phrase = count(left, hebrew) + " to " + count(next, hebrew)
		}
	}
	if period := clockPeriod(hours, meridian, hebrew); period != "" {
		phrase += " " + period
	}
	if meridian == "Z" || meridian == "UTC" {
		phrase += " UTC"
	}
	return phrase
}

// clockPeriod names the half of the day, from an AM/PM marker when there is
// one and from the 24-hour hour otherwise. It returns "" for the hours a
// period word would only make ambiguous.
func clockPeriod(hours int, meridian string, hebrew bool) string {
	switch meridian {
	case "AM":
		if hours == 12 {
			return night(hebrew)
		}
		return morning(hebrew)
	case "PM":
		if hours%12 <= 5 {
			return afternoon(hebrew)
		}
		return evening(hebrew)
	}
	switch {
	case hours >= 13 && hours <= 17:
		return afternoon(hebrew)
	case hours >= 18 && hours <= 21:
		return evening(hebrew)
	case hours >= 22 || hours <= 5:
		return night(hebrew)
	}
	return ""
}

func morning(hebrew bool) string {
	if hebrew {
		return "בבוקר"
	}
	return "in the morning"
}

func afternoon(hebrew bool) string {
	if hebrew {
		return "אחר הצהריים"
	}
	return "in the afternoon"
}

func evening(hebrew bool) string {
	if hebrew {
		return "בערב"
	}
	return "in the evening"
}

func night(hebrew bool) string {
	if hebrew {
		return "בלילה"
	}
	return "at night"
}

// count spells a number of hours or minutes, 1 through 29.
func count(n int, hebrew bool) string {
	if hebrew {
		return hebrewCount(n)
	}
	return englishCount(n)
}

// hebrewCount spells 1-29 in the feminine count a clock uses.
func hebrewCount(n int) string {
	switch {
	case n <= 10:
		return hebrewUnits[n]
	case n == 11:
		return "אחת עשרה"
	case n == 12:
		return "שתים עשרה"
	case n < 20:
		return hebrewUnits[n-10] + " עשרה"
	case n == 20:
		return "עשרים"
	default:
		return "עשרים ו" + hebrewUnits[n-20]
	}
}

// englishCount spells 1-29.
func englishCount(n int) string {
	if n <= 19 {
		return englishUnits[n]
	}
	if n == 20 {
		return "twenty"
	}
	return "twenty-" + englishUnits[n-20]
}
