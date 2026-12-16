import { describe, expect, it } from 'vitest'
import { isNoiseTranscript } from './transcriptFilter'

describe('isNoiseTranscript', () => {
  it.each(['', '  ', 'תודה', 'תודה רבה.', 'Thank you.', 'Thanks for watching!', 'thank you for watching'])('drops %j however long the voice', (text) => {
    expect(isNoiseTranscript(text, 5000)).toBe(true)
  })

  it('drops a single word heard over under 0.6 s of voice, keeps it with more', () => {
    expect(isNoiseTranscript('yes', 400)).toBe(true)
    expect(isNoiseTranscript('yes', 700)).toBe(false)
  })

  it('keeps two words and real sentences that contain a listed phrase', () => {
    expect(isNoiseTranscript('merge it', 100)).toBe(false)
    expect(isNoiseTranscript('thank you, now run the tests', 100)).toBe(false)
    expect(isNoiseTranscript('תודה, תריץ את הבדיקות', 100)).toBe(false)
  })
})
