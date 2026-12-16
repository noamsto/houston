import { describe, expect, it } from 'vitest'
import { isVoiceFrame } from './voiceBand'

const BIN_HZ = 43
const BINS = 512

/** A spectrum in dB from a per-frequency function. */
const spectrum = (db: (hz: number) => number) => Float32Array.from({ length: BINS }, (_, i) => db(i * BIN_HZ))

describe('isVoiceFrame', () => {
  it('rejects low-frequency rumble (engine, road, a bump)', () => {
    expect(isVoiceFrame(spectrum((hz) => (hz < 200 ? -20 : -80)), BIN_HZ)).toBe(false)
  })

  it('rejects broadband noise that is flat across the voice band', () => {
    expect(isVoiceFrame(spectrum(() => -50), BIN_HZ)).toBe(false)
  })

  it('accepts a harmonic spectrum inside the voice band', () => {
    // Peaks every ~130 Hz, deep valleys between them.
    expect(isVoiceFrame(spectrum((hz) => (hz >= 300 && hz <= 3400 ? (Math.round(hz / 130) * 130 - hz) ** 2 < 100 ? -20 : -70 : -90)), BIN_HZ)).toBe(true)
  })

  it('treats a silent (-Infinity) frame as no voice', () => {
    expect(isVoiceFrame(spectrum(() => -Infinity), BIN_HZ)).toBe(false)
  })
})
