/** Energy-based end-of-turn detection for hands-free conversation: fed one
 *  microphone level (RMS of a frame, 0..1) at a time, it tells when the owner
 *  started speaking and when they have been quiet long enough to end the turn.
 *  The noise floor adapts, so steady car or road noise is not taken as speech;
 *  background talk it cannot separate from the owner's voice is a known limit. */

/** Frames before this only seed the floor; a floor carried from the previous turn skips it. */
export const CALIBRATE_MS = 300
/** Voiced (and loud) for this long, dips under `DIP_MS` allowed, before a turn counts as speech: a click or a bump is shorter. */
export const MIN_SPEECH_MS = 250
/** Speech starts above `floor * ON_RATIO` and counts as quiet again below `floor * OFF_RATIO`. */
export const ON_RATIO = 3
export const OFF_RATIO = 2
/** Below this RMS nothing is speech however quiet the room, so a silent floor cannot make a breath a turn. */
export const MIN_LEVEL = 0.01
/** Loud without a single dip for this long is a new steady noise (a window opened), not speech: the floor moves up to it. */
export const RESEAT_MS = 6000
/** The same for frames that look voiced (`voiced === true`; an unknown spectrum keeps the plain bound): a long sentence on a
 *  phone mic that levels speech has no dips either, so only a bound beyond any sentence (a steady tone the spectrum takes for
 *  a voice) reseats the floor, never mid-sentence. The same bound applies to voiced frames that stay between the end and
 *  start levels without a louder or quieter frame. */
export const VOICED_RESEAT_MS = 20000
/** The floor follows quieter frames at once and louder ones slowly: about 2 s before speech, 6 s within a turn.
 *  Voiced frames within a turn never pull it up: that is the owner talking, and a floor that creeps up to
 *  the speech level counts the rest of the sentence as quiet. */
const RISE_MS = 2000
const RISE_IN_TURN_MS = 6000
const FALL = 0.5
/** A frame after a stall (a throttled timer) counts for no more than this, so one late frame is not a long speech. */
const MAX_FRAME_MS = 100
/** Voiced time carries over a dip this short (the gap between two words); a longer one starts the count again. */
const DIP_MS = 300

export type TurnEvent = 'quiet' | 'speech' | 'end'

export interface TurnDetector {
  /** `voiced` is whether the frame's spectrum looks like a voice; undefined (unknown) counts as voiced. */
  push(level: number, atMs: number, voiced?: boolean): TurnEvent
  /** The noise floor, to carry into the next turn of the same conversation; undefined while calibrating. */
  floor(): number | undefined
  /** Speech has been heard in this turn. */
  heard(): boolean
  /** How long voiced speech has been heard in this turn, for judging a transcript of it. */
  voiceMs(): number
}

export function createTurnDetector(opts: { endSilenceMs: number; floor?: number; onRatio?: number; minSpeechMs?: number; fall?: number; minLevel?: number }): TurnDetector {
  const onRatio = opts.onRatio ?? ON_RATIO
  const minSpeechMs = opts.minSpeechMs ?? MIN_SPEECH_MS
  const fall = opts.fall ?? FALL
  const minLevel = opts.minLevel ?? MIN_LEVEL
  let floor = opts.floor
  let calibrated = opts.floor !== undefined
  let calibration = 0
  let frames = 0
  let start: number | undefined
  let last = 0
  let loudSince: number | undefined
  let quietSince: number | undefined
  let heard = false
  let voicedMs = 0
  let dipSince: number | undefined
  let holdSince: number | undefined

  const follow = (level: number, dt: number, rise: boolean) => {
    if (floor === undefined) return
    if (level < floor) {
      floor += (level - floor) * fall
      return
    }
    if (!rise) return
    floor += (level - floor) * (1 - Math.exp(-dt / (heard ? RISE_IN_TURN_MS : RISE_MS)))
  }

  const push = (level: number, at: number, voiced?: boolean): TurnEvent => {
    start ??= at
    const dt = Math.max(0, at - last)
    last = at
    if (!calibrated) {
      calibration += level
      frames++
      floor = calibration / frames
      if (at - start >= CALIBRATE_MS) calibrated = true
      return 'quiet'
    }
    const f = floor ?? 0
    const on = Math.max(f * onRatio, minLevel)
    const off = Math.max(f * OFF_RATIO, minLevel)
    // Inside a turn only voice holds it open: noise, however loud, counts as quiet.
    const nonVoice = heard && voiced === false
    if (level >= on && !nonVoice) {
      loudSince ??= at
      quietSince = undefined
      dipSince = undefined
      holdSince = undefined
      if (voiced !== false) voicedMs += Math.min(dt, MAX_FRAME_MS)
      if (at - loudSince >= (voiced === true ? VOICED_RESEAT_MS : RESEAT_MS)) {
        floor = level
        loudSince = undefined
        return heard ? 'speech' : 'quiet'
      }
      if (!heard && voicedMs >= minSpeechMs) heard = true
      return heard ? 'speech' : 'quiet'
    }
    loudSince = undefined
    follow(level, dt, !(heard && voiced === true))
    if (!heard) {
      dipSince ??= at
      if (at - dipSince >= DIP_MS) voicedMs = 0
      return 'quiet'
    }
    if (level >= off && !nonVoice) {
      quietSince = undefined
      if (voiced !== false) voicedMs += Math.min(dt, MAX_FRAME_MS)
      // Voiced frames here never raise the floor (it is the owner talking), so a steady one would hold the turn open for good.
      if (voiced !== true) return 'speech'
      holdSince ??= at
      if (at - holdSince < VOICED_RESEAT_MS) return 'speech'
      floor = level
      holdSince = undefined
      return 'speech'
    }
    holdSince = undefined
    quietSince ??= at
    return at - quietSince >= opts.endSilenceMs ? 'end' : 'speech'
  }

  return { push, floor: () => (calibrated ? floor : undefined), heard: () => heard, voiceMs: () => voicedMs }
}
