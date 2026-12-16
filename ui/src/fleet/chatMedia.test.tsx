import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ChatPage, ChatUpdate } from '../api/chat'
import type { MediaItem } from '../api/media'
import type { Run } from '../api/runs'
import { installFakeEventSource } from '../testing/fakeEventSource'
import type { FakeEventSourceHandle } from '../testing/fakeEventSource'
import { ChatTab } from './ChatTab'
import { MediaStrip } from './ChatMedia'

const now = 1_800_000_000_000

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'r1', agent: 'claude', state: 'running',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true, chat: true },
    updated_at: Math.floor(now / 1000),
    ...p,
  } as Run
}

const text = (t: string) => [{ type: 'content' as const, content: { type: 'text' as const, text: t } }]

// One tool call, so an anchored entry has a row to hang under (the collapsed
// tools row keeps this call's id).
const updates: ChatUpdate[] = [
  { id: 'u1', seq: 1, ts: 1000, sessionUpdate: 'user_message_chunk', content: text('draw the flow') },
  { id: 'call-a', seq: 2, ts: 2000, sessionUpdate: 'tool_call', toolCallId: 't1', _meta: { tool: 'Read' } },
  { id: 'a1', seq: 3, ts: 3000, sessionUpdate: 'agent_message_chunk', content: text('here it is') },
]

const media = (over: Partial<MediaItem> & { id: string }): MediaItem => ({
  name: 'diagram.png',
  kind: 'diagram',
  source: 'd2',
  ts: 1000,
  variants: ['dark', 'light'],
  ...over,
})

// A screenshot the transcript names through the tool call that read it.
const shot = media({ id: 'shot-1', name: 'shot.png', kind: 'image', source: 'Read', ts: 2000, anchor: 'call-a' })
// A rendered diagram: no transcript anchor, so it is newer than every item.
const diagram = media({ id: 'diag-1', name: 'flow.png', ts: 4000 })

function jsonResponse(body: unknown): Response {
  return { status: 200, ok: true, json: async () => body, text: async () => JSON.stringify(body) } as Response
}

interface Fixture {
  updates?: ChatUpdate[]
  media?: MediaItem[]
}

// Every url `ChatTab` touches. The media route must be answered: without it
// `useRunMedia` fails and the strip never renders.
function installFetch(fixture: Fixture = {}): ReturnType<typeof vi.fn> {
  const mock = vi.fn((url: string) => {
    if (url.includes('/media')) return Promise.resolve(jsonResponse({ media: fixture.media ?? [] }))
    if (url.includes('/chat')) return Promise.resolve(jsonResponse({ epoch: 'e1', updates: fixture.updates ?? [], more: false } as ChatPage))
    if (url.includes('/prompt')) return Promise.resolve({ status: 404, ok: false, text: async () => '' } as Response)
    if (url.endsWith('/pending-input')) return Promise.resolve(jsonResponse({ text: '' }))
    if (url === '/api/transcribe' || url === '/api/speech') return Promise.resolve(jsonResponse({ enabled: false }))
    throw new Error(`unexpected fetch: ${url}`)
  })
  vi.stubGlobal('fetch', mock)
  return mock
}

async function renderReady(fixture: Fixture, p: Partial<Run> = {}) {
  installFetch(fixture)
  const view = render(<ChatTab run={run(p)} now={now} />)
  await waitFor(() => expect(screen.queryByText(/loading chat/i)).toBeNull())
  return view
}

const strips = (container: HTMLElement) => Array.from(container.querySelectorAll<HTMLElement>('.media-strip'))
const thumbImg = (strip: Element) => strip.querySelector('img') as HTMLImageElement

let fake: FakeEventSourceHandle

beforeEach(() => {
  localStorage.clear()
  fake = installFakeEventSource()
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: false,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  })) as unknown as typeof window.matchMedia
})

afterEach(() => {
  cleanup()
  fake.uninstall()
  vi.unstubAllGlobals()
  document.documentElement.classList.remove('light')
})

describe('ChatTab inline media', () => {
  it('renders a transcript image under the row its anchor names', async () => {
    const { container } = await renderReady({ updates, media: [shot] })
    await waitFor(() => expect(strips(container)).toHaveLength(1))

    const strip = strips(container)[0]
    const img = thumbImg(strip)
    expect(img.getAttribute('src')).toBe('/api/runs/r1/media/shot-1/dark')
    expect(img.getAttribute('loading')).toBe('lazy')
    expect(img.getAttribute('decoding')).toBe('async')
    // An image is not a diagram: no ✦ badge.
    expect(strip.querySelector('.media-badge')).toBeNull()
    // The anchor resolves to the tool row that read the file.
    expect(strip.previousElementSibling?.className).toContain('chat-tools')
  })

  it('renders a manifest diagram after the last row, badged, and once only', async () => {
    const { container } = await renderReady({ updates, media: [diagram] })
    await waitFor(() => expect(strips(container)).toHaveLength(1))

    // A newer-than-every-item entry is also placed on the last item by
    // mediaForItem; it still renders exactly one strip.
    const strip = strips(container)[0]
    expect(strip.querySelector('.media-badge svg')?.getAttribute('data-icon')).toBe('sparkle')
    expect(thumbImg(strip).getAttribute('src')).toBe('/api/runs/r1/media/diag-1/dark')
    // After the assistant bubble, before the working row.
    expect(strip.previousElementSibling?.className).toContain('chat-assistant')
    expect(strip.nextElementSibling?.className).toContain('chat-working')
  })

  it('renders a trailing strip on a run with no items at all', async () => {
    const { container } = await renderReady({ updates: [], media: [diagram] })
    await waitFor(() => expect(strips(container)).toHaveLength(1))

    expect(container.querySelector('.chat-bubble')).toBeNull()
    expect(strips(container)[0].querySelectorAll('.media-thumb')).toHaveLength(1)
  })

  it('renders nothing for a run with no media', async () => {
    const { container } = await renderReady({ updates, media: [] })
    await act(async () => {})
    expect(strips(container)).toHaveLength(0)
  })

  it('asks for the light variant under the light theme and re-picks on a toggle', async () => {
    document.documentElement.classList.add('light')
    const { container } = await renderReady({ updates, media: [shot] })
    await waitFor(() => expect(strips(container)).toHaveLength(1))
    expect(thumbImg(strips(container)[0]).getAttribute('src')).toBe('/api/runs/r1/media/shot-1/light')

    await act(async () => {
      document.documentElement.classList.remove('light')
    })
    await waitFor(() => expect(thumbImg(strips(container)[0]).getAttribute('src')).toBe('/api/runs/r1/media/shot-1/dark'))
  })

  it('opens the viewer on the tapped thumbnail and closes it on Esc', async () => {
    const two = [shot, media({ id: 'shot-2', name: 'second.png', kind: 'image', source: 'Read', ts: 2100, anchor: 'call-a' })]
    const { container } = await renderReady({ updates, media: two })
    await waitFor(() => expect(strips(container)).toHaveLength(1))

    fireEvent.click(screen.getByRole('button', { name: 'Open second.png' }))
    const box = await waitFor(() => {
      const el = container.querySelector('.media-lightbox')
      if (!el) throw new Error('no lightbox')
      return el as HTMLElement
    })
    expect(box.querySelector('.media-lightbox-name')?.textContent).toBe('second.png')
    expect(box.querySelector('.media-lightbox-count')?.textContent).toBe('2 / 2')

    fireEvent.keyDown(window, { key: 'Escape' })
    await waitFor(() => expect(container.querySelector('.media-lightbox')).toBeNull())
  })
})

// The strip owns the viewer's open item, so a refetch of the listing is what
// these drive: the same array, replaced with a newer one.
describe('MediaStrip', () => {
  it('keeps the same entry when a refetch rebuilds the list', () => {
    const before = [shot, media({ id: 'new-1', name: 'newer.png', kind: 'image', ts: 5000 })]
    const { rerender } = render(<MediaStrip items={before} runId="r1" />)

    fireEvent.click(screen.getByRole('button', { name: 'Open shot.png' }))
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('shot.png')
    expect(screen.getByText('1 / 2')).toBeDefined()

    // A live refetch prepends a file, so the open item's index moves: only the
    // id keeps the viewer on the file the user tapped.
    const after = [media({ id: 'new-2', name: 'newest.png', kind: 'image', ts: 6000 }), ...before]
    rerender(<MediaStrip items={after} runId="r1" />)

    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('shot.png')
    expect(screen.getByText('2 / 3')).toBeDefined()
  })

  it('closes the viewer when the open entry is no longer listed', () => {
    const { rerender } = render(<MediaStrip items={[shot, diagram]} runId="r1" />)

    fireEvent.click(screen.getByRole('button', { name: 'Open shot.png' }))
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('shot.png')

    // A reaped upload leaves nothing to show, and an index would point at
    // whatever slid into its place.
    rerender(<MediaStrip items={[diagram]} runId="r1" />)

    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('does not reopen the viewer when a strip empties and refills with the same entry', () => {
    const { rerender } = render(<MediaStrip items={[shot, diagram]} runId="r1" />)
    fireEvent.click(screen.getByRole('button', { name: 'Open shot.png' }))
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('shot.png')

    // The listing goes empty — a run reloading, a refetch that answers nothing.
    rerender(<MediaStrip items={[]} runId="r1" />)
    expect(screen.queryByRole('dialog')).toBeNull()

    // It comes back with the same content-hash id: the viewer the user closed
    // must stay closed, or a full-screen image pops up with no tap and pins the
    // body scroll.
    rerender(<MediaStrip items={[shot, diagram]} runId="r1" />)
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(document.body.style.overflow).toBe('')
  })

  it('pages the viewer over the refetched order after a refetch', () => {
    const before = [shot, media({ id: 'new-1', name: 'newer.png', kind: 'image', ts: 5000 })]
    const { rerender } = render(<MediaStrip items={before} runId="r1" />)
    fireEvent.click(screen.getByRole('button', { name: 'Open shot.png' }))

    const after = [media({ id: 'new-2', name: 'newest.png', kind: 'image', ts: 6000 }), ...before]
    rerender(<MediaStrip items={after} runId="r1" />)

    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('newer.png')
    expect(screen.getByText('3 / 3')).toBeDefined()
  })

  it('keeps the zoom and pan when the open diagram is redrawn under a new id', () => {
    const v1 = media({ id: 'roster-v1', name: 'roster-a', ts: 1000 })
    const { rerender } = render(<MediaStrip items={[v1]} runId="r1" />)
    fireEvent.click(screen.getByRole('button', { name: 'Open roster-a' }))

    const stage = document.querySelector('.media-stage') as HTMLElement
    const img = () => screen.getByRole('dialog').querySelector('img.media-lightbox-image') as HTMLImageElement
    fireEvent.pointerDown(stage, { pointerId: 1, clientX: 0, clientY: 0 })
    fireEvent.pointerDown(stage, { pointerId: 2, clientX: 100, clientY: 0 })
    fireEvent.pointerMove(stage, { pointerId: 2, clientX: 300, clientY: 0 })
    fireEvent.pointerUp(stage, { pointerId: 1, clientX: 0, clientY: 0 })
    fireEvent.pointerUp(stage, { pointerId: 2, clientX: 300, clientY: 0 })
    fireEvent.pointerDown(stage, { pointerId: 1, clientX: 10, clientY: 10 })
    fireEvent.pointerMove(stage, { pointerId: 1, clientX: 40, clientY: 25 })
    fireEvent.pointerUp(stage, { pointerId: 1, clientX: 40, clientY: 25 })
    const zoomed = img().style.transform
    expect(zoomed).toMatch(/scale\((?!1\))/)
    const stageBefore = img()

    // The renderer rewrites the roster: same name, a new content-hashed file.
    const v2 = media({ id: 'roster-v2', name: 'roster-a', ts: 2000 })
    rerender(<MediaStrip items={[v1, v2]} runId="r1" />)

    expect(img()).toBe(stageBefore)
    expect(img().style.transform).toBe(zoomed)
    expect(img().getAttribute('src')).toContain('/media/roster-v2/')
    expect(screen.getByText('2 / 2')).toBeDefined()
  })

  it('does not follow a redraw when an older version was opened on purpose', () => {
    const v1 = media({ id: 'roster-v1', name: 'roster-a', ts: 1000 })
    const v2 = media({ id: 'roster-v2', name: 'roster-a', ts: 2000 })
    const { rerender } = render(<MediaStrip items={[v1, v2]} runId="r1" />)
    fireEvent.click(screen.getAllByRole('button', { name: 'Open roster-a' })[0])

    rerender(<MediaStrip items={[v1, v2, media({ id: 'roster-v3', name: 'roster-a', ts: 3000 })]} runId="r1" />)

    expect(screen.getByRole('dialog').querySelector('img.media-lightbox-image')?.getAttribute('src')).toContain('/media/roster-v1/')
  })

  it('starts a swipe to another version of the same diagram at fit', () => {
    const v1 = media({ id: 'roster-v1', name: 'roster-a', ts: 1000 })
    const v2 = media({ id: 'roster-v2', name: 'roster-a', ts: 2000 })
    render(<MediaStrip items={[v1, v2]} runId="r1" />)
    fireEvent.click(screen.getAllByRole('button', { name: 'Open roster-a' })[1])
    const stage = document.querySelector('.media-stage') as HTMLElement
    fireEvent.pointerDown(stage, { pointerId: 1, clientX: 0, clientY: 0 })
    fireEvent.pointerDown(stage, { pointerId: 2, clientX: 100, clientY: 0 })
    fireEvent.pointerMove(stage, { pointerId: 2, clientX: 300, clientY: 0 })
    fireEvent.pointerUp(stage, { pointerId: 1, clientX: 0, clientY: 0 })
    fireEvent.pointerUp(stage, { pointerId: 2, clientX: 300, clientY: 0 })

    fireEvent.click(screen.getByRole('button', { name: 'Previous' }))

    const img = screen.getByRole('dialog').querySelector('img.media-lightbox-image') as HTMLImageElement
    expect(img.getAttribute('src')).toContain('/media/roster-v1/')
    expect(img.style.transform).toContain('scale(1)')
  })
})
