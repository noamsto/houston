import { acquireMic, stopOwnMic } from './micSession'
import { watchMicLevel } from './micLevel'
import { createTurnDetector } from './turnDetector'

/** Speech must be this many times the playback's own level: the reply leaking back through the
 *  speaker (what echo cancellation does not remove) is steady, the owner's voice is louder than it. */
export const BARGE_ON_RATIO = 4
/** Loud this long without a dip: longer than a turn's 150 ms, so a cough, a bump or a clip's own
 *  peak is not a barge-in; a word the owner means is longer. */
export const BARGE_MIN_SPEECH_MS = 400

/** The baseline falls this slowly (per frame), so the pauses of the reply's own speech do not
 *  drop it to the room's silence and let the echo of the next word count as the owner. */
export const BARGE_FALL = 0.01
/** Below this nothing counts, however quiet the baseline looked. */
export const BARGE_MIN_LEVEL = 0.02

/** Pending (nothing playing): frames this soon after arming are ignored, so the tail of a clip that
 *  just ended, or the owner's own send tone, is not taken for speech. */
export const BARGE_SETTLE_MS = 600

export interface BargeOptions {
  /** The room's noise floor, carried from the conversation's own turns, for when nothing plays and
   *  there is no playback to calibrate on (calibrating on silence would make any noise speech). */
  floor?: number
  /** Ignore the first frames after arming for this long. */
  settleMs?: number
}

export interface BargeSink {
  /** The owner began speaking over the reply; the watcher has already stopped itself. */
  onSpeech(): void
}

/** Listens for the owner's voice while a reply is read aloud. It meters an echo-cancelled microphone
 *  stream (the conversation's own, when one is held), never records it (nothing is recorded), and calibrates on the playback
 *  itself, or starts from `opts.floor` (the room) when nothing plays yet. A browser or device that cannot do this just never fires. Returns the stop function. */
export function watchBargeIn(sink: BargeSink, opts: BargeOptions = {}): () => void {
  let stopped = false
  let stopMeter: (() => void) | null = null
  let stream: MediaStream | null = null
  const stop = () => {
    stopped = true
    stopMeter?.()
    stopMeter = null
    if (stream) stopOwnMic(stream)
    stream = null
  }
  void (async () => {
    let s: MediaStream
    try {
      s = await acquireMic(true)
    } catch {
      return
    }
    if (stopped) {
      stopOwnMic(s)
      return
    }
    stream = s
    const detector = createTurnDetector({ endSilenceMs: Infinity, floor: opts.floor, onRatio: BARGE_ON_RATIO, minSpeechMs: BARGE_MIN_SPEECH_MS, fall: BARGE_FALL, minLevel: BARGE_MIN_LEVEL })
    let armedAt: number | undefined
    try {
      stopMeter = watchMicLevel(s, {
        onLevel: (level, at, voiced) => {
          armedAt ??= at
          if (stopped || at - armedAt < (opts.settleMs ?? 0)) return
          if (stopped || detector.push(level, at, voiced) !== 'speech') return
          stop()
          sink.onSpeech()
        },
        onLost: stop,
        onSuspended: stop,
      })
    } catch {
      stop()
    }
  })()
  return stop
}
