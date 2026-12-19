import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import type { Ops } from '../api/ops'
import { fetchOps } from '../api/ops'
import { OPS_POLL_MS, OPS_SECTIONS, useOps } from './useOps'

vi.mock('../api/ops', () => ({ fetchOps: vi.fn() }))

const ops: Ops = { generated_at: 1, hosts: [], crews: [], policies: [] }

afterEach(() => {
  vi.useRealTimers()
  vi.mocked(fetchOps).mockReset()
})

describe('useOps', () => {
  it('shows a fast section while a slow one is still loading', async () => {
    vi.useFakeTimers()
    let release: (o: Ops) => void = () => {}
    vi.mocked(fetchOps).mockImplementation((section) =>
      section === 'usage'
        ? new Promise<Ops>((resolve) => { release = resolve })
        : Promise.resolve({ ...ops, crews: [{ crew: 'c1', queue: [], holds: [] }] }),
    )
    const { result } = renderHook(() => useOps(true))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    expect(result.current.loaded.has('crews')).toBe(true)
    expect(result.current.loaded.has('usage')).toBe(false)
    expect(result.current.ops?.crews).toHaveLength(1)

    await act(async () => { release({ ...ops, usage: { fetched_at: 5, engines: [] } }) })
    expect(result.current.loaded.has('usage')).toBe(true)
    expect(result.current.ops?.usage?.fetched_at).toBe(5)
  })

  it('re-polls, and a failed refresh keeps the last read beside the error', async () => {
    vi.useFakeTimers()
    vi.mocked(fetchOps).mockImplementation((section) =>
      section === 'usage' && vi.mocked(fetchOps).mock.calls.filter((c) => c[0] === 'usage').length > 1
        ? Promise.reject(new Error('fetchOps: 502'))
        : Promise.resolve({ ...ops, usage: { fetched_at: 7, engines: [] } }),
    )
    const { result } = renderHook(() => useOps(true))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    expect(result.current.error).toBeNull()

    await act(async () => { await vi.advanceTimersByTimeAsync(OPS_POLL_MS) })
    expect(fetchOps).toHaveBeenCalledTimes(OPS_SECTIONS.length * 2)
    expect(result.current.error).toBe('fetchOps: 502')
    expect(result.current.ops?.usage?.fetched_at).toBe(7)
  })

  it('keeps the other sections rendered when one fails its first read', async () => {
    vi.useFakeTimers()
    vi.mocked(fetchOps).mockImplementation((section) =>
      section === 'usage' ? Promise.reject(new Error('fetchOps: 500')) : Promise.resolve(ops),
    )
    const { result } = renderHook(() => useOps(true))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    expect(result.current.errors).toEqual({ usage: 'fetchOps: 500' })
    expect(result.current.loaded.has('usage')).toBe(false)
    expect(result.current.loaded.has('crews')).toBe(true)
  })

  it('stops polling once inactive', async () => {
    vi.useFakeTimers()
    vi.mocked(fetchOps).mockResolvedValue(ops)
    const { rerender } = renderHook(({ active }) => useOps(active), { initialProps: { active: true } })
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    rerender({ active: false })
    await act(async () => { await vi.advanceTimersByTimeAsync(OPS_POLL_MS * 3) })
    expect(fetchOps).toHaveBeenCalledTimes(OPS_SECTIONS.length)
  })
})
