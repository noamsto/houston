import { startPreRoll, stopPreRoll } from './preRoll'

/** One microphone stream for a whole hands-free conversation. iOS re-asks for permission on
 *  every getUserMedia that follows all tracks being stopped, so while a conversation holds the
 *  microphone the turns, the barge-in meter and the dictation clips all reuse the same stream
 *  and never stop its tracks, and a short pre-roll of it is kept so a turn's clip can start before its recorder did. Outside a conversation each caller gets (and stops) its own. */

/** Echo-cancelled, so the reply playing through the speaker is not taken for the owner. */
const ECHO_CANCELLED: MediaStreamConstraints = { audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } }

let holding = false
let shared: MediaStream | null = null
let opening: Promise<MediaStream> | null = null
/** Bumped by every release, so a prompt answered after one is told apart from a current one. */
let epoch = 0

function alive(s: MediaStream): boolean {
  const tracks = s.getAudioTracks()
  return tracks.length > 0 && tracks.every((t) => t.readyState !== 'ended')
}

/** A conversation starts: from now on the stream is acquired once and kept. Opens nothing yet. */
export function holdMic(): void {
  holding = true
}

/** The conversation ended or the app was hidden: stop the kept stream, so the browser's mic indicator goes. */
export function releaseMic(): void {
  holding = false
  opening = null
  epoch++
  const s = shared
  shared = null
  stopPreRoll()
  s?.getTracks().forEach((t) => t.stop())
}

/** Whether `stream` is the conversation's: its tracks are never stopped by a single turn. */
export function isSharedMic(stream: MediaStream): boolean {
  return shared === stream
}

/** The microphone for one recording or meter. While a conversation holds it, the same stream is
 *  returned every time (reopened only if the device dropped it), always echo-cancelled; otherwise
 *  a fresh stream, echo-cancelled only when `echoCancelled` asks. */
export async function acquireMic(echoCancelled = false): Promise<MediaStream> {
  if (!holding) return navigator.mediaDevices.getUserMedia(echoCancelled ? ECHO_CANCELLED : { audio: true })
  if (shared && alive(shared)) return shared
  shared = null
  opening ??= navigator.mediaDevices.getUserMedia(ECHO_CANCELLED)
  const pending = opening
  const mine = epoch
  try {
    const s = await pending
    if (!holding || epoch !== mine) {
      // Released while the prompt was up: nobody keeps this stream.
      s.getTracks().forEach((t) => t.stop())
      return s
    }
    shared = s
    startPreRoll(s)
    return s
  } finally {
    if (opening === pending) opening = null
  }
}

/** Stops a stream a single recording or meter owns; the conversation's stream is left running. */
export function stopOwnMic(stream: MediaStream): void {
  if (isSharedMic(stream)) return
  stream.getTracks().forEach((t) => t.stop())
}
