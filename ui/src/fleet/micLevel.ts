import { voiceAudioContext } from './voiceCues'

/** How often the meter reads the microphone. A timer, not animation frames: those stop while the screen is covered. */
export const LEVEL_FRAME_MS = 50
/** A context still not running after this long (a call or Siri interrupted it on iOS) would read silence forever. */
export const SUSPENDED_MS = 1000

export interface MicLevelSink {
  /** The RMS of the latest frame, 0..1, and when it was read. */
  onLevel(level: number, atMs: number): void
  /** The microphone went away under the recording: permission revoked or the device gone. */
  onLost(): void
  /** The audio context will not run, so every level would read as silence. */
  onSuspended(): void
}

/** Meters a recording's microphone stream for hands-free turn detection. The
 *  analyser is never connected to the speakers, so nothing feeds back. Throws
 *  where the browser has no Web Audio; the returned function stops it. */
export function watchMicLevel(stream: MediaStream, sink: MicLevelSink): () => void {
  const ctx = voiceAudioContext()
  if (!ctx) throw new Error('no Web Audio')
  if (ctx.state !== 'running') void ctx.resume().catch(() => {})
  const source = ctx.createMediaStreamSource(stream)
  const analyser = ctx.createAnalyser()
  analyser.fftSize = 1024
  source.connect(analyser)
  const frame = new Float32Array(analyser.fftSize)
  let stalled = 0
  const timer = setInterval(() => {
    if (ctx.state !== 'running') {
      stalled += LEVEL_FRAME_MS
      if (stalled === SUSPENDED_MS) sink.onSuspended()
      return
    }
    stalled = 0
    analyser.getFloatTimeDomainData(frame)
    let sum = 0
    for (const v of frame) sum += v * v
    sink.onLevel(Math.sqrt(sum / frame.length), Date.now())
  }, LEVEL_FRAME_MS)
  // `stop()` on a track does not fire `ended`; only a loss the page did not ask for does.
  const tracks = stream.getAudioTracks()
  const onEnded = () => sink.onLost()
  for (const t of tracks) t.addEventListener('ended', onEnded)
  return () => {
    clearInterval(timer)
    for (const t of tracks) t.removeEventListener('ended', onEnded)
    source.disconnect()
    analyser.disconnect()
  }
}
