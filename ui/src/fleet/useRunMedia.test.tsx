import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook } from '@testing-library/react'
import { useRunMedia } from './useRunMedia'
import type { MediaItem } from '../api/media'
import type { Run } from '../api/runs'

const fetchMediaMock = vi.fn<(runId: string) => Promise<MediaItem[]>>()
// Keep the real module's other exports: mediaModel imports them alongside.
vi.mock('../api/media', async (importActual) => ({
  ...(await importActual<typeof import('../api/media')>()),
  fetchMedia: (runId: string) => fetchMediaMock(runId),
}))

// Named (not anonymous) so eslint-plugin-react-hooks recognises this as a
// custom hook rather than an arbitrary function calling a hook.
function useProbe(run: Run) {
  return useRunMedia(run)
}

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'r1',
    agent: 'claude',
    state: 'running',
    activity: { tool: 'Read', message: 'reading', turn: 3 },
    updated_at: 100,
    caps: { terminal: true, reply: true, kill: true, chat: true },
    ...p,
  } as Run
}

function item(id: string): MediaItem {
  return { id, name: `${id}.png`, kind: 'image', source: 'upload', ts: 1, variants: ['dark'] }
}

interface Deferred<T> {
  promise: Promise<T>
  resolve: (value: T) => void
  reject: (err: unknown) => void
}

function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => {}
  let reject: (err: unknown) => void = () => {}
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

/** Let the debounce elapse (fake timers) and the fetch promise settle. */
async function settleFetch(ms = 1000) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  fetchMediaMock.mockReset()
  fetchMediaMock.mockResolvedValue([])
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('useRunMedia', () => {
  it('fetches on mount, reporting loading then ready', async () => {
    const pending = deferred<MediaItem[]>()
    fetchMediaMock.mockReturnValue(pending.promise)
    const { result } = renderHook(() => useProbe(run()))

    expect(result.current.status).toBe('loading')
    expect(result.current.media).toEqual([])
    expect(fetchMediaMock).toHaveBeenCalledTimes(1)
    expect(fetchMediaMock).toHaveBeenCalledWith('r1')

    await act(async () => {
      pending.resolve([item('a')])
    })
    expect(result.current.status).toBe('ready')
    expect(result.current.media).toEqual([item('a')])
  })

  it('reports error when the fetch fails', async () => {
    fetchMediaMock.mockRejectedValue(new Error('boom'))
    const { result } = renderHook(() => useProbe(run()))

    expect(result.current.status).toBe('loading')
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(result.current.status).toBe('error')
    expect(result.current.media).toEqual([])
  })

  it('does not refetch for an identical re-render', async () => {
    const { rerender } = renderHook(({ r }) => useProbe(r), { initialProps: { r: run() } })
    await settleFetch(0)

    // A fresh object every time, as the Fleet list hands one down: the fields
    // the key covers are unchanged, so nothing refetches.
    rerender({ r: run() })
    rerender({ r: run() })
    await settleFetch(1000)

    expect(fetchMediaMock).toHaveBeenCalledTimes(1)
  })

  it('refetches once per changed run field', async () => {
    const base = run()
    const { rerender } = renderHook(({ r }) => useProbe(r), { initialProps: { r: base } })
    await settleFetch(0)
    expect(fetchMediaMock).toHaveBeenCalledTimes(1)

    const changes: Array<[string, Partial<Run>]> = [
      ['activity.tool', { activity: { ...base.activity, tool: 'Bash' } }],
      ['activity.message', { activity: { ...base.activity, message: 'running tests' } }],
      ['activity.turn', { activity: { ...base.activity, turn: 4 } }],
      ['state', { state: 'review' }],
      ['updated_at', { updated_at: 101 }],
    ]
    let expected = 1
    for (const [name, p] of changes) {
      rerender({ r: run(p) })
      await settleFetch(1000)
      expect(fetchMediaMock, `${name} scheduled a refetch`).toHaveBeenCalledTimes(expected + 1)
      expected++
    }
  })

  it('debounces a burst of changes into one refetch', async () => {
    const { rerender } = renderHook(({ r }) => useProbe(r), { initialProps: { r: run() } })
    await settleFetch(0)
    expect(fetchMediaMock).toHaveBeenCalledTimes(1)

    rerender({ r: run({ activity: { tool: 'Bash', message: 'a', turn: 4 } }) })
    await settleFetch(400)
    rerender({ r: run({ activity: { tool: 'Bash', message: 'b', turn: 4 } }) })
    await settleFetch(400)
    rerender({ r: run({ activity: { tool: 'Edit', message: 'b', turn: 5 } }) })
    // Nothing has fired yet: every change restarted the 1000 ms wait.
    expect(fetchMediaMock).toHaveBeenCalledTimes(1)
    await settleFetch(1000)
    expect(fetchMediaMock).toHaveBeenCalledTimes(2)
  })

  it('keeps refetching a done run on a real change', async () => {
    const done = run({ state: 'done' })
    const { rerender } = renderHook(({ r }) => useProbe(r), { initialProps: { r: done } })
    await settleFetch(0)
    expect(fetchMediaMock).toHaveBeenCalledTimes(1)

    // The diagram/image written as the turn ended lands after `done`, so the
    // state must not be treated as a stop signal.
    fetchMediaMock.mockResolvedValue([item('late')])
    rerender({ r: run({ state: 'done', updated_at: 101 }) })
    await settleFetch(1000)
    expect(fetchMediaMock).toHaveBeenCalledTimes(2)
  })

  it('clears the previous listing when the detail run changes', async () => {
    fetchMediaMock.mockResolvedValueOnce([item('a')])
    const { result, rerender } = renderHook(({ r }) => useProbe(r), { initialProps: { r: run() } })
    await settleFetch(0)
    expect(result.current.media).toEqual([item('a')])
    expect(result.current.status).toBe('ready')

    // The tab is not keyed, so another run's /media reuses this hook: the old
    // run's names must not sit over the new run's URLs while it loads.
    const second = deferred<MediaItem[]>()
    fetchMediaMock.mockReturnValueOnce(second.promise)
    rerender({ r: run({ id: 'r2' }) })

    expect(fetchMediaMock).toHaveBeenLastCalledWith('r2')
    expect(result.current.media).toEqual([])
    expect(result.current.status).toBe('loading')

    await act(async () => {
      second.resolve([item('b')])
    })
    expect(result.current.media).toEqual([item('b')])
    expect(result.current.status).toBe('ready')
  })

  it('resets an error status to loading when the detail run changes', async () => {
    fetchMediaMock.mockRejectedValueOnce(new Error('boom'))
    const { result, rerender } = renderHook(({ r }) => useProbe(r), { initialProps: { r: run() } })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(result.current.status).toBe('error')

    fetchMediaMock.mockResolvedValueOnce([item('b')])
    rerender({ r: run({ id: 'r2' }) })
    expect(result.current.status).toBe('loading')
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(result.current.media).toEqual([item('b')])
    expect(result.current.status).toBe('ready')
  })

  it('does not overwrite a newer response with a stale one', async () => {
    const first = deferred<MediaItem[]>()
    const second = deferred<MediaItem[]>()
    fetchMediaMock.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    const { result, rerender } = renderHook(({ r }) => useProbe(r), { initialProps: { r: run() } })
    expect(fetchMediaMock).toHaveBeenCalledTimes(1)

    rerender({ r: run({ updated_at: 101 }) })
    await settleFetch(1000)
    expect(fetchMediaMock).toHaveBeenCalledTimes(2)

    // The newer fetch lands first, the older one afterwards: the older listing
    // is what the stale guard has to drop.
    await act(async () => {
      second.resolve([item('new')])
    })
    await act(async () => {
      first.resolve([item('old')])
    })
    expect(result.current.media).toEqual([item('new')])
    expect(result.current.status).toBe('ready')
  })

  it('drops an in-flight response after unmount', async () => {
    const pending = deferred<MediaItem[]>()
    fetchMediaMock.mockReturnValue(pending.promise)
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    const { unmount } = renderHook(() => useProbe(run()))
    expect(fetchMediaMock).toHaveBeenCalledTimes(1)

    unmount()
    await act(async () => {
      pending.resolve([item('a')])
    })
    expect(errors).not.toHaveBeenCalled()
  })
})
