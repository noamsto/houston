import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { startPresence } from './presence'

type Post = { visible: boolean; id: string }

function stubFetch(res: Response = emptyResponse()) {
  const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(() => Promise.resolve(res))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

function emptyResponse(): Response {
  return { ok: true, status: 204, text: () => Promise.resolve('') } as Response
}

function bodies(fetchMock: ReturnType<typeof stubFetch>): Post[] {
  return fetchMock.mock.calls.map((call) => JSON.parse(call[1]?.body as string) as Post)
}

function setVisibility(state: DocumentVisibilityState) {
  Object.defineProperty(document, 'visibilityState', { get: () => state, configurable: true })
}

beforeEach(() => {
  vi.useFakeTimers()
  setVisibility('visible')
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('startPresence', () => {
  it('posts visible immediately and every 20s with one opaque id', async () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-1' })
    const fetchMock = stubFetch()

    const stop = startPresence()

    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/presence')
    expect(fetchMock.mock.calls[0][1]?.method).toBe('POST')
    expect(fetchMock.mock.calls[0][1]?.headers).toEqual({ 'Content-Type': 'application/json' })
    expect(bodies(fetchMock)).toEqual([{ visible: true, id: 'page-1' }])

    await vi.advanceTimersByTimeAsync(20_000)
    expect(fetchMock).toHaveBeenCalledTimes(2)

    await vi.advanceTimersByTimeAsync(40_000)
    expect(fetchMock).toHaveBeenCalledTimes(4)
    expect(bodies(fetchMock)).toEqual(Array(4).fill({ visible: true, id: 'page-1' }))

    stop()
  })

  it('mints a distinct opaque id per call', () => {
    vi.stubGlobal('crypto', {})
    const fetchMock = stubFetch()

    const stopA = startPresence()
    const stopB = startPresence()
    const [a, b] = bodies(fetchMock).map((p) => p.id)
    expect(a).not.toBe(b)
    expect(a).toMatch(/^[a-z0-9]+$/i)
    expect(b).toMatch(/^[a-z0-9]+$/i)

    stopA()
    stopB()
  })

  it('mints a random string when crypto.randomUUID is unavailable', async () => {
    vi.stubGlobal('crypto', {})
    const fetchMock = stubFetch()

    const stop = startPresence()
    await vi.advanceTimersByTimeAsync(20_000)

    const posts = bodies(fetchMock)
    expect(posts).toHaveLength(2)
    const id = posts[0].id
    expect(typeof id).toBe('string')
    expect(id.length).toBeGreaterThan(8)
    expect(posts[1].id).toBe(id)

    stop()
  })

  it('posts nothing and leaves no timer when the page starts hidden', async () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-9' })
    const fetchMock = stubFetch()
    setVisibility('hidden')

    const stop = startPresence()

    // Nothing is announced until the owner sees the page: a background tab must
    // not suppress pushes for its first minute.
    expect(fetchMock).not.toHaveBeenCalled()
    expect(vi.getTimerCount()).toBe(0)

    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchMock).not.toHaveBeenCalled()

    stop()
    expect(bodies(fetchMock)).toEqual([{ visible: false, id: 'page-9' }])
  })

  it('posts visible once immediately when the page starts visible', () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-10' })
    const fetchMock = stubFetch()

    const stop = startPresence()

    expect(bodies(fetchMock)).toEqual([{ visible: true, id: 'page-10' }])
    expect(vi.getTimerCount()).toBe(1)

    stop()
  })

  it('skips the heartbeat while the document is hidden', async () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-2' })
    const fetchMock = stubFetch()

    const stop = startPresence()
    setVisibility('hidden')
    await vi.advanceTimersByTimeAsync(60_000)

    expect(fetchMock).toHaveBeenCalledTimes(1)
    stop()
  })

  it('reports hidden and stops the heartbeat on visibilitychange', async () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-3' })
    const fetchMock = stubFetch()

    const stop = startPresence()
    setVisibility('hidden')
    document.dispatchEvent(new Event('visibilitychange'))

    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(bodies(fetchMock)[1]).toEqual({ visible: false, id: 'page-3' })

    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchMock).toHaveBeenCalledTimes(2)

    stop()
  })

  it('resumes the heartbeat when the page becomes visible again', async () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-4' })
    const fetchMock = stubFetch()

    const stop = startPresence()
    setVisibility('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
    setVisibility('visible')
    document.dispatchEvent(new Event('visibilitychange'))

    expect(bodies(fetchMock)).toEqual([
      { visible: true, id: 'page-4' },
      { visible: false, id: 'page-4' },
      { visible: true, id: 'page-4' },
    ])

    await vi.advanceTimersByTimeAsync(20_000)
    expect(fetchMock).toHaveBeenCalledTimes(4)

    stop()
  })

  it('reports hidden on pagehide', () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-5' })
    const fetchMock = stubFetch()

    const stop = startPresence()
    window.dispatchEvent(new Event('pagehide'))

    expect(bodies(fetchMock)[1]).toEqual({ visible: false, id: 'page-5' })
    stop()
  })

  it('stop posts hidden once, clears every timer and listener, and is idempotent', async () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-6' })
    const fetchMock = stubFetch()

    const stop = startPresence()
    stop()

    expect(bodies(fetchMock)).toEqual([
      { visible: true, id: 'page-6' },
      { visible: false, id: 'page-6' },
    ])
    expect(vi.getTimerCount()).toBe(0)

    await vi.advanceTimersByTimeAsync(60_000)
    window.dispatchEvent(new Event('pagehide'))
    document.dispatchEvent(new Event('visibilitychange'))
    stop()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('leaves no timer when stopped from a hidden page', async () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-7' })
    const fetchMock = stubFetch()

    const stop = startPresence()
    setVisibility('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
    stop()

    expect(vi.getTimerCount()).toBe(0)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchMock).toHaveBeenCalledTimes(3)
    expect(bodies(fetchMock)[2]).toEqual({ visible: false, id: 'page-7' })
  })

  it('swallows failed posts', async () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'page-8' })
    const fetchMock = vi.fn(() => Promise.reject(new TypeError('offline')))
    vi.stubGlobal('fetch', fetchMock)

    const stop = startPresence()
    await vi.advanceTimersByTimeAsync(40_000)
    window.dispatchEvent(new Event('pagehide'))
    stop()

    expect(fetchMock).toHaveBeenCalledTimes(5)
    // No unhandled rejection: the suite fails if one escapes.
    await Promise.resolve()
  })
})
