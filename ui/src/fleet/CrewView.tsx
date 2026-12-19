import { useState } from 'react'
import type { Run } from '../api/runs'
import type { Ops, OpsPolicies, QueuedTask } from '../api/ops'
import { bucket, countsLabel } from './crewsModel'
import { DispatchView } from './DispatchView'
import { agoLabel } from './format'
import { crewShortId } from './fleetList'
import { back, onAppLink, openPage } from './nav'
import { crewCards, holdLabel, settingsRows, workerMeta, workerTitle, type CrewCard } from './opsModel'
import { dispatchHash, tabHash, useDispatchRoute } from './routes'
import { useNow } from './useNow'
import type { OpsSection } from '../api/ops'
import { useOps } from './useOps'
import './fleet.css'
import './ops.css'

const QUEUE_PREVIEW = 3

const BUCKET_LABEL = { working: 'working', needsYou: 'needs you', stuck: 'stuck', done: 'done', idle: 'idle', ended: 'ended' } as const

function WorkerRow({ run, now, onOpen }: { run: Run; now: number; onOpen: (id: string) => void }) {
  const b = bucket(run, now)
  return (
    <button type="button" className={`ops-worker ${b}`} onClick={() => onOpen(run.id)}>
      <span className="run-dot" style={{ background: run.crew?.color ?? `var(--state-${run.state}, var(--text-faint))` }} />
      <span className="ops-worker-main">
        <span className="ops-worker-title" dir="auto">
          {run.crew?.codename && <b>{run.crew.codename} · </b>}
          {workerTitle(run)}
        </span>
        <span className="ops-worker-meta" dir="auto">{[workerMeta(run), agoLabel(run.updated_at, now)].filter(Boolean).join(' · ')}</span>
      </span>
      <span className={`ops-state ${b}`}>{BUCKET_LABEL[b]}</span>
    </button>
  )
}

function QueueList({ queue }: { queue: QueuedTask[] }) {
  const [all, setAll] = useState(false)
  const shown = all ? queue : queue.slice(0, QUEUE_PREVIEW)
  return (
    <div className="ops-rows">
      {shown.map((q) => (
        <div className="ops-queued" key={q.id}>
          <span className="ops-worker-title" dir="auto">{q.title || q.ref || q.id}</span>
          {q.after.length > 0 && <span className="ops-worker-meta">after {q.after.join(', ')}</span>}
        </div>
      ))}
      {queue.length > QUEUE_PREVIEW && (
        <button type="button" className="ops-more" onClick={() => setAll(!all)}>
          {all ? 'Show fewer' : `${queue.length - QUEUE_PREVIEW} more`}
        </button>
      )}
    </div>
  )
}

function CrewCardView({ card, now, onOpen }: { card: CrewCard; now: number; onOpen: (id: string) => void }) {
  const nowSec = Math.floor(now / 1000)
  const d = card.dispatcher
  const counts = countsLabel(card.counts)
  return (
    <>
      <section className="ops-card" aria-label={`crew ${card.crew}`}>
        <div className="ops-card-head">
          <h2>
            {card.label}
            <span className="ops-plan" title={card.crew}>{crewShortId(card.crew)}</span>
          </h2>
          <button type="button" className="ops-verdict neutral" onClick={() => onOpen(d.id)}>
            dispatcher {d.attention === 'standby' ? 'standing by' : d.state}
          </button>
        </div>
        <div className="ops-counts">{counts || 'no workers yet'}{card.queue.length > 0 ? ` · ${card.queue.length} queued` : ''}</div>
        {card.workers.map((r) => <WorkerRow key={r.id} run={r} now={now} onOpen={onOpen} />)}
        {card.holds.map((h) => (
          <div className="ops-queued" key={h.id}>
            <span className="ops-worker-title" dir="auto">{h.title || h.ref || h.id}</span>
            <span className="ops-worker-meta">held · {holdLabel(h, nowSec)}</span>
          </div>
        ))}
        {card.queueError && <div className="ops-muted">Queue: {card.queueError}</div>}
        {card.holdsError && <div className="ops-muted">Holds: {card.holdsError}</div>}
      </section>
      {card.queue.length > 0 && (
        <>
          <div className="ops-group">Queued · {card.queue.length}</div>
          <section className="ops-card" aria-label={`queue ${card.crew}`}>
            <QueueList queue={card.queue} />
          </section>
        </>
      )}
    </>
  )
}

function PolicyList({ group }: { group: OpsPolicies }) {
  if (group.error) return <div className="ops-row"><span>{group.project}</span><span className="ops-muted">{group.error}</span></div>
  return (
    <>
      {group.policies.map((p) => (
        <details className="ops-policy" key={`${group.project}:${p.name}`}>
          <summary>
            <span>{p.name}</span>
            <span className="ops-muted">{p.kind === 'preset' ? 'preset' : group.project}</span>
          </summary>
          <p dir="auto">{p.text || (p.grants?.length ? `grants ${p.grants.join(', ')}` : '')}</p>
        </details>
      ))}
    </>
  )
}

function RulesCard({ ops, loaded, failed }: { ops: Ops | null; loaded: ReadonlySet<OpsSection>; failed: boolean }) {
  const rows = ops?.settings ? settingsRows(ops.settings) : []
  const policies = ops?.policies ?? []
  return (
    <>
      <div className="ops-group">Rules · settings</div>
      <section className="ops-card" aria-label="rules and settings">
        <div className="ops-rows">
          {rows.map((r) => (
            <div className="ops-row" key={r.label}><span>{r.label}</span><span>{r.value}</span></div>
          ))}
          {ops?.settings_error && <div className="ops-muted">Settings: {ops.settings_error}</div>}
          {!loaded.has('settings') && !failed && <div className="ops-muted">Reading settings…</div>}
        </div>
        {policies.some((g) => g.error || g.policies.length > 0) && (
          <div className="ops-rows">
            <div className="ops-subhead">Standing policies</div>
            {policies.map((g) => <PolicyList key={g.project} group={g} />)}
          </div>
        )}
        <div className="ops-rows">
          <a className="ops-link" href={dispatchHash({})} onClick={onAppLink(() => openPage(dispatchHash({})))}>Dispatch by hand…</a>
        </div>
      </section>
    </>
  )
}

/** The Crew tab: each local crew's live workers and queue, the rules that
 *  govern runs, and hand dispatch as a page of its own (`#/dispatch`). */
export function CrewView({ runs, active, onOpen }: { runs: Run[]; active: boolean; onOpen: (id: string) => void }) {
  const dispatching = useDispatchRoute() !== null
  const { ops, loaded, errors, error } = useOps(active && !dispatching)
  const now = useNow()
  const cards = crewCards(runs, ops?.crews ?? [], now)
  return (
    <>
      {/* Kept mounted, so a half-typed dispatch survives leaving the page. */}
      <div hidden={!dispatching} className="ops-dispatch">
        <DispatchView runs={runs} onBack={() => back(tabHash('crew'))} />
      </div>
      {!dispatching && (
        <div className="ops mocha">
          <header className="fleet-nav">
            <h1>Crew</h1>
          </header>
          {error && <p className="ops-banner" role="alert">{ops ? `Showing the last read — ${error}` : error}</p>}
          <div className="ops-body">
            {cards.length === 0 && <div className="fleet-empty">No dispatcher is running here.</div>}
            {cards.map((c) => <CrewCardView key={c.crew} card={c} now={now} onOpen={onOpen} />)}
            <RulesCard ops={ops} loaded={loaded} failed={errors.settings !== undefined} />
          </div>
        </div>
      )}
    </>
  )
}
