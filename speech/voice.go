package speech

// VoiceGender reports the grammatical gender a Gemini prebuilt voice sounds
// like: "f", "m", or "" for a voice this table does not name.
//
// Talk stamps a dictated message with it (`[voice f] `) so the agent can pick
// feminine or masculine self-reference, which Hebrew needs and English does not.
func VoiceGender(voice string) string {
	return voiceGenders[voice]
}

// voiceGenders holds the Gemini prebuilt voices houston documents. A voice
// outside the table leaves the gender unknown; -gemini-tts-voice-gender
// overrides the lookup either way.
var voiceGenders = map[string]string{
	"Sulafat":   "f",
	"Kore":      "f",
	"Leda":      "f",
	"Aoede":     "f",
	"Zephyr":    "f",
	"Puck":      "m",
	"Charon":    "m",
	"Fenrir":    "m",
	"Orus":      "m",
	"Enceladus": "m",
	"Iapetus":   "m",
}
