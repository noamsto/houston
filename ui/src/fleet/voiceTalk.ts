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

/** How long the owner must be quiet after speaking before hands-free conversation ends the turn. */
export const SILENCE_CHOICES_MS = [1500, 2000, 3000] as const
const DEFAULT_SILENCE_MS = 2000
const SILENCE_KEY = 'houston-conversation-silence-ms'

export function loadConversationSilence(): number {
  try {
    const stored = Number(localStorage.getItem(SILENCE_KEY))
    return (SILENCE_CHOICES_MS as readonly number[]).includes(stored) ? stored : DEFAULT_SILENCE_MS
  } catch {
    return DEFAULT_SILENCE_MS
  }
}

/** The choice after `ms`, wrapping round, saved for the next conversation on this device. */
export function nextConversationSilence(ms: number): number {
  const i = (SILENCE_CHOICES_MS as readonly number[]).indexOf(ms)
  const next = SILENCE_CHOICES_MS[(i + 1) % SILENCE_CHOICES_MS.length]
  try {
    localStorage.setItem(SILENCE_KEY, String(next))
  } catch {
    // ignore
  }
  return next
}
