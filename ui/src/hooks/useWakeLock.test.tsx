import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook } from '@testing-library/react'
import { useWakeLock } from './useWakeLock'

interface FakeSentinel {
  release: ReturnType<typeof vi.fn>
}

function fakeSentinel(): FakeSentinel {
  return { release: vi.fn(() => Promise.resolve()) }
}

/**
 * Replaces the whole navigator: the hook only ever touches `wakeLock`, and
 * happy-dom has no real one to fall back on.
 */
function stubWakeLock(pending?: Promise<FakeSentinel>) {
  const sentinel = fakeSentinel()
  const request = vi.fn(() => pending ?? Promise.resolve(sentinel))
  vi.stubGlobal('navigator', { wakeLock: { request } })
  return { request, sentinel }
}

function setVisibility(state: DocumentVisibilityState) {
  Object.defineProperty(document, 'visibilityState', { value: state, configurable: true })
  document.dispatchEvent(new Event('visibilitychange'))
}

/** The sentinel lands in a promise callback, so assertions need one turn. */
async function settle() {
  await act(async () => { await Promise.resolve() })
}

afterEach(() => {
  cleanup()
  setVisibility('visible')
  vi.unstubAllGlobals()
})

describe('useWakeLock', () => {
  it('asks for the screen lock once while active', async () => {
    const { request } = stubWakeLock()
    renderHook(() => useWakeLock(true))
    await settle()

    expect(request).toHaveBeenCalledTimes(1)
    expect(request).toHaveBeenCalledWith('screen')
  })

  it('releases the lock on unmount', async () => {
    const { sentinel } = stubWakeLock()
    const { unmount } = renderHook(() => useWakeLock(true))
    await settle()

    unmount()

    expect(sentinel.release).toHaveBeenCalledTimes(1)
  })

  it('does nothing while inactive and acquires when it turns active', async () => {
    const { request } = stubWakeLock()
    const { rerender } = renderHook(({ active }) => useWakeLock(active), { initialProps: { active: false } })
    await settle()
    expect(request).not.toHaveBeenCalled()

    rerender({ active: true })
    await settle()
    expect(request).toHaveBeenCalledTimes(1)
  })

  it('releases the lock on hidden and asks again when visible', async () => {
    const { request, sentinel } = stubWakeLock()
    renderHook(() => useWakeLock(true))
    await settle()

    setVisibility('hidden')
    expect(sentinel.release).toHaveBeenCalledTimes(1)

    setVisibility('visible')
    await settle()
    expect(request).toHaveBeenCalledTimes(2)
  })

  it('does not re-request while it still holds the lock', async () => {
    const { request } = stubWakeLock()
    renderHook(() => useWakeLock(true))
    await settle()

    setVisibility('visible')
    await settle()

    expect(request).toHaveBeenCalledTimes(1)
  })

  it('releases a sentinel that resolves only after unmount', async () => {
    let resolve!: (s: FakeSentinel) => void
    const pending = new Promise<FakeSentinel>((r) => { resolve = r })
    const { sentinel } = stubWakeLock(pending)
    const { unmount } = renderHook(() => useWakeLock(true))

    unmount()
    expect(sentinel.release).not.toHaveBeenCalled()

    await act(async () => { resolve(sentinel); await pending })
    expect(sentinel.release).toHaveBeenCalledTimes(1)
  })

  it('is a silent no-op without the wake lock API', async () => {
    vi.stubGlobal('navigator', {})
    const { unmount } = renderHook(() => useWakeLock(true))
    await settle()

    expect(() => { unmount() }).not.toThrow()
  })
})
