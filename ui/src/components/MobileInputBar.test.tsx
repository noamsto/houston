import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MobileInputBar } from './MobileInputBar'
import type { TerminalAddress } from '../api/terminal'
import { composerMaxHeight } from './composerMaxHeight'
import { dictation, resetDictationForTest } from './dictation'

// Keeps the composer's capability probe out of the fetch mock these tests assert on.
const transcribe = vi.hoisted(() => ({
  enabled: false,
  // Unset, the clip never settles, which keeps the transcribing state put; a test that wants a
  // transcript answers the clip here before stopping the recorder.
  answer: null as null | string,
}))
vi.mock('../api/transcribe', () => ({
  fetchTranscribeEnabled: () => Promise.resolve(transcribe.enabled),
  transcribeClip: () =>
    transcribe.answer === null ? new Promise(() => {}) : Promise.resolve({ ok: true as const, text: transcribe.answer }),
}))

const runAddress: TerminalAddress = { kind: 'run', id: 'run-1' }

function lastJSONRequest(): { url: string; body: unknown } {
  const calls = vi.mocked(fetch).mock.calls
  const [url, init] = calls[calls.length - 1]
  return { url: String(url), body: JSON.parse(String(init?.body)) }
}

beforeEach(() => {
  transcribe.enabled = false
  transcribe.answer = null
  localStorage.clear()
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: true } as Response)))
})

afterEach(() => {
  // The store keeps a capture alive across unmounts by design, so a leftover one would leak into the next test.
  resetDictationForTest()
  cleanup()
  vi.unstubAllGlobals()
})

async function click(el: HTMLElement) {
  await act(async () => {
    fireEvent.click(el)
  })
}

describe('MobileInputBar composer', () => {
  it('a draft_key change on a mounted composer drops the old text and never writes it under the new key', () => {
    const view = render(<MobileInputBar address={runAddress} draftKey="sess-a" />)
    const field = () => screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement
    fireEvent.change(field(), { target: { value: 'for agent A' } })

    view.rerender(<MobileInputBar key="run:run-1:sess-b" address={runAddress} draftKey="sess-b" />)
    expect(field().value).toBe('')
    fireEvent.change(field(), { target: { value: 'x' } })
    expect(JSON.parse(localStorage.getItem('houston-draft:run:sess-b') ?? '{}').t).toBe('x')
    expect(JSON.parse(localStorage.getItem('houston-draft:run:sess-a') ?? '{}').t).toBe('for agent A')
  })

  it('keeps a draft per session: the same session restores it, another on the same run id does not', () => {
    const first = render(<MobileInputBar address={runAddress} draftKey="sess-a" />)
    fireEvent.change(screen.getByPlaceholderText('Send a message...'), { target: { value: 'for agent A' } })
    first.unmount()

    const other = render(<MobileInputBar address={runAddress} draftKey="sess-b" />)
    expect((screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement).value).toBe('')
    other.unmount()

    render(<MobileInputBar address={runAddress} draftKey="sess-a" />)
    expect((screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement).value).toBe('for agent A')
  })

  it('Send posts the typed text (server appends Enter) and clears the field', async () => {
    render(<MobileInputBar address={runAddress} />)
    const field = screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement
    fireEvent.change(field, { target: { value: 'echo hi' } })

    await click(screen.getByRole('button', { name: 'Send' }))

    const { url, body } = lastJSONRequest()
    expect(url).toBe('/api/runs/run-1/input')
    expect(body).toEqual({ type: 'text', text: 'echo hi' })
    expect(field.value).toBe('')
  })

  it('Send with an empty field presses Enter', async () => {
    render(<MobileInputBar address={runAddress} />)
    await click(screen.getByRole('button', { name: 'Send' }))
    expect(lastJSONRequest().body).toEqual({ type: 'key', key: 'Enter' })
  })

  it('plain Enter inserts a newline; Ctrl+Enter sends', async () => {
    render(<MobileInputBar address={runAddress} />)
    const field = screen.getByPlaceholderText('Send a message...')
    fireEvent.change(field, { target: { value: 'line1\nline2' } })

    fireEvent.keyDown(field, { key: 'Enter' })
    expect(fetch).not.toHaveBeenCalled()

    await act(async () => {
      fireEvent.keyDown(field, { key: 'Enter', ctrlKey: true })
    })
    expect(lastJSONRequest().body).toEqual({ type: 'text', text: 'line1\nline2' })
  })

  it('marks the textarea dir="auto" so a right-to-left draft reads right-to-left', () => {
    render(<MobileInputBar address={runAddress} />)
    expect(screen.getByPlaceholderText('Send a message...').getAttribute('dir')).toBe('auto')
  })

  it('uses the placeholder from the agent input text when given', () => {
    render(<MobileInputBar address={runAddress} inputText="Type a reply" />)
    expect(screen.getByPlaceholderText('Type a reply')).toBeTruthy()
  })
})

describe('MobileInputBar quick keys', () => {
  it.each([
    ['Esc', 'Escape'],
    ['Enter', 'Enter'],
    ['Tab', 'Tab'],
    ['Shift+Tab', 'BTab'],
    ['Up', 'Up'],
    ['Down', 'Down'],
    ['1', '1'],
    ['2', '2'],
    ['3', '3'],
    ['4', '4'],
    ['5', '5'],
    ['Y', 'y'],
    ['N', 'n'],
    ['Alt+P', 'M-p'],
    ['Ctrl+O', 'C-o'],
    ['Ctrl+Z', 'C-z'],
  ])('%s sends the %s key', async (label, key) => {
    render(<MobileInputBar address={runAddress} />)
    await click(screen.getByRole('button', { name: label }))
    const { url, body } = lastJSONRequest()
    expect(url).toBe('/api/runs/run-1/input')
    expect(body).toEqual({ type: 'key', key })
  })
})

describe('MobileInputBar ^C', () => {
  it('needs a confirm before sending C-c', async () => {
    render(<MobileInputBar address={runAddress} />)
    await click(screen.getByRole('button', { name: 'Ctrl+C' }))
    expect(fetch).not.toHaveBeenCalled()
    await click(screen.getByRole('button', { name: 'Confirm' }))
    expect(lastJSONRequest().body).toEqual({ type: 'key', key: 'C-c' })
  })

  it('Cancel sends nothing', async () => {
    render(<MobileInputBar address={runAddress} />)
    await click(screen.getByRole('button', { name: 'Ctrl+C' }))
    await click(screen.getByRole('button', { name: 'Cancel' }))
    expect(fetch).not.toHaveBeenCalled()
    expect(screen.queryByText('Send ^C?')).toBeNull()
  })

  it('shows quick commands for a claude run and prefills /compact', async () => {
    render(<MobileInputBar address={runAddress} runAgent="claude" runState="idle" />)
    await click(screen.getByRole('button', { name: 'Commands' }))
    await click(screen.getByRole('button', { name: '/compact…' }))
    expect((screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement).value).toBe('/compact ')
  })

  it('does not overwrite a draft with /compact…', async () => {
    render(<MobileInputBar address={runAddress} runAgent="claude" runState="idle" />)
    const field = screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement
    fireEvent.change(field, { target: { value: 'my draft' } })
    await click(screen.getByRole('button', { name: 'Commands' }))
    await click(screen.getByRole('button', { name: '/compact…' }))
    expect(field.value).toBe('my draft')
    expect(screen.getByText('Clear the draft and attachment first, then tap /compact…')).toBeTruthy()
  })
})

describe('MobileInputBar choices', () => {
  it('/copy is sent as text (with Enter), not a keystroke', async () => {
    render(<MobileInputBar address={runAddress} />)
    await click(screen.getByRole('button', { name: '/copy' }))
    expect(lastJSONRequest().body).toEqual({ type: 'text', text: '/copy' })
  })

  it('renders no choice group when the agent shows no prompt', () => {
    render(<MobileInputBar address={runAddress} />)
    expect(screen.queryByTestId('choices')).toBeNull()
    render(<MobileInputBar address={runAddress} choices={[]} />)
    expect(screen.queryByTestId('choices')).toBeNull()
  })

  it('renders each choice as a numbered button and answers with its ordinal key', async () => {
    render(<MobileInputBar address={runAddress} agent="claude-code" choices={['Yes', 'Yes, always', 'No']} />)
    const group = screen.getByTestId('choices')
    expect(group.querySelectorAll('button')).toHaveLength(3)

    await click(screen.getByRole('button', { name: '2. Yes, always' }))
    expect(lastJSONRequest().body).toEqual({ type: 'key', key: '2' })
  })

  it('non-Claude agents keep label + Enter (ordinals would be wrong once Amp reorders)', async () => {
    render(<MobileInputBar address={runAddress} agent="amp" choices={['Allow All', 'Yes', 'No']} />)
    await click(screen.getByRole('button', { name: 'Yes' }))
    expect(lastJSONRequest().body).toEqual({ type: 'text', text: 'Yes' })
  })
})

describe('MobileInputBar send failures', () => {
  function typeAndSend(text: string) {
    render(<MobileInputBar address={runAddress} />)
    const field = screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement
    fireEvent.change(field, { target: { value: text } })
    return field
  }

  it('keeps the text and shows the status on a non-ok response', async () => {
    vi.mocked(fetch).mockResolvedValue({ ok: false, status: 503 } as Response)
    const field = typeAndSend('echo hi')
    await click(screen.getByRole('button', { name: 'Send' }))
    expect(field.value).toBe('echo hi')
    expect(screen.getByTestId('send-error').textContent).toContain('HTTP 503')
  })

  it('keeps the text and shows offline when fetch rejects; Send again delivers', async () => {
    vi.mocked(fetch).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    const field = typeAndSend('echo hi')
    await click(screen.getByRole('button', { name: 'Send' }))
    expect(field.value).toBe('echo hi')
    expect(screen.getByTestId('send-error').textContent).toContain('offline')

    await click(screen.getByRole('button', { name: 'Send' }))
    expect(field.value).toBe('')
    expect(screen.queryByTestId('send-error')).toBeNull()
  })

  it('401 says the session expired', async () => {
    vi.mocked(fetch).mockResolvedValue({ ok: false, status: 401 } as Response)
    typeAndSend('x')
    await click(screen.getByRole('button', { name: 'Send' }))
    expect(screen.getByTestId('send-error').textContent).toContain('session expired — reload')
  })

  it('disables Send while in flight, keeps the textarea editable, and sends once', async () => {
    let resolve!: (r: Response) => void
    vi.mocked(fetch).mockReturnValue(new Promise<Response>((r) => { resolve = r }))
    const field = typeAndSend('echo hi')
    const send = screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement
    await click(send)
    expect(send.disabled).toBe(true)
    expect(field.disabled).toBe(false)
    fireEvent.keyDown(field, { key: 'Enter', ctrlKey: true })
    expect(fetch).toHaveBeenCalledTimes(1)

    await act(async () => resolve({ ok: true } as Response))
    expect(send.disabled).toBe(false)
    expect(field.value).toBe('')
  })

  it('quick-key failure surfaces a transient indicator', async () => {
    vi.mocked(fetch).mockResolvedValue({ ok: false, status: 500 } as Response)
    render(<MobileInputBar address={runAddress} />)
    await click(screen.getByRole('button', { name: 'Ctrl+C' }))
    await click(screen.getByRole('button', { name: 'Confirm' }))
    expect(screen.getByTestId('key-error').textContent).toContain('HTTP 500')
  })

  it('choice failure surfaces the indicator', async () => {
    vi.mocked(fetch).mockRejectedValue(new TypeError('x'))
    render(<MobileInputBar address={runAddress} agent="claude-code" choices={['Yes']} />)
    await click(screen.getByRole('button', { name: '1. Yes' }))
    expect(screen.getByTestId('key-error').textContent).toContain('offline')
  })
})

const FIELD = 'Send a message...'
const field = () => screen.getByPlaceholderText(FIELD) as HTMLTextAreaElement
const sendBtn = () => screen.getByRole('button', { name: 'Send' })

describe('MobileInputBar durable draft', () => {
  it('restores the draft after a remount with the same address', () => {
    const { unmount } = render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'half-typed\nthought' } })
    unmount()
    render(<MobileInputBar address={runAddress} />)
    expect(field().value).toBe('half-typed\nthought')
  })

  it('keeps drafts isolated per run', () => {
    const { unmount } = render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'for run-1' } })
    unmount()
    render(<MobileInputBar address={{ kind: 'run', id: 'run-2' }} />)
    expect(field().value).toBe('')
  })

  it('clears the draft after a successful send, including across a remount', async () => {
    const { unmount } = render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'echo hi' } })
    await click(sendBtn())
    expect(field().value).toBe('')
    unmount()
    render(<MobileInputBar address={runAddress} />)
    expect(field().value).toBe('')
  })
})

describe('MobileInputBar send in flight', () => {
  let resolve!: (r: Response) => void
  const storedDraft = () => {
    const raw = localStorage.getItem('houston-draft:run:run-1')
    return raw === null ? null : (JSON.parse(raw) as { t: string }).t
  }
  beforeEach(() => {
    vi.mocked(fetch).mockReturnValue(new Promise<Response>((r) => { resolve = r }))
  })

  it('a send that succeeds after the composer remounted leaves the new one empty', async () => {
    const first = render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'deploy prod' } })
    await click(sendBtn())
    first.unmount()

    render(<MobileInputBar address={runAddress} />)
    expect(field().value).toBe('deploy prod')

    await act(async () => resolve({ ok: true } as Response))
    expect(field().value).toBe('')
    expect(localStorage.getItem('houston-draft:run:run-1')).toBeNull()
  })

  it('keeps text typed while the send was in flight, in the field and in storage', async () => {
    render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'hello' } })
    await click(sendBtn())
    fireEvent.change(field(), { target: { value: 'hello again' } })

    await act(async () => resolve({ ok: true } as Response))
    expect(field().value).toBe('hello again')
    expect(storedDraft()).toBe('hello again')
  })

  it('picking a file while a send is in flight reports busy and stages nothing', async () => {
    render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'hello' } })
    await click(sendBtn())
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [new File(['x'], 'a.png', { type: 'image/png' })] } })

    expect(screen.getByTestId('send-error').textContent).toContain('busy — pick the file again')
    expect(screen.queryByTestId('staged-image')).toBeNull()
    await act(async () => resolve({ ok: true } as Response))
  })
})

describe('MobileInputBar failed sends keep the draft', () => {
  const multi = 'line one\nline two\nline three'

  it.each([
    ['a non-ok response', () => vi.mocked(fetch).mockResolvedValue({ ok: false, status: 500 } as Response), 'HTTP 500'],
    ['a timeout', () => vi.mocked(fetch).mockRejectedValue(new DOMException('x', 'TimeoutError')), 'timed out'],
  ])('%s shows the alert and keeps the full text across a remount', async (_name, arrange, message) => {
    arrange()
    const { unmount } = render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: multi } })
    await click(sendBtn())
    expect(screen.getByTestId('send-error').textContent).toContain(message)
    expect(field().value).toBe(multi)
    unmount()
    render(<MobileInputBar address={runAddress} />)
    expect(field().value).toBe(multi)
  })
})

describe('MobileInputBar staged attachment', () => {
  // Staging normalizes the image first, so the chip lands a tick after the pick.
  const pick = async (name = 'a.png') => {
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [new File(['x'], name, { type: 'image/png' })] } })
    await waitFor(() => expect(screen.getByTestId('staged-image')).toBeTruthy())
  }
  const sendWithImage = async () => {
    const before = vi.mocked(fetch).mock.calls.length
    await act(async () => {
      fireEvent.click(sendBtn())
      // The image is read before the POST, so the delay a loaded run needs varies.
      await vi.waitFor(() => expect(vi.mocked(fetch).mock.calls.length).toBeGreaterThan(before))
      await new Promise((r) => setTimeout(r, 20))
    })
  }

  it('refuses the /compact… prefill while an image is staged', async () => {
    render(<MobileInputBar address={runAddress} runAgent="claude" runState="idle" />)
    await pick()
    await click(screen.getByRole('button', { name: 'Commands' }))
    await click(screen.getByRole('button', { name: '/compact…' }))
    expect((field() as HTMLTextAreaElement).value).toBe('')
    expect(screen.getByText('Clear the draft and attachment first, then tap /compact…')).toBeTruthy()
  })

  it('picking a file stages a chip and does not call fetch', async () => {
    render(<MobileInputBar address={runAddress} />)
    await pick()
    expect(fetch).not.toHaveBeenCalled()
    expect(screen.getByTestId('staged-image').textContent).toContain('a.png')
  })

  it('x removes the chip and a following Send is Enter-only', async () => {
    render(<MobileInputBar address={runAddress} />)
    await pick()
    fireEvent.click(screen.getByRole('button', { name: 'Remove attachment' }))
    expect(screen.queryByTestId('staged-image')).toBeNull()
    await click(sendBtn())
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(lastJSONRequest().body).toEqual({ type: 'key', key: 'Enter' })
  })

  it('Send posts text and image once, then clears the chip and field', async () => {
    render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'look at this' } })
    await pick()
    await sendWithImage()
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(lastJSONRequest().body).toEqual({
      type: 'image',
      text: 'look at this',
      images: [{ name: 'a.png', type: 'image/png', data: 'eA==' }],
    })
    expect(screen.queryByTestId('staged-image')).toBeNull()
    expect(field().value).toBe('')
  })

  const pickMany = async (...names: string[]) => {
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: names.map((n) => new File(['x'], n, { type: 'image/png' })) } })
    await waitFor(() => expect(screen.getAllByTestId('staged-image')).toHaveLength(names.length))
  }

  it('two files in one pick show two chips; one Send posts both in order with the text', async () => {
    render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'both' } })
    await pickMany('a.png', 'b.png')
    expect(screen.getAllByTestId('staged-image')).toHaveLength(2)
    await sendWithImage()
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(lastJSONRequest().body).toEqual({
      type: 'image',
      text: 'both',
      images: [
        { name: 'a.png', type: 'image/png', data: 'eA==' },
        { name: 'b.png', type: 'image/png', data: 'eA==' },
      ],
    })
    expect(screen.queryByTestId('staged-image')).toBeNull()
    expect(field().value).toBe('')
  })

  it('a failed send keeps both chips', async () => {
    vi.mocked(fetch).mockResolvedValueOnce({ ok: false, status: 500 } as Response)
    render(<MobileInputBar address={runAddress} />)
    await pickMany('a.png', 'b.png')
    await sendWithImage()
    expect(screen.getByTestId('send-error').textContent).toContain('HTTP 500')
    expect(screen.getAllByTestId('staged-image')).toHaveLength(2)
  })

  it('removing one chip leaves the other, and Send posts only that one', async () => {
    render(<MobileInputBar address={runAddress} />)
    await pickMany('a.png', 'b.png')
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove attachment' })[0])
    const chips = screen.getAllByTestId('staged-image')
    expect(chips).toHaveLength(1)
    expect(chips[0].textContent).toContain('b.png')
    await sendWithImage()
    expect(lastJSONRequest().body).toMatchObject({ images: [{ name: 'b.png' }] })
  })

  it('a pick past the size cap keeps the files that fit and names how many were skipped', async () => {
    render(<MobileInputBar address={runAddress} />)
    const big = new File(['x'], 'big.png', { type: 'image/png' })
    Object.defineProperty(big, 'size', { value: 40 * 1024 * 1024 })
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [new File(['x'], 'a.png', { type: 'image/png' }), big] } })
    await waitFor(() => expect(screen.getAllByTestId('staged-image')).toHaveLength(1))
    expect(screen.getByTestId('send-error').textContent).toContain('1 file skipped')
  })

  it('a failed image send keeps the chip and the text, and retry delivers', async () => {
    vi.mocked(fetch).mockResolvedValueOnce({ ok: false, status: 500 } as Response)
    render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'look at this' } })
    await pick()
    await sendWithImage()
    expect(screen.getByTestId('send-error').textContent).toContain('HTTP 500')
    expect(screen.getByTestId('staged-image')).toBeTruthy()
    expect(field().value).toBe('look at this')

    await sendWithImage()
    expect(fetch).toHaveBeenCalledTimes(2)
    expect(screen.queryByTestId('staged-image')).toBeNull()
    expect(field().value).toBe('')
  })
})

describe('MobileInputBar pick still normalizing', () => {
  it('Send does nothing while a picked image is still decoding', async () => {
    let resolveBitmap!: (bitmap: ImageBitmap) => void
    const decode = vi.fn(() => new Promise<ImageBitmap>((r) => { resolveBitmap = r }))
    vi.stubGlobal('createImageBitmap', decode)
    render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'look at this' } })

    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    fireEvent.change(input, { target: { files: [new File(['heic'], 'IMG_1234.HEIC', { type: 'image/heic' })] } })
    // The decode goes through the stage queue, so it starts a tick after the pick.
    await waitFor(() => expect(decode).toHaveBeenCalled())

    // No chip yet, and a Send now would type a bare Enter into the agent's terminal.
    await click(sendBtn())
    expect(fetch).not.toHaveBeenCalled()
    expect(screen.queryByTestId('send-error')).toBeNull()
    expect(screen.queryByTestId('staged-image')).toBeNull()

    await act(async () => {
      resolveBitmap({ width: 4000, height: 3000, close: () => {} } as unknown as ImageBitmap)
    })
    await waitFor(() => expect(screen.getByTestId('staged-image')).toBeTruthy())
  })

  it('keeps Send disabled while a second attach is still decoding after the first settles, then stages both', async () => {
    const decodes: ((bitmap: ImageBitmap) => void)[] = []
    const decode = vi.fn(() => new Promise<ImageBitmap>((r) => decodes.push(r)))
    vi.stubGlobal('createImageBitmap', decode)
    render(<MobileInputBar address={runAddress} />)
    fireEvent.change(field(), { target: { value: 'look at this' } })
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    const pick = (name: string) =>
      fireEvent.change(input, { target: { files: [new File(['heic'], name, { type: 'image/heic' })] } })
    const send = () => screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement
    const bitmap = () => ({ width: 4000, height: 3000, close: () => {} }) as unknown as ImageBitmap

    pick('IMG_1.HEIC')
    await waitFor(() => expect(decode).toHaveBeenCalledTimes(1))
    // A second attach arrives while the first is still decoding; it queues behind it.
    pick('IMG_2.HEIC')
    await waitFor(() => expect(send().disabled).toBe(true))

    // The first attach settling must not open the gate: the second is still decoding.
    await act(async () => decodes[0](bitmap()))
    expect(send().disabled).toBe(true)
    fireEvent.click(send())
    fireEvent.keyDown(field(), { key: 'Enter', ctrlKey: true })
    expect(fetch).not.toHaveBeenCalled()
    expect(screen.queryByTestId('send-error')).toBeNull()

    await act(async () => decodes[1](bitmap()))
    await waitFor(() => expect(screen.getAllByTestId('staged-image')).toHaveLength(2))
    const chips = screen.getAllByTestId('staged-image')
    expect(chips[0].textContent).toContain('IMG_1')
    expect(chips[1].textContent).toContain('IMG_2')
    expect(send().disabled).toBe(false)
  })
})

describe('composer auto-grow', () => {
  it('caps at 40% of the viewport', () => {
    expect(composerMaxHeight(800)).toBe(320)
    expect(composerMaxHeight(400)).toBe(160)
  })

  it('grows to the cap then scrolls internally', () => {
    vi.stubGlobal('visualViewport', { height: 500 })
    render(<MobileInputBar address={runAddress} />)
    const field = screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement
    expect(field.className).toContain('composer-field')

    Object.defineProperty(field, 'scrollHeight', { configurable: true, value: 120 })
    fireEvent.change(field, { target: { value: 'a\nb\nc' } })
    expect(field.style.height).toBe('120px')
    expect(field.style.overflowY).toBe('hidden')

    Object.defineProperty(field, 'scrollHeight', { configurable: true, value: 900 })
    fireEvent.change(field, { target: { value: 'x\n'.repeat(30) } })
    expect(field.style.height).toBe('200px')
    expect(field.style.overflowY).toBe('auto')
  })

  it('Send, voice and attach have a hit area of at least 44px', async () => {
    vi.resetModules()
    vi.stubGlobal('SpeechRecognition', class {})
    const { MobileInputBar: Bar } = await import('./MobileInputBar')
    render(<Bar address={runAddress} />)
    for (const el of [
      screen.getByRole('button', { name: 'Send' }),
      screen.getByTitle('Voice input'),
      screen.getByTitle('Attach image'),
    ]) {
      expect(parseInt(el.style.minWidth, 10)).toBeGreaterThanOrEqual(44)
      expect(parseInt(el.style.minHeight, 10)).toBeGreaterThanOrEqual(44)
    }
  })
})

describe('MobileInputBar recorded dictation', () => {
  // A recorder that hands over one chunk on stop, so the store's clip path runs end to end.
  const stubRecorder = () => {
    const track = { stop: vi.fn() }
    vi.stubGlobal('navigator', {
      ...navigator,
      mediaDevices: { getUserMedia: vi.fn(() => Promise.resolve({ getTracks: () => [track] })) },
    })
    vi.stubGlobal('MediaRecorder', class {
      static isTypeSupported = () => true
      mimeType = 'audio/webm'
      ondataavailable: ((e: { data: Blob }) => void) | null = null
      onstop: (() => void) | null = null
      start() {}
      stop() {
        this.ondataavailable?.({ data: new Blob(['audio']) })
        this.onstop?.()
      }
    })
  }

  it('disables the voice button while the clip is being transcribed', async () => {
    transcribe.enabled = true
    stubRecorder()
    render(<MobileInputBar address={runAddress} />)

    await click(await screen.findByTitle('Voice input'))
    await click(screen.getByTitle('Stop recording'))

    const busy = screen.getByTitle('Transcribing…') as HTMLButtonElement
    expect(busy.disabled).toBe(true)
    // The mic button's label alone is not a sign anything is happening.
    const panel = screen.getByText('Transcribing…')
    expect(panel.getAttribute('aria-live')).toBe('polite')
    expect(panel.closest('.composer-transcribing')).toBeTruthy()
    // Text typed now would be overwritten when the transcript lands.
    expect((screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement).readOnly).toBe(true)
  })

  it('keeps a capture started in one bar for its run, and its transcript lands in that run’s field', async () => {
    transcribe.enabled = true
    transcribe.answer = 'hello world'
    stubRecorder()
    const first = render(<MobileInputBar address={runAddress} runLabel="repo/branch" />)
    const second = render(<MobileInputBar address={{ kind: 'run', id: 'run-2' }} />)

    await click(await within(first.container).findByTitle('Voice input'))

    // Both bars render a mic; the one that recorded is the only one with a stop.
    expect(within(first.container).getByTitle('Stop recording')).toBeTruthy()
    expect(within(second.container).queryByTitle('Stop recording')).toBeNull()

    await act(async () => {
      dictation.stop('run:run-1')
    })

    // run-1's composer is still mounted, so the transcript replaces its draft. It is never sent.
    const firstField = within(first.container).getByPlaceholderText(FIELD) as HTMLTextAreaElement
    expect(firstField.value).toBe('hello world')
    expect(fetch).not.toHaveBeenCalled()
    expect(within(second.container).queryByRole('status')).toBeNull()
    expect(JSON.parse(localStorage.getItem('houston-draft:run:run-1') ?? '{}').t).toBe('hello world')
  })
})

describe('MobileInputBar question panel and choices', () => {
  const call = { toolCallId: 'q1', tool: 'AskUserQuestion', status: 'in_progress' as const, seq: 1 }
  const state = {
    tabbed: true, step: 0, count: 2,
    questions: [
      { question: 'Which color?', header: 'Color', multiSelect: false, preview: false, options: [{ label: 'Red' }, { label: 'Blue' }] },
      { question: 'Which size?', header: 'Size', multiSelect: false, preview: false, options: [{ label: 'S' }, { label: 'L' }] },
    ],
  }
  const stubState = (status: number) =>
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ status, ok: status < 300, text: async () => '', json: async () => state } as Response)))

  it('shows the step panel instead of the chips when the pane reports the dialog', async () => {
    stubState(200)
    const { container } = render(<MobileInputBar address={runAddress} choices={['Red', 'Blue']} agent="claude-code" question={{ runId: 'run-1', call }} />)
    await screen.findByText('1 of 2')
    await waitFor(() => expect(screen.queryByTestId('choices')).toBeNull())
    expect(container.querySelector<HTMLElement>('.terminal-question-panel')!.hidden).toBe(false)
  })

  it('keeps the chips and hides the panel when the pane shows no dialog (404)', async () => {
    stubState(404)
    const { container } = render(<MobileInputBar address={runAddress} choices={['Red', 'Blue']} agent="claude-code" question={{ runId: 'run-1', call }} />)
    await waitFor(() => expect(fetch).toHaveBeenCalled())
    await act(async () => { await new Promise((r) => setTimeout(r, 0)) })
    expect(screen.getByTestId('choices')).toBeTruthy()
    expect(container.querySelector<HTMLElement>('.terminal-question-panel')!.hidden).toBe(true)
  })

  it('does not cap or scroll the chips row', () => {
    render(<MobileInputBar address={runAddress} choices={['Red', 'Blue']} agent="claude-code" />)
    const style = screen.getByTestId('choices').style
    expect(style.maxHeight).toBe('')
    expect(style.overflowY).toBe('')
  })

  it('ignores the pane input text as placeholder while a dialog is showing, and uses it otherwise', () => {
    const view = render(<MobileInputBar address={runAddress} choices={['Red']} inputText="Type something." />)
    expect(screen.getByPlaceholderText('Send a message...')).toBeTruthy()
    view.rerender(<MobileInputBar address={runAddress} inputText="Type something." />)
    expect(screen.getByPlaceholderText('Type something.')).toBeTruthy()
  })
})

describe('MobileInputBar send button on touch', () => {
  const field = () => screen.getByPlaceholderText('Send a message...') as HTMLTextAreaElement
  const pointer = (coarse: boolean) =>
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: coarse && q === '(pointer: coarse)', addEventListener() {}, removeEventListener() {} }))

  it('default-prevents pointerdown and mousedown so the textarea keeps focus', () => {
    render(<MobileInputBar address={runAddress} />)
    const send = screen.getByRole('button', { name: 'Send' })
    expect(fireEvent.pointerDown(send)).toBe(false)
    expect(fireEvent.mouseDown(send)).toBe(false)
  })

  it('sends on the first tap after a focus change, and a coarse pointer closes the keyboard', async () => {
    pointer(true)
    render(<MobileInputBar address={runAddress} />)
    field().focus()
    fireEvent.change(field(), { target: { value: 'hello' } })
    field().blur()
    field().focus()
    await click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(lastJSONRequest().body).toMatchObject({ text: 'hello' }))
    expect(document.activeElement).not.toBe(field())
  })

  it('keeps focus in the textarea after a send on a fine pointer', async () => {
    pointer(false)
    render(<MobileInputBar address={runAddress} />)
    field().focus()
    fireEvent.change(field(), { target: { value: 'hello' } })
    await click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(lastJSONRequest().body).toMatchObject({ text: 'hello' }))
    expect(document.activeElement).toBe(field())
  })
})
