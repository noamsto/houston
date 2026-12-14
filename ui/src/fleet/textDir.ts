const VOICE_MARKER = /^\[voice(?::[a-z]+)?(?: [fm])?\]\s*/
const RTL_LETTER = /(?=\p{L})[\p{Script=Hebrew}\p{Script=Arabic}\p{Script=Syriac}\p{Script=Thaana}\p{Script=Nko}\p{Script=Adlam}]/u
const LETTER = /\p{L}/u

// Voice messages open with a Latin marker, which would otherwise decide the
// direction of a right-to-left body under dir="auto".
export function textDir(text: string): 'rtl' | 'ltr' | 'auto' {
  const body = text.replace(VOICE_MARKER, '')
  for (const ch of body) {
    if (RTL_LETTER.test(ch)) return 'rtl'
    if (LETTER.test(ch)) return 'ltr'
  }
  return 'auto'
}
