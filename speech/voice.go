package speech

import "strings"

// VoiceGender reports the grammatical gender a Gemini prebuilt voice sounds
// like: "f", "m", or "" for a voice this table does not name. The voice name
// is matched case-insensitively.
//
// Talk stamps a dictated message with it (`[voice f] `) so the agent can pick
// feminine or masculine self-reference, which Hebrew needs and English does not.
func VoiceGender(voice string) string {
	return voiceGenders[strings.ToLower(voice)]
}

// voiceGenders holds houston's own list of the Gemini prebuilt voices it knows
// the gender of, not Gemini's catalogue: -gemini-tts-voice-gender overrides
// the lookup, and a voice outside the table stays unknown.
var voiceGenders = map[string]string{
	"sulafat":   "f",
	"kore":      "f",
	"leda":      "f",
	"aoede":     "f",
	"zephyr":    "f",
	"puck":      "m",
	"charon":    "m",
	"fenrir":    "m",
	"orus":      "m",
	"enceladus": "m",
	"iapetus":   "m",
}
