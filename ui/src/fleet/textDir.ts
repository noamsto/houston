const VOICE_MARKER = /^\[voice(?::[a-z]+)?(?: [fm])?\]\s*/
const STRONG = /(\p{Script=Hebrew}|\p{Script=Arabic})|\p{L}/u

// Voice messages open with a Latin marker, which would otherwise decide the
// direction of a right-to-left body under dir="auto".
export function textDir(text: string): 'rtl' | 'ltr' | 'auto' {
  const body = text.replace(VOICE_MARKER, '')
  const m = STRONG.exec(body)
  if (!m) return 'auto'
  return m[1] ? 'rtl' : 'ltr'
}
