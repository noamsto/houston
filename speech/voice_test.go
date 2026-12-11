package speech

import "testing"

func TestVoiceGender(t *testing.T) {
	cases := map[string]string{
		"Sulafat": "f",
		"sulafat": "f",
		"SULAFAT": "f",
		"Puck":    "m",
		"":        "",
		"Nobody":  "",
	}
	for voice, want := range cases {
		if got := VoiceGender(voice); got != want {
			t.Errorf("VoiceGender(%q) = %q, want %q", voice, got, want)
		}
	}
}
