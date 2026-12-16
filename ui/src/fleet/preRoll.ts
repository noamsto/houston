import { voiceAudioContext } from './voiceCues'

/** How much audio before a turn's recorder starts is kept, so the owner's first words survive the reopen delay and a barge-in's detection. */
export const PRE_ROLL_MS = 800
const BUFFER_SIZE = 1024

export interface PreRoll {
  /** Mono samples, oldest first, ending when the snapshot was taken. */
  pcm: Float32Array
  sampleRate: number
  /** How long the pre-roll was louder than `threshold` (RMS), for the transcript filter's voice minimum. */
  loudMs(threshold: number): number
  /** Set once the clip was really sent with this pre-roll in front (a clip that could not be decoded goes without it). */
  prepended?: boolean
}

interface Chunk {
  samples: Float32Array
  rms: number
  /** How many of its samples fall inside the snapshot. */
  used: number
}

let chunks: Chunk[] = []
let held = 0
let sampleRate = 0
let teardown: (() => void) | null = null

/** Keeps the last PRE_ROLL_MS of `stream` in memory until `stopPreRoll`. A browser without Web Audio keeps nothing. */
export function startPreRoll(stream: MediaStream): void {
  stopPreRoll()
  try {
    const ctx = voiceAudioContext()
    if (!ctx || typeof ctx.createScriptProcessor !== 'function') return
    const source = ctx.createMediaStreamSource(stream)
    const node = ctx.createScriptProcessor(BUFFER_SIZE, 1, 1)
    teardown = () => source.disconnect()
    sampleRate = ctx.sampleRate
    const limit = Math.ceil((PRE_ROLL_MS / 1000) * sampleRate)
    node.onaudioprocess = (e) => {
      const samples = new Float32Array(e.inputBuffer.getChannelData(0))
      let sum = 0
      for (const v of samples) sum += v * v
      chunks.push({ samples, rms: Math.sqrt(sum / samples.length), used: samples.length })
      held += samples.length
      while (chunks.length > 1 && held - chunks[0].samples.length >= limit) held -= chunks.shift()?.samples.length ?? 0
    }
    source.connect(node)
    // A script processor only runs while connected onward; its output stays silent.
    node.connect(ctx.destination)
    teardown = () => {
      node.onaudioprocess = null
      source.disconnect()
      node.disconnect()
    }
  } catch {
    stopPreRoll()
  }
}

/** The ring is emptied when a clip is taken from it, so the next turn never starts with the previous one's tail. */
export function clearPreRoll(): void {
  chunks = []
  held = 0
}

export function stopPreRoll(): void {
  teardown?.()
  teardown = null
  chunks = []
  held = 0
}

/** What the ring holds now, trimmed to PRE_ROLL_MS; null when nothing is kept. */
export function takePreRoll(): PreRoll | null {
  if (chunks.length === 0) return null
  const keep = Math.min(held, Math.ceil((PRE_ROLL_MS / 1000) * sampleRate))
  const pcm = new Float32Array(keep)
  let at = keep
  const taken: Chunk[] = []
  for (let i = chunks.length - 1; i >= 0 && at > 0; i--) {
    const { samples } = chunks[i]
    const n = Math.min(samples.length, at)
    pcm.set(samples.subarray(samples.length - n), at - n)
    at -= n
    taken.push({ ...chunks[i], used: n })
  }
  const rate = sampleRate
  return {
    pcm,
    sampleRate: rate,
    loudMs: (threshold) => taken.reduce((ms, c) => (c.rms >= threshold ? ms + (c.used / rate) * 1000 : ms), 0),
  }
}
