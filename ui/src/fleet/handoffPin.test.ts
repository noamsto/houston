import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { HANDOFF_GRACE_MS, useHandoffPin } from './handoffPin'
import type { Run } from '../api/runs'

function run(chat: boolean, p: Partial<Run> = {}): Run {
  return {
    id: 'pane-1', agent: 'claude', state: 'running', activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true, chat }, updated_at: 1, ...p,
  } as Run
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('useHandoffPin', () => {
  it('holds chat capability, draft key and super identity through the sessionless gap', () => {
    const live = run(true, { draft_key: 'k', crew: { name: 'c', super: true } })
    const { result, rerender } = renderHook(({ r }) => useHandoffPin(r), { initialProps: { r: live } })
    rerender({ r: run(false, { draft_key: 'gap' }) })
    expect(result.current.caps.chat).toBe(true)
    expect(result.current.draft_key).toBe('k')
    expect(result.current.crew?.super).toBe(true)
    rerender({ r: run(true, { draft_key: 'k', continued_from: 'sess-old' }) })
    expect(result.current.continued_from).toBe('sess-old')
  })

  it('lets a run that never gets a successor degrade after the grace period', () => {
    const { result, rerender } = renderHook(({ r }) => useHandoffPin(r), { initialProps: { r: run(true, { draft_key: 'k' }) } })
    rerender({ r: run(false) })
    expect(result.current.caps.chat).toBe(true)
    act(() => { vi.advanceTimersByTime(HANDOFF_GRACE_MS + 1) })
    expect(result.current.caps.chat).toBe(false)
  })

  it('does not pin a run that never had a chat', () => {
    const { result } = renderHook(() => useHandoffPin(run(false)))
    expect(result.current.caps.chat).toBe(false)
  })
})
