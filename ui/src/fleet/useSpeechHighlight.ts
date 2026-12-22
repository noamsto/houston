import { useCallback, useEffect, useRef } from 'react'
import type { NarrationState, SpeechPosition } from './narration'
import { alignWords, normalizeWord, screenWords, type ScreenWord } from './speechAlign'
import { wordAt, wordStarts } from './speechTiming'

const TICK_MS = 100
const HIGHLIGHT = 'narration'
const SCROLLERS = '.chat-timeline, .drive-reply'
const SCROLL_KEYS = new Set(['ArrowUp', 'ArrowDown', 'PageUp', 'PageDown', 'Home', 'End', ' '])

const supported = () => typeof Highlight !== 'undefined' && typeof CSS !== 'undefined' && CSS.highlights !== undefined

interface Mapped {
  root: Element
  text: string
  words: ScreenWord[]
  key: string
  starts: number[]
  map: number[]
  shown: number
}

const spokenWords = (text: string) => text.split(/\s+/).filter(Boolean)

/** Marks the word being read in the message on screen and keeps it in view. It
 *  works on the DOM directly, so playback never re-renders the message. */
export function useSpeechHighlight(state: NarrationState, position: () => SpeechPosition | null): { stopFollowing: () => void } {
  const following = useRef(true)
  const playRef = useRef(0)
  const mapped = useRef<Mapped | null>(null)
  const shownId = useRef<string | null>(null)

  const clear = useCallback(() => {
    mapped.current = null
    if (supported()) CSS.highlights.delete(HIGHLIGHT)
  }, [])

  const stopFollowing = useCallback(() => {
    following.current = false
  }, [])

  const { id, phase } = state
  useEffect(() => {
    if (shownId.current !== id) clear()
    shownId.current = id
    if (id === null || phase === 'idle' || phase === 'error') return clear()
    if (phase !== 'playing' || !supported()) return

    const tick = () => {
      const at = position()
      // Between two parts there is no position: the last word stays marked.
      if (!at || at.id !== id) return
      if (at.play !== playRef.current) {
        playRef.current = at.play
        following.current = true
      }
      const quoted = id.replace(/["\\]/g, '\\$&')
      const root = document.querySelector(`.chat-assistant[data-id="${quoted}"], [data-speech-id="${quoted}"]`)
      if (!root) return clear()

      let m = mapped.current
      const text = root.textContent ?? ''
      if (!m || m.root !== root || m.text !== text || m.words.some((w) => !w.start.node.isConnected)) {
        m = mapped.current = { root, text, words: screenWords(root), key: '', starts: [], map: [], shown: -1 }
      }
      const key = `${at.play}:${at.part}:${at.duration}`
      if (m.key !== key) {
        const spoken = at.texts.map(spokenWords)
        const current = spoken[at.part] ?? []
        // Aligned from the first part, so a rebuilt screen finds its place again.
        const all = alignWords(spoken.flat().map(normalizeWord), m.words.map((w) => w.norm))
        const before = spoken.slice(0, at.part).reduce((n, words) => n + words.length, 0)
        m.key = key
        m.map = all.slice(before, before + current.length)
        m.starts = wordStarts(current, at.duration, at.silences)
        m.shown = -1
      }

      const index = m.map[wordAt(m.starts, at.time)] ?? -1
      const word = m.words[index]
      if (index === m.shown) return
      m.shown = index
      if (!word) {
        CSS.highlights.delete(HIGHLIGHT)
        return
      }
      const range = document.createRange()
      range.setStart(word.start.node, word.start.offset)
      range.setEnd(word.end.node, word.end.offset)
      CSS.highlights.set(HIGHLIGHT, new Highlight(range))

      const scroller = root.closest(SCROLLERS)
      if (!scroller || !following.current) return
      const rect = range.getBoundingClientRect()
      const box = scroller.getBoundingClientRect()
      if (rect.top < box.top || rect.bottom > box.bottom) scroller.scrollTop += rect.top - box.top - box.height / 3
    }
    tick()
    const timer = setInterval(tick, TICK_MS)
    return () => clearInterval(timer)
  }, [id, phase, position, clear])

  useEffect(() => clear, [clear])

  // Only the owner's own gestures count: the follow scrolls fire `scroll` too.
  useEffect(() => {
    const inScroller = (e: Event) => e.target instanceof Element && e.target.closest(SCROLLERS) !== null
    const gesture = (e: Event) => {
      if (inScroller(e)) stopFollowing()
    }
    const key = (e: KeyboardEvent) => {
      if (SCROLL_KEYS.has(e.key) && !(e.target instanceof Element && e.target.closest('input, textarea, button, [contenteditable]'))) stopFollowing()
    }
    // A mouse press on the scroller itself is its scrollbar (or a gap beside the messages).
    const press = (e: PointerEvent) => {
      if (e.pointerType === 'mouse' && e.target instanceof Element && e.target.matches(SCROLLERS)) stopFollowing()
    }
    const opts = { capture: true, passive: true }
    document.addEventListener('wheel', gesture, opts)
    document.addEventListener('touchmove', gesture, opts)
    document.addEventListener('keydown', key, opts)
    document.addEventListener('pointerdown', press, opts)
    return () => {
      document.removeEventListener('wheel', gesture, opts)
      document.removeEventListener('touchmove', gesture, opts)
      document.removeEventListener('keydown', key, opts)
      document.removeEventListener('pointerdown', press, opts)
    }
  }, [stopFollowing])

  return { stopFollowing }
}
