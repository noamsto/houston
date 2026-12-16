import { describe, expect, it, vi } from 'vitest'
import { encodeWav, prependPreRoll } from './wavClip'

const ctx = vi.hoisted(() => ({ decode: null as null | (() => Promise<unknown>) }))
vi.mock('./voiceCues', () => ({ voiceAudioContext: () => ({ decodeAudioData: () => ctx.decode?.() }) }))

const bytes = async (b: Blob) => new DataView(await b.arrayBuffer())

describe('wav clip', () => {
  it('encodes 16 kHz mono 16-bit', async () => {
    const wav = encodeWav(new Float32Array(160).fill(0.5), 16_000)
    const v = await bytes(wav)
    expect(wav.type).toBe('audio/wav')
    expect(v.byteLength).toBe(44 + 320)
    expect(v.getUint32(24, true)).toBe(16_000)
    expect(v.getInt16(44, true)).toBe(Math.round(0.5 * 0x7fff))
  })

  it('puts the pre-roll before the clip with no overlap', async () => {
    ctx.decode = async () => ({ sampleRate: 16_000, getChannelData: () => new Float32Array(100).fill(-0.5) })
    const out = await prependPreRoll(new Blob(['x']), { pcm: new Float32Array(50).fill(0.5), sampleRate: 16_000, loudMs: () => 0 })
    const v = await bytes(out)
    expect(v.byteLength).toBe(44 + 150 * 2)
    expect(v.getInt16(44 + 49 * 2, true)).toBeGreaterThan(0)
    expect(v.getInt16(44 + 50 * 2, true)).toBeLessThan(0)
  })

  it('returns the clip untouched when it cannot be decoded', async () => {
    ctx.decode = () => Promise.reject(new Error('bad'))
    const clip = new Blob(['x'])
    expect(await prependPreRoll(clip, { pcm: new Float32Array(1), sampleRate: 16_000, loudMs: () => 0 })).toBe(clip)
  })
})
