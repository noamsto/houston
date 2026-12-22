import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ChatMarkdown } from './chatMarkdown'
import { alignWords, normalizeWord, screenWords } from './speechAlign'

/** The screen word each spoken word lands on. */
function follow(root: Element, spoken: string): (string | undefined)[] {
  const screen = screenWords(root).map((w) => w.norm)
  return alignWords(spoken.split(/\s+/).map(normalizeWord), screen).map((k) => screen[k])
}

const markdown = (text: string) => render(<ChatMarkdown text={text} />).container

function plain(text: string) {
  const el = document.createElement('span')
  el.textContent = text
  return el
}

const reply = [
  '## Done',
  '',
  'I fixed **the loop** in `server/speech/clip.go`, see [the PR](https://example.com/pr/1).',
  '',
  '```go',
  'func secret() {}',
  '```',
  '',
  '| go | secret |',
  '|----|--------|',
  '| a  | b      |',
  '',
  'Run `this is a very long inline command that nobody would ever read aloud` then go.',
].join('\n')

const spoken = 'Done. I fixed the loop in clip.go, see the PR. Code block skipped. A table with 1 row is in the chat. Run some code then go.'

describe('speech to screen mapping', () => {
  it.each([
    ['markdown', () => markdown(reply)],
    ['source text', () => plain(reply)],
  ])('follows the rewrite over %s and never lands in skipped content', (_, make) => {
    const root = make()
    const screen = screenWords(root).map((w) => w.norm)
    for (const skipped of ['func', 'secret', 'nobody', 'aloud']) expect(screen).not.toContain(skipped)
    const got = follow(root, spoken)
    const words = spoken.split(' ')
    for (const word of ['Done.', 'fixed', 'loop', 'clip.go,', 'PR.', 'Run', 'then']) expect(got[words.indexOf(word)]).toBe(normalizeWord(word))
    expect(got[got.length - 1]).toBe('go')
  })

  it.each([
    ['| a |\n|---|\n| b |\n\nThe fix is in the server.', 'A table with 1 row is in the chat. The fix is in the server.'],
    ['```\nx\n```\n\nThis code block runs first.', 'Code block skipped. This code block runs first.'],
  ])('keeps the stand-in for skipped content from using up screen words', (source, said) => {
    const got = follow(markdown(source), said)
    const words = said.split(' ').map(normalizeWord)
    const from = said.split(' ').findIndex((w) => w === 'chat.' || w === 'skipped.') + 1
    expect(got.slice(from)).toEqual(words.slice(from))
  })

  it.each([
    ['rendered', () => markdown('Done.\n\n<!-- the secret note -->\n\nNow.')],
    ['source', () => plain('Done. <!-- the secret note --> Now.')],
  ])('leaves a comment off the %s screen words', (_, make) => {
    expect(screenWords(make()).map((w) => w.norm)).toEqual(['done', 'now'])
  })

  it('does not let a stray backtick blank the paragraphs after it', () => {
    const got = screenWords(plain('A stray ` tick here.\n\nAnother paragraph that is rather long, then `foo`.')).map((w) => w.norm)
    expect(got).toContain('paragraph')
  })

  it.each([`a | b\n${'-'.repeat(20000)}x`, `${'-'.repeat(20000)}1a${'-'.repeat(20000)}z`])('stays quick on a hostile run of dashes', (source) => {
    const started = performance.now()
    screenWords(plain(source))
    expect(performance.now() - started).toBeLessThan(1000)
  })

  it('never takes a code block language label for a word', () => {
    expect(screenWords(markdown('```bash\nls\n```\n\nThen bash it.')).map((w) => w.norm)).toEqual(['then', 'bash', 'it'])
  })

  it('leaves bare URLs, ids and hashes off the screen words', () => {
    const got = screenWords(plain('see https://example.com/x at 1a2b3c4d5e now')).map((w) => w.norm)
    expect(got).toEqual(['see', 'at', 'now'])
  })

  it.each([
    ['quotes and punctuation', () => plain('"התחילה", החדש. (go)!'), ['התחילה', 'החדש', 'go']],
    ['vowel points on the last letter', () => plain('«שָׁלוֹםָ».'), ['שָׁלוֹםָ']],
    ['punctuation in another text node', () => markdown('**done**. Next'), ['done', 'Next']],
    ['a symbol with no letter', () => plain('™.'), ['™.']],
  ])('marks only the letters of a word: %s', (_, make, expected) => {
    const marked = screenWords(make()).map((w) => {
      const range = document.createRange()
      range.setStart(w.start.node, w.start.offset)
      range.setEnd(w.end.node, w.end.offset)
      return range.toString()
    })
    expect(marked).toEqual(expected)
  })

  it('holds the previous word through words that are not on screen', () => {
    expect(follow(plain('Meet at 14:45 today'), 'Meet at a quarter to three in the afternoon today')).toEqual(
      ['meet', 'at', 'at', 'at', 'at', 'at', 'at', 'at', 'at', 'today'],
    )
  })

  it('follows mixed Hebrew and English', () => {
    expect(follow(markdown('תיקנתי את ה-bug בקובץ **שלום**.'), 'תיקנתי את ה-bug בקובץ שלום.')).toEqual(['תיקנתי', 'את', 'הbug', 'בקובץ', 'שלום'])
  })

  it('does not jump far on a single common word', () => {
    const screen = `alpha beta ${'x '.repeat(10)}gamma delta`
    expect(follow(plain(screen), 'alpha gamma beta')).toEqual(['alpha', 'alpha', 'beta'])
  })

  it('maps a word split across formatting onto both nodes', () => {
    const [word] = screenWords(markdown('**un**done'))
    expect(word.norm).toBe('undone')
    expect(word.start.node).not.toBe(word.end.node)
  })
})
