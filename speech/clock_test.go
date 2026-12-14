package speech

import "testing"

func TestClockSentenceBoundaries(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		hebrew bool
		want   string
	}{
		{"prose colon keeps match", "10:30: standup", false, "half past ten: standup"},
		{"hebrew prose colon keeps match", "10:30: סטנדאפ", true, "עשר וחצי: סטנדאפ"},
		{"am marker before prose colon", "10:00 AM: kickoff", false, "ten in the morning: kickoff"},
		{"seconds then decimal stays", "10:30:00.5", false, "10:30:00.5"},
		{"decimal after minutes stays", "10:30.5", false, "10:30.5"},
		{"dotted pm marker", "3:30 p.m.", false, "half past three in the afternoon."},
		{"dotted am marker", "10:30 a.m.", false, "half past ten in the morning."},
		{"four field number stays", "00:11:22:33", false, "00:11:22:33"},
		{"three digit seconds stay", "1:23:456", false, "1:23:456"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := clockSentence(c.in, c.hebrew); got != c.want {
				t.Errorf("clockSentence(%q, %v) = %q, want %q", c.in, c.hebrew, got, c.want)
			}
		})
	}
}
