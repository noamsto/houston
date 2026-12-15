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
  spendLines,
  tokensLabel,
  usedLabel,
  windowName,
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

describe('window figures', () => {
  it('words crew\'s ahead_pts as burn pace', () => {
    expect(paceLabel(undefined)).toBe('—')
    expect(paceLabel(12)).toBe('12 ahead')
    expect(paceLabel(-7)).toBe('7 behind')
    expect(paceLabel(0)).toBe('on pace')
  })

  it('keeps a sliver of bar for any use and caps at 100', () => {
    expect(barPct(0)).toBe(0)
    expect(barPct(0.2)).toBe(1)
    expect(barPct(140)).toBe(100)
    expect(usedLabel(26)).toBe('26%')
    expect(usedLabel(70.33)).toBe('70.3%')
    expect(usedLabel(112)).toBe('112%')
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

describe('spendLines (pi on openrouter)', () => {
  it('lists crew\'s own figures and its projection sentence, computing none', () => {
    expect(spendLines({
      spend_usd: 35.04, target_usd: 50, target_source: 'key_limit', key_limit_usd: 50, key_limit_left_usd: 14.96,
      elapsed_pct: 46.7, projected_usd: 75.02, projection: 'pi projected $75.02 at month end, over the $50.00 monthly target',
    })).toEqual([
      '$35.04 spent this month',
      'target $50.00 · from the key limit',
      '$14.96 left of the $50.00 key limit',
      '46.7% of the month elapsed',
      'pi projected $75.02 at month end, over the $50.00 monthly target',
    ])
  })

  it('names a configured target and falls back to the projected figure', () => {
    expect(spendLines({ spend_usd: 10, target_usd: 40, target_source: 'config', projected_usd: 20 })).toEqual([
      '$10.00 spent this month',
      'target $40.00 · set in config',
      'projected $20.00 at month end',
    ])
    expect(spendLines({ key_limit_left_usd: -0.5 })).toEqual(['-$0.50 left on the key'])
  })
})

describe('engineVerdict', () => {
  const e = (p: Partial<EngineUsage>): EngineUsage => ({ name: 'claude', enabled: true, known: true, windows: [], ...p })

  it('says whether the dispatcher would send work there now', () => {
    // No gate from crew (its capacity read failed, or it did not name the engine): no verdict.
    expect(engineVerdict(e({}), undefined)).toBeNull()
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
  const ops: OpsCrew[] = [{ crew: '17-1', queue: [{ id: 'q', title: 'next', after: [] }], holds: [] }]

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
