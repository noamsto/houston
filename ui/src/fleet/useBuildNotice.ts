import { useCallback, useEffect, useRef, useState } from 'react'
import { DEV_REVISION, fetchBuild, type Build } from '../api/build'
import { isNarrating } from './narration'
import { anyDriving } from './driving'
import { cueUpdated } from './voiceCues'

const CHECK_MS = 5 * 60_000

/** True when `next` is a real build other than the one the page loaded with. */
export function isNewBuild(loaded: Build | null, next: Build): boolean {
  return loaded !== null && loaded.revision !== DEV_REVISION && next.revision !== DEV_REVISION && loaded.revision !== next.revision
}

/**
 * The build that replaced the one this page loaded with, or null. Checked on
 * every stream reconnect and on a slow timer; each new build is announced once,
 * and a dismissed one stays dismissed. A reload is what makes it the loaded build.
 */
export function useBuildNotice(connected: boolean): { build: Build | null; dismiss: () => void } {
  const loaded = useRef<Build | null>(null)
  const announced = useRef<string | null>(null)
  const [build, setBuild] = useState<Build | null>(null)

  const check = useCallback(() => {
    fetchBuild().then(
      (next) => {
        if (loaded.current === null) {
          loaded.current = next
          return
        }
        if (!isNewBuild(loaded.current, next) || announced.current === next.revision) return
        announced.current = next.revision
        setBuild(next)
        if (!isNarrating() && anyDriving()) cueUpdated()
      },
      () => {},
    )
  }, [])

  useEffect(() => {
    check()
    const timer = setInterval(check, CHECK_MS)
    return () => clearInterval(timer)
  }, [check])

  const was = useRef(connected)
  useEffect(() => {
    if (connected && !was.current) check()
    was.current = connected
  }, [connected, check])

  return { build, dismiss: () => setBuild(null) }
}
