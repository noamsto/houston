import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook } from '@testing-library/react'
import { useWorkingClock } from './useDriveActivity'
import { driveStatus, workingSeconds, workingStart } from './driving'

const NOW = 1_800_000_000_000
const sec = (ms: number) => ms / 1000

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })

describe('useWorkingClock', () => {
  it('starts at the run\'s own since when it is already working, and advances every second', async () => {
    const { result } = renderHook(() => useWorkingClock('running', sec(NOW) - 42))
    expect(result.current).toBe(42)
    await tick(3000)
    expect(result.current).toBe(45)
  })

  it('keeps counting across running, thinking and a changed since', async () => {
    const { result, rerender } = renderHook(({ state, since }) => useWorkingClock(state, since), {
      initialProps: { state: 'running', since: sec(NOW) - 10 },
    })
    await tick(5000)
    rerender({ state: 'thinking', since: sec(NOW) + 5 })
    expect(result.current).toBe(15)
    await tick(2000)
    rerender({ state: 'running', since: sec(NOW) + 7 })
    expect(result.current).toBe(17)
  })

  it('counts from entering work on the phone clock, and restarts after an idle gap', async () => {
    const { result, rerender } = renderHook(({ state }) => useWorkingClock(state, sec(NOW) + 3600), {
      initialProps: { state: 'idle' },
    })
    expect(result.current).toBeUndefined()
    await tick(60_000)
    rerender({ state: 'running' })
    expect(result.current).toBe(0)
    await tick(4000)
    expect(result.current).toBe(4)
    rerender({ state: 'blocked' })
    expect(result.current).toBeUndefined()
    await tick(10_000)
    rerender({ state: 'thinking' })
    expect(result.current).toBe(0)
  })

  it('hides the clock when since is in the future, instead of showing 0:00', () => {
    const { result } = renderHook(() => useWorkingClock('running', sec(NOW) + 30))
    expect(result.current).toBeUndefined()
  })
})

describe('working clock helpers', () => {
  it('drops the start outside work and keeps it inside', () => {
    expect(workingStart(5, 'idle', undefined, NOW, true)).toBeNull()
    expect(workingStart(5, 'compacting', undefined, NOW, true)).toBe(5)
    expect(workingStart(undefined, 'running', undefined, NOW, false)).toBeNull()
  })

  it('reports no seconds for an unknown or negative span, and the band omits the clock', () => {
    expect(workingSeconds(null, NOW)).toBeUndefined()
    expect(workingSeconds(NOW + 1, NOW)).toBeUndefined()
    const label = driveStatus({ online: true, runState: 'running', stage: 'none', count: 0, needsYou: false, saved: 0, narration: 'idle', waiting: 0, liveWorkers: 0, elapsed: undefined }).label
    expect(label).toBe('Working')
  })
})
