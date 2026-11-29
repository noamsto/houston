import { afterEach, describe, expect, it } from 'vitest'
import type { DispatchOptions } from '../api/dispatch'
import type { Run } from '../api/runs'
import {
  crewAgeLabel,
  defaultCrew,
  defaultModel,
  engineForTier,
  workerEngines,
  tierModels,
  findDispatchedRun,
  isValidIssue,
  loadPrefs,
  resolveInitial,
  runIdFor,
  safeIssueURL,
  savePrefs,
  taskMaxHeight,
  type DispatchPrefs,
} from './dispatchForm'

const PREFS_KEY = 'houston-dispatch-prefs'

const options: DispatchOptions = {
  repos: [
    { path: '/repo/a', name: 'repo-a', crews: ['200-1', '100-2'] },
    { path: '/repo/b', name: 'repo-b', crews: [] },
  ],
  tiers: ['trivial', 'standard', 'deep'],
  efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
  plans: ['required', 'provided'],
  engines: {
    claude: ['opus', 'sonnet', 'haiku'],
    codex: ['gpt-5.6-sol', 'gpt-5.6-terra'],
  },
  engine_order: ['claude', 'codex'],
  dispatcher_engines: ['claude', 'codex'],
  tier_models: {
    claude: { trivial: 'haiku', standard: 'sonnet', deep: 'opus' },
    codex: { trivial: 'gpt-5.6-luna', standard: 'gpt-5.6-terra', deep: 'gpt-5.6-sol' },
  },
}

afterEach(() => {
  localStorage.clear()
})

describe('loadPrefs / savePrefs', () => {
  it('returns {} when nothing is persisted', () => {
    expect(loadPrefs()).toEqual({})
  })

  it('round-trips a saved value', () => {
    const prefs: DispatchPrefs = { repo: '/repo/a', engine: 'claude', model: 'sonnet', tier: 'standard', effort: 'high' }
    savePrefs(prefs)
    expect(loadPrefs()).toEqual(prefs)
  })

  it('keeps the local key and gives each peer its own', () => {
    savePrefs({ repo: '/repo/a' })
    savePrefs({ repo: '/repo/b' }, 'b')
    savePrefs({ repo: '/repo/b' }, 'local')
    expect(localStorage.getItem(PREFS_KEY)).toBe(JSON.stringify({ repo: '/repo/b' }))
    expect(localStorage.getItem(`${PREFS_KEY}@b`)).toBe(JSON.stringify({ repo: '/repo/b' }))
    savePrefs({ repo: '/repo/a' }, 'c')
    expect(loadPrefs('c')).toEqual({ repo: '/repo/a' })
    expect(loadPrefs('b')).toEqual({ repo: '/repo/b' })
    expect(loadPrefs('d')).toEqual({})
  })

  it('ignores garbage JSON', () => {
    localStorage.setItem(PREFS_KEY, 'not json')
    expect(loadPrefs()).toEqual({})
  })

  it('ignores a non-object JSON value', () => {
    localStorage.setItem(PREFS_KEY, '"a string"')
    expect(loadPrefs()).toEqual({})
    localStorage.setItem(PREFS_KEY, '[1,2,3]')
    expect(loadPrefs()).toEqual({})
  })
})

describe('defaultModel', () => {
  it('picks the tier map model when it is one of the engine models', () => {
    expect(defaultModel(options, 'claude', 'standard')).toBe('sonnet')
    expect(defaultModel(options, 'claude', 'deep')).toBe('opus')
  })

  it('falls back to the engine first model when the tier pick is not offered', () => {
    // codex/trivial maps to gpt-5.6-luna, which isn't in this fixture's engine list.
    expect(defaultModel(options, 'codex', 'trivial')).toBe('gpt-5.6-sol')
  })
})

const choiceOptions: DispatchOptions = {
  ...options,
  tier_choices: {
    claude: {
      trivial: { default: 'haiku', models: ['haiku'] },
      standard: { default: 'sonnet', models: ['sonnet', 'opus'] },
      deep: { trial: 'fable', models: ['opus', 'fable'] },
    },
    codex: { standard: { models: ['gpt-5.6-terra', 'gpt-5.6-sol'] } },
  },
}

describe('tierModels / defaultModel with tier_choices', () => {
  it('lists only the tier models', () => {
    expect(tierModels(choiceOptions, 'claude', 'trivial')).toEqual(['haiku'])
    expect(tierModels(choiceOptions, 'claude', 'deep')).toEqual(['opus', 'fable'])
    expect(tierModels(choiceOptions, 'codex', 'deep')).toEqual([])
  })

  it('prefers the tier default, else the first model', () => {
    expect(defaultModel(choiceOptions, 'claude', 'standard')).toBe('sonnet')
    expect(defaultModel(choiceOptions, 'claude', 'deep')).toBe('opus')
    expect(defaultModel(choiceOptions, 'codex', 'standard')).toBe('gpt-5.6-terra')
  })

  it('falls back to the engine list for a peer without tier_choices', () => {
    expect(tierModels(options, 'claude', 'deep')).toEqual(['opus', 'sonnet', 'haiku'])
  })

  it('accepts a saved model only when the chosen tier offers it', () => {
    const ok = resolveInitial(choiceOptions, { engine: 'claude', tier: 'standard', model: 'opus' }, null)
    expect(ok.model).toBe('opus')
    const other = resolveInitial(choiceOptions, { engine: 'claude', tier: 'trivial', model: 'opus' }, null)
    expect(other.model).toBe('haiku')
  })
})

describe('engines per tier', () => {
  const noClaudeStandard: DispatchOptions = {
    ...options,
    tier_choices: {
      claude: {
        trivial: { default: 'haiku', models: ['haiku'] },
        deep: { default: 'opus', models: ['opus'] },
      },
      codex: {
        standard: { models: ['gpt-5.6-terra'] },
        deep: { models: ['gpt-5.6-sol'] },
      },
    },
  }

  it('lists only engines with models at the tier', () => {
    expect(workerEngines(noClaudeStandard, 'standard')).toEqual(['codex'])
    expect(workerEngines(noClaudeStandard, 'deep')).toEqual(['claude', 'codex'])
    expect(workerEngines(noClaudeStandard)).toEqual(['claude', 'codex'])
  })

  it('keeps the engine when it has models, else switches to the first that does', () => {
    expect(engineForTier(noClaudeStandard, 'claude', 'deep')).toBe('claude')
    expect(engineForTier(noClaudeStandard, 'claude', 'standard')).toBe('codex')
  })

  it('resolves an engine that has models at the resolved tier', () => {
    const r = resolveInitial(noClaudeStandard, {}, null)
    expect(r).toMatchObject({ tier: 'standard', engine: 'codex', model: 'gpt-5.6-terra' })
    const saved = resolveInitial(noClaudeStandard, { engine: 'claude', tier: 'standard' }, null)
    expect(saved).toMatchObject({ engine: 'codex', model: 'gpt-5.6-terra' })
  })

  it('moves to a tier that has an engine when the preferred one has none', () => {
    const o: DispatchOptions = {
      ...noClaudeStandard,
      tier_choices: { claude: { deep: { models: ['opus'] } } },
    }
    expect(resolveInitial(o, {}, null)).toMatchObject({ tier: 'deep', engine: 'claude', model: 'opus' })
  })
})

describe('defaultCrew', () => {
  it('picks the newest (first) crew', () => {
    expect(defaultCrew(options.repos[0])).toBe('200-1')
  })

  it('is "new" for a crewless repo or an undefined repo', () => {
    expect(defaultCrew(options.repos[1])).toBe('new')
    expect(defaultCrew(undefined)).toBe('new')
  })
})

describe('resolveInitial', () => {
  it('defaults: first repo, claude/standard/sonnet/medium, newest crew, no link', () => {
    const r = resolveInitial(options, {}, null)
    expect(r).toEqual({
      repo: '/repo/a',
      crew: '200-1',
      engine: 'claude',
      tier: 'standard',
      model: 'sonnet',
      effort: 'medium',
      linkRepoUnknown: false,
      linkCrewUnknown: false,
    })
  })

  it('prefers remembered prefs over defaults when still valid', () => {
    const prefs: DispatchPrefs = { repo: '/repo/b', engine: 'codex', model: 'gpt-5.6-sol', tier: 'deep', effort: 'high' }
    const r = resolveInitial(options, prefs, null)
    expect(r.repo).toBe('/repo/b')
    expect(r.engine).toBe('codex')
    expect(r.model).toBe('gpt-5.6-sol')
    expect(r.tier).toBe('deep')
    expect(r.effort).toBe('high')
  })

  it('ignores invalid remembered prefs and falls back to defaults', () => {
    const prefs: DispatchPrefs = {
      repo: '/repo/gone',
      engine: 'bogus-engine',
      model: 'bogus-model',
      tier: 'bogus-tier',
      effort: 'bogus-effort',
    }
    const r = resolveInitial(options, prefs, null)
    expect(r).toEqual({
      repo: '/repo/a',
      crew: '200-1',
      engine: 'claude',
      tier: 'standard',
      model: 'sonnet',
      effort: 'medium',
      linkRepoUnknown: false,
      linkCrewUnknown: false,
    })
  })

  it('case (a): link.repo known — applies link.crew when it is one of that repo crews', () => {
    const r = resolveInitial(options, {}, { repo: '/repo/a', crew: '100-2' })
    expect(r.repo).toBe('/repo/a')
    expect(r.crew).toBe('100-2')
    expect(r.linkRepoUnknown).toBe(false)
  })

  it('case (a): link.repo known — falls back to defaultCrew when link.crew is not one of that repo crews', () => {
    const r = resolveInitial(options, {}, { repo: '/repo/a', crew: 'no-such-crew' })
    expect(r.repo).toBe('/repo/a')
    expect(r.crew).toBe('200-1')
  })

  it('case (a): link.crew "new" is always valid', () => {
    const r = resolveInitial(options, {}, { repo: '/repo/a', crew: 'new' })
    expect(r.crew).toBe('new')
  })

  it('case (b): no link.repo — applies link.crew against the chosen (pref/default) repo when valid', () => {
    const prefs: DispatchPrefs = { repo: '/repo/a' }
    const r = resolveInitial(options, prefs, { crew: '100-2' })
    expect(r.repo).toBe('/repo/a')
    expect(r.crew).toBe('100-2')
  })

  it('case (b): no link.repo — falls back to defaultCrew when link.crew is invalid for the chosen repo', () => {
    const r = resolveInitial(options, {}, { crew: 'no-such-crew' })
    expect(r.repo).toBe('/repo/a')
    expect(r.crew).toBe('200-1')
  })

  it('case (c): link.repo unknown — ignores link.crew, uses defaultCrew(chosen repo), and flags linkRepoUnknown', () => {
    const r = resolveInitial(options, {}, { repo: '/repo/unknown', crew: '200-1' })
    expect(r.repo).toBe('/repo/a')
    expect(r.crew).toBe('200-1') // coincidentally equal to defaultCrew(/repo/a), not because the link matched
    expect(r.linkRepoUnknown).toBe(true)
  })

  it('case (c): link.repo unknown with a crewless default repo still gets "new", not the link crew', () => {
    const prefs: DispatchPrefs = { repo: '/repo/b' }
    const r = resolveInitial(options, prefs, { repo: '/repo/unknown', crew: '200-1' })
    expect(r.repo).toBe('/repo/b')
    expect(r.crew).toBe('new')
    expect(r.linkRepoUnknown).toBe(true)
  })
})

describe('resolveInitial crew-only link', () => {
  const withHome: DispatchOptions = {
    ...options,
    repos: [
      { path: '/repo/a', name: 'repo-a', crews: ['200-1', '300-3'] },
      { path: '/repo/b', name: 'repo-b', crews: ['300-3'], home: ['300-3'] },
    ],
  }

  it('picks the repo whose home holds the crew', () => {
    expect(resolveInitial(withHome, {}, { crew: '300-3' }).repo).toBe('/repo/b')
    expect(resolveInitial(withHome, {}, { crew: '300-3' }).crew).toBe('300-3')
  })

  it('falls back to the first repo listing the crew', () => {
    expect(resolveInitial(withHome, { repo: '/repo/b' }, { crew: '200-1' }).repo).toBe('/repo/a')
  })

  it('keeps prefs when no repo has the crew, and for new', () => {
    expect(resolveInitial(withHome, { repo: '/repo/b' }, { crew: '999-9' }).repo).toBe('/repo/b')
    expect(resolveInitial(withHome, { repo: '/repo/b' }, { crew: 'new' }).repo).toBe('/repo/b')
  })

  it('flags a named crew that no repo lists', () => {
    const r = resolveInitial(withHome, { repo: '/repo/b' }, { crew: '999-9' })
    expect(r.linkCrewUnknown).toBe(true)
    expect(r.repo).toBe('/repo/b')
    expect(r.crew).toBe('300-3')
    expect(resolveInitial(withHome, {}, { repo: '/repo/a', crew: '999-9' }).linkCrewUnknown).toBe(true)
  })

  it('does not flag a listed crew, new, or no crew', () => {
    expect(resolveInitial(withHome, {}, { crew: '300-3' }).linkCrewUnknown).toBe(false)
    expect(resolveInitial(withHome, {}, { repo: '/repo/a', crew: '200-1' }).linkCrewUnknown).toBe(false)
    expect(resolveInitial(withHome, {}, { crew: 'new' }).linkCrewUnknown).toBe(false)
    expect(resolveInitial(withHome, {}, { repo: '/repo/a' }).linkCrewUnknown).toBe(false)
    expect(resolveInitial(withHome, {}, null).linkCrewUnknown).toBe(false)
  })
})

describe('safeIssueURL', () => {
  it('keeps a GitHub issue URL', () => {
    expect(safeIssueURL('https://github.com/acme/houston.js/issues/53')).toBe('https://github.com/acme/houston.js/issues/53')
  })

  it('drops anything else', () => {
    expect(safeIssueURL(undefined)).toBeUndefined()
    expect(safeIssueURL('')).toBeUndefined()
    expect(safeIssueURL('https://evil.example/x')).toBeUndefined()
    expect(safeIssueURL('javascript:alert(1)')).toBeUndefined()
    expect(safeIssueURL('http://github.com/acme/houston/issues/53')).toBeUndefined()
    expect(safeIssueURL('https://github.com/acme/houston/pull/53')).toBeUndefined()
    expect(safeIssueURL('https://github.com/acme/houston/issues/53?x=1')).toBeUndefined()
    expect(safeIssueURL('https://github.com.evil.example/acme/houston/issues/53')).toBeUndefined()
  })
})

describe('runIdFor', () => {
  it('accepts a local id for local only', () => {
    expect(runIdFor(undefined, 'pane-5')).toBe('pane-5')
    expect(runIdFor('local', 'pane-5')).toBe('pane-5')
    expect(runIdFor('local', 'peer-b.pane-5')).toBeUndefined()
    expect(runIdFor(undefined, 'peer-b.pane-5')).toBeUndefined()
  })

  it('accepts only that peer\'s ids for a peer', () => {
    expect(runIdFor('b', 'peer-b.pane-5')).toBe('peer-b.pane-5')
    expect(runIdFor('b', 'pane-5')).toBeUndefined()
    expect(runIdFor('b', 'peer-bb.pane-5')).toBeUndefined()
    expect(runIdFor('b', 'peer-c.pane-5')).toBeUndefined()
  })

  it('drops a missing id', () => {
    expect(runIdFor(undefined, undefined)).toBeUndefined()
    expect(runIdFor('b', undefined)).toBeUndefined()
    expect(runIdFor('b', '')).toBeUndefined()
  })
})

describe('crewAgeLabel', () => {
  it('formats id + age', () => {
    const nowSec = 1_700_000_030
    expect(crewAgeLabel('1700000000-4242', nowSec * 1000)).toBe('1700000000-4242 · 30s ago')
  })

  it('returns the bare id when it does not start with a unix prefix', () => {
    expect(crewAgeLabel('not-a-timestamp', Date.now())).toBe('not-a-timestamp')
  })
})

describe('taskMaxHeight', () => {
  it('floors at 120', () => {
    expect(taskMaxHeight(100)).toBe(120)
    expect(taskMaxHeight(0)).toBe(120)
  })

  it('is 40% of the viewport once that exceeds the floor', () => {
    expect(taskMaxHeight(500)).toBe(200)
    expect(taskMaxHeight(1000)).toBe(400)
  })
})

describe('findDispatchedRun', () => {
  function run(p: Partial<Run>): Run {
    return {
      id: 'r1',
      agent: 'claude',
      state: 'idle',
      activity: {},
      tokens: { input: 0, output: 0 },
      caps: { terminal: false, reply: false, kill: false },
      updated_at: 1000,
      ...p,
    } as Run
  }

  it('matches by branch alone when crew is undefined', () => {
    const r = run({ id: 'r1', branch: 'feat/x' })
    expect(findDispatchedRun([r], 'feat/x')).toBe(r)
  })

  it('excludes non-matching branches', () => {
    const r = run({ id: 'r1', branch: 'feat/other' })
    expect(findDispatchedRun([r], 'feat/x')).toBeUndefined()
  })

  it('returns the worker even when a history run on the branch is newer', () => {
    const w = run({ id: 'w', branch: 'feat/x', crew: { name: 'c' }, since: 100 })
    const h = run({ id: 'sess-a', branch: 'feat/x', crew: { name: 'c', history: true }, since: 200 })
    expect(findDispatchedRun([w, h], 'feat/x', 'c')).toBe(w)
  })

  it('excludes removed runs', () => {
    const r = run({ id: 'r1', branch: 'feat/x', removed: true })
    expect(findDispatchedRun([r], 'feat/x')).toBeUndefined()
  })

  it('skips a newer peer run on the same branch', () => {
    const local = run({ id: 'local', branch: 'feat/x', started_at: 100 })
    const peer = run({ id: 'peer-b.x', branch: 'feat/x', started_at: 200, host: 'b' })
    expect(findDispatchedRun([local, peer], 'feat/x')).toBe(local)
    expect(findDispatchedRun([peer], 'feat/x')).toBeUndefined()
  })

  it('with a peer host returns only that host\'s run', () => {
    const local = run({ id: 'local', branch: 'feat/x', started_at: 300 })
    const peer = run({ id: 'peer-b.x', branch: 'feat/x', started_at: 200, host: 'b' })
    const other = run({ id: 'peer-c.x', branch: 'feat/x', started_at: 400, host: 'c' })
    expect(findDispatchedRun([local, peer, other], 'feat/x', undefined, 'b')).toBe(peer)
    expect(findDispatchedRun([local, peer, other], 'feat/x')).toBe(local)
    expect(findDispatchedRun([local, peer], 'feat/x', undefined, 'local')).toBe(local)
    expect(findDispatchedRun([local], 'feat/x', undefined, 'b')).toBeUndefined()
  })

  it('narrows by crew.name when both are known and mismatched', () => {
    const r = run({ id: 'r1', branch: 'feat/x', crew: { name: 'other-crew' } })
    expect(findDispatchedRun([r], 'feat/x', 'my-crew')).toBeUndefined()
  })

  it('treats an empty/undefined run.crew.name as a wildcard', () => {
    const noCrew = run({ id: 'r1', branch: 'feat/x' })
    const emptyCrew = run({ id: 'r2', branch: 'feat/x', crew: { name: '' } })
    expect(findDispatchedRun([noCrew], 'feat/x', 'my-crew')).toBe(noCrew)
    expect(findDispatchedRun([emptyCrew], 'feat/x', 'my-crew')).toBe(emptyCrew)
  })

  it('picks the newest by started_at, then since, then updated_at', () => {
    const older = run({ id: 'older', branch: 'feat/x', started_at: 100, since: 900, updated_at: 500 })
    const newer = run({ id: 'newer', branch: 'feat/x', started_at: 200, since: 10, updated_at: 300 })
    expect(findDispatchedRun([older, newer], 'feat/x')).toBe(newer)
    expect(findDispatchedRun([newer, older], 'feat/x')).toBe(newer)

    const s1 = run({ id: 's1', branch: 'feat/x', since: 100, updated_at: 500 })
    const s2 = run({ id: 's2', branch: 'feat/x', since: 200, updated_at: 300 })
    expect(findDispatchedRun([s1, s2], 'feat/x')).toBe(s2)

    const u1 = run({ id: 'u1', branch: 'feat/x', updated_at: 100 })
    const u2 = run({ id: 'u2', branch: 'feat/x', updated_at: 200 })
    expect(findDispatchedRun([u1, u2], 'feat/x')).toBe(u2)
  })
})

describe('isValidIssue', () => {
  it('accepts empty', () => {
    expect(isValidIssue('')).toBe(true)
    expect(isValidIssue('   ')).toBe(true)
  })

  it('accepts a GitHub issue number', () => {
    expect(isValidIssue('123')).toBe(true)
  })

  it('accepts a Linear id', () => {
    expect(isValidIssue('ENG-123')).toBe(true)
  })

  it('rejects a bogus id', () => {
    expect(isValidIssue('not-an-issue')).toBe(false)
  })

  it('rejects a leading #', () => {
    expect(isValidIssue('#123')).toBe(false)
  })

  it('trims surrounding whitespace before matching', () => {
    expect(isValidIssue('  123  ')).toBe(true)
  })
})
