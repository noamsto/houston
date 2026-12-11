import type { VoiceGender } from '../api/speech'

export type { VoiceGender }

/** Reading pace the grace countdown assumes, in words per second. */
const WORDS_PER_SECOND = 4
export const MIN_GRACE_SECONDS = 3
export const MAX_GRACE_SECONDS = 7

/** Seconds a transcript waits before it sends: a long dictation gets longer to
 *  read back, never under 3 s and never over 7 s (Hold is there for longer). */
export function graceSeconds(text: string): number {
  const words = text.trim().split(/\s+/).filter(Boolean).length
  return Math.min(MAX_GRACE_SECONDS, Math.max(MIN_GRACE_SECONDS, Math.ceil(words / WORDS_PER_SECOND)))
}

/** Marks every message sent from Talk, so the agent knows the owner is
 *  listening and answers in a speakable style. One marker, so another voice
 *  mode (driving) can send its own. */
export const VOICE_MARK = 'voice'

/** `[voice] `, `[voice f] `, `[voice:driving] `, `[voice:driving m] `; the
 *  gender rides along when the narrator voice knows it (Hebrew needs it). */
export function voicePrefix(gender: VoiceGender | null, mode?: string): string {
  const mark = mode ? `${VOICE_MARK}:${mode}` : VOICE_MARK
  return `[${mark}${gender ? ` ${gender}` : ''}] `
}

/** The text a Talk-sent message actually delivers: the marker, then the transcript. */
export function markVoice(text: string, gender: VoiceGender | null, mode?: string): string {
  return voicePrefix(gender, mode) + text
}
