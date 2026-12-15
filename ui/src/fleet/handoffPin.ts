import { useEffect, useState } from 'react'
import type { Run } from '../api/runs'

/** How long a run that lost its session is shown as if it still had one. A
 *  same-pane handoff leaves the pane with no vouched session between the old
 *  session ending and the new one starting; a few seconds in practice. */
export const HANDOFF_GRACE_MS = 30_000

/**
 * Keeps a run's chat and driving surface mounted across a same-pane session
 * handoff. While the run has lost chat capability for less than the grace
 * period, it is returned with the last chat-capable run's draft key, chat cap
 * and crew identity, so the open view, the composer draft and driving mode all
 * survive until the successor session appears. A run that stays without a
 * session past the grace period degrades as before.
 */
export function useHandoffPin(run: Run): Run {
  const [last, setLast] = useState<Run | null>(run.caps.chat ? run : null)
  const [expired, setExpired] = useState<Run | null>(null)
  if (run.caps.chat && last !== run) setLast(run)
  const pinning = !run.caps.chat && last !== null && last.id === run.id && expired !== last
  useEffect(() => {
    if (!pinning) return
    const t = setTimeout(() => setExpired(last), HANDOFF_GRACE_MS)
    return () => clearTimeout(t)
  }, [pinning, last])
  if (!pinning) return run
  return { ...run, caps: { ...run.caps, chat: true }, draft_key: last.draft_key, continued_from: last.continued_from, crew: run.crew ?? last.crew, role: run.role ?? last.role }
}
