import type { Run } from '../api/runs'
import { isDone, isFresh, isHistory, isStuck, needsYou } from './staleness'
import { agoLabel, isWebUrl, nameLabel, subtitle } from './format'
import { projectOf } from './fleetList'
import { useSuperName } from '../hooks/useSuperName'

// The card is a <button>, so a link inside it must not bubble to onOpen.
export function PRChip({ pr }: { pr: NonNullable<Run['pr']> }) {
  const cls = `run-chip pr${pr.check_state === 'failure' ? ' failing' : ''}`
  const label = pr.number ? `#${pr.number}` : 'PR'
  if (!pr.url || !isWebUrl(pr.url)) return <span className={cls}>{label}</span>
  return (
    <a className={cls} href={pr.url} target="_blank" rel="noreferrer" onClick={(e) => e.stopPropagation()}>
      {label}
    </a>
  )
}

interface RunCardProps {
  run: Run
  now: number
  onOpen?: (r: Run) => void
  selected?: boolean
  crewLine?: string | null
}

export function RunCard({ run, now, onOpen, selected, crewLine }: RunCardProps) {
  const attention = needsYou(run, now)
  // Stale blocked runs are never in the sort's attention bucket, but they
  // still need a visible marker wherever they land — a muted version of the
  // same border, not a whole new signal.
  const staleBlocked = run.state === 'blocked' && !isFresh(run, now)
  const history = isHistory(run, now)
  const stale = !isFresh(run, now)
  // Transport-stale (the session's control connection is down) is distinct
  // from time-stale (updated_at is old); a run can be both, either, or neither.
  const connStale = run.stale === true

  const isSuper = run.role === 'dispatcher' && run.crew?.super === true
  const superName = useSuperName()
  const stuck = isStuck(run, now)
  const done = isDone(run, now)

  const attentionClass = attention ? ' attention' : staleBlocked ? ' attention muted' : ''
  const staleStuck = run.attention === 'stuck' && !stuck
  const staleDone = run.attention === 'done' && !done
  const calmClass = stuck ? ' stuck' : staleStuck ? ' stuck muted' : done ? ' done' : staleDone ? ' done muted' : ''

  return (
    <button
      type="button"
      className={`run-card${attentionClass}${calmClass}${history ? ' history' : ''}${selected ? ' selected' : ''}`}
      aria-current={selected ? 'true' : undefined}
      onClick={() => onOpen?.(run)}
      style={{ '--run-accent': run.crew?.color } as React.CSSProperties}
    >
      <div className="run-head">
        <span className="run-dot" style={{ background: `var(--state-${run.state}, var(--text-faint))` }} />
        {isSuper ? (
          <span className="run-project run-super">{superName}</span>
        ) : (
          <span className="run-project">{projectOf(run)}</span>
        )}
        <span className="run-name">{run.branch || (isSuper ? 'super agent' : nameLabel(run))}</span>
        <span className={`run-age${stale ? ' stale' : ''}`}>{agoLabel(run.updated_at, now)}</span>
      </div>

      {run.crew?.title && <div className="run-title" dir="auto">{run.crew.title}</div>}

      {!(run.question && subtitle(run) === run.question.text) && <div className="run-sub" dir="auto">{subtitle(run)}</div>}

      {run.crew?.detail && run.crew.detail !== run.question?.text && <div className="run-card-detail" dir="auto">{run.crew.detail}</div>}

      {crewLine && <div className="run-crew">{crewLine}</div>}

      {run.question && <div className="run-question" dir="auto">{run.question.text}</div>}

      {run.attention === 'stuck' && run.attention_note && <div className="run-stuck-note" dir="auto">{run.attention_note}</div>}

      {run.role === 'worker' && run.crew?.view_notice && <div className="run-stuck-note" dir="auto">{run.crew.view_notice}</div>}

      <div className="run-chips">
        {run.role && <span className={`run-role ${run.role}`}>{run.role}</span>}
        {run.attention === 'stuck' && <span className="run-chip stuck">stuck</span>}
        {run.attention === 'done' && <span className="run-chip done">done</span>}
        {run.attention === 'standby' && (
          <span className="run-chip standby" title="Waiting on its workers — nothing needs you">standby</span>
        )}
        {run.host && <span className="run-chip host">{run.host}</span>}
        <span className="run-chip">{run.agent}</span>
        {run.issue && <span className="run-chip issue">{run.issue.id}</span>}
        {run.pr && <PRChip pr={run.pr} />}
        {run.crew?.codename && run.role !== 'dispatcher' && <span className="run-chip codename">{run.crew.codename}</span>}
        {run.crew?.tier && <span className="run-chip tier">{run.crew.tier}</span>}
        {run.crew?.model && <span className="run-chip model">{run.crew.model}</span>}
        {!!run.background?.length && (
          <span className="run-chip bg" title={run.background.map((t) => t.hint || t.kind).join('\n')}>
            {run.background.length} bg
          </span>
        )}
        {connStale && <span className="run-chip stale">stale</span>}
      </div>
    </button>
  )
}
