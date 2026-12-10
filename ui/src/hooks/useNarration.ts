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
}

interface Narration {
  state: NarrationState
  play: (item: AssistantItem) => void
  stop: () => void
  listening: boolean
  toggleListen: () => void
  interrupt: () => void
}

/** Plays assistant messages on demand and, while listening, each reply once the turn has ended. */
export function useNarration({ enabled, runId, epoch, items, liveIds, runState, hold }: Options): Narration {
  const [player, setPlayer] = useState(() => new NarrationPlayer(runId))
  if (player.runId !== runId) setPlayer(new NarrationPlayer(runId))
  const [listeningState, setListeningState] = useState(false)
  if (!enabled && listeningState) setListeningState(false)
  const listening = listeningState && enabled
  const state = useSyncExternalStore(player.subscribe, player.getState)

  const queue = useRef<AssistantItem[]>([])
  const narrated = useRef(new Map<string, Set<string>>())
  const sinceSeq = useRef(0)
  const holdRef = useRef(hold)
  // Bumped whenever queued work must not continue; a finished play() checks it before starting the next.
  const generation = useRef(0)
  const pumping = useRef(false)

  useEffect(() => {
    holdRef.current = hold
  }, [hold])

  const clearQueue = useCallback(() => {
    generation.current++
    pumping.current = false
    queue.current = []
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
    async (ep: string) => {
      if (pumping.current) return
      pumping.current = true
      const gen = generation.current
      for (let next = queue.current.shift(); next; next = holdRef.current ? undefined : queue.current.shift()) {
        await player.play({ id: next.id, epoch: ep, seq: next.seq })
        if (gen !== generation.current) return
      }
      pumping.current = false
    },
    [player],
  )

  useEffect(() => {
    if (!listening || hold || epoch === null || WORKING_STATES.has(runState ?? '')) return
    const timer = setTimeout(() => {
      let seen = narrated.current.get(epoch)
      if (!seen) narrated.current.set(epoch, (seen = new Set()))
      for (const item of listenCandidates(items, liveIds, seen, sinceSeq.current)) {
        seen.add(item.id)
        queue.current.push(item)
      }
      void pump(epoch)
    }, SETTLE_MS)
    return () => clearTimeout(timer)
  }, [items, liveIds, runState, hold, listening, epoch, pump])

  const play = (item: AssistantItem) => {
    if (!enabled || epoch === null) return
    player.prime()
    // Restarting the pump replaces the running clip; the old pump sees the new generation and returns.
    generation.current++
    pumping.current = false
    queue.current = [item, ...queue.current.filter((q) => q.id !== item.id)]
    let seen = narrated.current.get(epoch)
    if (!seen) narrated.current.set(epoch, (seen = new Set()))
    seen.add(item.id)
    void pump(epoch)
  }

  const stop = () => {
    clearQueue()
    player.stop()
  }

  const toggleListen = () => {
    if (!enabled) return
    if (listening) {
      setListeningState(false)
      stop()
      return
    }
    player.prime()
    sinceSeq.current = items.reduce((max, it) => Math.max(max, it.seq), 0)
    setListeningState(true)
  }

  return { state, play, stop, listening, toggleListen, interrupt: stop }
}
