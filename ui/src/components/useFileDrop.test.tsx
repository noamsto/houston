import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, createEvent, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useRef } from 'react'
import { MobileInputBar } from './MobileInputBar'
import { useFileDrop } from './useFileDrop'
import { MAX_STAGED_BYTES } from './useStagedImage'

vi.mock('../api/transcribe', () => ({
  fetchTranscribeEnabled: () => Promise.resolve(false),
  transcribeClip: () => new Promise(() => {}),
}))

beforeEach(() => {
  localStorage.clear()
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: true } as Response)))
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const png = (name: string, size = 1) => new File([new Uint8Array(size)], name, { type: 'image/png' })
const pdf = (name: string) => new File(['x'], name, { type: 'application/pdf' })

function dragEvent(type: string, el: Element, dt: Partial<DataTransfer>) {
  const ev = createEvent[type as 'dragOver' | 'dragEnter' | 'drop'](el) as Event & { dataTransfer?: Partial<DataTransfer> }
  ev.dataTransfer = dt
  fireEvent(el, ev)
  return ev
}
const fileDrag = (files: File[]) => ({ types: ['Files'], files: files as unknown as FileList })

const composer = () => document.querySelector('.composer') as HTMLElement
const names = () => screen.queryAllByTestId('staged-image').map((c) => c.textContent)

function setup() {
  render(<MobileInputBar address={{ kind: 'run', id: 'r1' }} draftKey="k" />)
}

describe('composer file drop', () => {
  it('stages 3 dropped images in order', async () => {
    setup()
    dragEvent('drop', composer(), fileDrag([png('a.png'), png('b.png'), png('c.png')]))
    await waitFor(() => expect(names()).toHaveLength(3))
    const got = names()
    expect(got).toHaveLength(3)
    expect(got[0]).toContain('a.png')
    expect(got[1]).toContain('b.png')
    expect(got[2]).toContain('c.png')
  })

  it('stages only the images of a mixed drop and reports the rest', async () => {
    setup()
    dragEvent('drop', composer(), fileDrag([png('a.png'), pdf('doc.pdf'), png('b.png')]))
    await waitFor(() => expect(names()).toHaveLength(2))
    expect(screen.getByTestId('send-error').textContent).toContain('1 file skipped')
  })

  it('applies the total cap to a drop', async () => {
    setup()
    dragEvent('drop', composer(), fileDrag([png('big.png', MAX_STAGED_BYTES), png('over.png', 10)]))
    await waitFor(() => expect(names()).toHaveLength(1))
    expect(screen.getByTestId('send-error').textContent).toContain('1 file skipped')
  })

  it('ignores a drag that carries no files', () => {
    setup()
    const ev = dragEvent('dragOver', composer(), { types: ['text/plain'], files: [] as unknown as FileList })
    expect(ev.defaultPrevented).toBe(false)
    expect(screen.queryByText('Drop to attach')).toBeNull()
    const drop = dragEvent('drop', composer(), { types: ['text/plain'], files: [] as unknown as FileList })
    expect(drop.defaultPrevented).toBe(false)
    expect(names()).toHaveLength(0)
  })

  it('shows the overlay while files are dragged over and hides it when dragover stops, on drop and on Esc', () => {
    vi.useFakeTimers()
    try {
      setup()
      const drag = fileDrag([png('a.png')])
      dragEvent('dragOver', composer(), drag)
      expect(screen.getByText('Drop to attach')).toBeTruthy()
      act(() => {
        vi.advanceTimersByTime(700)
      })
      expect(screen.queryByText('Drop to attach')).toBeNull()

      dragEvent('dragOver', composer(), drag)
      fireEvent.keyDown(window, { key: 'Escape' })
      expect(screen.queryByText('Drop to attach')).toBeNull()

      dragEvent('dragOver', composer(), drag)
      dragEvent('drop', composer(), drag)
      expect(screen.queryByText('Drop to attach')).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('reports both the cap and the non-image counts', async () => {
    setup()
    dragEvent('drop', composer(), fileDrag([png('big.png', MAX_STAGED_BYTES), png('over.png', 10), pdf('d.pdf')]))
    await waitFor(() => expect(screen.getByTestId('send-error').textContent).toContain('only images'))
    const msg = screen.getByTestId('send-error').textContent ?? ''
    expect(msg).toContain('36 MiB')
    expect(msg).toContain('only images')
  })

  it('accepts a drop anywhere in the surrounding drop zone', async () => {
    render(
      <div data-drop-zone="" data-testid="zone">
        <MobileInputBar address={{ kind: 'run', id: 'r1' }} draftKey="k" />
      </div>,
    )
    dragEvent('drop', screen.getByTestId('zone'), fileDrag([png('z.png')]))
    await waitFor(() => expect(names()).toHaveLength(1))
  })

  it('stages an image pasted into the field and leaves a text paste alone', async () => {
    setup()
    const field = screen.getByPlaceholderText('Send a message...')
    const item = (file: File) => ({ kind: 'file', type: file.type, getAsFile: () => file })
    const paste = (items: unknown[]) => {
      const ev = createEvent.paste(field)
      Object.defineProperty(ev, 'clipboardData', {
        value: { items, types: (items as { kind: string; type: string }[]).map((i) => (i.kind === 'file' ? 'Files' : i.type)) },
      })
      fireEvent(field, ev)
      return ev
    }
    const text = paste([{ kind: 'string', type: 'text/plain', getAsFile: () => null }])
    expect(text.defaultPrevented).toBe(false)
    expect(names()).toHaveLength(0)
    const img = paste([item(png('shot.png'))])
    expect(img.defaultPrevented).toBe(true)
    await waitFor(() => expect(names()).toHaveLength(1))
  })

  it('lets a paste that also carries text through', () => {
    setup()
    const field = screen.getByPlaceholderText('Send a message...')
    const ev = createEvent.paste(field)
    const file = png('word.png')
    Object.defineProperty(ev, 'clipboardData', {
      value: { types: ['text/plain', 'Files'], items: [{ kind: 'file', type: 'image/png', getAsFile: () => file }] },
    })
    fireEvent(field, ev)
    expect(ev.defaultPrevented).toBe(false)
    expect(names()).toHaveLength(0)
  })

  it('stages an image copied from a web page, which carries html but no plain text', async () => {
    setup()
    const field = screen.getByPlaceholderText('Send a message...')
    const ev = createEvent.paste(field)
    const file = png('web.png')
    Object.defineProperty(ev, 'clipboardData', {
      value: { types: ['text/html', 'Files'], items: [{ kind: 'file', type: 'image/png', getAsFile: () => file }] },
    })
    fireEvent(field, ev)
    await waitFor(() => expect(names()).toHaveLength(1))
  })

  it('swallows a file drop while disabled: no overlay, nothing staged, browser navigation prevented', () => {
    const onFiles = vi.fn()
    function Harness() {
      const ref = useRef<HTMLDivElement>(null)
      const dropping = useFileDrop(ref, false, onFiles)
      return <div ref={ref} data-testid="h">{dropping ? 'Drop to attach' : 'idle'}</div>
    }
    render(<Harness />)
    const el = screen.getByTestId('h')
    const over = dragEvent('dragOver', el, fileDrag([png('a.png')]))
    const drop = dragEvent('drop', el, fileDrag([png('a.png')]))
    expect(over.defaultPrevented).toBe(true)
    expect(drop.defaultPrevented).toBe(true)
    expect(screen.queryByText('Drop to attach')).toBeNull()
    expect(onFiles).not.toHaveBeenCalled()
  })
})
