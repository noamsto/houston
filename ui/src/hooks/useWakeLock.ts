import { useEffect, useRef } from 'react'

/**
 * Drops a sentinel without caring whether it is still pending: `release` can
 * throw or reject (an already-released lock), and losing the screen lock is
 * never worth an unhandled rejection.
 */
function drop(sentinel: WakeLockSentinel | null): void {
  if (!sentinel) return
  try {
    void sentinel.release().catch(() => {})
  } catch {
    // already released
  }
}

/**
 * Keeps the screen on while `active` — a phone propped up in a car would
 * otherwise sleep and hide the page.
 *
 * The browser drops the lock on every hide, so it must be asked for again on
 * the way back. A sentinel that resolves after the caller cleaned up is
 * released rather than kept: it outlives the effect that requested it, so
 * nobody else would ever let go of it.
 */
export function useWakeLock(active: boolean): void {
  const sentinel = useRef<WakeLockSentinel | null>(null)
  // Per mount, not module-level: one caller's cleanup must not swallow a
  // later caller's sentinel.
  const ended = useRef(false)

  useEffect(() => {
    if (!active) return
    ended.current = false

    const acquire = () => {
      let pending: Promise<WakeLockSentinel>
      try {
        pending = navigator.wakeLock.request('screen')
      } catch {
        // No wakeLock API (or a navigator that refuses): nothing to hold.
        return
      }
      void pending.then(
        (s) => {
          if (ended.current) {
            drop(s)
            return
          }
          sentinel.current = s
        },
        () => {
          // NotAllowedError, or the tab went hidden mid-request: a lost lock
          // is a nicety, not a failure the driver needs to hear about.
        },
      )
    }

    const onVisibilityChange = () => {
      if (document.visibilityState === 'hidden') {
        drop(sentinel.current)
        sentinel.current = null
        return
      }
      if (!sentinel.current) acquire()
    }

    acquire()
    document.addEventListener('visibilitychange', onVisibilityChange)

    return () => {
      ended.current = true
      document.removeEventListener('visibilitychange', onVisibilityChange)
      drop(sentinel.current)
      sentinel.current = null
    }
  }, [active])
}
