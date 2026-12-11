import { memo, useState } from 'react'
import type { Run } from '../api/runs'
import { agoLabel } from './format'
import { COLLAPSE_OVER, MEMBER_CAP } from './fleetEntries'
import { projectOf } from './fleetList'
import { PRChip } from './RunCard'
import { isCrewHistory } from './crewsModel'
import { isFresh, needsYou } from './staleness'

const ATTENTION_LABEL = { 'needs-you': 'needs you', stuck: 'stuck', done: 'done', standby: 'standby' } as const

interface WorkerRowProps {
  run: Run
  now: number
  onOpen?: (r: Run) => void
  selected?: boolean
  /** The project the surrounding group is filed under; a worker in another repo gets a chip. */
  groupProject?: string
}

export const WorkerRow = memo(function WorkerRow({ run, now, onOpen, selected, groupProject }: WorkerRowProps) {
  const stale = !isFresh(run, now)
  // The server flags every blocked run needs-you; deriving it keeps the row
  // in step with the group's count when a run carries only the state.
  const attention = run.attention ?? (run.state === 'blocked' ? 'needs-you' : undefined)
  const remote = run.crew?.origin === 'remote_worker' || run.crew?.origin === 'peer'
  const project = projectOf(run)
  const session = isCrewHistory(run)
  const meta = [run.crew?.tier, run.agent, run.crew?.model].filter(Boolean).join(' · ')
  return (
    <div className={`worker-row${attention ? ` ${attention}` : ''}${attention && stale ? ' muted' : ''}${selected ? ' selected' : ''}${session && !needsYou(run, now) ? ' worker-row-history' : ''}`}>
      <button
        type="button"
        className="worker-row-main"
        aria-current={selected ? 'true' : undefined}
        onClick={() => onOpen?.(run)}
      >
        <span className="worker-row-head">
          <span className="worker-row-swatch" style={{ background: run.crew?.color || 'var(--text-faint)' }} />
          <span className="worker-row-codename">{run.crew?.codename || 'worker'}</span>
          {remote && (
            <span className="crew-host-chip" title="runs on another machine">
              {run.crew?.host}
            </span>
          )}
          {session && (
            <span className="run-chip worker-row-session" title="an earlier or extra session of this worker">
              session
            </span>
          )}
          {project !== 'unknown' && project !== groupProject && (
            <span className="run-project worker-row-project" title={`works in ${project}`}>
              {project}
            </span>
          )}
          <span className="worker-row-title" dir="auto">{run.crew?.title || run.issue?.title || run.branch}</span>
          <span className={`run-age${stale ? ' stale' : ''}`}>{agoLabel(run.updated_at, now)}</span>
        </span>
        <span className="worker-row-sub" dir="auto">
          <span className="run-dot" style={{ background: `var(--state-${run.state}, var(--text-faint))` }} />
          {attention && <span className={`run-chip worker-row-attention ${attention}`}>{ATTENTION_LABEL[attention]}</span>}
          {!attention && run.state === 'idle' && <span className="run-chip worker-row-idle">idle</span>}
          <span className="worker-row-meta">{meta}</span>
        </span>
      </button>
      {run.pr && (
        <span className="worker-row-pr">
          <PRChip pr={run.pr} />
        </span>
      )}
    </div>
  )
})

interface MemberRowsProps {
  shown: Run[]
  now: number
  onOpen?: (r: Run) => void
  selectedId?: string
  groupProject?: string
}

/** A group's worker rows; past COLLAPSE_OVER only MEMBER_CAP render until expanded. */
export function MemberRows({ shown, now, onOpen, selectedId, groupProject }: MemberRowsProps) {
  const [expanded, setExpanded] = useState(false)
  const collapsible = shown.length > COLLAPSE_OVER
  const rows = collapsible && !expanded ? shown.slice(0, MEMBER_CAP) : shown
  return (
    <div className="fleet-group-members">
      {rows.map((r) => (
        <WorkerRow key={r.id} run={r} now={now} onOpen={onOpen} selected={selectedId === r.id} groupProject={groupProject} />
      ))}
      {collapsible && (
        <button type="button" className="fleet-group-more" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
          {expanded ? 'Show less' : `Show ${shown.length - MEMBER_CAP} more`}
        </button>
      )}
    </div>
  )
}
