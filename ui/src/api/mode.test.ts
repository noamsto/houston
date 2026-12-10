import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchMode, setSuperAgentNameForTest, subscribeSuperAgentName, superAgentName } from './mode'

function response(status: number, body: unknown): Response {
  return { ok: status >= 200 && status < 300, status, json: () => Promise.resolve(body) } as Response
}

afterEach(() => {
  vi.unstubAllGlobals()
  setSuperAgentNameForTest(null)
})

describe('fetchMode', () => {
  it('returns the mode the server names', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { mode: 'tmux' })))
    vi.stubGlobal('fetch', fetchMock)

    await expect(fetchMode()).resolves.toBe('tmux')
    expect(fetchMock).toHaveBeenCalledWith('/api/mode')
  })

  it('rejects on a non-ok response', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(404, {}))))

    await expect(fetchMode()).rejects.toThrow()
  })

  it('rejects on an unknown mode', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, { mode: 'x' }))))

    await expect(fetchMode()).rejects.toThrow()
  })

  it('records the super agent name and notifies subscribers', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, { mode: 'tmux', super_name: 'Nova' }))))
    const listener = vi.fn()
    const unsubscribe = subscribeSuperAgentName(listener)

    await expect(fetchMode()).resolves.toBe('tmux')

    expect(superAgentName()).toBe('Nova')
    expect(listener).toHaveBeenCalled()
    unsubscribe()
  })

  it.each([
    ['absent', {}],
    ['not a string', { super_name: 7 }],
    ['empty', { super_name: '' }],
  ])('keeps the fallback name when super_name is %s', async (_, extra) => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, { mode: 'tmux', ...extra }))))

    await fetchMode()

    expect(superAgentName()).toBe('Super')
  })
})
