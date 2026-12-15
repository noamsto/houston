import { useEffect, useState } from 'react'
import { fetchOps, type Ops } from '../api/ops'

// The server caches crew's reads for 30 s; quota and the queue move in minutes.
export const OPS_POLL_MS = 60_000

export interface OpsState {
  ops: Ops | null
  error: string | null
}

/** Reads /api/ops while `active` (its tab is on screen), then every
 *  OPS_POLL_MS. A failed refresh keeps the last data beside the error. */
export function useOps(active: boolean): OpsState {
  const [state, setState] = useState<OpsState>({ ops: null, error: null })
  useEffect(() => {
    if (!active) return
    const ctrl = new AbortController()
    let timer: number | undefined
    const load = async () => {
      try {
        const ops = await fetchOps(ctrl.signal)
        setState({ ops, error: null })
      } catch (err) {
        if (ctrl.signal.aborted) return
        setState((s) => ({ ops: s.ops, error: err instanceof Error ? err.message : String(err) }))
      }
      if (!ctrl.signal.aborted) timer = window.setTimeout(() => void load(), OPS_POLL_MS)
    }
    void load()
    return () => {
      ctrl.abort()
      window.clearTimeout(timer)
    }
  }, [active])
  return state
}
