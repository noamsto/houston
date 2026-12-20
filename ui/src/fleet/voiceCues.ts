/** Short, quiet tones for eyes-off use, synthesised with the Web Audio API
 *  (no audio files): transcript ready, sent, hands-free listening, and the driving view's activity
 *  cues. The callers keep them silent while narration audio is playing, and
 *  they are silenced entirely where the browser has no Web Audio. */

type Tone = { hz: number; seconds: number }

const READY: Tone = { hz: 880, seconds: 0.08 }
// Rising: the microphone is open for the next turn.
const LISTEN: Tone[] = [{ hz: 523, seconds: 0.06 }, { hz: 784, seconds: 0.08 }]
const SENT: Tone = { hz: 523, seconds: 0.14 }
const WORKING: Tone[] = [{ hz: 392, seconds: 0.08 }]
const REPLY_READY: Tone[] = [{ hz: 659, seconds: 0.07 }, { hz: 988, seconds: 0.09 }]
const NEW_REPLY: Tone[] = [{ hz: 740, seconds: 0.06 }]
// Three beats, higher than anything else: the one cue that asks for the driver.
const NEEDS_YOU: Tone[] = [{ hz: 988, seconds: 0.12 }, { hz: 740, seconds: 0.12 }, { hz: 988, seconds: 0.16 }]
const OFFLINE: Tone[] = [{ hz: 440, seconds: 0.1 }, { hz: 330, seconds: 0.16 }]
// Two rising notes: a new build is live.
const UPDATED: Tone[] = [{ hz: 587, seconds: 0.08 }, { hz: 880, seconds: 0.12 }]
const ERROR: Tone[] = [{ hz: 220, seconds: 0.25 }]
/** Gap between the tones of one cue. */
const GAP = 0.03
// Quiet enough to sit under speech, loud enough to hear across a room.
const VOLUME = 0.05

let shared: AudioContext | null | undefined

// Safari ships the prefixed constructor too (iOS included).
declare global {
  interface Window {
    webkitAudioContext?: typeof AudioContext
  }
}

/** The one AudioContext behind the cues and the hands-free microphone meter, so priming it once inside a gesture serves both. */
export function voiceAudioContext(): AudioContext | null {
  if (shared !== undefined) return shared
  const Ctor = window.AudioContext ?? window.webkitAudioContext
  shared = Ctor ? new Ctor() : null
  return shared
}

function ensureRunning(ctx: AudioContext): void {
  if (ctx.state === 'running') return
  void ctx.resume().catch(() => {})
}

/** Called from the button's own gesture: iOS Safari only starts or resumes an
 *  AudioContext inside one, and a tone played from a promise continuation is
 *  silent until then. */
export function primeVoiceCues(): void {
  try {
    const ctx = voiceAudioContext()
    if (ctx) ensureRunning(ctx)
  } catch { /* a blocked cue is silent, never a failed press */ }
}

function play(...tones: Tone[]): void {
  try {
    const ctx = voiceAudioContext()
    if (!ctx) return
    ensureRunning(ctx)
    let now = ctx.currentTime
    for (const tone of tones) {
      const osc = ctx.createOscillator()
      const gain = ctx.createGain()
      osc.type = 'sine'
      osc.frequency.setValueAtTime(tone.hz, now)
      // A short fade in and out: an abrupt start clicks.
      gain.gain.setValueAtTime(0, now)
      gain.gain.linearRampToValueAtTime(VOLUME, now + 0.01)
      gain.gain.linearRampToValueAtTime(0, now + tone.seconds)
      osc.connect(gain)
      gain.connect(ctx.destination)
      osc.start(now)
      osc.stop(now + tone.seconds)
      osc.onended = () => {
        gain.disconnect()
        osc.disconnect()
      }
      now += tone.seconds + GAP
    }
  } catch {
    // A cue must never fail the send it announces.
  }
}

/** The transcript arrived and the countdown is about to start. */
export function cueReady(): void {
  play(READY)
}

/** Hands-free conversation opened the microphone for the next turn. */
export function cueListen(): void {
  play(...LISTEN)
}

/** The message went to the run. */
export function cueSent(): void {
  play(SENT)
}

/** The run started working on the owner's message. */
export function cueWorking(): void {
  play(...WORKING)
}

/** A reply was picked for speaking and its clip is loading. */
export function cueReplyReady(): void {
  play(...REPLY_READY)
}

/** A reply arrived while narration is paused. */
export function cueNewReply(): void {
  play(...NEW_REPLY)
}

/** The run needs the owner, or a question wants a spoken answer. */
export function cueNeedsYou(): void {
  play(...NEEDS_YOU)
}

/** The run stream dropped. */
export function cueOffline(): void {
  play(...OFFLINE)
}

/** Houston was updated to a new build. */
export function cueUpdated(): void {
  play(...UPDATED)
}

/** A send or a narration failed. */
export function cueError(): void {
  play(...ERROR)
}

export function resetVoiceCuesForTest(): void {
  shared = undefined
}
