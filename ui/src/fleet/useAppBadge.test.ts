import { act, cleanup, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useAppBadge } from './useAppBadge'
import { FRESH_MS } from './staleness'
import type { Run } from '../api/runs'

const now = 1_800_000_000_000 // fixed ms

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'pane-1', agent: 'claude', state: 'blocked',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: false, reply: false, kill: false },
    updated_at: Math.floor(now / 1000),
    ...p,
  } as Run
}

const agoSec = (ms: number) => Math.floor((now - ms) / 1000)

type BadgeNavigator = Navigator & {
  setAppBadge?: (contents?: number) => Promise<void>
  clearAppBadge?: () => Promise<void>
}

const nav = navigator as BadgeNavigator
const installed: string[] = []

/** happy-dom has neither method: install the one under test as an own property. */
function install(name: 'setAppBadge' | 'clearAppBadge', impl: () => Promise<void>) {
  Object.defineProperty(nav, name, { configurable: true, writable: true, value: vi.fn(impl) })
  installed.push(name)
}

afterEach(() => {
  cleanup()
  for (const name of installed.splice(0)) delete (nav as unknown as Record<string, unknown>)[name]
  vi.restoreAllMocks()
})

function render(props: { runs: Run[]; now: number }) {
  return renderHook(
    ({ runs, now }: { runs: Run[]; now: number }) => useAppBadge(runs, now),
    { initialProps: props },
  )
}

describe('useAppBadge', () => {
  it('sets the fresh needs-you count', () => {
    install('setAppBadge', () => Promise.resolve())
    install('clearAppBadge', () => Promise.resolve())

    render({ runs: [run({ id: 'a' }), run({ id: 'b' }), run({ id: 'c', state: 'running' })], now })

    expect(nav.setAppBadge).toHaveBeenCalledTimes(1)
    expect(nav.setAppBadge).toHaveBeenCalledWith(2)
    expect(nav.clearAppBadge).not.toHaveBeenCalled()
  })

  it('clears the badge when nothing needs you', () => {
    install('setAppBadge', () => Promise.resolve())
    install('clearAppBadge', () => Promise.resolve())

    render({ runs: [run({ state: 'running' }), run({ id: 'b', state: 'idle' })], now })

    expect(nav.setAppBadge).not.toHaveBeenCalled()
    expect(nav.clearAppBadge).toHaveBeenCalledTimes(1)
  })

  it('does nothing when the API is absent', () => {
    expect('setAppBadge' in nav).toBe(false)

    expect(() => render({ runs: [run()], now })).not.toThrow()
  })

  it('swallows a rejected call', async () => {
    const unhandled: unknown[] = []
    const onUnhandled = (reason: unknown) => { unhandled.push(reason) }
    process.on('unhandledRejection', onUnhandled)
    install('setAppBadge', () => Promise.reject(new Error('no badge here')))
    install('clearAppBadge', () => Promise.resolve())

    render({ runs: [run()], now })
    await act(async () => { await new Promise((r) => setTimeout(r, 0)) })

    expect(nav.setAppBadge).toHaveBeenCalledWith(1)
    expect(unhandled).toEqual([])
    process.off('unhandledRejection', onUnhandled)
  })

  it('drops an hour-old run when now alone advances', () => {
    install('setAppBadge', () => Promise.resolve())
    install('clearAppBadge', () => Promise.resolve())

    const old = run({ updated_at: agoSec(30 * 60_000) })
    const { rerender } = render({ runs: [old], now })
    expect(nav.setAppBadge).toHaveBeenCalledWith(1)

    // Same runs, same element: only the clock moved past FRESH_MS.
    rerender({ runs: [old], now: now + FRESH_MS + 60_000 })

    expect(nav.setAppBadge).toHaveBeenCalledTimes(1)
    expect(nav.clearAppBadge).toHaveBeenCalledTimes(1)
  })
})
