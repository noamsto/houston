import { useEffect, useRef, useState } from 'react'
import { closeDispatcher, type CloseOutcome } from '../api/dispatch'
import type { Run } from '../api/runs'
import { isBusy } from './crewsModel'
import { crewShortId } from './fleetList'

type Phase = 'idle' | 'confirm' | 'sending' | 'failed' | 'dropped' | 'done'

function workersLine(n: number): string {
  if (n === 0) return 'No workers are running.'
  const noun = n === 1 ? 'worker is' : 'workers are'
  return `${n} live ${noun} running and will keep running unwatched until a dispatcher is relaunched.`
}

export function CloseDispatcher({ run, onActive }: { run: Run; onActive?: (active: boolean) => void }) {
  const [phase, setPhase] = useState<Phase>('idle')
  const [forceAsked, setForceAsked] = useState(false)
  const [error, setError] = useState('')
  const [closedWorkers, setClosedWorkers] = useState(0)
  const sending = useRef(false)

  useEffect(() => {
    onActive?.(phase !== 'idle')
  }, [phase, onActive])

  const liveWorkers = run.crew?.live_workers ?? 0

  function cancel(): void {
    setPhase('idle')
    setForceAsked(false)
    setError('')
  }

  async function send(): Promise<void> {
    if (sending.current) return
    sending.current = true
    setPhase('sending')
    const result: CloseOutcome = await closeDispatcher(run.id, forceAsked ? { force: true } : {})
    sending.current = false
    if (result.kind === 'closed') {
      setClosedWorkers(result.liveWorkers)
      setPhase('done')
      return
    }
    if (result.status === 0 || result.status === 504) {
      setPhase('dropped')
      return
    }
    if (result.busy) {
      setForceAsked(true)
      setPhase('confirm')
      return
    }
    setError(result.error)
    setPhase('failed')
  }

  if (phase === 'idle') {
    return (
      <button
        type="button"
        className="crews-restart"
        onClick={() => {
          setForceAsked(isBusy(run))
          setPhase('confirm')
        }}
      >
        Close dispatcher…
      </button>
    )
  }

  if (phase === 'done') {
    return (
      <div className="crews-restart-confirm dispatch-result">
        <p>Dispatcher closed. {workersLine(closedWorkers)}</p>
      </div>
    )
  }

  if (phase === 'dropped') {
    return (
      <div className="crews-restart-confirm dispatch-result failure">
        <p>The connection dropped — the close may still have happened. Watch Fleet before retrying.</p>
        <div className="crews-restart-actions">
          <button type="button" className="crews-restart" onClick={cancel}>
            Dismiss
          </button>
        </div>
      </div>
    )
  }

  if (phase === 'failed') {
    return (
      <div className="crews-restart-confirm dispatch-result failure">
        <pre>{error}</pre>
        <div className="crews-restart-actions">
          <button type="button" className="crews-restart" onClick={() => { void send() }}>
            Retry
          </button>
          <button type="button" className="crews-restart" onClick={cancel}>
            Cancel
          </button>
        </div>
      </div>
    )
  }

  const isSending = phase === 'sending'
  return (
    <div className="crews-restart-confirm">
      <p>
        Ends this dispatcher&apos;s session for good (crew {crewShortId(run.crew?.name ?? '')}). {workersLine(liveWorkers)}
      </p>
      {forceAsked && <p className="crews-restart-warn">It is in the middle of a turn — closing interrupts it.</p>}
      <div className="crews-restart-actions">
        <button
          type="button"
          className="crews-restart crews-restart-go"
          disabled={isSending}
          onClick={() => { void send() }}
        >
          {isSending ? 'Closing…' : forceAsked ? 'Force close' : 'Confirm close'}
        </button>
        <button type="button" className="crews-restart" disabled={isSending} onClick={cancel}>
          Cancel
        </button>
      </div>
    </div>
  )
}
