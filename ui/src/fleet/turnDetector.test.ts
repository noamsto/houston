import { describe, expect, it } from 'vitest'
import { CALIBRATE_MS, createTurnDetector, MIN_SPEECH_MS, RESEAT_MS, type TurnEvent, VOICED_RESEAT_MS } from './turnDetector'

const FRAME = 50
const NOISE = 0.02
const SPEECH = 0.2

/** Feeds `level` for `ms` from `at`, returning the events and the time after. */
function feed(d: ReturnType<typeof createTurnDetector>, level: number, ms: number, at: number) {
  const events: TurnEvent[] = []
  for (let t = 0; t < ms; t += FRAME) events.push(d.push(level, at + t))
  return { events, at: at + ms }
}

describe('createTurnDetector', () => {
  it('ends the turn once silence after speech reaches the threshold', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    const speech = feed(d, SPEECH, 1000, at)
    expect(speech.events).toContain('speech')
    at = speech.at
    const quiet = feed(d, NOISE, 1500, at)
    expect(quiet.events).not.toContain('end')
    expect(d.push(NOISE, quiet.at)).toBe('end')
  })

  it('keeps a pause shorter than the threshold inside the same turn', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    at = feed(d, SPEECH, 800, at).at
    const pause = feed(d, NOISE, 1200, at)
    at = feed(d, SPEECH, 800, pause.at).at
    const tail = feed(d, NOISE, 1400, at)
    expect([...pause.events, ...tail.events]).not.toContain('end')
  })

  it('never starts a turn on a steady noise floor', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    // Road noise with a little jitter, for a minute.
    let at = 0
    for (let i = 0; i < 1200; i++) {
      expect(d.push(NOISE * (1 + 0.3 * Math.sin(i)), at)).toBe('quiet')
      at += FRAME
    }
    expect(d.heard()).toBe(false)
  })

  it('does not take a short knock as speech', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    at = feed(d, SPEECH, MIN_SPEECH_MS - FRAME, at).at
    feed(d, NOISE, 3000, at)
    expect(d.heard()).toBe(false)
  })

  it('adapts to louder steady noise so a new floor ends the turn rather than holding it open', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    at = feed(d, SPEECH, 1000, at).at
    // A window opens: the noise settles at 5x the old floor and stays there.
    const loud = feed(d, NOISE * 5, 15000, at)
    expect(loud.events).toContain('end')
  })

  it('hears speech over road noise', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, 0.05, 2000, 0).at
    at = feed(d, 0.25, 600, at).at
    expect(d.heard()).toBe(true)
    expect(feed(d, 0.05, 1600, at).events).toContain('end')
  })

  it('takes a carried floor and skips calibration', () => {
    const d = createTurnDetector({ endSilenceMs: 1500, floor: NOISE })
    const speech = feed(d, SPEECH, CALIBRATE_MS, 0)
    expect(speech.events).toContain('speech')
    expect(d.floor()).toBeCloseTo(NOISE)
  })

  it('reports no floor until calibration is done', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    d.push(NOISE, 0)
    expect(d.floor()).toBeUndefined()
    feed(d, NOISE, CALIBRATE_MS + FRAME, FRAME)
    expect(d.floor()).toBeCloseTo(NOISE)
  })

  it('starts no turn on loud frames that are not voiced, however long', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    // Bumps: loud, 500 ms, unvoiced; then steady rumble that is louder than the floor.
    for (let t = 0; t < 500; t += FRAME) expect(d.push(SPEECH, at + t, false)).toBe('quiet')
    at += 500
    at = feed(d, NOISE, 1000, at).at
    for (let t = 0; t < 4000; t += FRAME) expect(d.push(SPEECH, at + t, false)).toBe('quiet')
    expect(d.heard()).toBe(false)
  })

  it('counts voiced frames toward speech and reports how long the voice lasted', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    const events: TurnEvent[] = []
    for (let t = 0; t < 1000; t += FRAME) events.push(d.push(SPEECH, at + t, true))
    expect(events).toContain('speech')
    expect(d.voiceMs()).toBeGreaterThanOrEqual(900)
    at += 1000
    feed(d, NOISE, 500, at)
    expect(d.voiceMs()).toBeLessThan(1100)
  })
  it('hears syllabic speech whose bursts are short and separated by brief dips', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    // 200 ms voiced bursts with a 50 ms dip between them: words, not a held vowel.
    for (let i = 0; i < 6; i++) {
      for (let t = 0; t < 200; t += FRAME) d.push(SPEECH, at + t, true)
      at += 200
      d.push(NOISE, at, true)
      at += FRAME
    }
    expect(d.heard()).toBe(true)
  })
  it('starts the voiced count again after a dip of 300 ms or more', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    for (let i = 0; i < 2; i++) {
      for (let t = 0; t < 200; t += FRAME) d.push(SPEECH, at + t, true)
      at += 200
      at = feed(d, NOISE, 350, at).at
    }
    expect(d.heard()).toBe(false)
  })

  it('ends the turn when loud non-voiced noise follows speech', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    at = feed(d, SPEECH, 1000, at).at
    const events: TurnEvent[] = []
    for (let t = 0; t < 2000; t += FRAME) events.push(d.push(SPEECH, at + t, false))
    expect(events).toContain('end')
  })

  it('keeps short non-voiced frames inside speech from ending the turn', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    at = feed(d, SPEECH, 1000, at).at
    const events: TurnEvent[] = []
    for (let i = 0; i < 10; i++) {
      for (let t = 0; t < 250; t += FRAME) events.push(d.push(SPEECH, at + t, false))
      at += 250
      for (let t = 0; t < 500; t += FRAME) events.push(d.push(SPEECH, at + t, true))
      at += 500
    }
    expect(events).not.toContain('end')
  })

  it('treats an unknown spectrum as voiced', () => {
    const d = createTurnDetector({ endSilenceMs: 1500 })
    let at = feed(d, NOISE, 1000, 0).at
    at = feed(d, SPEECH, 1000, at).at
    expect(feed(d, SPEECH, 1900, at).events).not.toContain('end')
  })

  // Invariant: voiced speech is never counted as quiet, so a pause shorter than endSilenceMs
  // inside it never ends the turn, however long the sentence has run.
  describe('voiced speech is never counted as quiet', () => {
    /** Voiced frames at `level` for `ms`, a little jitter on top so no two are alike. */
    const speak = (d: ReturnType<typeof createTurnDetector>, level: number, ms: number, at: number) => {
      const events: TurnEvent[] = []
      for (let t = 0; t < ms; t += FRAME) events.push(d.push(level * (1 + 0.1 * Math.sin(t)), at + t, true))
      return { events, at: at + ms }
    }

    it('keeps a long unbroken sentence and the pause inside it in one turn', () => {
      const d = createTurnDetector({ endSilenceMs: 1500 })
      const at = feed(d, NOISE, 1000, 0).at
      // Every frame well above the floor for longer than RESEAT_MS: a phone mic that levels speech leaves no dips.
      const run = speak(d, 0.12, RESEAT_MS + 1000, at)
      // A hesitation, then the rest of the sentence at the same level.
      const pause = feed(d, NOISE, 1000, run.at)
      const rest = speak(d, 0.12, 4000, pause.at)
      expect([...run.events, ...pause.events, ...rest.events]).not.toContain('end')
    })

    it('keeps speech that trails off softer than it began', () => {
      const d = createTurnDetector({ endSilenceMs: 1500 })
      let at = feed(d, NOISE, 1000, 0).at
      at = speak(d, 0.2, 1000, at).at
      // Above the end threshold (2x the floor) but under the start one (3x), for longer than the floor takes to follow it.
      const soft = speak(d, NOISE * 2.5, 15000, at)
      expect(soft.events).not.toContain('end')
    })

    it('still ends on steady voice-like noise between the end and start levels, after the same bound', () => {
      const d = createTurnDetector({ endSilenceMs: 1500 })
      let at = feed(d, NOISE, 1000, 0).at
      at = speak(d, 0.2, 1000, at).at
      const held = speak(d, NOISE * 2.5, VOICED_RESEAT_MS - 2000, at)
      expect(held.events).not.toContain('end')
      expect(speak(d, NOISE * 2.5, 6000, held.at).events).toContain('end')
    })

    it('still ends on steady voice-like noise, after a bound longer than any sentence', () => {
      const d = createTurnDetector({ endSilenceMs: 1500 })
      let at = feed(d, NOISE, 1000, 0).at
      at = speak(d, 0.2, 1000, at).at
      // A steady tone the spectrum calls voiced: no dips, no change, nobody speaking.
      const events: TurnEvent[] = []
      for (let t = 0; t < VOICED_RESEAT_MS + 5000; t += FRAME) events.push(d.push(0.1, at + t, true))
      expect(events).toContain('end')
    })
  })
})
