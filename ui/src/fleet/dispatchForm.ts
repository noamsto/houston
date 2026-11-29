import type { DispatchOptions, DispatchRepo } from '../api/dispatch'
import { NEW_CREW } from '../api/dispatch'
import type { Run } from '../api/runs'
import { agoLabel } from './format'
import { isCrewHistory } from './crewsModel'

export interface DispatchPrefs {
  mode?: 'worker' | 'dispatcher'
  repo?: string
  engine?: string
  model?: string
  tier?: string
  effort?: string
}

const PREFS_KEY = 'houston-dispatch-prefs'

function prefsKey(host?: string): string {
  return !host || host === 'local' ? PREFS_KEY : `${PREFS_KEY}@${host}`
}

export function loadPrefs(host?: string): DispatchPrefs {
  try {
    const saved = localStorage.getItem(prefsKey(host))
    if (!saved) return {}
    const parsed: unknown = JSON.parse(saved)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    return parsed as DispatchPrefs
  } catch {
    return {}
  }
}

export function savePrefs(p: DispatchPrefs, host?: string): void {
  try {
    localStorage.setItem(prefsKey(host), JSON.stringify(p))
  } catch {
    // ignore
  }
}

/** Engines the worker form offers: those with models (for `tier`, when given),
 *  narrowed to what this host can dispatch unless that lookup failed. */
export function workerEngines(o: DispatchOptions, tier?: string): string[] {
  const withModels = o.engine_order.filter((e) =>
    tier === undefined ? (o.engines[e] ?? []).length > 0 : tierModels(o, e, tier).length > 0,
  )
  if (o.dispatcher_engines_error) return withModels
  return withModels.filter((e) => (o.dispatcher_engines ?? []).includes(e))
}

/** `engine` if it has models at `tier`, else the first engine that does. */
export function engineForTier(o: DispatchOptions, engine: string, tier: string): string {
  const offered = workerEngines(o, tier)
  return offered.includes(engine) ? engine : (offered[0] ?? engine)
}

/** The models selectable for an engine+tier. A peer too old to send
 *  tier_choices falls back to the engine's whole list. */
export function tierModels(o: DispatchOptions, engine: string, tier: string): string[] {
  if (!o.tier_choices) return o.engines[engine] ?? []
  return o.tier_choices[engine]?.[tier]?.models ?? []
}

/** The default model for an engine+tier, falling back to the tier's first
 *  model when no default is (or is no longer) one of them. */
export function defaultModel(o: DispatchOptions, engine: string, tier: string): string {
  const models = tierModels(o, engine, tier)
  const preferred = o.tier_choices ? o.tier_choices[engine]?.[tier]?.default : o.tier_models[engine]?.[tier]
  if (preferred && models.includes(preferred)) return preferred
  return models[0] ?? ''
}

export function defaultCrew(repo?: DispatchRepo): string {
  return repo?.crews[0] ?? NEW_CREW
}

interface ResolvedInitial {
  repo: string
  crew: string
  engine: string
  tier: string
  model: string
  effort: string
  linkRepoUnknown: boolean
  linkCrewUnknown: boolean
}

/** Merges a `#/dispatch?repo=&crew=` link, remembered device prefs, and
 *  hard defaults into the form's initial state. */
export function resolveInitial(
  o: DispatchOptions,
  prefs: DispatchPrefs,
  link: { repo?: string; crew?: string } | null,
): ResolvedInitial {
  const repoKnown = !!link?.repo && o.repos.some((r) => r.path === link.repo)
  const linkedCrew = link?.crew && link.crew !== NEW_CREW && !link.repo ? link.crew : undefined
  const crewRepo = linkedCrew
    ? (o.repos.find((r) => r.home?.includes(linkedCrew)) ?? o.repos.find((r) => r.crews.includes(linkedCrew)))
    : undefined
  const repo =
    link?.repo && repoKnown
      ? link.repo
      : crewRepo
        ? crewRepo.path
        : prefs.repo && o.repos.some((r) => r.path === prefs.repo)
          ? prefs.repo
          : (o.repos[0]?.path ?? '')

  const preferredTier =
    prefs.tier && o.tiers.includes(prefs.tier)
      ? prefs.tier
      : o.tiers.includes('standard')
        ? 'standard'
        : (o.tiers[0] ?? '')
  // A tier no engine has models for would leave the form with no engine.
  const tier = [preferredTier, ...o.tiers].find((t) => workerEngines(o, t).length > 0) ?? preferredTier

  const offered = workerEngines(o, tier)
  const engine =
    prefs.engine && offered.includes(prefs.engine)
      ? prefs.engine
      : offered.includes('claude')
        ? 'claude'
        : (offered[0] ?? '')

  const effort =
    prefs.effort && o.efforts.includes(prefs.effort)
      ? prefs.effort
      : o.efforts.includes('medium')
        ? 'medium'
        : (o.efforts[0] ?? '')

  const model = prefs.model && tierModels(o, engine, tier).includes(prefs.model) ? prefs.model : defaultModel(o, engine, tier)

  const chosenRepo = o.repos.find((r) => r.path === repo)
  // A crew from a link whose repo we don't know belongs to that repo, not ours.
  const linkCrew = link?.repo && !repoKnown ? undefined : link?.crew
  const crew =
    linkCrew !== undefined && (linkCrew === NEW_CREW || (chosenRepo?.crews.includes(linkCrew) ?? false))
      ? linkCrew
      : defaultCrew(chosenRepo)

  const namedCrew = link?.crew && link.crew !== NEW_CREW ? link.crew : undefined
  const linkCrewUnknown = !!namedCrew && !o.repos.some((r) => r.crews.includes(namedCrew))

  return { repo, crew, engine, tier, model, effort, linkRepoUnknown: !!link?.repo && !repoKnown, linkCrewUnknown }
}

/** `<id> · <age> ago`, or bare `id` if it doesn't start with a unix timestamp. */
export function crewAgeLabel(id: string, now: number): string {
  const m = id.match(/^(\d+)-/)
  if (!m) return id
  return `${id} · ${agoLabel(Number(m[1]), now)} ago`
}

/** Matches server/dispatch.go's dispatchIssueRe — a GitHub issue number or a
 *  Linear id. Empty is valid (the field is optional). */
const ISSUE_RE = /^([0-9]{1,9}|[A-Z]{2,10}-[0-9]{1,9})$/

export function isValidIssue(issue: string): boolean {
  return issue.trim() === '' || ISSUE_RE.test(issue.trim())
}

// A peer's dispatch answer is not trusted to name a safe link.
const ISSUE_URL = /^https:\/\/github\.com\/[A-Za-z0-9-]+\/[A-Za-z0-9._-]+\/issues\/[0-9]+$/

export function safeIssueURL(url?: string): string | undefined {
  return url && ISSUE_URL.test(url) ? url : undefined
}

/** A launch or restart answer's run id, only when it addresses a run of that
 *  host: `peer-<host>.` for a peer, never a `peer-` id for local. */
export function runIdFor(host: string | undefined, runId: string | undefined): string | undefined {
  if (!runId) return undefined
  const peer = host && host !== 'local' ? host : undefined
  if (peer) return runId.startsWith(`peer-${peer}.`) ? runId : undefined
  return runId.startsWith('peer-') ? undefined : runId
}

/** Same 40%-of-viewport cap as the terminal composer. */
export function taskMaxHeight(vh: number): number {
  return Math.max(120, Math.round(vh * 0.4))
}

const startKey = (r: Run) => r.started_at ?? r.since ?? r.updated_at

/** The newest non-removed run on the dispatched host for a just-dispatched
 *  branch (`host` a peer name; local otherwise, so peer runs are skipped),
 *  optionally narrowed to a crew — an empty/undefined run.crew.name is a
 *  wildcard (tmux-only runs belong to no crew group and still match). */
export function findDispatchedRun(runs: Run[], branch: string, crew?: string, host?: string): Run | undefined {
  const peer = host && host !== 'local' ? host : undefined
  let best: Run | undefined
  for (const r of runs) {
    if (r.removed || isCrewHistory(r)) continue
    if (peer ? r.host !== peer : r.host) continue
    if (r.branch !== branch) continue
    if (crew !== undefined && r.crew?.name && r.crew.name !== crew) continue
    if (!best || startKey(r) > startKey(best)) best = r
  }
  return best
}
