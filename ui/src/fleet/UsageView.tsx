import type { Capacity, EngineGate, EngineUsage, Ops, OpsHost, Spend, UsageWindow } from '../api/ops'
import { agoLabel } from './format'
import {
  barPct,
  durationLabel,
  engineVerdict,
  orderEngines,
  paceLabel,
  resetLabel,
  spendState,
  spendView,
  targetPct,
  usedLabel,
  VERDICT_LABEL,
  windowName,
  windowState,
  type WindowState,
} from './opsModel'
import { useNow } from './useNow'
import { useOps } from './useOps'
import './fleet.css'
import './ops.css'

/** A usage gauge with the even-burn target tick crew dash draws. */
export function UsageBar({ pct, target, state, label }: { pct: number; target?: number; state: WindowState; label: string }) {
  return (
    <div className={`ops-bar ${state}`} role="img" aria-label={label}>
      <span className="ops-bar-fill" style={{ width: `${barPct(pct)}%` }} />
      {target !== undefined && <span className="ops-bar-target" style={{ left: `${target}%` }} />}
    </div>
  )
}

function WindowRow({ w, limited, nowSec }: { w: UsageWindow; limited: boolean; nowSec: number }) {
  const state = windowState(w, limited)
  const target = targetPct(w)
  const label = `${windowName(w)}: ${usedLabel(w.used_pct)} used${target !== undefined ? `, target ${Math.round(target)}%` : ''}`
  return (
    <div className="ops-window">
      <div className="ops-window-head">
        <span className="ops-window-name">{windowName(w)}</span>
        <span className={`ops-used ${state}`}>{usedLabel(w.used_pct)}</span>
      </div>
      <UsageBar pct={w.used_pct} target={target} state={state} label={label} />
      <div className="ops-window-foot">
        <span className={`ops-pace ${w.ahead_pts !== undefined && w.ahead_pts > 0 ? state : 'ok'}`}>burn {paceLabel(w.ahead_pts)}</span>
        <span>{resetLabel(w.resets_at, nowSec)}</span>
      </div>
      {w.advice && <div className="ops-advice">{w.advice}</div>}
    </div>
  )
}

function SpendBlock({ spend }: { spend: Spend }) {
  const v = spendView(spend)
  const state = spendState(v)
  return (
    <div className="ops-window">
      <div className="ops-window-head">
        <span className="ops-spend">{spend.spend_usd !== undefined ? `$${spend.spend_usd.toFixed(2)}` : '—'}</span>
        <span className="ops-window-name">this month</span>
      </div>
      {v.pct !== undefined && (
        <UsageBar pct={v.pct} target={v.targetPct} state={state} label={`${Math.round(v.pct)}% of the month's budget spent, target ${Math.round(v.targetPct ?? 0)}%`} />
      )}
      <div className="ops-spend-lines">
        <span>{v.headline}</span>
        {v.keyLimit && <span>{v.keyLimit}</span>}
        {v.projected && <span className={v.overTarget ? 'ops-over' : undefined}>{v.projected}</span>}
      </div>
    </div>
  )
}

function EngineCard({ e, gate, nowSec }: { e: EngineUsage; gate?: EngineGate; nowSec: number }) {
  const verdict = engineVerdict(e, gate)
  if (verdict === 'off') {
    return (
      <section className="ops-card ops-engine off" aria-label={e.name}>
        <div className="ops-card-head">
          <h2>{e.name}</h2>
          <span className="ops-verdict off">{VERDICT_LABEL.off}</span>
        </div>
      </section>
    )
  }
  const limited = !!e.limit_reached
  return (
    <section className="ops-card ops-engine" aria-label={e.name}>
      <div className="ops-card-head">
        <h2>
          {e.name}
          {e.plan && <span className="ops-plan">{e.plan}</span>}
        </h2>
        <span className={`ops-verdict ${verdict}`}>{VERDICT_LABEL[verdict]}</span>
      </div>
      {e.limit_reached && (
        <div className="ops-limit">
          {e.limit_reached}
          {e.limit_resets_at ? ` · back in ${durationLabel(e.limit_resets_at - nowSec)}` : ''}
        </div>
      )}
      {!e.known && <div className="ops-muted">crew has no quota figures for this engine</div>}
      {e.spend && <SpendBlock spend={e.spend} />}
      {e.windows.length > 0 && (
        <div className={`ops-windows${e.windows.length > 1 ? ' two' : ''}`}>
          {e.windows.map((w) => (
            <WindowRow key={`${w.pool ?? ''}:${w.key}`} w={w} limited={limited} nowSec={nowSec} />
          ))}
        </div>
      )}
    </section>
  )
}

function CapacityCard({ capacity, hosts }: { capacity?: Capacity; hosts: OpsHost[] }) {
  return (
    <section className="ops-card" aria-label="capacity">
      <div className="ops-card-head"><h2>Capacity</h2></div>
      {capacity && (
        <div className="ops-rows">
          <div className="ops-row">
            <span>Worker slots</span>
            <span>{capacity.slot_weight} of {capacity.slot_budget} in use · {capacity.slot_free} free</span>
          </div>
          <div className="ops-row">
            <span>Load</span>
            <span className={capacity.load_over ? 'ops-over' : undefined}>
              {capacity.load1.toFixed(1)} on {capacity.cores} cores{capacity.load_over ? ' · over' : ''}
            </span>
          </div>
          {capacity.local_models.map((m) => (
            <div className="ops-row" key={m.id}>
              <span className="ops-mono">{m.id.replace(/^[^/]+\//, '')}</span>
              <span>{m.in_use} of {m.max_concurrent} in use</span>
            </div>
          ))}
        </div>
      )}
      {hosts.length > 0 && (
        <div className="ops-rows">
          {hosts.map((h) => (
            <div className="ops-row" key={h.name}>
              <span>{h.name}{h.peer ? ' (peer)' : ''}</span>
              <span className={h.online ? 'ops-ok' : 'ops-over'} title={h.error}>{h.online ? 'reachable' : 'unreachable'}</span>
            </div>
          ))}
        </div>
      )}
    </section>
  )
}

export function UsageBody({ ops, nowSec }: { ops: Ops; nowSec: number }) {
  const gates = new Map((ops.capacity?.gates ?? []).map((g) => [g.engine, g]))
  return (
    <div className="ops-body">
      {ops.usage_error && <p className="ops-banner" role="alert">Quota: {ops.usage_error}</p>}
      {ops.usage?.warnings?.map((w) => <p key={w} className="ops-banner">{w}</p>)}
      {ops.usage && orderEngines(ops.usage.engines).map((e) => (
        <EngineCard key={e.name} e={e} gate={gates.get(e.name)} nowSec={nowSec} />
      ))}
      {ops.capacity_error && <p className="ops-banner" role="alert">Capacity: {ops.capacity_error}</p>}
      {(ops.capacity || ops.hosts.length > 0) && <CapacityCard capacity={ops.capacity} hosts={ops.hosts} />}
    </div>
  )
}

/** The Usage tab: each engine's quota windows with burn pace and target, pi's
 *  month, and the machine's capacity. Read-only. */
export function UsageView({ active }: { active: boolean }) {
  const { ops, error } = useOps(active)
  const now = useNow()
  const fetchedAt = ops?.usage?.fetched_at
  return (
    <div className="ops mocha">
      <header className="fleet-nav">
        <h1>Usage</h1>
        {fetchedAt ? <span className="ops-updated">quota read {agoLabel(fetchedAt, now)} ago</span> : null}
      </header>
      {!ops && !error && <div className="fleet-empty">Reading quota…</div>}
      {!ops && error && <div className="fleet-empty">{error}</div>}
      {ops && error && <p className="ops-banner" role="alert">Showing the last read — {error}</p>}
      {ops && <UsageBody ops={ops} nowSec={Math.floor(now / 1000)} />}
    </div>
  )
}
