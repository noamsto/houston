import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook } from '@testing-library/react'
import type { ChatUpdate } from '../api/chat'
import type { MediaItem } from '../api/media'
import { buildItems } from './chatModel'
import { mediaForItem, newestFirst, pickVariant, svgVariant, trailingMedia, useThemeLight } from './mediaModel'

const media = (over: Partial<MediaItem> & { id: string }): MediaItem => ({
  name: 'diagram.png',
  kind: 'diagram',
  source: 'd2',
  ts: 1000,
  variants: ['dark'],
  ...over,
})

const text = (t: string) => [{ type: 'content' as const, content: { type: 'text' as const, text: t } }]

// Two consecutive tool calls collapse into one row that keeps only the first
// call's id — the reason an anchor needs resolving through the update list.
const updates: ChatUpdate[] = [
  { id: 'u1', seq: 1, ts: 1000, sessionUpdate: 'user_message_chunk', content: text('draw me a diagram') },
  { id: 'call-a', seq: 2, ts: 2000, sessionUpdate: 'tool_call', toolCallId: 't1', _meta: { tool: 'Read' } },
  { id: 'call-b', seq: 3, ts: 3000, sessionUpdate: 'tool_call', toolCallId: 't2', _meta: { tool: 'Read' } },
  { id: 'a1', seq: 4, ts: 4000, sessionUpdate: 'agent_message_chunk', content: text('done') },
]
const items = buildItems(updates)

afterEach(() => {
  cleanup()
  document.documentElement.classList.remove('light')
})

describe('pickVariant', () => {
  it('follows the theme when the entry lists both rasters', () => {
    const both = media({ id: 'm', variants: ['dark', 'light'] })

    expect(pickVariant(both, false)).toBe('dark')
    expect(pickVariant(both, true)).toBe('light')
  })

  it('falls back to the other raster when the theme pick is absent', () => {
    expect(pickVariant(media({ id: 'm', variants: ['dark'] }), true)).toBe('dark')
    expect(pickVariant(media({ id: 'm', variants: ['light'] }), false)).toBe('light')
  })

  it('is dark when the entry lists no raster at all', () => {
    expect(pickVariant(media({ id: 'm', variants: [] }), true)).toBe('light')
    expect(pickVariant(media({ id: 'm', variants: ['dark.svg'] }), false)).toBe('dark')
  })
})

describe('svgVariant', () => {
  it('picks the theme’s vector when it is listed', () => {
    const both = media({ id: 'm', variants: ['dark', 'light', 'dark.svg', 'light.svg'] })

    expect(svgVariant(both, false)).toBe('dark.svg')
    expect(svgVariant(both, true)).toBe('light.svg')
  })

  it('follows the raster pick when only one pair exists', () => {
    expect(svgVariant(media({ id: 'm', variants: ['dark', 'dark.svg'] }), true)).toBe('dark.svg')
  })

  it('is empty rather than a raster stand-in when the vector is not listed', () => {
    expect(svgVariant(media({ id: 'm', variants: ['dark', 'light'] }), false)).toBe('')
    expect(svgVariant(media({ id: 'm', variants: ['dark.svg'] }), true)).toBe('')
  })
})

describe('useThemeLight', () => {
  it('reads the html class and follows a runtime toggle', async () => {
    const { result } = renderHook(() => useThemeLight())
    expect(result.current).toBe(false)

    await act(async () => {
      document.documentElement.classList.add('light')
    })
    await vi.waitFor(() => expect(result.current).toBe(true))

    await act(async () => {
      document.documentElement.classList.remove('light')
    })
    await vi.waitFor(() => expect(result.current).toBe(false))
  })

  it('starts light when the document already is', () => {
    document.documentElement.classList.add('light')

    expect(renderHook(() => useThemeLight()).result.current).toBe(true)
  })
})

describe('mediaForItem', () => {
  it('resolves an anchor that names a collapsed tool call, not an item', () => {
    const entry = media({ id: 'm', ts: 2500, anchor: 'call-b' })

    expect(items.map((it) => it.id)).not.toContain('call-b')
    expect(mediaForItem(items, updates, [entry]).get('call-a')).toEqual([entry])
  })

  it('places an unanchored entry after the last item its ts follows', () => {
    const entry = media({ id: 'm', ts: 2500 })

    const strips = mediaForItem(items, updates, [entry])

    expect(strips.get('call-a')).toEqual([entry])
    expect(strips.has('u1')).toBe(false)
    expect(strips.has('a1')).toBe(false)
  })

  it('orders a strip oldest first', () => {
    const early = media({ id: 'early', ts: 2100 })
    const late = media({ id: 'late', ts: 2900 })

    expect(mediaForItem(items, updates, [late, early]).get('call-a')).toEqual([early, late])
  })

  it('places an unanchored entry newer than every item after the last one', () => {
    const entry = media({ id: 'm', ts: 9000 })

    expect(mediaForItem(items, updates, [entry]).get('a1')).toEqual([entry])
  })

  it('places an unanchored entry older than every item on the first one', () => {
    const entry = media({ id: 'm', ts: 500 })

    const strips = mediaForItem(items, updates, [entry])

    expect(strips.get('u1')).toEqual([entry])
    expect(strips.size).toBe(1)
    expect(trailingMedia(items, [entry], updates)).toEqual([])
  })

  it('places an unanchored entry level with the oldest item’s ts on the first one', () => {
    const entry = media({ id: 'm', ts: 1000 })

    expect(mediaForItem(items, updates, [entry]).get('u1')).toEqual([entry])
    expect(trailingMedia(items, [entry], updates)).toEqual([])
  })

  it('places nothing when the items cannot be dated', () => {
    const entry = media({ id: 'm', ts: 500 })

    expect(mediaForItem(items, [], [entry]).size).toBe(0)
  })
})

describe('trailingMedia', () => {
  it('returns the entries newer than every item', () => {
    const older = media({ id: 'older', ts: 2500 })
    const newer = media({ id: 'newer', ts: 9000 })

    expect(trailingMedia(items, [newer, older], updates).map((m) => m.id)).toEqual(['newer'])
  })

  it('returns every entry when there are no items', () => {
    const a = media({ id: 'a', ts: 2000 })
    const b = media({ id: 'b', ts: 1000, anchor: 'call-b' })

    expect(trailingMedia([], [a, b], updates).map((m) => m.id)).toEqual(['b', 'a'])
  })

  it('returns the unanchored entries when it is given no updates to date items with', () => {
    const unanchored = media({ id: 'a', ts: 9000 })
    const anchored = media({ id: 'b', ts: 9000, anchor: 'call-b' })

    expect(trailingMedia(items, [unanchored, anchored]).map((m) => m.id)).toEqual(['a'])
  })
})

describe('newestFirst', () => {
  it('orders newest first without touching its input', () => {
    const listed = [media({ id: 'a', ts: 2000 }), media({ id: 'b', ts: 5000 }), media({ id: 'c', ts: 1000 })]

    expect(newestFirst(listed).map((m) => m.id)).toEqual(['b', 'a', 'c'])
    expect(listed.map((m) => m.id)).toEqual(['a', 'b', 'c'])
  })
})
