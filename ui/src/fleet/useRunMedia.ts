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

/** A listing and the run it was fetched for. */
interface Listing {
  runId: string
  media: MediaItem[]
  status: RunMediaStatus
}

/**
 * One run's media: fetched on mount, refetched (debounced) when the run's
 * activity, state or `updated_at` moves. No polling and no stream of its own —
 * the Fleet SSE already carries every field this depends on. A run that reached
 * `done` still refetches: an image written at the end of a turn lands after the
 * state settles.
 */
export function useRunMedia(run: Run): UseRunMediaResult {
  const runId = run.id
  const key = mediaKey(run)
  // The listing is tagged with the run it came from, so a detail switch that
  // does not unmount this tab (a hashchange to another run's /media) reads as
  // empty-and-loading rather than as the previous run's names over the new
  // run's URLs — which would 404 until the listing lands. Derived on read: the
  // reset needs no effect, so a switch costs no extra render pass.
  const [state, setState] = useState<Listing>({ runId, media: [], status: 'loading' })
  // Bumped by every effect run, so a listing that arrives after a newer fetch
  // started (or after unmount) is dropped instead of overwriting newer state.
  const generationRef = useRef(0)
  const runIdRef = useRef<string | null>(null)

  useEffect(() => {
    const generation = ++generationRef.current
    let cancelled = false

    function load() {
      void fetchMedia(runId).then(
        (items) => {
          if (cancelled || generation !== generationRef.current) return
          setState({ runId, media: items, status: 'ready' })
        },
        () => {
          if (cancelled || generation !== generationRef.current) return
          // A refetch of the same run keeps the thumbnails already on screen;
          // an error for a run this state does not belong to keeps nothing.
          setState((current) => ({
            runId,
            media: current.runId === runId ? current.media : [],
            status: 'error',
          }))
        },
      )
    }

    // First sight of a run is the tab opening (or a switch to another run), so
    // it fetches now; every later change waits out the debounce.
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

  // Another run's state is no listing for this one.
  if (state.runId !== runId) return { media: [], status: 'loading' }
  return { media: state.media, status: state.status }
}
