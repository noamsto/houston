import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// Importing the module must stay cheap: the real App pulls in the whole fleet
// shell, and only the bootstrap side effects are under test here.
vi.mock('./App', () => ({ default: () => null }))

type FetchCall = { url: string; init?: RequestInit }

function stubFetch() {
  const calls: FetchCall[] = []
  const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>((url, init) => {
    calls.push({ url, init })
    // A resolved 204 keeps the immediate presence POST from rejecting; the real
    // bootstrap swallows rejections too, but this test must not hit the network.
    return Promise.resolve({ ok: true, status: 204 } as Response)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

function stubServiceWorker(register: (url: string, opts?: RegistrationOptions) => Promise<unknown>) {
  Object.defineProperty(navigator, 'serviceWorker', {
    value: { register },
    configurable: true,
    writable: true,
  })
}

function removeServiceWorker() {
  Object.defineProperty(navigator, 'serviceWorker', {
    value: undefined,
    configurable: true,
    writable: true,
  })
}

function seedRoot() {
  document.body.innerHTML = '<div id="root"></div>'
}

function presenceBodies(fetchMock: ReturnType<typeof stubFetch>): unknown[] {
  return fetchMock.mock.calls
    .filter((call) => call[0] === '/api/presence')
    .map((call) => JSON.parse(call[1]?.body as string) as unknown)
}

beforeEach(() => {
  vi.resetModules()
  // The heartbeat must not fire real timers behind the test's back.
  vi.useFakeTimers()
  seedRoot()
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('main bootstrap', () => {
  it('registers /sw.js at scope / and posts presence visible once', async () => {
    const register = vi.fn(() => Promise.resolve({ scope: '/' }))
    stubServiceWorker(register)
    const fetchMock = stubFetch()

    await import('./main')

    expect(register).toHaveBeenCalledTimes(1)
    expect(register.mock.calls[0]).toEqual(['/sw.js', { scope: '/' }])

    const bodies = presenceBodies(fetchMock) as { visible?: boolean; id?: string }[]
    expect(bodies).toHaveLength(1)
    expect(bodies[0].visible).toBe(true)
    expect(typeof bodies[0].id).toBe('string')
  })

  it('imports without throwing when navigator.serviceWorker is absent', async () => {
    removeServiceWorker()
    const fetchMock = stubFetch()

    await expect(import('./main')).resolves.toBeTruthy()
    // Presence does not depend on the service worker, so it still starts.
    expect(presenceBodies(fetchMock)).toHaveLength(1)
  })

  it('registerServiceWorker returns quietly without the service worker API', async () => {
    removeServiceWorker()
    stubFetch()

    const mod = await import('./main')

    expect(() => mod.registerServiceWorker()).not.toThrow()
    expect(mod.registerServiceWorker()).toBeUndefined()
  })
})
