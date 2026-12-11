import { afterEach, expect, it, vi } from 'vitest'
import { cueReady, cueSent, primeVoiceCues, resetVoiceCuesForTest } from './voiceCues'

interface FakeOsc {
  type: string
  frequency: { setValueAtTime: (hz: number, at: number) => void }
  connect: (n: unknown) => void
  disconnect: () => void
  start: () => void
  stop: (at: number) => void
  onended: (() => void) | null
  hz: number
  stopAt: number
}

function fakeAudio() {
  const made: FakeOsc[] = []
  const gains: number[] = []
  const contexts: FakeContext[] = []
  class FakeGain {
    peak = 0
    gain = {
      setValueAtTime: () => {},
      linearRampToValueAtTime: (v: number) => { this.peak = Math.max(this.peak, v); gains.push(v) },
    }
    connect() {}
    disconnect() {}
  }
  class FakeContext {
    currentTime = 0
    destination = {}
    state = 'suspended'
    resume = vi.fn(() => Promise.resolve())
    constructor() {
      contexts.push(this)
    }
    createOscillator(): FakeOsc {
      const osc: FakeOsc = {
        type: '',
        hz: 0,
        stopAt: 0,
        frequency: { setValueAtTime: (hz) => { osc.hz = hz } },
        connect() {},
        disconnect() {},
        start() {},
        stop: (at) => { osc.stopAt = at },
        onended: null,
      }
      made.push(osc)
      return osc
    }
    createGain() {
      return new FakeGain() as unknown as GainNode
    }
  }
  vi.stubGlobal('AudioContext', FakeContext)
  return { made, gains, contexts }
}

afterEach(() => {
  vi.unstubAllGlobals()
  resetVoiceCuesForTest()
})

it('plays a short, quiet tone at a different pitch for ready and sent', () => {
  const { made, gains } = fakeAudio()
  cueReady()
  cueSent()
  expect(made).toHaveLength(2)
  expect(made[0].hz).not.toBe(made[1].hz)
  for (const osc of made) {
    expect(osc.type).toBe('sine')
    // Under 200 ms, and quiet enough to sit under speech.
    expect(osc.stopAt).toBeLessThan(0.2)
  }
  expect(Math.max(...gains)).toBeLessThanOrEqual(0.1)
})

it('stays silent, and never throws, where the browser has no Web Audio', () => {
  vi.stubGlobal('AudioContext', undefined)
  expect(() => primeVoiceCues()).not.toThrow()
  expect(() => cueReady()).not.toThrow()
  expect(() => cueSent()).not.toThrow()
})

it('primes one shared context, resumes it when it is not running, and resumes it again before a tone', () => {
  const { contexts } = fakeAudio()
  primeVoiceCues()
  expect(contexts).toHaveLength(1)
  expect(contexts[0].resume).toHaveBeenCalledTimes(1)
  primeVoiceCues()
  expect(contexts).toHaveLength(1)
  cueReady()
  expect(contexts[0].resume).toHaveBeenCalledTimes(3)
  contexts[0].state = 'running'
  cueSent()
  expect(contexts[0].resume).toHaveBeenCalledTimes(3)
})
