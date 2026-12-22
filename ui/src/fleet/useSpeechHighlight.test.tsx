import { act, fireEvent, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { NarrationState, SpeechPosition } from './narration'
import { useSpeechHighlight } from './useSpeechHighlight'

const marked = new Map<string, { range: Range }>()
let scroller: HTMLElement
let at: SpeechPosition | null
const position = () => at
const word = () => marked.get('narration')?.range.toString()

const playing: NarrationState = { id: 'a1', phase: 'playing' }
const clip = (extra: Partial<SpeechPosition> = {}): SpeechPosition => ({
  id: 'a1', play: 1, part: 0, texts: ['one two three four'], time: 0, duration: 4, silences: [], ...extra,
})
const advance = (next: SpeechPosition | null) => {
  at = next
  act(() => void vi.advanceTimersByTime(100))
}

beforeEach(() => {
  vi.useFakeTimers()
  marked.clear()
  vi.stubGlobal('Highlight', class {
    range: Range
    constructor(range: Range) {
      this.range = range
    }
  })
  vi.stubGlobal('CSS', { highlights: marked })
  scroller = document.createElement('div')
  scroller.className = 'chat-timeline'
  scroller.innerHTML = '<div class="chat-assistant" data-id="a1">one two three four</div>'
  document.body.append(scroller)
  // The box shows 0..100; every word below the first sits under it.
  scroller.getBoundingClientRect = () => ({ top: 0, bottom: 100, height: 90 }) as DOMRect
  vi.spyOn(Range.prototype, 'getBoundingClientRect').mockImplementation(function (this: Range) {
    const top = this.startOffset === 0 ? 10 : 230
    return { top, bottom: top + 20 } as DOMRect
  })
  at = clip()
})

afterEach(() => {
  scroller.remove()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const run = () => renderHook(({ state }) => useSpeechHighlight(state, position), { initialProps: { state: playing } })

describe('useSpeechHighlight', () => {
  it('marks the word being read, keeps it on pause and clears it when playback ends', () => {
    const hook = run()
    expect(word()).toBe('one')
    advance(clip({ time: 3.9 }))
    expect(word()).toBe('four')
    hook.rerender({ state: { id: 'a1', phase: 'paused' } })
    expect(word()).toBe('four')
    hook.rerender({ state: { id: null, phase: 'idle' } })
    expect(word()).toBeUndefined()
  })

  it('clears on unmount', () => {
    run().unmount()
    expect(word()).toBeUndefined()
  })

  it('finds its place again after the message is redrawn during a later part', () => {
    run()
    const later = clip({ part: 1, texts: ['one two', 'three four'] })
    advance(later)
    expect(word()).toBe('three')
    scroller.innerHTML = '<div class="chat-assistant" data-id="a1"><p>one two</p><p>three four</p></div>'
    advance(later)
    expect(word()).toBe('three')
  })

  it('scrolls the word into view', () => {
    run()
    expect(scroller.scrollTop).toBe(0)
    advance(clip({ time: 3.9 }))
    expect(scroller.scrollTop).toBe(200)
  })

  it.each([
    ['a touch drag', () => fireEvent.touchMove(scroller)],
    ['the wheel', () => fireEvent.wheel(scroller)],
    ['a scroll key', () => fireEvent.keyDown(document.body, { key: 'PageDown' })],
    ['a scroll key on a focused button', () => {
      const button = scroller.appendChild(document.createElement('button'))
      fireEvent.keyDown(button, { key: 'PageDown' })
    }],
  ])('stops following after %s, until the next play', (_, gesture) => {
    const hook = run()
    gesture()
    advance(clip({ time: 3.9 }))
    expect(word()).toBe('four')
    expect(scroller.scrollTop).toBe(0)
    hook.rerender({ state: { id: 'a1', phase: 'loading' } })
    hook.rerender({ state: playing })
    advance(clip({ play: 2, time: 3.9 }))
    advance(clip({ play: 2, time: 1.5 }))
    expect(scroller.scrollTop).toBeGreaterThan(0)
  })

  it('keeps a scroll made while the clip was still loading', () => {
    at = null
    const hook = renderHook(({ state }) => useSpeechHighlight(state, position), { initialProps: { state: { id: 'a1', phase: 'loading' } as NarrationState } })
    fireEvent.touchMove(scroller)
    hook.rerender({ state: playing })
    advance(clip({ time: 3.9 }))
    expect(scroller.scrollTop).toBe(0)
  })

  it('stops following when asked', () => {
    const hook = run()
    hook.result.current.stopFollowing()
    advance(clip({ time: 3.9 }))
    expect(scroller.scrollTop).toBe(0)
  })
})
