import type { Run } from '../api/runs'
import type { EngineGate, EngineUsage, Hold, OpsCrew, QueuedTask, RunSettings, Spend, UsageWindow } from '../api/ops'
import { bucket, isCrewHistory, type CrewCounts } from './crewsModel'

/** crew's `ahead_pts` in words: points used past (or short of) an even burn. */
export function paceLabel(aheadPts: number | undefined): string {
  if (aheadPts === undefined) return '—'
  if (aheadPts > 0) return `${aheadPts} ahead`
  if (aheadPts < 0) return `${-aheadPts} behind`
  return 'on pace'
}

export function barPct(usedPct: number): number {
  if (usedPct > 0 && usedPct < 1) return 1
  return clamp(usedPct, 0, 100)
}

export function usedLabel(usedPct: number): string {
  return `${Math.round(usedPct * 10) / 10}%`
}

export function windowName(w: UsageWindow): string {
  return w.pool ? `${w.pool} ${w.key}` : w.key
}

/** "2h 35m", "4d 23h", "12m"; "now" once due. */
export function durationLabel(seconds: number): string {
  if (seconds <= 0) return 'now'
  const m = Math.floor(seconds / 60)
  if (m < 60) return `${Math.max(m, 1)}m`
  const h = Math.floor(m / 60)
  if (h < 24) return m % 60 ? `${h}h ${m % 60}m` : `${h}h`
  const d = Math.floor(h / 24)
  return h % 24 ? `${d}d ${h % 24}h` : `${d}d`
}

export function resetLabel(resetsAt: number | undefined, nowSec: number): string {
  if (resetsAt === undefined) return '—'
  return `resets in ${durationLabel(resetsAt - nowSec)}`
}

export function usd(n: number): string {
  return n < 0 ? `-$${(-n).toFixed(2)}` : `$${n.toFixed(2)}`
}

const TARGET_SOURCE: Record<string, string> = { config: 'set in config', key_limit: 'from the key limit' }

/** A dollar-billed month as lines of crew's own figures: spend, target and
 *  where it comes from, the key limit left, the month elapsed, and crew's
 *  projection (its sentence when it has one). */
export function spendLines(s: Spend): string[] {
  const lines: string[] = []
  if (s.spend_usd !== undefined) lines.push(`${usd(s.spend_usd)} spent this month`)
  if (s.target_usd !== undefined) {
    const from = s.target_source ? ` · ${TARGET_SOURCE[s.target_source] ?? s.target_source}` : ''
    lines.push(`target ${usd(s.target_usd)}${from}`)
  }
  if (s.key_limit_left_usd !== undefined) {
    lines.push(`${usd(s.key_limit_left_usd)} left${s.key_limit_usd !== undefined ? ` of the ${usd(s.key_limit_usd)} key limit` : ' on the key'}`)
  }
  if (s.elapsed_pct !== undefined) lines.push(`${s.elapsed_pct}% of the month elapsed`)
  if (s.projection) lines.push(s.projection)
  else if (s.projected_usd !== undefined) lines.push(`projected ${usd(s.projected_usd)} at month end`)
  return lines
}

export type EngineVerdict = 'ok' | 'over' | 'limit' | 'off' | 'unknown'

export const VERDICT_LABEL: Record<EngineVerdict, string> = {
  ok: 'can dispatch',
  over: 'over budget',
  limit: 'limit reached',
  off: 'disabled',
  unknown: 'no data',
}

/** Whether the dispatcher would send work to this engine now. The capacity
 *  gate is crew's own judgment; without it, the limit flag decides. */
export function engineVerdict(e: EngineUsage, gate: EngineGate | undefined): EngineVerdict | null {
  if (!e.enabled) return 'off'
  if (e.limit_reached || gate?.limit_reached) return 'limit'
  if (!e.known) return 'unknown'
  if (!gate) return null
  return gate.in_budget ? 'ok' : 'over'
}

/** Enabled engines first, then by name; disabled ones trail. */
export function orderEngines(engines: EngineUsage[]): EngineUsage[] {
  return [...engines].sort((a, b) => Number(b.enabled) - Number(a.enabled) || a.name.localeCompare(b.name))
}

export function tokensLabel(n: number): string {
  if (n >= 1_000_000) return `${Math.round(n / 100_000) / 10}M tokens`
  if (n >= 1000) return `${Math.round(n / 1000)}k tokens`
  return `${n} tokens`
}

export interface SettingRow {
  label: string
  value: string
}

export function settingsRows(s: RunSettings): SettingRow[] {
  const rows: SettingRow[] = []
  const agent = [s.dispatcher_agent, s.model, s.effort].filter(Boolean).join(' · ')
  if (agent) rows.push({ label: 'Super agent', value: agent })
  if (s.auto_compact) rows.push({ label: 'Auto-compact at', value: tokensLabel(s.auto_compact) })
  if (s.handoff_warn_tokens) rows.push({ label: 'Handoff warning at', value: tokensLabel(s.handoff_warn_tokens) })
  const engines = Object.entries(s.engines).sort(([a], [b]) => a.localeCompare(b))
  const on = engines.filter(([, v]) => v).map(([k]) => k)
  const off = engines.filter(([, v]) => !v).map(([k]) => k)
  if (on.length) rows.push({ label: 'Engines on', value: on.join(' · ') })
  if (off.length) rows.push({ label: 'Engines off', value: off.join(' · ') })
  return rows
}

export interface CrewCard {
  crew: string
  dispatcher: Run
  label: string
  workers: Run[]
  counts: CrewCounts
  queue: QueuedTask[]
  holds: Hold[]
  queueError?: string
  holdsError?: string
}

const ORDER: (keyof CrewCounts)[] = ['needsYou', 'stuck', 'working', 'idle', 'done', 'ended']

/** One card per local dispatcher crew: its live workers (ended ones only
 *  counted), the queue and holds ops read for it. */
export function crewCards(runs: Run[], ops: OpsCrew[], now: number): CrewCard[] {
  const cards: CrewCard[] = []
  const seen = new Set<string>()
  for (const d of runs) {
    const crew = d.crew?.name
    if (d.host || d.role !== 'dispatcher' || !crew || isCrewHistory(d) || seen.has(crew)) continue
    seen.add(crew)
    const counts: CrewCounts = { working: 0, needsYou: 0, stuck: 0, done: 0, idle: 0, ended: 0 }
    const live: [Run, keyof CrewCounts][] = []
    for (const r of runs) {
      if (r.host || r.role !== 'worker' || r.crew?.name !== crew || isCrewHistory(r)) continue
      const b = bucket(r, now)
      counts[b] += 1
      if (b !== 'ended') live.push([r, b])
    }
    live.sort(([a, ab], [b, bb]) => ORDER.indexOf(ab) - ORDER.indexOf(bb) || (b.updated_at ?? 0) - (a.updated_at ?? 0))
    const read = ops.find((o) => o.crew === crew)
    cards.push({
      crew,
      dispatcher: d,
      label: d.crew?.super ? 'super crew' : d.project || d.repo || 'crew',
      workers: live.map(([r]) => r),
      counts,
      queue: read?.queue ?? [],
      holds: read?.holds ?? [],
      queueError: read?.queue_error,
      holdsError: read?.holds_error,
    })
  }
  // The super agent's crew leads; the rest by crew id, oldest first.
  return cards.sort((a, b) => Number(!!b.dispatcher.crew?.super) - Number(!!a.dispatcher.crew?.super) || a.crew.localeCompare(b.crew))
}

/** "#42 fix the login form" — issue and title as the roster names a task. */
export function workerTitle(r: Run): string {
  const title = r.crew?.title || r.issue?.title || r.branch || r.id
  const id = r.issue?.id
  if (!id) return title
  return `${/^\d+$/.test(id) ? `#${id}` : id} ${title}`
}

export function workerMeta(r: Run): string {
  return [r.project || r.repo, r.crew?.model, r.crew?.tier, r.crew?.detail].filter(Boolean).join(' · ')
}

export function holdLabel(h: Hold, nowSec: number): string {
  if (h.fleet) return 'waiting for a free slot'
  const win = [h.engine, h.window].filter(Boolean).join(' ')
  return h.resets_at ? `waiting on ${win}, ${resetLabel(h.resets_at, nowSec)}` : `waiting on ${win}`
}

function clamp(n: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, n))
}
