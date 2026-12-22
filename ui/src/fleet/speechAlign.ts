/** Maps the words the voice speaks onto the words on screen. The spoken text is a
 *  rewrite (`speech/speakable.go`): content it skipped never becomes a screen
 *  word, so it can never be highlighted. */

export interface ScreenWord {
  norm: string
  start: { node: Text; offset: number }
  end: { node: Text; offset: number }
}

const SKIPPED = 'pre, .chat-md-code, .chat-md-table, .chat-md-img, [data-footnote-ref]'
const BLOCKS = new Set(['ADDRESS', 'BLOCKQUOTE', 'BR', 'DIV', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'LI', 'OL', 'P', 'SECTION', 'UL'])
/** `maxSpokenCode` in `speech/speakable.go`: longer inline code is read as "some code". */
const MAX_SPOKEN_CODE = 40

export function normalizeWord(word: string): string {
  return word.normalize('NFKC').toLowerCase().replace(/[^\p{L}\p{N}]/gu, '')
}

const blank = (s: string) => s.replace(/[^\n]/g, ' ')

const blankComments = (text: string) => text.replace(/<!--[\s\S]*?-->/g, blank)

/** Blanks each table as `tableAt` in `speech/speakable.go` finds it: a header with
 *  a pipe over a separator row. Line by line, so no input can make it backtrack. */
function blankTables(text: string): string {
  const lines = text.split('\n')
  for (let i = 0; i + 1 < lines.length; i++) {
    const separator = lines[i + 1]
    if (!lines[i].includes('|') || !separator.includes('|') || !separator.includes('-') || !/^[\s|:-]+$/.test(separator)) continue
    let end = i + 1
    while (end + 1 < lines.length && lines[end + 1].includes('|')) end++
    for (; i <= end; i++) lines[i] = blank(lines[i])
    i--
  }
  return lines.join('\n')
}

/** Blanks, at unchanged offsets, what markdown source holds that is never read out. */
function maskSource(text: string): string {
  const unfenced = text.replace(/^[ \t]{0,3}(```|~~~)[\s\S]*?(^[ \t]*\1.*$|(?![\s\S]))/gm, blank)
  return blankTables(unfenced)
    .replace(/\]\([^)\n]*\)/g, blank)
    // Inline code never spans a blank line: a stray backtick must not pair across paragraphs.
    .replace(/`+((?:(?!\n[ \t]*\n)[^`])+)`+/g, (m: string, code: string) => ([...code.trim()].length > MAX_SPOKEN_CODE ? blank(m) : m))
}

/** Longer than any id or hash; past it the pattern below would backtrack badly. */
const MAX_ID_LENGTH = 64

/** From a word's first letter or number to its last, with the marks on it. */
const LETTERS = /[\p{L}\p{N}](?:.*[\p{L}\p{N}])?\p{M}*/u

/** The form of a screen word as the voice says it, or null when it never does. */
function screenNorm(word: string): string | null {
  if (/https?:\/\//i.test(word)) return null
  if (word.length <= MAX_ID_LENGTH && /^\W*(?=[\da-f-]*\d)(?=[\da-f-]*[a-f])[\da-f-]{8,}\W*$/i.test(word)) return null
  const path = /(?:\/[\w.~@+-]+){2,}\/?/.test(word) ? word.replace(/\/+$/, '').split('/').pop()! : word
  return normalizeWord(path) || null
}

export function screenWords(root: Element): ScreenWord[] {
  const markdown = root.querySelector('.chat-md') !== null
  let text = ''
  const nodes: { node: Text; at: number }[] = []
  const walk = (el: Node) => {
    for (const child of el.childNodes) {
      if (child.nodeType === Node.TEXT_NODE) {
        nodes.push({ node: child as Text, at: text.length })
        text += (child as Text).data
        continue
      }
      if (!(child instanceof Element) || child.matches(SKIPPED)) continue
      if (child.tagName === 'CODE' && [...(child.textContent ?? '').trim()].length > MAX_SPOKEN_CODE) {
        text += ' '
        continue
      }
      const block = BLOCKS.has(child.tagName)
      if (block) text += ' '
      walk(child)
      if (block) text += ' '
    }
  }
  walk(root)

  // Comments are read by neither: react-markdown shows raw HTML as text.
  const visible = blankComments(text)
  const source = markdown ? visible : maskSource(visible)
  let n = 0
  const locate = (offset: number) => {
    while (n + 1 < nodes.length && nodes[n + 1].at <= offset) n++
    return { node: nodes[n].node, offset: offset - nodes[n].at }
  }
  const words: ScreenWord[] = []
  for (const m of source.matchAll(/\S+/g)) {
    const norm = screenNorm(m[0])
    if (norm === null) continue
    // A symbol such as ™ is a word to the voice yet holds no letter: mark it whole.
    const letters = LETTERS.exec(m[0])
    const from = m.index + (letters?.index ?? 0)
    const start = locate(from)
    const last = locate(from + (letters?.[0] ?? m[0]).length - 1)
    words.push({ norm, start, end: { node: last.node, offset: last.offset + 1 } })
  }
  return words
}

const SHORT_REACH = 4
const REACH = 40
const UNCONFIRMED_REACH = 6

/** The sentences `speech/speakable.go` puts in place of what it skipped. */
const STAND_INS = [/^code block skipped$/, /^a table with \d+ rows? is in the chat$/, /^the rest of this reply is in the chat$/]
const STAND_IN_WORDS = 9

/** The spoken words with the stand-in sentences blanked: none of them is on screen. */
function withoutStandIns(spoken: readonly string[]): string[] {
  const out = [...spoken]
  for (let i = 0; i < spoken.length; i++) {
    for (let n = 3; n <= STAND_IN_WORDS && i + n <= spoken.length; n++) {
      const phrase = spoken.slice(i, i + n).join(' ')
      if (STAND_INS.some((re) => re.test(phrase))) out.fill('', i, i + n)
    }
  }
  return out
}

/** For each spoken word the index of the screen word it is, walking both in
 *  order. A word with no match keeps the previous one (the leading ones take the
 *  first); -1 only when nothing matched at all. */
export function alignWords(words: readonly string[], screen: readonly string[]): number[] {
  const spoken = withoutStandIns(words)
  const out: number[] = []
  let cursor = 0
  let held = -1
  for (let i = 0; i < spoken.length; i++) {
    const word = spoken[i]
    const reach = word.length <= 3 ? SHORT_REACH : REACH
    for (let k = cursor; word !== '' && k < Math.min(screen.length, cursor + reach); k++) {
      if (screen[k] !== word) continue
      // A far jump on one common word would strand the cursor: the next word must agree.
      const next = spoken[i + 1]
      if (k - cursor >= UNCONFIRMED_REACH && next && !screen.slice(k + 1, k + 3).includes(next)) continue
      held = k
      cursor = k + 1
      break
    }
    out.push(held)
  }
  const first = out.find((k) => k >= 0) ?? -1
  return out.map((k) => (k < 0 ? first : k))
}
