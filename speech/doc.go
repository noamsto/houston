// Package speech turns chat replies into speech and speech into text through
// Gemini: it reduces markdown to speakable sentences, synthesises them into
// WAV clips behind a bounded on-disk cache, and transcribes dictated audio.
// It imports only the standard library (enforced by boundary_test.go), so it
// can be reused without the rest of houston.
package speech
