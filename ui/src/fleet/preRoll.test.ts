import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { PRE_ROLL_MS, startPreRoll, stopPreRoll, takePreRoll } from './preRoll'

const RATE = 16_000
const CHUNK = 2048

const ctx = vi.hoisted(() => ({ node: null as null | { onaudioprocess: ((e: unknown) => void) | null } }))
vi.mock('./voiceCues', () => ({
  voiceAudioContext: () => ({
    sampleRate: 16_000,
    destination: {},
    createMediaStreamSource: () => ({ connect: () => {}, disconnect: () => {} }),
    createScriptProcessor: () => {
      ctx.node = { onaudioprocess: null, connect: () => {}, disconnect: () => {} } as never
      return ctx.node
    },
  }),
}))

function feed(level: number, chunks = 1) {
  for (let i = 0; i < chunks; i++) ctx.node?.onaudioprocess?.({ inputBuffer: { getChannelData: () => new Float32Array(CHUNK).fill(level) } })
}

beforeEach(() => startPreRoll({} as MediaStream))
afterEach(stopPreRoll)

describe('pre-roll', () => {
  it('keeps nothing before audio arrives', () => {
    expect(takePreRoll()).toBeNull()
  })

  it('keeps only the last PRE_ROLL_MS, oldest first', () => {
    feed(0.5, 2)
    feed(0.1, 5)
    const p = takePreRoll()
    expect(p?.pcm.length).toBe((PRE_ROLL_MS / 1000) * RATE)
    expect(p?.pcm[p.pcm.length - 1]).toBeCloseTo(0.1)
    expect(p?.pcm[0]).toBeCloseTo(0.5)
  })

  it('counts how long it was louder than a threshold', () => {
    feed(0.5, 3)
    feed(0.01, 3)
    expect(takePreRoll()?.loudMs(0.1)).toBeCloseTo(((3 * CHUNK) / RATE) * 1000)
  })

  it('is gone once stopped', () => {
    feed(0.5)
    stopPreRoll()
    expect(takePreRoll()).toBeNull()
  })
})
