import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { MediaItem } from '../api/media'
import type { Run } from '../api/runs'
import type { UseRunMediaResult } from './useRunMedia'
import { MediaTab } from './MediaTab'

let listing: UseRunMediaResult
const useRunMedia = vi.fn()
vi.mock('./useRunMedia', () => ({
  useRunMedia: (...args: unknown[]) => useRunMedia(...args),
}))

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'run-1',
    agent: 'claude',
    state: 'running',
    activity: {},
    tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: 0,
    ...p,
  } as Run
}

function item(p: Partial<MediaItem> & { id: string }): MediaItem {
  return { name: `${p.id}.png`, kind: 'image', source: 'upload', ts: 1000, variants: ['dark'], ...p }
}

function setMedia(p: Partial<UseRunMediaResult>) {
  listing = { media: [], status: 'ready', ...p }
}

function renderTab(p: Partial<Run> = {}) {
  return render(<MediaTab run={run(p)} />)
}

const tiles = () => Array.from(document.querySelectorAll('.media-tile')) as HTMLElement[]
const tileNames = () => Array.from(document.querySelectorAll('.media-tile-name')).map((n) => n.textContent)

beforeEach(() => {
  setMedia({})
  useRunMedia.mockImplementation(() => listing)
})

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  document.documentElement.classList.remove('light')
})

describe('MediaTab', () => {
  it('reads the media of the run it was given', () => {
    renderTab({ id: 'peer-b.run-1' })
    expect(useRunMedia).toHaveBeenCalledWith(expect.objectContaining({ id: 'peer-b.run-1' }))
  })

  it('renders newest first, whatever order the listing arrives in', () => {
    setMedia({
      media: [
        item({ id: 'old', name: 'old.png', ts: 1000 }),
        item({ id: 'new', name: 'new.png', ts: 3000 }),
        item({ id: 'mid', name: 'mid.png', ts: 2000 }),
      ],
    })
    renderTab()
    expect(tileNames()).toEqual(['new.png', 'mid.png', 'old.png'])
  })

  it('labels each tile with its source', () => {
    setMedia({ media: [item({ id: 'd2', name: 'flow.svg', kind: 'diagram', source: 'd2', variants: ['dark.svg'] })] })
    renderTab()
    expect(document.querySelector('.media-tile-source')?.textContent).toBe('d2')
  })

  it('says so when the run has no media', () => {
    renderTab()
    expect(screen.getByText('No media yet.').className).toBe('media-empty')
    expect(tiles()).toHaveLength(0)
  })

  it('shows an error instead of an empty gallery when the listing failed', () => {
    setMedia({ status: 'error' })
    renderTab()
    expect(screen.getByRole('alert').className).toBe('media-error')
  })

  it('keeps the tiles and the open viewer when a refetch fails', () => {
    setMedia({ media: [item({ id: 'a', name: 'a.png', ts: 1000 })] })
    const { rerender } = renderTab()
    expect(tiles()).toHaveLength(1)
    fireEvent.click(tiles()[0])

    // The gallery is already on screen: a failed background refetch must not
    // blank it, and must not unmount the viewer either.
    setMedia({ media: [item({ id: 'a', name: 'a.png', ts: 1000 })], status: 'error' })
    rerender(<MediaTab run={run()} />)

    expect(screen.queryByRole('alert')).toBeNull()
    expect(tileNames()).toEqual(['a.png'])
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('a.png')
  })

  it('keeps the viewer on the same entry when a newer one prepends', () => {
    setMedia({
      media: [item({ id: 'a', name: 'a.png', ts: 1000 }), item({ id: 'b', name: 'b.png', ts: 2000 })],
    })
    const { rerender } = renderTab()
    // Newest first: `b.png` opens at index 0.
    fireEvent.click(tiles()[0])
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('b.png')
    expect(screen.getByText('1 / 2')).toBeTruthy()

    // A new image lands at the top, so every index below it shifts; the open
    // entry is held by id, so the viewer stays on the same file.
    setMedia({
      media: [
        item({ id: 'a', name: 'a.png', ts: 1000 }),
        item({ id: 'b', name: 'b.png', ts: 2000 }),
        item({ id: 'c', name: 'c.png', ts: 3000 }),
      ],
    })
    rerender(<MediaTab run={run()} />)

    expect(tileNames()).toEqual(['c.png', 'b.png', 'a.png'])
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('b.png')
    expect(screen.getByText('2 / 3')).toBeTruthy()
  })

  it('closes the viewer when the open entry drops out of the listing', () => {
    setMedia({
      media: [item({ id: 'a', name: 'a.png', ts: 1000 }), item({ id: 'b', name: 'b.png', ts: 2000 })],
    })
    const { rerender } = renderTab()
    fireEvent.click(tiles()[0])
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('b.png')
    expect(document.body.style.overflow).toBe('hidden')

    setMedia({ media: [item({ id: 'a', name: 'a.png', ts: 1000 })] })
    rerender(<MediaTab run={run()} />)

    expect(screen.queryByRole('dialog')).toBeNull()
    // No viewer left mounted over a missing entry: the page is not left
    // scroll-locked with nothing to close.
    expect(document.body.style.overflow).toBe('')
    expect(tileNames()).toEqual(['a.png'])
  })

  it('opens the lightbox on the tapped tile', () => {
    setMedia({
      media: [
        item({ id: 'a', name: 'a.png', ts: 1000 }),
        item({ id: 'b', name: 'b.png', ts: 2000 }),
        item({ id: 'c', name: 'c.png', ts: 3000 }),
      ],
    })
    renderTab()
    expect(screen.queryByRole('dialog')).toBeNull()

    // Second in the newest-first grid is `b.png`.
    fireEvent.click(tiles()[1])
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('b.png')
    expect(screen.getByText('2 / 3')).toBeTruthy()

    // The viewer's own navigation lands back in this tab's state.
    fireEvent.click(screen.getByRole('button', { name: 'Next' }))
    expect(screen.getByRole('dialog').getAttribute('aria-label')).toBe('a.png')

    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('badges a diagram and asks for the variant of the current theme', () => {
    setMedia({
      media: [item({ id: 'diag', name: 'flow.svg', kind: 'diagram', source: 'd2', variants: ['dark', 'light'] })],
    })
    const { container } = renderTab()

    const img = container.querySelector('.media-tile img') as HTMLImageElement
    expect(img.getAttribute('src')).toBe('/api/runs/run-1/media/diag/dark')
    expect(container.querySelector('.media-badge svg')?.getAttribute('data-icon')).toBe('sparkle')

    cleanup()
    document.documentElement.classList.add('light')
    const light = renderTab()
    const lightImg = light.container.querySelector('.media-tile img') as HTMLImageElement
    expect(lightImg.getAttribute('src')).toBe('/api/runs/run-1/media/diag/light')
    // The badge is the diagram marker, not a theme artefact.
    expect(light.container.querySelector('.media-badge')).toBeTruthy()
  })
})
