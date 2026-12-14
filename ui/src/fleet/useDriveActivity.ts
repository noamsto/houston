import { useEffect, useRef, useState } from 'react'
import { workingSeconds, workingStart, type DriveInput } from './driving'
import { cueError, cueNeedsYou, cueNewReply, cueOffline, cueReplyReady, cueWorking } from './voiceCues'
import { WORKING_STATES } from './narration'

/** `useRuns` drops `connected` on every stream reopen, so only an outage that
 *  outlasts this counts as offline. */
const OFFLINE_DEBOUNCE_MS = 4000

/** The runs stream's `connected`, minus the blips of a reopen. */
export function useOnline(connected: boolean): boolean {
  const [offline, setOffline] = useState(false)
  if (connected && offline) setOffline(false)
  useEffect(() => {
    if (connected) return
    const timer = setTimeout(() => setOffline(true), OFFLINE_DEBOUNCE_MS)
    return () => clearTimeout(timer)
  }, [connected])
  return !offline
}

function vibrate(pattern: number | number[]): void {
  try {
    // Android Chrome only, and only after a gesture; never the sole channel.
    navigator.vibrate?.(pattern)
  } catch { /* vibration is an extra */ }
}

/** The audio and haptic cues for the driving view's activity changes. A cue
 *  never repeats on its own; recording mutes every cue, and narration mutes all
 *  but "needs you". The first render only records the starting point, so
 *  entering the mode while the agent already works is silent. */
export function useDriveCues(input: Pick<DriveInput, 'online' | 'runState' | 'stage' | 'needsYou' | 'narration' | 'waiting' | 'questionKind'>): void {
  const { online, runState, stage, needsYou, narration, waiting, questionKind } = input
  const asking = needsYou || (runState === 'blocked' && questionKind === 'turn')
  const working = WORKING_STATES.has(runState)
  const previous = useRef({ online, asking, working, narration, waiting })

  useEffect(() => {
    const before = previous.current
    previous.current = { online, asking, working, narration, waiting }
    if (stage === 'recording') return
    const quiet = narration === 'playing'
    const fire = (cue: () => void, overNarration = false) => {
      if (quiet && !overNarration) return
      try {
        cue()
      } catch { /* a cue is a nicety */ }
    }
    if (before.online && !online) fire(cueOffline)
    if (!before.asking && asking) {
      fire(cueNeedsYou, true)
      vibrate([90, 70, 90])
    }
    // A Resume of an armed pause passes through `loading` again: the same reply, not a new pick.
    if (before.narration !== 'loading' && before.narration !== 'paused' && narration === 'loading') {
      fire(cueReplyReady)
      vibrate(40)
    }
    if (before.narration !== 'error' && narration === 'error') fire(cueError)
    if (narration === 'paused' && waiting > before.waiting) fire(cueNewReply)
    if (!before.working && working) fire(cueWorking)
  }, [online, asking, working, narration, waiting, stage])
}

/** Seconds the run has been working, ticking every second while it works; undefined when unknown. */
export function useWorkingClock(runState: string, since: number | undefined): number | undefined {
  const [nowMs, setNowMs] = useState(() => Date.now())
  const [start, setStart] = useState(() => workingStart(null, runState, since, nowMs, false))
  const working = WORKING_STATES.has(runState)
  const mounted = useRef(false)
  useEffect(() => {
    if (!working) {
      mounted.current = true
      setStart(null)
      return
    }
    // The first pass already read the stretch under way; later entries start on this clock.
    if (mounted.current) {
      const t = Date.now()
      setNowMs(t)
      setStart((prev) => workingStart(prev, runState, since, t, true))
    }
    mounted.current = true
    const id = setInterval(() => setNowMs(Date.now()), 1000)
    return () => clearInterval(id)
    // Only entering or leaving work moves the start: running, thinking and tool changes keep it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [working])
  return working ? workingSeconds(start, nowMs) : undefined
}
