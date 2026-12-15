import type { Run } from '../api/runs'
import type { EngineGate, EngineUsage, Hold, OpsCrew, QueuedTask, RunSettings, Spend, UsageWindow } from '../api/ops'
import { bucket, isCrewHistory, type CrewCounts } from './crewsModel'

/** crew dash's window colouring: danger at the limit or 95%, ahead when
 *  burning faster than the window elapses or past 85%. */
export type WindowState = 'ok' | 'ahead' | 'danger'

export function windowState(w: UsageWindow, limitReached: boolean): WindowState {
  if (limitReached || w.used_pct >= 95) return 'danger'
  if (w.used_pct >= 85 || (w.ahead_pts !== undefined && w.ahead_pts > 0)) return 'ahead'
  return 'ok'
}

/** The burn rate against an even spread over the window, in crew dash's words. */
export function paceLabel(aheadPts: number | undefined): string {
  if (aheadPts === undefined) return '—'
  if (aheadPts > 0) return `${aheadPts} ahead`
  if (aheadPts < 0) return `${-aheadPts} behind`
  return 'on pace'
}

/** Where usage would sit at an even burn: the bar's target tick, 0–100.
 *  Computed before the 100% cap, so an over-spent window keeps its tick. */
export function targetPct(w: UsageWindow): number | undefined {
  if (w.ahead_pts === undefined) return undefined
  return clamp(w.used_pct - w.ahead_pts, 0, 100)
}

export function barPct(usedPct: number): number {
  if (usedPct > 0 && usedPct < 1) return 1
  return clamp(usedPct, 0, 100)
}

export function usedLabel(usedPct: number): string {
  if (usedPct > 100) return 'over'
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
  return `$${n.toFixed(2)}`
}

function usdShort(n: number): string {
  return Number.isInteger(n) ? `$${n}` : usd(n)
}

export interface SpendView {
  /** Used share of the target or key limit, for the bar; undefined with neither. */
  pct?: number
  /** Elapsed share of the month: the bar's target tick. */
  targetPct?: number
  headline: string
  keyLimit?: string
  projected?: string
  overTarget: boolean
}

/** pi's month as crew dash's openrouter box shows it: spend against the local
 *  target with the month elapsed, the key limit left, the projection. */
export function spendView(s: Spend): SpendView {
  const spent = s.spend_usd ?? 0
  const cap = s.target_usd ?? s.key_limit_usd
  const elapsed = s.elapsed_pct !== undefined ? `${Math.round(s.elapsed_pct)}% of month gone` : undefined
  let headline: string
  if (s.target_usd !== undefined) headline = `${usd(spent)} of ${usdShort(s.target_usd)} target`
  else if (s.key_limit_usd !== undefined) headline = `${usd(spent)} of ${usdShort(s.key_limit_usd)} key limit`
  else headline = `${usd(spent)} this month`
  if (elapsed) headline += ` · ${elapsed}`
  const view: SpendView = {
    pct: cap ? clamp((spent / cap) * 100, 0, 100) : undefined,
    targetPct: s.elapsed_pct !== undefined ? clamp(s.elapsed_pct, 0, 100) : undefined,
    headline,
    overTarget: false,
  }
  if (s.key_limit_usd !== undefined && s.target_usd !== undefined) {
    view.keyLimit = s.key_limit_left_usd !== undefined
      ? `${usd(s.key_limit_left_usd)} left of ${usdShort(s.key_limit_usd)} key limit`
      : `key limit ${usdShort(s.key_limit_usd)}`
  } else if (s.key_limit_left_usd !== undefined) {
    view.keyLimit = `${usd(s.key_limit_left_usd)} left on the key`
  }
  if (s.projected_usd !== undefined) {
    view.overTarget = cap !== undefined && s.projected_usd > cap
    view.projected = `projected ${usd(s.projected_usd)} at month end${view.overTarget ? ' — over target' : ''}`
  } else if (s.projection) {
    view.projected = s.projection
  }
  return view
}

/** The pace of a spend month: ahead when the spent share outruns the month. */
export function spendState(v: SpendView): WindowState {
  if (v.pct !== undefined && v.pct >= 95) return 'danger'
  if (v.overTarget || (v.pct !== undefined && v.targetPct !== undefined && v.pct > v.targetPct)) return 'ahead'
  return 'ok'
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
export function engineVerdict(e: EngineUsage, gate: EngineGate | undefined): EngineVerdict {
  if (!e.enabled) return 'off'
  if (e.limit_reached || gate?.limit_reached) return 'limit'
  if (!e.known) return 'unknown'
  if (gate && !gate.in_budget) return 'over'
  return 'ok'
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
  error?: string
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
      error: read?.error,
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
