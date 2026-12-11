/** Two short, quiet tones for eyes-off use, synthesised with the Web Audio API
 *  (no audio files): one when a transcript is ready to read back, a different
 *  one when it was sent. Silent while narration audio is playing, and silenced
 *  entirely where the browser has no Web Audio. */

type Tone = { hz: number; seconds: number }

const READY: Tone = { hz: 880, seconds: 0.08 }
const SENT: Tone = { hz: 523, seconds: 0.14 }
// Quiet enough to sit under speech, loud enough to hear across a room.
const VOLUME = 0.05

let shared: AudioContext | null | undefined

function audioContext(): AudioContext | null {
  if (shared !== undefined) return shared
  const w = window as unknown as { AudioContext?: typeof AudioContext; webkitAudioContext?: typeof AudioContext }
  const Ctor = w.AudioContext ?? w.webkitAudioContext
  shared = Ctor ? new Ctor() : null
  return shared
}

function ensureRunning(ctx: AudioContext): void {
  if (ctx.state === 'running') return
  void ctx.resume().catch(() => {
    // A refused resume just means a silent cue.
  })
}

/** Called from the button's own gesture: iOS Safari only starts or resumes an
 *  AudioContext inside one, and a tone played from a promise continuation is
 *  silent until then. */
export function primeVoiceCues(): void {
  try {
    const ctx = audioContext()
    if (ctx) ensureRunning(ctx)
  } catch {
    // A blocked cue must never fail the press.
  }
}

function play(tone: Tone): void {
  // A cue must never fail the send it announces.
  try {
    const ctx = audioContext()
    if (!ctx) return
    ensureRunning(ctx)
    const now = ctx.currentTime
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
  } catch {
    // A cue must never fail the send it announces.
  }
}

/** The transcript arrived and the countdown is about to start. */
export function cueReady(): void {
  play(READY)
}

/** The message went to the run. */
export function cueSent(): void {
  play(SENT)
}

export function resetVoiceCuesForTest(): void {
  shared = undefined
}
