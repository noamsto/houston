import { describe, expect, it } from 'vitest'
import { textDir } from './textDir'

describe('textDir', () => {
  it.each([
    ['[voice:driving f] יש כמה בעיות driving', 'rtl'],
    ['[voice] merge the thing', 'ltr'],
    ['שלום עולם', 'rtl'],
    ['hello there', 'ltr'],
    ['[voice f] 123 ...', 'auto'],
    ['driving מצב', 'ltr'],
  ])('%s -> %s', (text, dir) => {
    expect(textDir(text)).toBe(dir)
  })
})
