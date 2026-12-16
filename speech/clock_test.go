package speech

import "testing"

func TestClockSentenceBoundaries(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		hebrew bool
		want   string
	}{
		{"prose colon keeps match", "10:30: standup", false, "half past ten in the morning: standup"},
		{"hebrew prose colon keeps match", "10:30: סטנדאפ", true, "עשר וחצי בבוקר: סטנדאפ"},
		{"hebrew just after half past", "11:32", true, "קצת אחרי אחת עשרה וחצי בבוקר"},
		{"english just after half past", "11:32", false, "just after half past eleven in the morning"},
		{"hebrew exact half past", "11:30", true, "אחת עשרה וחצי בבוקר"},
		{"hebrew just after quarter to, afternoon", "13:47", true, "קצת אחרי רבע לשתיים בצהריים"},
		{"hebrew morning five past", "09:05", true, "תשע וחמישה בבוקר"},
		{"hebrew twenty to, afternoon", "16:40", true, "עשרים לחמש אחר הצהריים"},
		{"hebrew almost twelve at night", "23:58", true, "כמעט שתים עשרה בלילה"},
		{"hebrew noon", "12:00", true, "שתים עשרה בצהריים"},
		{"english noon", "12:00", false, "twelve at noon"},
		{"english five to, evening", "18:55", false, "five to seven in the evening"},
		{"english just after twenty-five past", "13:27", false, "just after twenty-five past one in the early afternoon"},
		{"english almost half past", "13:28", false, "almost half past one in the early afternoon"},
		{"hebrew ten past", "10:10", true, "עשר ועשרה בבוקר"},
		{"hebrew twenty-five past", "10:25", true, "עשר ועשרים וחמישה בבוקר"},
		{"hebrew ten to", "14:50", true, "עשרה לשלוש בצהריים"},
		{"hebrew five to", "14:55", true, "חמישה לשלוש בצהריים"},
		{"english rounds 59 to next hour", "10:59", false, "almost eleven in the morning"},
		{"english AM at 11:58 stays morning", "11:58 AM", false, "almost twelve in the morning"},
		{"english PM noon", "12:00 PM", false, "twelve at noon"},
		{"english UTC keeps suffix", "10:30Z", false, "half past ten in the morning UTC"},
		{"am marker before prose colon", "10:00 AM: kickoff", false, "ten in the morning: kickoff"},
		{"seconds then decimal stays", "10:30:00.5", false, "10:30:00.5"},
		{"decimal after minutes stays", "10:30.5", false, "10:30.5"},
		{"dotted pm marker", "3:30 p.m.", false, "half past three in the afternoon."},
		{"dotted am marker", "10:30 a.m.", false, "half past ten in the morning."},
		{"four field number stays", "00:11:22:33", false, "00:11:22:33"},
		{"three digit seconds stay", "1:23:456", false, "1:23:456"},
		{"10:00 PM at night", "10:00 PM", false, "ten at night"},
		{"22:00 at night", "22:00", false, "ten at night"},
		{"1:00 AM at night", "1:00 AM", false, "one at night"},
		{"01:00 at night", "01:00", false, "one at night"},
		{"11:58 stays morning", "11:58", false, "almost twelve in the morning"},
		{"hebrew 10:00 PM at night", "10:00 PM", true, "עשר בלילה"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := clockSentence(c.in, c.hebrew); got != c.want {
				t.Errorf("clockSentence(%q, %v) = %q, want %q", c.in, c.hebrew, got, c.want)
			}
		})
	}
}
