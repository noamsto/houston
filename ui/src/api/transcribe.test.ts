import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchTranscribeEnabled, resetTranscribeEnabledForTest, transcribeClip } from './transcribe'

function response(status: number, body: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: () => Promise.resolve(body),
    text: () => Promise.resolve(typeof body === 'string' ? body : JSON.stringify(body)),
  } as Response
}

beforeEach(() => {
  resetTranscribeEnabledForTest()
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('fetchTranscribeEnabled', () => {
  it.each([true, false])('returns the capability the server reports (%s)', async (enabled) => {
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { enabled })))
    vi.stubGlobal('fetch', fetchMock)

    await expect(fetchTranscribeEnabled()).resolves.toBe(enabled)
    expect(fetchMock).toHaveBeenCalledWith('/api/transcribe')
  })

  it('asks the server once, however often it is called', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { enabled: true })))
    vi.stubGlobal('fetch', fetchMock)

    await Promise.all([fetchTranscribeEnabled(), fetchTranscribeEnabled()])
    await fetchTranscribeEnabled()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['a rejected fetch', () => Promise.reject(new Error('offline'))],
    ['a fetch that throws synchronously', () => { throw new Error('boom') }],
    ['a non-ok status', () => Promise.resolve(response(404, {}))],
    ['a body that is not JSON', () => Promise.resolve({ ok: true } as Response)],
  ])('resolves false on %s and asks again next time', async (_name, impl) => {
    const fetchMock = vi.fn(impl)
    vi.stubGlobal('fetch', fetchMock)

    await expect(fetchTranscribeEnabled()).resolves.toBe(false)
    await expect(fetchTranscribeEnabled()).resolves.toBe(false)
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('keeps a definitive {enabled:false} for the page', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { enabled: false })))
    vi.stubGlobal('fetch', fetchMock)

    await fetchTranscribeEnabled()
    await fetchTranscribeEnabled()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('recovers when a failed first check is followed by an answer', async () => {
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(response(200, { enabled: true }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(fetchTranscribeEnabled()).resolves.toBe(false)
    await expect(fetchTranscribeEnabled()).resolves.toBe(true)
  })
})

describe('transcribeClip', () => {
  const clip = new Blob(['audio'], { type: 'audio/webm' })

  it('posts the clip with its own content type and returns the text', async () => {
    const fetchMock = vi.fn<typeof fetch>(() => Promise.resolve(response(200, { text: 'hello world' })))
    vi.stubGlobal('fetch', fetchMock)

    await expect(transcribeClip(clip)).resolves.toEqual({ ok: true, text: 'hello world' })

    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/transcribe')
    expect(init?.method).toBe('POST')
    expect(init?.body).toBe(clip)
    expect(init?.headers).toEqual({ 'Content-Type': 'audio/webm' })
  })

  it('surfaces the server message of a non-ok response verbatim', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(502, 'transcription endpoint returned HTTP 502: quota\n'))))

    await expect(transcribeClip(clip)).resolves.toEqual({
      ok: false,
      error: 'transcription endpoint returned HTTP 502: quota',
      retryable: true,
    })
  })

  it('names the status when a non-ok response has no body', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(500, ''))))

    await expect(transcribeClip(clip)).resolves.toEqual({ ok: false, error: 'transcription failed: HTTP 500', retryable: true })
  })

  it('maps a network error to offline', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('failed to fetch'))))

    await expect(transcribeClip(clip)).resolves.toEqual({ ok: false, error: 'offline', retryable: true })
  })

  it('maps a client timeout to a timeout message', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new DOMException('timed out', 'TimeoutError'))))

    await expect(transcribeClip(clip)).resolves.toEqual({ ok: false, error: 'transcription timed out', retryable: true })
  })

  it('returns empty text when the server answers with no text', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, {}))))

    await expect(transcribeClip(clip)).resolves.toEqual({ ok: true, text: '' })
  })

  it.each([
    ['a rejected fetch', () => Promise.reject(new TypeError('failed to fetch')), true],
    ['a timeout abort', () => Promise.reject(new DOMException('timed out', 'TimeoutError')), true],
    ['HTTP 401', () => Promise.resolve(response(401, 'unauthorized')), true],
    ['HTTP 429', () => Promise.resolve(response(429, 'slow down')), true],
    ['HTTP 502', () => Promise.resolve(response(502, 'upstream down')), true],
    ['HTTP 400', () => Promise.resolve(response(400, 'could not read clip')), false],
    ['HTTP 413', () => Promise.resolve(response(413, 'clip too large')), false],
    ['HTTP 415', () => Promise.resolve(response(415, 'unsupported content type')), false],
  ])('marks %s retryable: %s', async (_name, impl, retryable) => {
    vi.stubGlobal('fetch', vi.fn(impl))

    await expect(transcribeClip(clip)).resolves.toMatchObject({ ok: false, retryable })
  })
})
