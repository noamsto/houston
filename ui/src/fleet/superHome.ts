import { useEffect, useRef } from 'react'
import type { Mode } from '../api/mode'
import type { Run } from '../api/runs'
import { navigateHash, runHash } from './routes'

/** The local super agent's run: a pane the crew layer's pid-verified discovery marked `crew.super`. */
export function findSuperRun(runs: Run[]): Run | undefined {
  return runs.find((r) => r.crew?.super === true && r.role === 'dispatcher' && !r.host)
}

/** The hashes an app launch opens on: the bare root and the installed app's `start_url` (`/#/fleet`). */
export function isLaunchHash(hash: string): boolean {
  return hash === '' || hash === '#' || hash === '#/' || hash === '#/fleet'
}

/** Sends a launch at the root to the super's chat, once.
 *
 *  Called above the layout switch (`Shell`), so a resize across the breakpoint cannot
 *  remount it into a second decision. The decision is taken at the first snapshot with a
 *  known mode and never again, so a super that shows up later cannot pull an owner off
 *  the Fleet list they are reading. `phone` false (the desktop layout) still spends it.
 *  It replaces the launch entry: nothing of houston's is left under the super's chat. */
export function useSuperLanding(mode: Mode | null, hasSnapshot: boolean, runs: Run[], phone: boolean): void {
  const launchedAtRoot = useRef(isLaunchHash(window.location.hash))
  const decided = useRef(false)
  useEffect(() => {
    if (decided.current || mode === null || !hasSnapshot) return
    decided.current = true
    if (!phone || mode !== 'dispatcher' || !launchedAtRoot.current || !isLaunchHash(window.location.hash)) return
    const sup = findSuperRun(runs)
    if (sup) navigateHash('replaceState', null, runHash(sup.id, 'chat'))
  }, [mode, hasSnapshot, runs, phone])
}
