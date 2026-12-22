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

  it('never takes a code block language label for a word', () => {
    expect(screenWords(markdown('```bash\nls\n```\n\nThen bash it.')).map((w) => w.norm)).toEqual(['then', 'bash', 'it'])
  })

  it('leaves bare URLs, ids and hashes off the screen words', () => {
    const got = screenWords(plain('see https://example.com/x at 1a2b3c4d5e now')).map((w) => w.norm)
    expect(got).toEqual(['see', 'at', 'now'])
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
