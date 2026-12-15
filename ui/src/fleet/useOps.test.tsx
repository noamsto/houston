import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import type { Ops } from '../api/ops'
import { fetchOps } from '../api/ops'
import { OPS_POLL_MS, useOps } from './useOps'

vi.mock('../api/ops', () => ({ fetchOps: vi.fn() }))

const ops: Ops = { generated_at: 1, hosts: [], crews: [], policies: [] }

afterEach(() => {
  vi.useRealTimers()
  vi.mocked(fetchOps).mockReset()
})

describe('useOps', () => {
  it('re-polls, and a failed refresh keeps the last read beside the error', async () => {
    vi.useFakeTimers()
    vi.mocked(fetchOps).mockResolvedValueOnce(ops).mockRejectedValueOnce(new Error('fetchOps: 502'))
    const { result } = renderHook(() => useOps(true))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    expect(result.current).toEqual({ ops, error: null })

    await act(async () => { await vi.advanceTimersByTimeAsync(OPS_POLL_MS) })
    expect(fetchOps).toHaveBeenCalledTimes(2)
    expect(result.current).toEqual({ ops, error: 'fetchOps: 502' })
  })

  it('stops polling once inactive', async () => {
    vi.useFakeTimers()
    vi.mocked(fetchOps).mockResolvedValue(ops)
    const { rerender } = renderHook(({ active }) => useOps(active), { initialProps: { active: true } })
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    rerender({ active: false })
    await act(async () => { await vi.advanceTimersByTimeAsync(OPS_POLL_MS * 3) })
    expect(fetchOps).toHaveBeenCalledTimes(1)
  })
})
