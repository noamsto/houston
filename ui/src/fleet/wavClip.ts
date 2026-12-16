import { voiceAudioContext } from './voiceCues'
import type { PreRoll } from './preRoll'

/** Speech recognition needs no more, and a 16-bit mono WAV of it is 32 KB a second. */
const WAV_RATE = 16_000

function resample(pcm: Float32Array, from: number, to: number): Float32Array {
  if (from === to) return pcm
  const out = new Float32Array(Math.floor((pcm.length * to) / from))
  const ratio = from / to
  // Each output sample averages the input span it covers: a box low-pass, so the band above the new
  // Nyquist is not folded into the speech band.
  for (let i = 0; i < out.length; i++) {
    const lo = Math.floor(i * ratio)
    const hi = Math.max(lo + 1, Math.min(pcm.length, Math.floor((i + 1) * ratio)))
    let sum = 0
    for (let j = lo; j < hi; j++) sum += pcm[j]
    out[i] = sum / (hi - lo)
  }
  return out
}

export function encodeWav(pcm: Float32Array, rate: number): Blob {
  const data = resample(pcm, rate, WAV_RATE)
  const view = new DataView(new ArrayBuffer(44 + data.length * 2))
  const text = (at: number, s: string) => [...s].forEach((ch, i) => view.setUint8(at + i, ch.charCodeAt(0)))
  text(0, 'RIFF')
  view.setUint32(4, 36 + data.length * 2, true)
  text(8, 'WAVEfmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true)
  view.setUint16(22, 1, true)
  view.setUint32(24, WAV_RATE, true)
  view.setUint32(28, WAV_RATE * 2, true)
  view.setUint16(32, 2, true)
  view.setUint16(34, 16, true)
  text(36, 'data')
  view.setUint32(40, data.length * 2, true)
  data.forEach((v, i) => view.setInt16(44 + i * 2, Math.round(Math.max(-1, Math.min(1, v)) * 0x7fff), true))
  return new Blob([view], { type: 'audio/wav' })
}

/** The recorded clip with the pre-roll in front, as one WAV. A clip the browser cannot decode is returned as it was: the turn loses its first words, not its transcript. */
export async function prependPreRoll(clip: Blob, preRoll: PreRoll): Promise<Blob> {
  try {
    const ctx = voiceAudioContext()
    if (!ctx) return clip
    const decoded = await ctx.decodeAudioData(await clip.arrayBuffer())
    const body = decoded.getChannelData(0)
    const pre = resample(preRoll.pcm, preRoll.sampleRate, decoded.sampleRate)
    const joined = new Float32Array(pre.length + body.length)
    joined.set(pre)
    joined.set(body, pre.length)
    preRoll.prepended = true
    return encodeWav(joined, decoded.sampleRate)
  } catch {
    return clip
  }
}
