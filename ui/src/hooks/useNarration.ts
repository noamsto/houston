import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { interimCandidates, listenCandidates, NarrationPlayer, QUIET_MS, WORKING_STATES } from '../fleet/narration'
import type { NarrationState, SpeechPosition } from '../fleet/narration'
import type { AssistantItem, ChatItem } from '../fleet/chatModel'

// Run state and chat chunks arrive on two streams; a text block only turns into
// commentary when the tool_call sharing its messageId lands just after it.
const SETTLE_MS = 700
// Re-check interval while a clip, queue or hold keeps an interim note waiting.
const BUSY_RECHECK_MS = 1000
// How long after a same-pane handoff the next epoch change still counts as the successor
// session's thread arriving rather than a reset of the one that was playing.
const HANDOFF_EPOCH_MS = 60_000

interface Options {
  enabled: boolean
  runId: string
  /** The session this run replaced on its pane; a change is a handoff, which must not cut playback. */
  handoff?: string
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
  /** Where the clip being read is; stable for one run. */
  position: () => SpeechPosition | null
  /** Unlocks audio inside the caller's gesture; the browser only lets a tap start playback. */
  prime: () => void
}

const newestItemSeq = (items: ChatItem[]) => items.reduce((max, it) => Math.max(max, it.seq), 0)

/** Plays assistant messages on demand and, while listening, each reply once the turn has ended. */
export function useNarration({ enabled, runId, handoff, epoch, items, liveIds, runState, hold, forced }: Options): Narration {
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
  const liveIdsRef = useRef(liveIds)
  // Bumped whenever queued work must not continue; a finished play() checks it before starting the next.
  const generation = useRef(0)
  const pumping = useRef(false)
  // Start of the current silence: the end of the last clip, else the start of the turn or of listening.
  const quietSince = useRef(Date.now())
  // Interim notes queued or playing, so a final reply can drop them.
  const interimIds = useRef(new Set<string>())
  const wasWorking = useRef(false)
  const [waiting, setWaiting] = useState(0)

  useEffect(() => {
    holdRef.current = hold
    itemsRef.current = items
    liveIdsRef.current = liveIds
  }, [hold, items, liveIds])

  const clearQueue = useCallback(() => {
    generation.current++
    pumping.current = false
    queue.current = []
    interimIds.current.clear()
    setWaiting(0)
  }, [])

  useEffect(() => () => player.dispose(), [player])

  // A same-pane handoff swaps the thread (a new epoch and seq axis) under the same run. The clip
  // playing is the owner's, not the old thread's, so the first epoch change after one lets it
  // finish. Replies queued behind it are named by the old epoch's seqs, which the server now
  // refuses, so they are dropped; the successor's replies queue under the new epoch.
  const lastHandoff = useRef(handoff)
  const handoffUntil = useRef(0)
  useEffect(() => {
    if (lastHandoff.current === handoff) return
    lastHandoff.current = handoff
    handoffUntil.current = Date.now() + HANDOFF_EPOCH_MS
  }, [handoff])

  useEffect(() => clearQueue, [enabled, player, clearQueue])

  // A pump that outlives a handoff must name what it plays under the epoch now served.
  const epochRef = useRef(epoch)
  const lastEpoch = useRef<string | null>(null)
  useEffect(() => {
    const carried = lastEpoch.current !== null && epoch !== null && lastEpoch.current !== epoch && Date.now() < handoffUntil.current
    lastEpoch.current = epoch
    epochRef.current = epoch
    sinceSeq.current = 0
    if (carried) {
      handoffUntil.current = 0
      queue.current = []
      interimIds.current.clear()
      setWaiting(0)
      return
    }
    clearQueue()
    narrated.current.clear()
    player.stop()
  }, [enabled, epoch, player, clearQueue])

  const pump = useCallback(
    async (ep: string, force = false) => {
      if (pumping.current || (holdRef.current && !force)) return
      pumping.current = true
      const gen = generation.current
      for (let next = queue.current.shift(); next; next = holdRef.current ? undefined : queue.current.shift()) {
        setWaiting(queue.current.length)
        await player.play({ id: next.id, epoch: epochRef.current ?? ep, seq: next.seq })
        if (gen !== generation.current) return
        if (player.getState().phase !== 'error') quietSince.current = Date.now()
      }
      pumping.current = false
    },
    [player],
  )

  // A final reply never waits behind an interim note that has not started: drop the queued ones and cut one still loading.
  const dropInterim = useCallback((seen: Set<string>) => {
    for (const item of interimCandidates(itemsRef.current, liveIdsRef.current, seen, sinceSeq.current)) seen.add(item.id)
    queue.current = queue.current.filter((q) => !interimIds.current.has(q.id))
    const { id, phase } = player.getState()
    if (id !== null && phase === 'loading' && interimIds.current.has(id)) {
      generation.current++
      pumping.current = false
      player.stop()
    }
    interimIds.current.clear()
  }, [player])

  useEffect(() => {
    // Queued even during a hold; the pump plays it once the hold ends.
    if (!listening || epoch === null || WORKING_STATES.has(runState ?? '')) return
    const timer = setTimeout(() => {
      let seen = narrated.current.get(epoch)
      if (!seen) narrated.current.set(epoch, (seen = new Set()))
      const finals = listenCandidates(items, liveIds, seen, sinceSeq.current)
      if (finals.length > 0) dropInterim(seen)
      for (const item of finals) {
        seen.add(item.id)
        queue.current.push(item)
      }
      setWaiting(queue.current.length)
      void pump(epoch)
    }, SETTLE_MS)
    return () => clearTimeout(timer)
  }, [items, liveIds, runState, listening, epoch, pump, dropInterim])

  useEffect(() => {
    if (listening) quietSince.current = Date.now()
  }, [listening, epoch])

  useEffect(() => {
    const working = WORKING_STATES.has(runState ?? '')
    if (working && !wasWorking.current) quietSince.current = Date.now()
    wasWorking.current = working
  }, [runState])

  // After a quiet spell, speak the newest interim note and drop older ones, so the owner hears progress without a backlog.
  useEffect(() => {
    if (!listening || epoch === null) return
    const ep = epoch
    let timer: ReturnType<typeof setTimeout> | undefined
    const arm = (wait: number) => {
      timer = setTimeout(fire, wait)
    }
    const fire = () => {
      const quiet = quietSince.current + QUIET_MS - Date.now()
      if (quiet > 0) return arm(quiet)
      if (pumping.current || queue.current.length > 0 || holdRef.current) return arm(BUSY_RECHECK_MS)
      let seen = narrated.current.get(ep)
      if (!seen) narrated.current.set(ep, (seen = new Set()))
      const notes = interimCandidates(itemsRef.current, liveIdsRef.current, seen, sinceSeq.current)
      const newest = notes[notes.length - 1]
      if (!newest) return
      for (const note of notes) seen.add(note.id)
      interimIds.current.add(newest.id)
      queue.current.push(newest)
      setWaiting(queue.current.length)
      void pump(ep)
    }
    if (interimCandidates(items, liveIds, narrated.current.get(ep) ?? new Set(), sinceSeq.current).length > 0) {
      arm(Math.max(0, quietSince.current + QUIET_MS - Date.now()))
    }
    return () => clearTimeout(timer)
  }, [items, liveIds, listening, epoch, pump])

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

  return { state, play, stop, listening, toggleListen, interrupt: stop, pause: () => player.pause(), resume: () => player.resume(), skip, waiting, position: player.position, prime: () => player.prime() }
}
