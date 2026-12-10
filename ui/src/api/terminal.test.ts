import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchPendingInput, readPendingInput, sendImages, sendKey, sendText, terminalKey, terminalSocketPath, type TerminalAddress } from './terminal'

const runAddr: TerminalAddress = { kind: 'run', id: 'run-1' }

function lastRequest(): { url: string; init: RequestInit } {
  const calls = vi.mocked(fetch).mock.calls
  const [url, init] = calls[calls.length - 1]
  return { url: String(url), init: init as RequestInit }
}

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: true } as Response)))
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('terminalKey', () => {
  it('formats a run address', () => {
    expect(terminalKey(runAddr)).toBe('run:run-1')
  })
})

describe('terminalSocketPath', () => {
  it('points at the run terminal route, encoding the id', () => {
    expect(terminalSocketPath({ kind: 'run', id: 'a/b' })).toBe('/api/runs/a%2Fb/terminal')
  })
})

describe('sendText', () => {
  it('JSON POST to /api/runs/:id/input', async () => {
    await sendText(runAddr, 'echo hi')
    const { url, init } = lastRequest()
    expect(url).toBe('/api/runs/run-1/input')
    expect(init.headers).toEqual({ 'Content-Type': 'application/json' })
    expect(JSON.parse(String(init.body))).toEqual({ type: 'text', text: 'echo hi' })
  })

  it('encodes a run id containing a slash', async () => {
    await sendText({ kind: 'run', id: 'a/b' }, 'x')
    expect(lastRequest().url).toBe('/api/runs/a%2Fb/input')
  })
})

describe('sendKey', () => {
  it('JSON POST with type key, no implicit Enter', async () => {
    await sendKey(runAddr, 'Escape')
    const { url, init } = lastRequest()
    expect(url).toBe('/api/runs/run-1/input')
    expect(JSON.parse(String(init.body))).toEqual({ type: 'key', key: 'Escape' })
  })
})

describe('sendImages', () => {
  const image = { name: 'a.png', type: 'image/png', data: 'ZGF0YQ==' }

  it('JSON POST with type image, text, and an images array and a 60s timeout', async () => {
    const timeout = vi.spyOn(AbortSignal, 'timeout')
    const second = { ...image, name: 'b.png' }
    await sendImages(runAddr, 'look at this', [image, second])
    const { url, init } = lastRequest()
    expect(url).toBe('/api/runs/run-1/input')
    expect(JSON.parse(String(init.body))).toEqual({ type: 'image', text: 'look at this', images: [image, second] })
    expect(timeout).toHaveBeenCalledWith(60000)
  })
})

describe('error mapping', () => {
  it('401 reads as a session expiry', async () => {
    vi.mocked(fetch).mockResolvedValue({ ok: false, status: 401 } as Response)
    expect(await sendText(runAddr, 'x')).toBe('session expired — reload')
  })

  it('other non-ok statuses read as HTTP <status>', async () => {
    vi.mocked(fetch).mockResolvedValue({ ok: false, status: 409 } as Response)
    expect(await sendText(runAddr, 'x')).toBe('HTTP 409')
  })

  it('409 surfaces the server text', async () => {
    vi.mocked(fetch).mockResolvedValue({ ok: false, status: 409, text: async () => 'run is working\n' } as Response)
    expect(await sendText(runAddr, 'x')).toBe("can't send: run is working")
  })

  it('409 with an empty body reads as HTTP 409', async () => {
    vi.mocked(fetch).mockResolvedValue({ ok: false, status: 409, text: async () => '' } as Response)
    expect(await sendText(runAddr, 'x')).toBe('HTTP 409')
  })

  it('a rejected fetch reads as offline', async () => {
    vi.mocked(fetch).mockRejectedValue(new TypeError('Failed to fetch'))
    expect(await sendKey(runAddr, 'Escape')).toBe('offline')
  })

  it('a timeout DOMException reads as timed out', async () => {
    vi.mocked(fetch).mockRejectedValue(new DOMException('The operation timed out.', 'TimeoutError'))
    expect(await sendKey(runAddr, 'Escape')).toBe('timed out')
  })

  it('a timeout on sendText warns the text may have been partly sent', async () => {
    vi.mocked(fetch).mockRejectedValue(new DOMException('The operation timed out.', 'TimeoutError'))
    expect(await sendText(runAddr, 'x')).toEqual(expect.stringContaining('may have been partly sent'))
  })

  it('502 with partial true warns the send may have been partly sent', async () => {
    vi.mocked(fetch).mockResolvedValue({
      ok: false,
      status: 502,
      json: async () => ({ partial: true }),
    } as Response)
    expect(await sendText(runAddr, 'x')).toEqual(expect.stringContaining('may have been partly sent'))
  })

  it('502 with an empty body reads as HTTP 502', async () => {
    vi.mocked(fetch).mockResolvedValue({
      ok: false,
      status: 502,
      json: async () => ({}),
    } as Response)
    expect(await sendText(runAddr, 'x')).toBe('HTTP 502')
  })

  it('502 whose json rejects reads as HTTP 502', async () => {
    vi.mocked(fetch).mockResolvedValue({
      ok: false,
      status: 502,
      json: async () => {
        throw new SyntaxError('Unexpected token')
      },
    } as unknown as Response)
    expect(await sendText(runAddr, 'x')).toBe('HTTP 502')
  })
})

describe('pending input and clear_first', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('fetchPendingInput returns the text, and "" on any failure', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => ({ text: 'abc' }) })))
    expect(await fetchPendingInput({ kind: 'run', id: 'r1' })).toBe('abc')
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 404 })))
    expect(await fetchPendingInput({ kind: 'run', id: 'r1' })).toBe('')
    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('x') }))
    expect(await fetchPendingInput({ kind: 'run', id: 'r1' })).toBe('')
  })

  describe('readPendingInput', () => {
    const addr: TerminalAddress = { kind: 'run', id: 'r1' }

    it('reads the text of a 200', async () => {
      vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => ({ text: 'abc' }) })))
      expect(await readPendingInput(addr)).toEqual({ ok: true, text: 'abc' })
    })

    it('reads an empty prompt when the field is missing', async () => {
      vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => ({}) })))
      expect(await readPendingInput(addr)).toEqual({ ok: true, text: '' })
    })

    it.each([
      ['a non-2xx', () => Promise.resolve({ ok: false, status: 404 })],
      ['a thrown fetch', () => Promise.reject(new Error('x'))],
      ['a body that is not JSON', () => Promise.resolve({ ok: true, json: () => Promise.reject(new SyntaxError('bad')) })],
      ['a body that is not an object', () => Promise.resolve({ ok: true, json: async () => null })],
      ['a text that is not a string', () => Promise.resolve({ ok: true, json: async () => ({ text: 7 }) })],
    ])('reports a failed read on %s', async (_name, impl) => {
      vi.stubGlobal('fetch', vi.fn(impl))
      expect(await readPendingInput(addr)).toEqual({ ok: false })
    })
  })

  it('fetchPendingInput maps every failed read and a missing field to ""', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => ({}) })))
    expect(await fetchPendingInput({ kind: 'run', id: 'r1' })).toBe('')
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => null })))
    expect(await fetchPendingInput({ kind: 'run', id: 'r1' })).toBe('')
  })

  it('adds clear_first only when requested', async () => {
    const m = vi.fn(async () => ({ ok: true }))
    vi.stubGlobal('fetch', m)
    await sendText({ kind: 'run', id: 'r1' }, 'a')
    await sendText({ kind: 'run', id: 'r1' }, 'a', { clearFirst: true })
    await sendImages({ kind: 'run', id: 'r1' }, 'a', [], { clearFirst: true })
    const bodies = m.mock.calls.map((c) => JSON.parse(String((c as unknown as [string, RequestInit])[1].body)) as unknown)
    expect(bodies).toEqual([
      { type: 'text', text: 'a' },
      { type: 'text', text: 'a', clear_first: true },
      { type: 'image', text: 'a', images: [], clear_first: true },
    ])
  })
})
