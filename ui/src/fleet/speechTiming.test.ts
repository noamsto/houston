import { describe, expect, it } from 'vitest'
import { pausesIn, wordAt, wordStarts, wordWeight } from './speechTiming'

const RATE = 8000

/** A 16-bit mono WAV of alternating loud and silent stretches, loud first. */
function wav(seconds: number[]): ArrayBuffer {
  const lengths = seconds.map((s) => Math.round(s * RATE))
  const samples = lengths.reduce((a, b) => a + b, 0)
  const view = new DataView(new ArrayBuffer(44 + samples * 2))
  const ascii = (at: number, s: string) => [...s].forEach((c, i) => view.setUint8(at + i, c.charCodeAt(0)))
  ascii(0, 'RIFF')
  view.setUint32(4, 36 + samples * 2, true)
  ascii(8, 'WAVE')
  ascii(12, 'fmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true)
  view.setUint16(22, 1, true)
  view.setUint32(24, RATE, true)
  view.setUint16(34, 16, true)
  ascii(36, 'data')
  view.setUint32(40, samples * 2, true)
  let at = 44
  lengths.forEach((n, i) => {
    for (let k = 0; k < n; k++, at += 2) view.setInt16(at, i % 2 === 0 ? (k % 2 ? 8000 : -8000) : 0, true)
  })
  return view.buffer
}

describe('pausesIn', () => {
  it('finds the duration and the pauses, ignoring a short gap', () => {
    const got = pausesIn(wav([1, 0.4, 1, 0.04, 1]))!
    expect(got.duration).toBeCloseTo(3.44, 2)
    expect(got.silences).toHaveLength(1)
    expect(got.silences[0][0]).toBeCloseTo(1, 1)
    expect(got.silences[0][1]).toBeCloseTo(1.4, 1)
  })

  it('is null for anything but a PCM WAV', () => {
    expect(pausesIn(new TextEncoder().encode('wav').buffer as ArrayBuffer)).toBeNull()
  })
})

describe('wordStarts', () => {
  const words = ['one', 'two', 'three', 'four']

  it('spreads words over the clip by length, in order', () => {
    const starts = wordStarts(words, 10)
    expect(starts[0]).toBe(0)
    expect([...starts].sort((a, b) => a - b)).toEqual(starts)
    expect(starts[3] - starts[2]).toBeGreaterThan(starts[1] - starts[0])
    expect(wordAt(starts, 10)).toBe(3)
  })

  it('leaves room after punctuation when no pause was heard', () => {
    expect(wordStarts(['aaa.', 'bbb'], 10)[1]).toBeGreaterThan(wordStarts(['aaa', 'bbb'], 10)[1])
  })

  it('starts the word after punctuation when the heard pause ends', () => {
    const starts = wordStarts(['one', 'two.', 'three', 'four'], 10, [[0, 1], [5, 6]])
    expect(starts[0]).toBe(1)
    expect(starts[2]).toBeCloseTo(6, 5)
  })

  it('weighs digits and Hebrew letters as longer to say', () => {
    expect(wordWeight('2026')).toBeGreaterThan(wordWeight('word'))
    expect(wordWeight('שלום')).toBeGreaterThan(wordWeight('word'))
  })

  it('has no word for an empty clip text', () => {
    expect(wordAt(wordStarts([], 3), 1)).toBe(-1)
  })
})
