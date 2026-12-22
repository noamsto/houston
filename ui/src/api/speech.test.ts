import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchSpeechEnabled, fetchSpeechPart, fetchVoiceGender, resetSpeechEnabledForTest } from './speech'

function response(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: new Headers(headers),
    json: () => Promise.resolve(body),
    text: () => Promise.resolve(typeof body === 'string' ? body : JSON.stringify(body)),
    blob: () => Promise.resolve(new Blob(['wav'], { type: 'audio/wav' })),
  } as Response
}

beforeEach(() => {
  resetSpeechEnabledForTest()
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('fetchSpeechEnabled', () => {
  it.each([true, false])('returns the capability the server reports (%s)', async (enabled) => {
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { enabled })))
    vi.stubGlobal('fetch', fetchMock)

    await expect(fetchSpeechEnabled()).resolves.toBe(enabled)
    expect(fetchMock).toHaveBeenCalledWith('/api/speech')
  })

  it('asks the server once, however often it is called', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { enabled: true })))
    vi.stubGlobal('fetch', fetchMock)

    await Promise.all([fetchSpeechEnabled(), fetchSpeechEnabled()])
    await fetchSpeechEnabled()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['a rejected fetch', () => Promise.reject(new Error('offline'))],
    ['a fetch that throws synchronously', () => { throw new Error('boom') }],
    ['a non-ok status', () => Promise.resolve(response(404, {}))],
    ['a body that is not JSON', () => Promise.resolve({ ok: true } as Response)],
  ])('caches false on %s', async (_name, impl) => {
    const fetchMock = vi.fn(impl)
    vi.stubGlobal('fetch', fetchMock)

    await expect(fetchSpeechEnabled()).resolves.toBe(false)
    await expect(fetchSpeechEnabled()).resolves.toBe(false)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})

describe('fetchVoiceGender', () => {
  it.each([
    ['f', 'f'],
    ['m', 'm'],
  ] as const)('reads the feminine or masculine gender the server reports (%s)', async (wire, want) => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, { enabled: true, voice_gender: wire }))))
    await expect(fetchVoiceGender()).resolves.toBe(want)
  })

  it.each([[''], ['x'], [null], [42]])('reports no gender for %j', async (voiceGender) => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, { enabled: true, voice_gender: voiceGender }))))
    await expect(fetchVoiceGender()).resolves.toBeNull()
  })

  it('shares one request with the capability probe', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { enabled: true, voice_gender: 'f' })))
    vi.stubGlobal('fetch', fetchMock)
    await Promise.all([fetchSpeechEnabled(), fetchVoiceGender()])
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})

describe('fetchSpeechPart', () => {
  it('requests the encoded part URL and reads the part count and truncation from the headers', async () => {
    const fetchMock = vi.fn<typeof fetch>(() =>
      Promise.resolve(response(200, '', { 'X-Houston-Speech-Parts': '3', 'X-Houston-Speech-Truncated': '1' })),
    )
    vi.stubGlobal('fetch', fetchMock)

    const got = await fetchSpeechPart('a/b c', 'e 1', 7, 2)

    expect(fetchMock.mock.calls[0][0]).toBe('/api/runs/a%2Fb%20c/chat/speech?epoch=e%201&seq=7&part=2')
    expect(got).toMatchObject({ ok: true, parts: 3, truncated: true })
    expect(got.ok && got.blob.size).toBe(3)
  })

  it.each([[null], ['0'], ['abc'], ['-2'], ['1.5']])('counts one part when the header is %s', async (header) => {
    const headers: Record<string, string> = header === null ? {} : { 'X-Houston-Speech-Parts': header }
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, '', headers))))

    await expect(fetchSpeechPart('r', 'e', 1, 0)).resolves.toMatchObject({ ok: true, parts: 1, truncated: false })
  })

  it.each([['0'], ['true'], ['2'], [null]])('does not report truncation when the header is %s', async (header) => {
    const headers: Record<string, string> = header === null ? {} : { 'X-Houston-Speech-Truncated': header }
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, '', headers))))

    await expect(fetchSpeechPart('r', 'e', 1, 0)).resolves.toMatchObject({ ok: true, truncated: false })
  })

  it.each([
    [encodeURIComponent('שלום world'), 'שלום world'],
    ['%E0%A4%A', undefined],
  ])('decodes the spoken text header %s, and keeps the audio when it cannot', async (header, text) => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, '', { 'X-Houston-Speech-Text': header }))))
    const got = await fetchSpeechPart('r', 'e', 1, 0)
    expect(got.ok && got.text).toBe(text)
  })

  it('reports the trimmed response text of a non-2xx', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(502, '  upstream down\n', { 'Content-Type': 'text/plain; charset=utf-8' }))))

    await expect(fetchSpeechPart('r', 'e', 1, 0)).resolves.toEqual({ ok: false, error: 'upstream down' })
  })

  it('uses the fallback for an HTML error page', async () => {
    const html = '<html>bad gateway</html>'
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(502, html, { 'Content-Type': 'text/html; charset=utf-8' }))))

    await expect(fetchSpeechPart('r', 'e', 1, 0)).resolves.toEqual({ ok: false, error: 'narration failed (HTTP 502)' })
  })

  it('uses the fallback for a plain-text body over 200 characters', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(502, 'x'.repeat(201), { 'Content-Type': 'text/plain' }))))

    await expect(fetchSpeechPart('r', 'e', 1, 0)).resolves.toEqual({ ok: false, error: 'narration failed (HTTP 502)' })
  })

  it('names the status when a non-2xx has no text', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(504, '  ', { 'Content-Type': 'text/plain' }))))

    await expect(fetchSpeechPart('r', 'e', 1, 0)).resolves.toEqual({ ok: false, error: 'narration failed (HTTP 504)' })
  })

  it('maps a network failure to narration unavailable', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new Error('offline'))))

    await expect(fetchSpeechPart('r', 'e', 1, 0)).resolves.toEqual({ ok: false, error: 'narration unavailable' })
  })

  it("aborts the request when the caller's signal aborts", async () => {
    let sent: AbortSignal | null | undefined
    vi.stubGlobal('fetch', vi.fn((_url: string, init?: RequestInit) => {
      sent = init?.signal
      return new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
      })
    }))
    const caller = new AbortController()

    const pending = fetchSpeechPart('r', 'e', 1, 0, caller.signal)
    caller.abort()

    await expect(pending).resolves.toEqual({ ok: false, error: 'narration unavailable' })
    expect(sent?.aborted).toBe(true)
  })

  it('aborts a request that is already cancelled', async () => {
    vi.stubGlobal('fetch', vi.fn((_url: string, init?: RequestInit) =>
      init?.signal?.aborted ? Promise.reject(new DOMException('aborted', 'AbortError')) : Promise.resolve(response(200, '')),
    ))
    const caller = new AbortController()
    caller.abort()

    await expect(fetchSpeechPart('r', 'e', 1, 0, caller.signal)).resolves.toEqual({ ok: false, error: 'narration unavailable' })
  })

  it('gives up after 70 seconds', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', vi.fn((_url: string, init?: RequestInit) =>
      new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
      }),
    ))

    const pending = fetchSpeechPart('r', 'e', 1, 0)
    await vi.advanceTimersByTimeAsync(69999)
    let settled = false
    void pending.then(() => { settled = true })
    await vi.advanceTimersByTimeAsync(0)
    expect(settled).toBe(false)

    await vi.advanceTimersByTimeAsync(1)
    await expect(pending).resolves.toEqual({ ok: false, error: 'narration unavailable' })
  })

  it('clears the timer once the request settles', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, ''))))

    await fetchSpeechPart('r', 'e', 1, 0)

    expect(vi.getTimerCount()).toBe(0)
  })

  it('calls onMeta with parsed headers while blob() is still pending, then resolves with the blob', async () => {
    let resolveBlob!: (b: Blob) => void
    const blobPromise = new Promise<Blob>((r) => {
      resolveBlob = r
    })
    const res = {
      ok: true,
      status: 200,
      headers: new Headers({ 'X-Houston-Speech-Parts': '3' }),
      blob: () => blobPromise,
    } as Response
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(res)))

    const onMeta = vi.fn()
    const pending = fetchSpeechPart('r', 'e', 1, 0, undefined, onMeta)
    let settled = false
    void pending.then(() => {
      settled = true
    })

    await new Promise<void>((r) => setTimeout(r, 0))
    expect(onMeta).toHaveBeenCalledTimes(1)
    expect(onMeta).toHaveBeenCalledWith({ parts: 3, truncated: false })
    expect(settled).toBe(false)

    const blob = new Blob(['wav'], { type: 'audio/wav' })
    resolveBlob(blob)
    await expect(pending).resolves.toEqual({ ok: true, blob, parts: 3, truncated: false })
  })

  it('does not call onMeta on HTTP 502 error responses', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() =>
        Promise.resolve(
          response(502, 'upstream down', { 'Content-Type': 'text/plain', 'X-Houston-Speech-Parts': '3' }),
        ),
      ),
    )
    const onMeta = vi.fn()

    await expect(fetchSpeechPart('r', 'e', 1, 0, undefined, onMeta)).resolves.toEqual({
      ok: false,
      error: 'upstream down',
    })
    expect(onMeta).not.toHaveBeenCalled()
  })
})
