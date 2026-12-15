import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchVapidKey, subscribe, unsubscribe } from './push'
import type { PushSubscriptionJSON } from './push'

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status >= 200 && status < 300, status, json: () => Promise.resolve(body) } as Response
}

function textResponse(status: number, body: string): Response {
  return { ok: status >= 200 && status < 300, status, text: () => Promise.resolve(body) } as Response
}

function emptyResponse(status: number): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: () => Promise.reject(new SyntaxError('no body')),
    text: () => Promise.resolve(''),
  } as Response
}

function stubFetch(res: Response) {
  const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(() => Promise.resolve(res))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const sub: PushSubscriptionJSON = {
  endpoint: 'https://push.apple.com/web/abc',
  keys: { p256dh: 'p256dh-key', auth: 'auth-key' },
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('fetchVapidKey', () => {
  it('GETs the key from the same origin', async () => {
    const fetchMock = stubFetch(jsonResponse(200, { publicKey: 'BPublic' }))

    await expect(fetchVapidKey()).resolves.toBe('BPublic')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/push/vapid')
    // A bare fetch is a GET: no method override, no body.
    expect(init).toBeUndefined()
  })

  it('throws with the status on a non-2xx response', async () => {
    stubFetch(jsonResponse(401, { error: 'no token' }))

    await expect(fetchVapidKey()).rejects.toThrow(/401/)
  })

  it('throws on a malformed body', async () => {
    stubFetch(jsonResponse(200, {}))

    await expect(fetchVapidKey()).rejects.toThrow()
  })

  it('throws when the body cannot be read', async () => {
    stubFetch({ ok: true, status: 200, json: () => Promise.reject(new SyntaxError('bad json')) } as Response)

    await expect(fetchVapidKey()).rejects.toThrow()
  })
})

describe('subscribe', () => {
  it('POSTs the subscription as JSON and resolves null when the body is missing (204)', async () => {
    const fetchMock = stubFetch(emptyResponse(204))

    await expect(subscribe(sub)).resolves.toBeNull()
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/push/subscribe')
    expect(init?.method).toBe('POST')
    expect(init?.headers).toEqual({ 'Content-Type': 'application/json' })
    expect(JSON.parse(init?.body as string)).toEqual(sub)
  })

  it('resolves the echoed events the store holds', async () => {
    stubFetch(jsonResponse(200, { events: { reply: false, needsYou: true } }))

    await expect(subscribe(sub)).resolves.toEqual({ reply: false, needsYou: true })
  })

  it('resolves null for a 200 whose events are not two booleans', async () => {
    stubFetch(jsonResponse(200, { events: { reply: 'yes', needsYou: false } }))

    await expect(subscribe(sub)).resolves.toBeNull()
  })

  it('resolves null for a body that is not JSON', async () => {
    stubFetch({ ok: true, status: 200, json: () => Promise.reject(new SyntaxError('bad json')) } as Response)

    // The subscription succeeded; only the echo is unusable.
    await expect(subscribe(sub)).resolves.toBeNull()
  })

  it('posts the events toggles when present', async () => {
    const fetchMock = stubFetch(emptyResponse(204))
    const withEvents: PushSubscriptionJSON = {
      ...sub,
      events: { reply: true, needsYou: false },
    }

    await subscribe(withEvents)
    expect(JSON.parse(fetchMock.mock.calls[0][1]?.body as string)).toEqual({
      endpoint: sub.endpoint,
      keys: sub.keys,
      events: { reply: true, needsYou: false },
    })
  })

  it('throws the server reason on a 400', async () => {
    stubFetch(textResponse(400, 'endpoint host is not a push service\n'))

    await expect(subscribe(sub)).rejects.toThrow('endpoint host is not a push service')
  })

  it('leaves the status in the error when a 400 carries no reason', async () => {
    stubFetch(textResponse(400, ''))

    await expect(subscribe(sub)).rejects.toThrow(/400/)
  })

  it('throws with the status on a 500', async () => {
    stubFetch(textResponse(500, 'boom'))

    await expect(subscribe(sub)).rejects.toThrow(/500/)
  })

  // A lost response rejects like a refused one, so a caller cannot assume the
  // store did not write.
  it('rejects when the request gets no response', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('Failed to fetch'))))

    await expect(subscribe(sub)).rejects.toThrow('Failed to fetch')
  })
})

describe('unsubscribe', () => {
  it('DELETEs the endpoint and tolerates 204', async () => {
    const fetchMock = stubFetch(emptyResponse(204))

    await expect(unsubscribe(sub.endpoint)).resolves.toBeUndefined()
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/push/subscribe')
    expect(init?.method).toBe('DELETE')
    expect(init?.headers).toEqual({ 'Content-Type': 'application/json' })
    expect(JSON.parse(init?.body as string)).toEqual({ endpoint: sub.endpoint })
  })

  it('is idempotent: a 204 for an unknown endpoint is fine', async () => {
    stubFetch(emptyResponse(204))

    await expect(unsubscribe('https://push.apple.com/web/gone')).resolves.toBeUndefined()
  })

  it('throws with the status on a non-2xx response', async () => {
    stubFetch(textResponse(401, 'unauthorized'))

    await expect(unsubscribe(sub.endpoint)).rejects.toThrow(/401/)
  })
})
