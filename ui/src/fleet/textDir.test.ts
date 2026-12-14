import { describe, expect, it } from 'vitest'
import { stripVoiceMarker, textDir } from './textDir'

describe('textDir', () => {
  it.each([
    ['[voice:driving f] יש כמה בעיות driving', 'rtl'],
    ['[voice] merge the thing', 'ltr'],
    ['שלום עולם', 'rtl'],
    ['hello there', 'ltr'],
    ['[voice f] 123 ...', 'auto'],
    ['driving מצב', 'ltr'],
    ['ܫܠܡܐ', 'rtl'],
    ['\uFEFFhello', 'ltr'],
    ['\u060C hello', 'ltr'],
  ])('%s -> %s', (text, dir) => {
    expect(textDir(text)).toBe(dir)
  })
})

describe('stripVoiceMarker', () => {
  it.each([
    ['[voice:driving f] שלום', 'שלום'],
    ['[voice] merge it', 'merge it'],
    ['plain text', 'plain text'],
    ['say [voice] later', 'say [voice] later'],
  ])('%s -> %s', (text, out) => {
    expect(stripVoiceMarker(text)).toBe(out)
  })
})
