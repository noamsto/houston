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
	// hebrewMinutes holds the colloquial masculine minute words a clock uses
	// after the hour ("שתיים וחמישה", "עשרים לשתיים").
	hebrewMinutes = map[int]string{5: "חמישה", 10: "עשרה", 20: "עשרים", 25: "עשרים וחמישה"}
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

// clockWords spells one time the way a person says it: rounded to the nearest
// five-minute mark, with "just after" or "almost" when it was not exact. A
// Z/UTC marker is spoken as "UTC"; an AM/PM marker names the half of the day
// itself, and otherwise the 24-hour hour does.
func clockWords(hours, minutes int, meridian string, hebrew bool) string {
	total := hours*60 + minutes
	raw := (total + 2) / 5 * 5
	spoken := raw % (24 * 60) / 60
	rm := raw % 60

	phrase := clockPhrase(hour12(spoken), hour12(spoken+1), rm, hebrew)
	if raw != total {
		phrase = approx(raw > total || rm > 30, hebrew) + phrase
	}
	phrase += " " + clockPeriod(hours, spoken, meridian, hebrew)
	if meridian == "Z" || meridian == "UTC" {
		phrase += " UTC"
	}
	return phrase
}

// approx is the prefix for a time that was rounded. "to" marks read as
// "almost" even when the time is past them, since "just after a quarter to"
// is not how anyone says it.
func approx(almost, hebrew bool) string {
	switch {
	case almost && hebrew:
		return "כמעט "
	case almost:
		return "almost "
	case hebrew:
		return "קצת אחרי "
	}
	return "just after "
}

// clockPhrase spells a five-minute mark: "this" is the hour just passed and
// "next" the one after it.
func clockPhrase(this, next, minute int, hebrew bool) string {
	switch minute {
	case 0:
		return count(this, hebrew)
	case 15:
		if hebrew {
			return count(this, hebrew) + " ורבע"
		}
		return "a quarter past " + count(this, hebrew)
	case 30:
		if hebrew {
			return count(this, hebrew) + " וחצי"
		}
		return "half past " + count(this, hebrew)
	case 45:
		if hebrew {
			return "רבע ל" + count(next, hebrew)
		}
		return "a quarter to " + count(next, hebrew)
	case 35:
		if hebrew {
			return count(this, hebrew) + " שלושים וחמש"
		}
		return count(this, hebrew) + " thirty-five"
	case 5, 10, 20, 25:
		if hebrew {
			return count(this, hebrew) + " ו" + hebrewMinutes[minute]
		}
		return englishCount(minute) + " past " + count(this, hebrew)
	}
	left := 60 - minute
	if hebrew {
		return hebrewMinutes[left] + " ל" + count(next, hebrew)
	}
	return englishCount(left) + " to " + count(next, hebrew)
}

// clockPeriod names the half of the day, from an AM/PM marker when there is
// one and from the spoken 24-hour hour otherwise. hours is the time as written
// and spoken the rounded hour, so "11:58 AM" stays in the morning.
func clockPeriod(hours, spoken int, meridian string, hebrew bool) string {
	switch meridian {
	case "AM":
		if hours == 12 {
			return night(hebrew)
		}
		return morning(hebrew)
	case "PM":
		if hours == 12 {
			return noon(spoken, hebrew)
		}
		if hours%12 <= 5 {
			return afternoon(hebrew)
		}
		return evening(hebrew)
	}
	switch {
	case spoken < 5 || spoken >= 22:
		return night(hebrew)
	case spoken < 12:
		return morning(hebrew)
	case spoken < 15:
		return noon(spoken, hebrew)
	case spoken < 18:
		return afternoon(hebrew)
	}
	return evening(hebrew)
}

// hour12 is the 12-hour clock hour for a 24-hour one.
func hour12(h int) int {
	if h%12 == 0 {
		return 12
	}
	return h % 12
}

func morning(hebrew bool) string {
	if hebrew {
		return "בבוקר"
	}
	return "in the morning"
}

func noon(spoken int, hebrew bool) string {
	if hebrew {
		return "בצהריים"
	}
	if spoken == 12 {
		return "at noon"
	}
	return "in the early afternoon"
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
