import { useEffect } from 'react'
import type { Run } from '../api/runs'
import { needsYou } from './staleness'

/**
 * The installed app's icon badge: how many runs need you right now.
 *
 * The count is the same `needsYou` predicate the header badge uses, so there
 * is no second source of truth; `now` is a dependency because it is
 * freshness-gated, and an hour-old blocked run must drop out of the count on
 * its own. `navigator.setAppBadge` only exists in an installed PWA, so the
 * hook no-ops elsewhere, and a rejected call is swallowed — a desktop page
 * with no badge is not an error worth surfacing.
 */
export function useAppBadge(runs: Run[], now: number): void {
  const count = runs.filter((run) => needsYou(run, now)).length

  useEffect(() => {
    if (typeof navigator.setAppBadge !== 'function') return
    const call = count > 0
      ? navigator.setAppBadge(count)
      : typeof navigator.clearAppBadge === 'function'
        ? navigator.clearAppBadge()
        : undefined
    void call?.catch(() => {})
    // Every runs/now change re-evaluates, not just a change in the count: the
    // freshness gate is the clock's business and must not wait for a count
    // that happens to stay the same.
  }, [runs, now, count])
}
