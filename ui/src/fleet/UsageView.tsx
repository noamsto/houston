import type { Capacity, EngineGate, EngineUsage, Ops, OpsHost, Spend, UsageWindow } from '../api/ops'
import { agoLabel } from './format'
import {
  barPct,
  durationLabel,
  engineVerdict,
  orderEngines,
  paceLabel,
  resetLabel,
  spendLines,
  usedLabel,
  VERDICT_LABEL,
  windowName,
} from './opsModel'
import { useNow } from './useNow'
import type { OpsSection } from '../api/ops'
import { EMPTY_OPS, useOps } from './useOps'
import './fleet.css'
import './ops.css'

/** A gauge of crew's `used_pct`. Houston draws no state colour or target tick
 *  of its own: those wait for crew to state them. */
export function UsageBar({ pct, label }: { pct: number; label: string }) {
  return (
    <div className="ops-bar" role="img" aria-label={label}>
      <span className="ops-bar-fill" style={{ width: `${barPct(pct)}%` }} />
    </div>
  )
}

function WindowRow({ w, nowSec }: { w: UsageWindow; nowSec: number }) {
  return (
    <div className="ops-window">
      <div className="ops-window-head">
        <span className="ops-window-name">{windowName(w)}</span>
        <span className="ops-used">{usedLabel(w.used_pct)}</span>
      </div>
      <UsageBar pct={w.used_pct} label={`${windowName(w)}: ${usedLabel(w.used_pct)} used`} />
      <div className="ops-window-foot">
        <span>burn {paceLabel(w.ahead_pts)}</span>
        <span>{resetLabel(w.resets_at, nowSec)}</span>
      </div>
      {w.verdict && <div className="ops-verdict-text">{w.verdict}</div>}
    </div>
  )
}

function SpendBlock({ spend }: { spend: Spend }) {
  return (
    <div className="ops-spend-lines">
      {spendLines(spend).map((l) => <span key={l}>{l}</span>)}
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
  return (
    <section className="ops-card ops-engine" aria-label={e.name}>
      <div className="ops-card-head">
        <h2>
          {e.name}
          {e.plan && <span className="ops-plan">{e.plan}</span>}
        </h2>
        {verdict && <span className={`ops-verdict ${verdict}`}>{VERDICT_LABEL[verdict]}</span>}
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
            <WindowRow key={`${w.pool ?? ''}:${w.key}`} w={w} nowSec={nowSec} />
          ))}
        </div>
      )}
    </section>
  )
}

function HostReach({ host }: { host: OpsHost }) {
  if (host.online === null) return <span className="ops-muted">not probed</span>
  return <span className={host.online ? 'ops-ok' : 'ops-over'} title={host.error}>{host.online ? 'reachable' : 'unreachable'}</span>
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
          {capacity.load1 !== undefined && (
            <div className="ops-row">
              <span>Load</span>
              <span className={capacity.load_over ? 'ops-over' : undefined}>
                {capacity.load1.toFixed(1)}{capacity.cores !== undefined ? ` on ${capacity.cores} cores` : ''}{capacity.load_over ? ' · over' : ''}
              </span>
            </div>
          )}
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
              <HostReach host={h} />
            </div>
          ))}
        </div>
      )}
    </section>
  )
}

/** `loaded` names the sections read so far; an unloaded one shows a loading
 *  line. Omitted, every section counts as loaded. */
export function UsageBody({ ops, nowSec, loaded, errors }: { ops: Ops; nowSec: number; loaded?: ReadonlySet<OpsSection>; errors?: Partial<Record<OpsSection, string>> }) {
  const loading = (s: OpsSection) => loaded !== undefined && !loaded.has(s) && !errors?.[s]
  const gates = new Map((ops.capacity?.gates ?? []).map((g) => [g.engine, g]))
  return (
    <div className="ops-body">
      {loading('usage') && <div className="fleet-empty">Reading quota…</div>}
      {ops.usage_error && <p className="ops-banner" role="alert">Quota: {ops.usage_error}</p>}
      {ops.usage?.warnings?.map((w) => <p key={w} className="ops-banner">{w}</p>)}
      {ops.usage && orderEngines(ops.usage.engines).map((e) => (
        <EngineCard key={e.name} e={e} gate={gates.get(e.name)} nowSec={nowSec} />
      ))}
      {loading('capacity') && <div className="fleet-empty">Reading capacity…</div>}
      {ops.capacity_error && <p className="ops-banner" role="alert">Capacity: {ops.capacity_error}</p>}
      {(ops.capacity || ops.hosts.length > 0) && <CapacityCard capacity={ops.capacity} hosts={ops.hosts} />}
    </div>
  )
}

/** The Usage tab: each engine's quota windows with crew's burn pace, pi's
 *  month, and the machine's capacity. Read-only. */
export function UsageView({ active }: { active: boolean }) {
  const { ops, loaded, errors } = useOps(active)
  const error = errors.usage ?? errors.capacity
  const now = useNow()
  const fetchedAt = ops?.usage?.fetched_at
  return (
    <div className="ops mocha">
      <header className="fleet-nav">
        <h1>Usage</h1>
        {fetchedAt ? <span className="ops-updated">quota read {agoLabel(fetchedAt, now)} ago</span> : null}
      </header>
      {error && <p className="ops-banner" role="alert">{loaded.has('usage') || loaded.has('capacity') ? `Showing the last read — ${error}` : error}</p>}
      <UsageBody ops={ops ?? EMPTY_OPS} nowSec={Math.floor(now / 1000)} loaded={loaded} errors={errors} />
    </div>
  )
}
