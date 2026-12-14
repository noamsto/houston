import { afterEach, describe, expect, it, vi } from 'vitest'
import { useState } from 'react'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { MediaItem } from '../api/media'
import { MediaLightbox } from './MediaLightbox'

const media = (over: Partial<MediaItem> & { id: string }): MediaItem => ({
  name: 'diagram.png',
  kind: 'image',
  source: 'upload',
  ts: 1000,
  variants: ['dark'],
  ...over,
})

const two = [media({ id: 'm1', name: 'first.png', ts: 1000 }), media({ id: 'm2', name: 'second.png', ts: 2000 })]

// The lightbox is controlled: the harness owns open/index, exactly as the
// gallery and the chat strip do.
function Harness({ items, start = 0, runId = 'run-1' }: { items: MediaItem[]; start?: number; runId?: string }) {
  const [open, setOpen] = useState(false)
  const [index, setIndex] = useState(start)
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        open
      </button>
      {open && (
        <MediaLightbox
          items={items}
          index={index}
          runId={runId}
          onClose={() => setOpen(false)}
          onIndex={setIndex}
        />
      )}
    </>
  )
}

// Focus lands on the opener first, so the viewer can record it and hand it back.
function open(items: MediaItem[], start = 0, runId = 'run-1'): HTMLElement {
  render(<Harness items={items} start={start} runId={runId} />)
  const opener = screen.getByRole('button', { name: 'open' })
  opener.focus()
  fireEvent.click(opener)
  return opener
}

const stage = () => document.querySelector('.media-stage') as HTMLElement
const image = () => screen.getByRole('img') as HTMLImageElement

// The stage renders the zoom as a transform; reading it back is how the
// gesture tests see the scale and the pan.
function transform(): { x: number; y: number; scale: number } {
  const m = /translate\((-?[\d.]+)px, (-?[\d.]+)px\) scale\(([\d.]+)\)/.exec(image().style.transform)
  if (!m) throw new Error(`unexpected transform: ${image().style.transform}`)
  return { x: Number(m[1]), y: Number(m[2]), scale: Number(m[3]) }
}

function pinch(from: [number, number], to: [number, number]): void {
  fireEvent.pointerDown(stage(), { pointerId: 1, clientX: from[0], clientY: 0 })
  fireEvent.pointerDown(stage(), { pointerId: 2, clientX: from[1], clientY: 0 })
  fireEvent.pointerMove(stage(), { pointerId: 2, clientX: to[1], clientY: 0 })
  fireEvent.pointerUp(stage(), { pointerId: 1, clientX: from[0], clientY: 0 })
  fireEvent.pointerUp(stage(), { pointerId: 2, clientX: to[1], clientY: 0 })
}

function doubleTap(x = 60, y = 60): void {
  fireEvent.pointerDown(stage(), { pointerId: 1, clientX: x, clientY: y })
  fireEvent.pointerUp(stage(), { pointerId: 1, clientX: x, clientY: y })
  fireEvent.pointerDown(stage(), { pointerId: 1, clientX: x, clientY: y })
  fireEvent.pointerUp(stage(), { pointerId: 1, clientX: x, clientY: y })
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  Reflect.deleteProperty(navigator, 'share')
  Reflect.deleteProperty(navigator, 'canShare')
  document.documentElement.classList.remove('light')
  document.body.style.overflow = ''
})

describe('MediaLightbox', () => {
  it('re-measures when the shell shows the tab bar again', async () => {
    const shell = document.createElement('div')
    shell.className = 'shell keyboard-open'
    const bar = document.createElement('nav')
    bar.className = 'shell-tabs'
    shell.appendChild(bar)
    document.body.appendChild(shell)
    bar.getBoundingClientRect = () =>
      ({ top: shell.classList.contains('keyboard-open') ? 0 : window.innerHeight - 56 }) as DOMRect
    try {
      open(two)
      const box = document.querySelector('.media-lightbox') as HTMLElement
      expect(box.style.bottom).toBe('')
      shell.classList.remove('keyboard-open')
      await waitFor(() => expect(box.style.bottom).toBe('56px'))
    } finally {
      shell.remove()
    }
  })

  it('stops above the phone tab bar and closes when a tab is tapped', () => {
    const bar = document.createElement('nav')
    bar.className = 'shell-tabs'
    const tab = document.createElement('button')
    bar.appendChild(tab)
    document.body.appendChild(bar)
    bar.getBoundingClientRect = () => ({ top: window.innerHeight - 56 }) as DOMRect
    const switched = vi.fn()
    tab.addEventListener('click', switched)
    try {
      open(two)
      const box = document.querySelector('.media-lightbox') as HTMLElement
      expect(box.style.bottom).toBe('56px')

      fireEvent.click(tab)
      expect(switched).toHaveBeenCalledTimes(1)
      expect(document.querySelector('.media-lightbox')).toBeNull()
    } finally {
      bar.remove()
    }
  })

  it('opens on the item at index, showing its name and a close button', () => {
    const opener = open(two, 1)

    expect(document.querySelector('.media-lightbox')).not.toBeNull()
    expect(document.querySelector('.media-stage')).not.toBeNull()
    expect(screen.getByText('second.png')).toBeDefined()
    expect(screen.getByText('2 / 2')).toBeDefined()
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Close' }))
    expect(document.activeElement).not.toBe(opener)
  })

  it('moves to the next and the previous item, and stops at the ends', () => {
    open(two)

    const prev = screen.getByRole('button', { name: 'Previous' })
    expect((prev as HTMLButtonElement).disabled).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(screen.getByText('second.png')).toBeDefined()
    expect((screen.getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: 'Previous' }))
    expect(screen.getByText('first.png')).toBeDefined()
  })

  it('navigates with the arrow keys', () => {
    open(two)

    fireEvent.keyDown(document, { key: 'ArrowRight' })
    expect(screen.getByText('second.png')).toBeDefined()

    fireEvent.keyDown(document, { key: 'ArrowLeft' })
    expect(screen.getByText('first.png')).toBeDefined()
  })

  it('closes on Esc and hands the body scroll and focus back', () => {
    const opener = open(two)

    expect(document.body.style.overflow).toBe('hidden')

    fireEvent.keyDown(document, { key: 'Escape' })

    expect(document.querySelector('.media-lightbox')).toBeNull()
    expect(document.body.style.overflow).toBe('')
    expect(document.activeElement).toBe(opener)
  })

  it('pins the body scroll while open even when it was already hidden', () => {
    document.body.style.overflow = 'scroll'

    open(two)
    expect(document.body.style.overflow).toBe('hidden')

    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(document.body.style.overflow).toBe('scroll')
  })

  it('zooms with a pinch and stops at 6×', () => {
    open(two)

    pinch([0, 100], [0, 600])

    expect(transform().scale).toBe(6)
  })

  it('never zooms below 1× on a pinch', () => {
    open(two)

    pinch([0, 1000], [0, 10])

    expect(transform().scale).toBe(1)
  })

  it('pans only while zoomed', () => {
    open(two)

    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 50, clientY: 50 })
    fireEvent.pointerMove(stage(), { pointerId: 1, clientX: 150, clientY: 120 })
    expect(transform()).toEqual({ x: 0, y: 0, scale: 1 })

    fireEvent.pointerUp(stage(), { pointerId: 1, clientX: 150, clientY: 120 })

    doubleTap()
    expect(transform().scale).toBe(2.5)

    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 50, clientY: 50 })
    fireEvent.pointerMove(stage(), { pointerId: 1, clientX: 150, clientY: 120 })
    expect(transform()).toEqual({ x: 100, y: 70, scale: 2.5 })
  })

  it('toggles fit and 2.5× on a double tap, and recentres on the way back', () => {
    open(two)

    doubleTap()
    expect(transform().scale).toBe(2.5)

    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 50, clientY: 50 })
    fireEvent.pointerMove(stage(), { pointerId: 1, clientX: 90, clientY: 80 })
    fireEvent.pointerUp(stage(), { pointerId: 1, clientX: 90, clientY: 80 })
    expect(transform().x).toBe(40)

    doubleTap()
    expect(transform()).toEqual({ x: 0, y: 0, scale: 1 })
  })

  it('toggles on a mouse double-click too', () => {
    open(two)

    fireEvent.doubleClick(stage())
    expect(transform().scale).toBe(2.5)

    fireEvent.doubleClick(stage())
    expect(transform().scale).toBe(1)
  })

  it('closes on a swipe down at fit', () => {
    open(two)

    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 100, clientY: 100 })
    fireEvent.pointerMove(stage(), { pointerId: 1, clientX: 100, clientY: 300 })
    fireEvent.pointerUp(stage(), { pointerId: 1, clientX: 100, clientY: 300 })

    expect(document.querySelector('.media-lightbox')).toBeNull()
  })

  it('does not close on a swipe down while zoomed', () => {
    open(two)
    doubleTap()

    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 100, clientY: 100 })
    fireEvent.pointerMove(stage(), { pointerId: 1, clientX: 100, clientY: 300 })
    fireEvent.pointerUp(stage(), { pointerId: 1, clientX: 100, clientY: 300 })

    expect(document.querySelector('.media-lightbox')).not.toBeNull()
  })

  it('swipes between items only at fit', () => {
    open(two)

    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 200, clientY: 100 })
    fireEvent.pointerUp(stage(), { pointerId: 1, clientX: 80, clientY: 100 })
    expect(screen.getByText('second.png')).toBeDefined()

    doubleTap()
    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 200, clientY: 100 })
    fireEvent.pointerUp(stage(), { pointerId: 1, clientX: 80, clientY: 100 })
    expect(screen.getByText('second.png')).toBeDefined()
  })

  it('asks for a diagram’s SVG variant, following the theme', async () => {
    open([media({ id: 'd1', kind: 'diagram', variants: ['dark', 'light', 'dark.svg', 'light.svg'] })])
    expect(image().getAttribute('src')).toBe('/api/runs/run-1/media/d1/dark.svg')

    await act(async () => {
      document.documentElement.classList.add('light')
    })
    await vi.waitFor(() => expect(image().getAttribute('src')).toBe('/api/runs/run-1/media/d1/light.svg'))
  })

  it('asks for the raster variant of a plain image, even when it has a vector', () => {
    open([media({ id: 'i1', kind: 'image', variants: ['dark', 'light', 'dark.svg', 'light.svg'] })])

    expect(image().getAttribute('src')).toBe('/api/runs/run-1/media/i1/dark')
  })

  it('falls back to a raster when a diagram lists no vector', () => {
    open([media({ id: 'd1', kind: 'diagram', variants: ['dark', 'light'] })])

    expect(image().getAttribute('src')).toBe('/api/runs/run-1/media/d1/dark')
  })

  it('offers a download link when the browser has no share sheet', () => {
    expect(typeof navigator.share).toBe('undefined')
    open([media({ id: 'i1', variants: ['light'] })])

    const link = screen.getByRole('link', { name: 'Download' })
    expect(link.getAttribute('href')).toBe('/api/runs/run-1/media/i1/light')
    expect(link.getAttribute('download')).toBe('diagram.png')
  })

  it('shares the file bytes when a share sheet exists', async () => {
    const share = vi.fn<(data?: ShareData) => Promise<void>>(async () => undefined)
    Object.defineProperty(navigator, 'share', { configurable: true, value: share })
    const fetchMock = vi.fn(async () => ({ ok: true, status: 200, blob: async () => new Blob(['x'], { type: 'image/svg+xml' }) }) as unknown as Response)
    vi.stubGlobal('fetch', fetchMock)

    open([media({ id: 'd1', kind: 'diagram', name: 'flow.svg', variants: ['dark', 'dark.svg'] })])
    expect(screen.queryByRole('link', { name: 'Download' })).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'Share' }))

    await vi.waitFor(() => expect(share).toHaveBeenCalledTimes(1))
    expect(fetchMock).toHaveBeenCalledWith('/api/runs/run-1/media/d1/dark.svg')
    const shared = share.mock.calls[0][0]
    expect(shared?.files?.[0]?.name).toBe('flow.svg')
    expect(shared?.files?.[0]?.type).toBe('image/svg+xml')
  })

  it('leaves no stale pointer after a cancelled pinch', () => {
    open(two)

    // The pinch the system stole: a long-press callout, a page scroll.
    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 100, clientY: 100 })
    fireEvent.pointerDown(stage(), { pointerId: 2, clientX: 200, clientY: 100 })
    fireEvent.pointerCancel(stage(), { pointerId: 1, clientX: 100, clientY: 100 })
    fireEvent.pointerCancel(stage(), { pointerId: 2, clientX: 200, clientY: 100 })

    // A cancelled pointer is never a tap, a swipe or a close.
    expect(document.querySelector('.media-lightbox')).not.toBeNull()
    expect(screen.getByText('first.png')).toBeDefined()

    // The next finger is one pointer again, so it pans instead of re-entering
    // the two-pointer zoom branch with a stale id.
    doubleTap()
    expect(transform().scale).toBe(2.5)
    fireEvent.pointerDown(stage(), { pointerId: 3, clientX: 50, clientY: 50 })
    fireEvent.pointerMove(stage(), { pointerId: 3, clientX: 120, clientY: 90 })
    expect(transform()).toEqual({ x: 70, y: 40, scale: 2.5 })
  })

  it('keeps the share button on the next item after a share fails', async () => {
    const share = vi.fn<(data?: ShareData) => Promise<void>>(async () => undefined)
    Object.defineProperty(navigator, 'share', { configurable: true, value: share })
    vi.stubGlobal('fetch', vi.fn(async (url: string) => (url.includes('/m1/')
      ? { ok: false, status: 404, blob: async () => new Blob(['gone'], { type: 'text/plain' }) }
      : { ok: true, status: 200, blob: async () => new Blob(['x'], { type: 'image/png' }) }) as unknown as Response))

    open(two)
    fireEvent.click(screen.getByRole('button', { name: 'Share' }))

    // The reaped upload falls back to its own download link...
    const link = await screen.findByRole('link', { name: 'Download' })
    expect(link.getAttribute('href')).toBe('/api/runs/run-1/media/m1/dark')

    // ...and the failure stays with it: one bad file must not take the share
    // sheet off every image after it.
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(screen.queryByRole('link', { name: 'Download' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Share' }))
    await vi.waitFor(() => expect(share).toHaveBeenCalledTimes(1))
    expect(share.mock.calls[0][0]?.files?.[0]?.name).toBe('second.png')
  })

  it('takes no cancelled pointer as the first half of a double tap', () => {
    open(two)

    // A long-press the system claimed: one stationary pointer, cancelled. Wiring
    // the cancel through onPointerUp would have recorded it as a tap.
    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 60, clientY: 60 })
    fireEvent.pointerCancel(stage(), { pointerId: 1, clientX: 60, clientY: 60 })

    // One real tap right after must not complete a pair the cancelled pointer
    // started: that tap zooms nothing.
    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 60, clientY: 60 })
    fireEvent.pointerUp(stage(), { pointerId: 1, clientX: 60, clientY: 60 })

    expect(transform().scale).toBe(1)
    expect(document.querySelector('.media-lightbox')).not.toBeNull()
  })

  it('does not close or swipe on a cancelled swipe-down', () => {
    open(two)

    fireEvent.pointerDown(stage(), { pointerId: 1, clientX: 100, clientY: 100 })
    fireEvent.pointerMove(stage(), { pointerId: 1, clientX: 100, clientY: 300 })
    fireEvent.pointerCancel(stage(), { pointerId: 1, clientX: 100, clientY: 300 })

    expect(document.querySelector('.media-lightbox')).not.toBeNull()
    expect(screen.getByText('first.png')).toBeDefined()
  })

  it('captures the pointer so a drag released off the stage still ends', () => {
    open(two)
    const el = stage()
    const capture = vi.fn()
    const release = vi.fn()
    Object.defineProperty(el, 'setPointerCapture', { configurable: true, value: capture })
    Object.defineProperty(el, 'hasPointerCapture', { configurable: true, value: () => true })
    Object.defineProperty(el, 'releasePointerCapture', { configurable: true, value: release })

    fireEvent.pointerDown(el, { pointerId: 7, clientX: 50, clientY: 50 })
    expect(capture).toHaveBeenCalledWith(7)

    fireEvent.pointerUp(el, { pointerId: 7, clientX: 50, clientY: 50 })
    expect(release).toHaveBeenCalledWith(7)
  })

  it('probes the share sheet for files when canShare exists', () => {
    const canShare = vi.fn(() => false)
    Object.defineProperty(navigator, 'share', { configurable: true, value: vi.fn(async () => undefined) })
    Object.defineProperty(navigator, 'canShare', { configurable: true, value: canShare })

    open([media({ id: 'i1', variants: ['light'] })])

    // A sheet that refuses files is no better than none: offer the download.
    expect(canShare).toHaveBeenCalled()
    expect((canShare.mock.calls[0] as unknown as [ShareData])[0].files?.length).toBe(1)
    expect(screen.queryByRole('button', { name: 'Share' })).toBeNull()
    expect(screen.getByRole('link', { name: 'Download' }).getAttribute('href')).toBe('/api/runs/run-1/media/i1/light')
  })

  it('never shares a file when the image does not load', async () => {
    const share = vi.fn<(data?: ShareData) => Promise<void>>(async () => undefined)
    Object.defineProperty(navigator, 'share', { configurable: true, value: share })
    const fetchMock = vi.fn(async () => ({ ok: false, status: 404, blob: async () => new Blob(['gone'], { type: 'text/plain' }) }) as unknown as Response)
    vi.stubGlobal('fetch', fetchMock)

    open([media({ id: 'i1', variants: ['light'] })])
    fireEvent.click(screen.getByRole('button', { name: 'Share' }))

    // A reaped upload must not be shared as an error text named like the image.
    const link = await screen.findByRole('link', { name: 'Download' })
    expect(link.getAttribute('download')).toBe('diagram.png')
    expect(share).not.toHaveBeenCalled()
  })

  it('falls back to the download when the share sheet rejects the file', async () => {
    const share = vi.fn<(data?: ShareData) => Promise<void>>(async () => {
      throw new Error('unsupported type')
    })
    Object.defineProperty(navigator, 'share', { configurable: true, value: share })
    const fetchMock = vi.fn(async () => ({ ok: true, status: 200, blob: async () => new Blob(['x'], { type: 'image/png' }) }) as unknown as Response)
    vi.stubGlobal('fetch', fetchMock)

    open([media({ id: 'i1', variants: ['light'] })])
    fireEvent.click(screen.getByRole('button', { name: 'Share' }))

    await vi.waitFor(() => expect(share).toHaveBeenCalledTimes(1))
    const link = await screen.findByRole('link', { name: 'Download' })
    expect(link.getAttribute('href')).toBe('/api/runs/run-1/media/i1/light')
  })

  it('keeps the download after the user backs out of the sheet', async () => {
    const share = vi.fn<(data?: ShareData) => Promise<void>>(async () => {
      throw new DOMException('cancelled', 'AbortError')
    })
    Object.defineProperty(navigator, 'share', { configurable: true, value: share })
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, status: 200, blob: async () => new Blob(['x'], { type: 'image/png' }) }) as unknown as Response))

    open([media({ id: 'i1', variants: ['light'] })])
    fireEvent.click(screen.getByRole('button', { name: 'Share' }))

    await vi.waitFor(() => expect(share).toHaveBeenCalledTimes(1))
    // A cancellation is the user's choice: the Share button stays.
    expect(screen.getByRole('button', { name: 'Share' })).toBeDefined()
  })
})
