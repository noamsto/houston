/** Drops what a speech-to-text backend invents for a clip that held noise or a breath. */

/** Below this much detected voice, a transcript of fewer than MIN_WORDS words is not trusted. */
export const MIN_VOICE_MS = 600
export const MIN_WORDS = 2

// Phrases transcription models are known to emit for silence or noise, compared whole after
// normalising: a real sentence that merely contains one is kept.
const HALLUCINATIONS = new Set([
  'תודה',
  'תודה רבה',
  'תודה על הצפייה',
  'תודה שצפיתם',
  'thank you',
  'thank you very much',
  'thank you for watching',
  'thanks',
  'thanks for watching',
  'thanks for listening',
  'you',
  'bye',
  'bye bye',
])

const normalize = (text: string) =>
  text
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s]/gu, ' ')
    .replace(/\s+/g, ' ')
    .trim()

/** Whether a conversation turn's transcript should be dropped unsent. `voiceMs` is how long the
 *  turn's audio actually sounded like a voice. */
export function isNoiseTranscript(text: string, voiceMs: number): boolean {
  const t = normalize(text)
  if (t === '') return true
  if (HALLUCINATIONS.has(t)) return true
  return t.split(' ').length < MIN_WORDS && voiceMs < MIN_VOICE_MS
}
