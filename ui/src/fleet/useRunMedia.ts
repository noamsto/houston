import { useEffect, useRef, useState } from 'react'
import { fetchMedia } from '../api/media'
import type { MediaItem } from '../api/media'
import type { Run } from '../api/runs'

export type RunMediaStatus = 'loading' | 'ready' | 'error'

export interface UseRunMediaResult {
  media: MediaItem[]
  status: RunMediaStatus
}

// A turn ticks several times a second (streamed message text, repeated tool
// progress), so every tick after the first waits out the burst: one listing per
// visible change rather than one per SSE tick.
const DEBOUNCE_MS = 1000

/**
 * The run fields the fleet SSE already delivers that can add or drop a media
 * entry. The key is a primitive, so an identical re-render (a new `Run` object
 * carrying the same fields) refetches nothing and the effect stays put.
 */
function mediaKey(run: Run): string {
  return [run.activity.tool, run.activity.message, run.activity.turn, run.state, run.updated_at].join('\u0000')
}

/**
 * One run's media: fetched on mount, refetched (debounced) when the run's
 * activity, state or `updated_at` moves. No polling and no stream of its own —
 * the Fleet SSE already carries every field this depends on. A run that reached
 * `done` still refetches: an image written at the end of a turn lands after the
 * state settles.
 */
export function useRunMedia(run: Run): UseRunMediaResult {
  const [media, setMedia] = useState<MediaItem[]>([])
  const [status, setStatus] = useState<RunMediaStatus>('loading')
  // Bumped by every effect run, so a listing that arrives after a newer fetch
  // started (or after unmount) is dropped instead of overwriting newer state.
  const generationRef = useRef(0)
  const runIdRef = useRef<string | null>(null)
  const runId = run.id
  const key = mediaKey(run)

  useEffect(() => {
    const generation = ++generationRef.current
    let cancelled = false

    function load() {
      void fetchMedia(runId).then(
        (items) => {
          if (cancelled || generation !== generationRef.current) return
          setMedia(items)
          setStatus('ready')
        },
        () => {
          if (cancelled || generation !== generationRef.current) return
          setStatus('error')
        },
      )
    }

    // First sight of a run is the tab opening, so it fetches now; every later
    // change (and a switch to another run) waits out the debounce. The status
    // is left alone on a refetch: the thumbnails already on screen stay until
    // the new listing arrives, rather than blanking on every turn.
    const firstSight = runIdRef.current !== runId
    runIdRef.current = runId
    let timer: ReturnType<typeof setTimeout> | undefined
    if (firstSight) load()
    else timer = setTimeout(load, DEBOUNCE_MS)

    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [runId, key])

  return { media, status }
}
