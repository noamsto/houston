import { afterEach, describe, expect, it } from 'vitest'
import { MAX_GRACE_SECONDS, MIN_GRACE_SECONDS, VOICE_MARK, graceSeconds, loadConversationSilence, markVoice, nextConversationSilence, voicePrefix } from './voiceTalk'

describe('graceSeconds', () => {
  it.each([
    [5, 3],
    [20, 5],
    [40, 7],
    [200, 7],
  ])('gives a %i word transcript %i seconds to read back', (words, seconds) => {
    expect(graceSeconds(Array.from({ length: words }, () => 'word').join(' '))).toBe(seconds)
  })

  it('never goes under the floor or over the ceiling', () => {
    expect(graceSeconds('')).toBe(MIN_GRACE_SECONDS)
    expect(graceSeconds('one')).toBe(MIN_GRACE_SECONDS)
    expect(graceSeconds(Array.from({ length: 500 }, () => 'w').join(' '))).toBe(MAX_GRACE_SECONDS)
  })

  it('counts words however the spaces are spread out', () => {
    expect(graceSeconds('  one\ntwo\tthree   four  ')).toBe(graceSeconds('one two three four'))
  })
})

describe('voicePrefix', () => {
  it('marks a Talk message with the voice marker alone when the gender is unknown', () => {
    expect(voicePrefix(null)).toBe('[voice] ')
    expect(markVoice('hello', null)).toBe('[voice] hello')
  })

  it('carries the narrator voice gender', () => {
    expect(voicePrefix('f')).toBe('[voice f] ')
    expect(markVoice('hello', 'm')).toBe('[voice m] hello')
  })

  it('leaves room for another voice mode after the marker', () => {
    expect(voicePrefix(null, 'driving')).toBe('[voice:driving] ')
    expect(voicePrefix('f', 'driving')).toBe('[voice:driving f] ')
    expect(VOICE_MARK).toBe('voice')
  })
})

describe('conversation silence', () => {
  afterEach(() => localStorage.clear())

  it('defaults to two seconds and ignores a value it does not offer', () => {
    expect(loadConversationSilence()).toBe(2000)
    localStorage.setItem('houston-conversation-silence-ms', '250')
    expect(loadConversationSilence()).toBe(2000)
  })

  it('cycles through the choices and remembers the last one', () => {
    expect(nextConversationSilence(2000)).toBe(3000)
    expect(loadConversationSilence()).toBe(3000)
    expect(nextConversationSilence(3000)).toBe(1500)
    expect(nextConversationSilence(1500)).toBe(2000)
  })
})
