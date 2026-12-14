import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { listenCandidates, NarrationPlayer, WORKING_STATES } from '../fleet/narration'
import type { NarrationState } from '../fleet/narration'
import type { AssistantItem, ChatItem } from '../fleet/chatModel'

// Run state and chat chunks arrive on two streams; a text block only turns into
// commentary when the tool_call sharing its messageId lands just after it.
const SETTLE_MS = 700

interface Options {
  enabled: boolean
  runId: string
  epoch: string | null
  items: ChatItem[]
  liveIds: ReadonlySet<string>
  runState: string | undefined
  hold: boolean
  forced?: boolean
}

interface Narration {
  state: NarrationState
  play: (item: AssistantItem) => void
  stop: () => void
  listening: boolean
  toggleListen: () => void
  interrupt: () => void
  /** Holds the clip where it is; `resume` continues it. Before the audio starts it is armed. */
  pause: () => void
  resume: () => void
  /** Drops the current clip and moves on to the replies waiting behind it. */
  skip: () => void
  /** Replies queued behind the current one. */
  waiting: number
  /** Unlocks audio inside the caller's gesture; the browser only lets a tap start playback. */
  prime: () => void
}

const newestItemSeq = (items: ChatItem[]) => items.reduce((max, it) => Math.max(max, it.seq), 0)

/** Plays assistant messages on demand and, while listening, each reply once the turn has ended. */
export function useNarration({ enabled, runId, epoch, items, liveIds, runState, hold, forced }: Options): Narration {
  const [player, setPlayer] = useState(() => new NarrationPlayer(runId))
  if (player.runId !== runId) setPlayer(new NarrationPlayer(runId))
  const [listeningState, setListeningState] = useState(false)
  if (!enabled && listeningState) setListeningState(false)
  // `forced` listens without touching the owner's own setting, so leaving it restores that setting.
  const listening = enabled && (listeningState || forced === true)
  const state = useSyncExternalStore(player.subscribe, player.getState)

  const queue = useRef<AssistantItem[]>([])
  const narrated = useRef(new Map<string, Set<string>>())
  const sinceSeq = useRef(0)
  const holdRef = useRef(hold)
  const itemsRef = useRef(items)
  // Bumped whenever queued work must not continue; a finished play() checks it before starting the next.
  const generation = useRef(0)
  const pumping = useRef(false)
  const [waiting, setWaiting] = useState(0)

  useEffect(() => {
    holdRef.current = hold
    itemsRef.current = items
  }, [hold, items])

  const clearQueue = useCallback(() => {
    generation.current++
    pumping.current = false
    queue.current = []
    setWaiting(0)
  }, [])

  useEffect(() => () => player.dispose(), [player])

  useEffect(() => {
    clearQueue()
    narrated.current.clear()
    sinceSeq.current = 0
    player.stop()
    return clearQueue
  }, [enabled, epoch, player, clearQueue])

  const pump = useCallback(
    async (ep: string, force = false) => {
      if (pumping.current || (holdRef.current && !force)) return
      pumping.current = true
      const gen = generation.current
      for (let next = queue.current.shift(); next; next = holdRef.current ? undefined : queue.current.shift()) {
        setWaiting(queue.current.length)
        await player.play({ id: next.id, epoch: ep, seq: next.seq })
        if (gen !== generation.current) return
      }
      pumping.current = false
    },
    [player],
  )

  useEffect(() => {
    // A reply is queued while the owner holds (recording, countdown, sending) and played once the
    // hold ends: it is never lost to the hold, only to the owner's own Stop or Skip.
    if (!listening || epoch === null || WORKING_STATES.has(runState ?? '')) return
    const timer = setTimeout(() => {
      let seen = narrated.current.get(epoch)
      if (!seen) narrated.current.set(epoch, (seen = new Set()))
      for (const item of listenCandidates(items, liveIds, seen, sinceSeq.current)) {
        seen.add(item.id)
        queue.current.push(item)
      }
      setWaiting(queue.current.length)
      void pump(epoch)
    }, SETTLE_MS)
    return () => clearTimeout(timer)
  }, [items, liveIds, runState, listening, epoch, pump])

  // The hold ending is what starts what queued behind it, even while the next turn already works.
  useEffect(() => {
    if (hold || !listening || epoch === null || queue.current.length === 0) return
    void pump(epoch)
  }, [hold, listening, epoch, pump])

  // Entering forced listening speaks only replies that arrive afterwards, and re-bumps after the
  // identity effect above zeroes the watermark on an epoch change or an `enabled` flip.
  // `items` is deliberately not a dependency (it is read through the ref): a new reply must never
  // move the watermark past itself. `epoch`/`enabled` only retrigger the re-bump after the reset.
  useEffect(() => {
    if (forced !== true) return
    sinceSeq.current = Math.max(sinceSeq.current, newestItemSeq(itemsRef.current))
  }, [forced, epoch, enabled])

  const play = (item: AssistantItem) => {
    if (!enabled || epoch === null) return
    player.prime()
    // Restarting the pump replaces the running clip; the old pump sees the new generation and returns.
    generation.current++
    pumping.current = false
    queue.current = [item, ...queue.current.filter((q) => q.id !== item.id)]
    setWaiting(queue.current.length)
    let seen = narrated.current.get(epoch)
    if (!seen) narrated.current.set(epoch, (seen = new Set()))
    seen.add(item.id)
    void pump(epoch)
  }

  const stop = () => {
    clearQueue()
    player.stop()
  }

  const skip = () => {
    if (epoch === null) return
    // A fresh generation retires the pump parked on the dropped clip, so the new one
    // starts the next waiting reply at once instead of racing the `hold` gate.
    generation.current++
    pumping.current = false
    player.stop()
    void pump(epoch, true)
  }

  // `stop` is re-created every render, so listing it would re-run this effect on every
  // render and cut playback immediately.
  const wasForced = useRef(forced === true)
  useEffect(() => {
    if (forced === true) {
      wasForced.current = true
      return
    }
    if (wasForced.current) stop()
    wasForced.current = false
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [forced])

  const toggleListen = () => {
    if (!enabled) return
    if (listening) {
      setListeningState(false)
      stop()
      return
    }
    player.prime()
    sinceSeq.current = newestItemSeq(items)
    setListeningState(true)
  }

  return { state, play, stop, listening, toggleListen, interrupt: stop, pause: () => player.pause(), resume: () => player.resume(), skip, waiting, prime: () => player.prime() }
}
