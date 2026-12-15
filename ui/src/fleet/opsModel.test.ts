import { describe, expect, it } from 'vitest'
import type { Run } from '../api/runs'
import type { EngineUsage, OpsCrew } from '../api/ops'
import {
  barPct,
  crewCards,
  durationLabel,
  engineVerdict,
  holdLabel,
  orderEngines,
  paceLabel,
  resetLabel,
  settingsRows,
  spendState,
  spendView,
  targetPct,
  tokensLabel,
  usedLabel,
  windowName,
  windowState,
  workerMeta,
  workerTitle,
} from './opsModel'

const now = 1_800_000_000_000
const nowSec = now / 1000

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'r', agent: 'claude', state: 'running',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: nowSec,
    ...p,
  } as Run
}

describe('window figures (crew dash budget tab)', () => {
  it('colours a window like crew dash: danger at the limit or 95%, ahead past 85% or burning ahead of pace', () => {
    expect(windowState({ key: '5h', used_pct: 40 }, false)).toBe('ok')
    expect(windowState({ key: '5h', used_pct: 40, ahead_pts: -3 }, false)).toBe('ok')
    expect(windowState({ key: '5h', used_pct: 40, ahead_pts: 0 }, false)).toBe('ok')
    expect(windowState({ key: '5h', used_pct: 40, ahead_pts: 12 }, false)).toBe('ahead')
    expect(windowState({ key: '5h', used_pct: 85 }, false)).toBe('ahead')
    expect(windowState({ key: '5h', used_pct: 95 }, false)).toBe('danger')
    expect(windowState({ key: '5h', used_pct: 10 }, true)).toBe('danger')
  })

  it('words the burn rate as pace against an even spread', () => {
    expect(paceLabel(undefined)).toBe('—')
    expect(paceLabel(12)).toBe('12 ahead')
    expect(paceLabel(-7)).toBe('7 behind')
    expect(paceLabel(0)).toBe('on pace')
  })

  it('puts the target tick at used minus ahead, clamped, before the 100% cap', () => {
    expect(targetPct({ key: '7d', used_pct: 70, ahead_pts: 35 })).toBe(35)
    expect(targetPct({ key: '7d', used_pct: 115, ahead_pts: 90 })).toBe(25)
    expect(targetPct({ key: '7d', used_pct: 10, ahead_pts: -95 })).toBe(100)
    expect(targetPct({ key: '7d', used_pct: 10 })).toBeUndefined()
  })

  it('keeps a sliver of bar for any use and caps at 100', () => {
    expect(barPct(0)).toBe(0)
    expect(barPct(0.2)).toBe(1)
    expect(barPct(140)).toBe(100)
    expect(usedLabel(26)).toBe('26%')
    expect(usedLabel(70.33)).toBe('70.3%')
    expect(usedLabel(120)).toBe('over')
  })

  it('names a pooled window by pool and cadence', () => {
    expect(windowName({ key: '7d', used_pct: 1, pool: 'gemini' })).toBe('gemini 7d')
    expect(windowName({ key: '5h', used_pct: 1 })).toBe('5h')
  })

  it('labels resets as a coarse countdown', () => {
    expect(durationLabel(0)).toBe('now')
    expect(durationLabel(30)).toBe('1m')
    expect(durationLabel(12 * 60)).toBe('12m')
    expect(durationLabel(2 * 3600 + 35 * 60)).toBe('2h 35m')
    expect(durationLabel(3 * 3600)).toBe('3h')
    expect(durationLabel(4 * 86400 + 23 * 3600 + 59)).toBe('4d 23h')
    expect(resetLabel(undefined, nowSec)).toBe('—')
    expect(resetLabel(nowSec + 3600, nowSec)).toBe('resets in 1h')
  })
})

describe('spendView (pi on openrouter)', () => {
  it('reads a key-limit month: spend against the key, month elapsed, projection over it', () => {
    const v = spendView({ spend_usd: 35.04, key_limit_usd: 50, key_limit_left_usd: 14.96, elapsed_pct: 46.5, projected_usd: 75.4 })
    expect(v.headline).toBe('$35.04 of $50 key limit · 47% of month gone')
    expect(v.pct).toBeCloseTo(70.08)
    expect(v.targetPct).toBe(46.5)
    expect(v.keyLimit).toBe('$14.96 left on the key')
    expect(v.projected).toBe('projected $75.40 at month end — over target')
    expect(v.overTarget).toBe(true)
    expect(spendState(v)).toBe('ahead')
  })

  it('reads a local target with the key limit listed apart', () => {
    const v = spendView({ spend_usd: 10, target_usd: 40, key_limit_usd: 100, key_limit_left_usd: 90, elapsed_pct: 50, projected_usd: 20 })
    expect(v.headline).toBe('$10.00 of $40 target · 50% of month gone')
    expect(v.keyLimit).toBe('$90.00 left of $100 key limit')
    expect(v.projected).toBe('projected $20.00 at month end')
    expect(v.overTarget).toBe(false)
    expect(spendState(v)).toBe('ok')
  })

  it('falls back to crew\'s projection text and a bare monthly spend', () => {
    const v = spendView({ spend_usd: 3, projection: 'too early to project' })
    expect(v.headline).toBe('$3.00 this month')
    expect(v.pct).toBeUndefined()
    expect(v.projected).toBe('too early to project')
    expect(spendState(v)).toBe('ok')
  })
})

describe('engineVerdict', () => {
  const e = (p: Partial<EngineUsage>): EngineUsage => ({ name: 'claude', enabled: true, known: true, windows: [], ...p })

  it('says whether the dispatcher would send work there now', () => {
    expect(engineVerdict(e({}), undefined)).toBe('ok')
    expect(engineVerdict(e({}), { engine: 'claude', in_budget: true, limit_reached: false, hot_windows: [] })).toBe('ok')
    expect(engineVerdict(e({}), { engine: 'claude', in_budget: false, limit_reached: false, hot_windows: ['5h'] })).toBe('over')
    expect(engineVerdict(e({ limit_reached: 'plan usage at 100%' }), undefined)).toBe('limit')
    expect(engineVerdict(e({ known: false }), undefined)).toBe('unknown')
    expect(engineVerdict(e({ enabled: false, limit_reached: 'x' }), undefined)).toBe('off')
  })

  it('orders enabled engines by name, disabled last', () => {
    const got = orderEngines([e({ name: 'codex', enabled: false }), e({ name: 'pi' }), e({ name: 'agy' })]).map((x) => x.name)
    expect(got).toEqual(['agy', 'pi', 'codex'])
  })
})

describe('settingsRows', () => {
  it('lists the super agent, thresholds and engines on/off', () => {
    expect(settingsRows({
      dispatcher_agent: 'claude', model: 'opus', effort: 'high',
      auto_compact: 400000, handoff_warn_tokens: 300000,
      engines: { pi: true, codex: false, claude: true },
    })).toEqual([
      { label: 'Super agent', value: 'claude · opus · high' },
      { label: 'Auto-compact at', value: '400k tokens' },
      { label: 'Handoff warning at', value: '300k tokens' },
      { label: 'Engines on', value: 'claude · pi' },
      { label: 'Engines off', value: 'codex' },
    ])
    expect(settingsRows({ engines: {} })).toEqual([])
    expect(tokensLabel(1_500_000)).toBe('1.5M tokens')
    expect(tokensLabel(900)).toBe('900 tokens')
  })
})

describe('crewCards', () => {
  const dispatcher = run({ id: 'd1', role: 'dispatcher', state: 'idle', project: 'houston', crew: { name: '17-1', super: true } })
  const other = run({ id: 'd2', role: 'dispatcher', state: 'idle', project: 'tmux-og', crew: { name: '10-1' } })
  const w = (id: string, p: Partial<Run>) => run({ id, role: 'worker', crew: { name: '17-1' }, ...p })
  const ops: OpsCrew[] = [{ crew: '17-1', queue: [{ id: 'q', title: 'next', after: [] }], holds: [], error: undefined }]

  it('groups a crew\'s live workers under its dispatcher, needs-you first, ended only counted', () => {
    const runs = [
      dispatcher,
      other,
      w('a', { state: 'running', updated_at: nowSec - 60 }),
      w('b', { state: 'blocked', attention: 'needs-you' }),
      w('c', { state: 'done' }),
      w('d', { state: 'running', crew: { name: '17-1', history: true } }),
      w('e', { state: 'running', host: 'peer' }),
      w('f', { state: 'running', crew: { name: '10-1' } }),
    ]
    const cards = crewCards(runs, ops, now)
    expect(cards.map((c) => c.crew)).toEqual(['17-1', '10-1'])
    const [sup, rest] = cards
    expect(sup.label).toBe('super crew')
    expect(sup.workers.map((r) => r.id)).toEqual(['b', 'a'])
    expect(sup.counts).toMatchObject({ working: 1, needsYou: 1, ended: 1 })
    expect(sup.queue).toHaveLength(1)
    expect(rest.label).toBe('tmux-og')
    expect(rest.workers.map((r) => r.id)).toEqual(['f'])
    expect(rest.queue).toEqual([])
  })

  it('skips peer, history and nameless dispatchers', () => {
    const runs = [
      run({ id: 'p', role: 'dispatcher', host: 'peer', crew: { name: 'p-1' } }),
      run({ id: 'h', role: 'dispatcher', crew: { name: 'h-1', history: true } }),
      run({ id: 'n', role: 'dispatcher' }),
    ]
    expect(crewCards(runs, [], now)).toEqual([])
  })
})

describe('roster labels', () => {
  it('prefixes a numeric issue with #, keeps a tracker id as is', () => {
    expect(workerTitle(run({ issue: { id: '498' }, crew: { name: 'c', title: 'replace the Dispatch tab' } }))).toBe('#498 replace the Dispatch tab')
    expect(workerTitle(run({ issue: { id: 'ENG-12' }, crew: { name: 'c', title: 't' } }))).toBe('ENG-12 t')
    expect(workerTitle(run({ branch: 'feat/x' }))).toBe('feat/x')
    expect(workerMeta(run({ project: 'houston', crew: { name: 'c', model: 'opus', tier: 'deep', detail: 'execute' } }))).toBe('houston · opus · deep · execute')
  })

  it('says what a hold waits on', () => {
    expect(holdLabel({ id: 'h', fleet: true }, nowSec)).toBe('waiting for a free slot')
    expect(holdLabel({ id: 'h', engine: 'claude', window: '5h', resets_at: nowSec + 7200 }, nowSec)).toBe('waiting on claude 5h, resets in 2h')
    expect(holdLabel({ id: 'h', engine: 'claude', window: '5h' }, nowSec)).toBe('waiting on claude 5h')
  })
})
