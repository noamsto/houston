import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { DispatchView } from './DispatchView'
import type { DispatchOptions, DispatchOutcome, DispatchRequest } from '../api/dispatch'
import type { HostHealth } from '../api/hosts'
import type { Run } from '../api/runs'

const fetchDispatchOptionsMock = vi.fn<(host?: string) => Promise<DispatchOptions>>()
const submitDispatchMock = vi.fn<(req: DispatchRequest, host?: string) => Promise<DispatchOutcome>>()
const submitDispatcherMock = vi.fn()
// The host is passed on only when set, so the local-only assertions below
// still see the single-argument calls.
vi.mock('../api/dispatch', () => ({
  NEW_CREW: 'new',
  fetchDispatchOptions: (host?: string) => fetchDispatchOptionsMock(host),
  submitDispatch: (req: DispatchRequest, host?: string) =>
    host === undefined ? submitDispatchMock(req) : submitDispatchMock(req, host),
  submitDispatcher: (req: unknown, host?: string) =>
    host === undefined ? submitDispatcherMock(req) : submitDispatcherMock(req, host),
}))

const fetchHostsMock = vi.fn<() => Promise<HostHealth[]>>()
vi.mock('../api/hosts', () => ({ fetchHosts: () => fetchHostsMock() }))

const addRepoMock = vi.fn()
vi.mock('../api/repos', () => ({
  fetchRepos: () => Promise.resolve({ roots: ['/repo'], repos: [] }),
  fetchRepoCandidates: () =>
    Promise.resolve({
      roots: ['/repo'],
      candidates: [{ path: '/repo/c', name: 'repo-c', registered: false }],
      truncated: false,
    }),
  addRepo: (path: string) => addRepoMock(path),
  removeRepo: () => Promise.resolve({ ok: true }),
}))

const PREFS_KEY = 'houston-dispatch-prefs'

const optionsFixture: DispatchOptions = {
  repos: [
    { path: '/repo/a', name: 'repo-a', crews: ['200-1', '100-2'] },
    { path: '/repo/b', name: 'repo-b', crews: [] },
  ],
  tiers: ['trivial', 'standard', 'deep'],
  efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
  plans: ['required', 'provided'],
  engines: {
    claude: ['opus', 'sonnet', 'haiku', 'fable'],
    codex: ['gpt-5.6-sol', 'gpt-5.6-terra'],
  },
  engine_order: ['claude', 'codex'],
  dispatcher_engines: ['claude', 'codex'],
  tier_models: {
    claude: { trivial: 'haiku', standard: 'sonnet', deep: 'opus' },
    codex: { trivial: 'gpt-5.6-sol', standard: 'gpt-5.6-terra', deep: 'gpt-5.6-sol' },
  },
}

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'pane-1', agent: 'claude', state: 'running',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: 1,
    ...p,
  } as Run
}

async function renderLoaded(runs: Run[] = []) {
  fetchDispatchOptionsMock.mockResolvedValue(structuredClone(optionsFixture))
  const utils = render(<DispatchView runs={runs} />)
  await screen.findByLabelText('Repo')
  return utils
}

// The dispatcher form stays mounted (hidden) in worker mode, so a label can
// match both forms; only the visible one is the field under test.
function visibleFields(label: string): HTMLElement[] {
  return screen.queryAllByLabelText(label).filter((el) => !el.closest('[hidden]'))
}

function field(label: string): HTMLElement {
  const els = visibleFields(label)
  expect(els, `visible fields labelled "${label}"`).toHaveLength(1)
  return els[0]
}

function value(label: string): string {
  return (field(label) as HTMLSelectElement | HTMLInputElement).value
}

function change(label: string, v: string): void {
  fireEvent.change(field(label), { target: { value: v } })
}

async function submitTitle(t = 'go'): Promise<void> {
  change('Title', t)
  fireEvent.click(screen.getByRole('button', { name: 'Dispatch' }))
  await waitFor(() => expect(submitDispatchMock).toHaveBeenCalled())
}

beforeEach(() => {
  fetchHostsMock.mockResolvedValue([{ name: 'local', local: true, health: 'connected' }])
})

afterEach(() => {
  cleanup()
  fetchHostsMock.mockReset()
  fetchDispatchOptionsMock.mockReset()
  submitDispatchMock.mockReset()
  submitDispatcherMock.mockReset()
  addRepoMock.mockReset()
  localStorage.clear()
  window.location.hash = ''
  vi.unstubAllGlobals()
})

describe('DispatchView engine select', () => {
  const engineOptions = (field: Partial<DispatchOptions>) => ({
    ...optionsFixture,
    engines: { ...optionsFixture.engines, pi: ['pi-model'] },
    engine_order: ['claude', 'codex', 'pi'],
    ...field,
  })
  const offered = () => Array.from((field('Engine') as HTMLSelectElement).options).map((o) => o.value)

  it('offers only the dispatchable engines', async () => {
    fetchDispatchOptionsMock.mockResolvedValue(engineOptions({ dispatcher_engines: ['claude', 'pi'] }))
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    expect(offered()).toEqual(['claude', 'pi'])
  })

  it('falls back to engines with models when the lookup failed', async () => {
    fetchDispatchOptionsMock.mockResolvedValue(
      engineOptions({ dispatcher_engines: [], dispatcher_engines_error: 'boom', engine_order: ['claude', 'cursor', 'codex'] }),
    )
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    expect(offered()).toEqual(['claude', 'codex'])
  })
})

describe('DispatchView tier models', () => {
  const choiceOptions = (extra: Partial<DispatchOptions> = {}): DispatchOptions => ({
    ...structuredClone(optionsFixture),
    tier_choices: {
      claude: {
        trivial: { default: 'haiku', models: ['haiku'] },
        standard: { default: 'sonnet', models: ['sonnet', 'opus'] },
        deep: { trial: 'fable', models: ['opus', 'fable'] },
      },
      codex: { standard: { models: ['gpt-5.6-terra'] } },
    },
    ...extra,
  })
  const models = () => Array.from((field('Model') as HTMLSelectElement).options).map((o) => o.value)

  it('lists only the current tier\'s models and preselects its default', async () => {
    fetchDispatchOptionsMock.mockResolvedValue(choiceOptions())
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    expect(models()).toEqual(['sonnet', 'opus'])
    expect(value('Model')).toBe('sonnet')

    change('Tier', 'trivial')
    expect(models()).toEqual(['haiku'])
    expect(value('Model')).toBe('haiku')
  })

  it('labels the trial model but keeps its id as the value', async () => {
    fetchDispatchOptionsMock.mockResolvedValue(choiceOptions())
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    change('Tier', 'deep')
    const opts = Array.from((field('Model') as HTMLSelectElement).options)
    expect(opts.map((o) => [o.value, o.textContent])).toEqual([['opus', 'opus'], ['fable', 'fable (trial)']])
  })

  it('ignores a saved model that belongs to another tier', async () => {
    localStorage.setItem(PREFS_KEY, JSON.stringify({ engine: 'claude', tier: 'trivial', model: 'opus' }))
    fetchDispatchOptionsMock.mockResolvedValue(choiceOptions())
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    expect(value('Model')).toBe('haiku')
  })

  it('falls back to the engine list for a peer without tier_choices', async () => {
    await renderLoaded()
    expect(models()).toEqual(['opus', 'sonnet', 'haiku', 'fable'])
  })

  it('switches engine when the new tier has no models for the current one', async () => {
    fetchDispatchOptionsMock.mockResolvedValue(
      choiceOptions({
        tier_choices: {
          claude: { trivial: { default: 'haiku', models: ['haiku'] }, deep: { models: ['opus'] } },
          codex: { standard: { models: ['gpt-5.6-terra'] }, deep: { models: ['gpt-5.6-sol'] } },
        },
      }),
    )
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    expect(value('Engine')).toBe('codex')
    expect(Array.from((field('Engine') as HTMLSelectElement).options).map((o) => o.value)).toEqual(['codex'])
    expect(value('Model')).toBe('gpt-5.6-terra')

    change('Tier', 'trivial')
    expect(value('Engine')).toBe('claude')
    expect(value('Model')).toBe('haiku')
  })

  it('disables submit with a reason when no model is offered', async () => {
    fetchDispatchOptionsMock.mockResolvedValue(
      choiceOptions({ tier_choices: {} }),
    )
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    fireEvent.change(field('Title'), { target: { value: 'x' } })
    expect(screen.getByText('No model for this engine at this tier.')).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Dispatch' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('keeps the form with a warning when an older peer sends the error and built-in lists', async () => {
    fetchDispatchOptionsMock.mockResolvedValue(
      choiceOptions({ tier_choices: undefined, dispatch_models_error: 'dispatch models: boom' }),
    )
    render(<DispatchView runs={[]} />)
    expect(await screen.findByText(/dispatch models: boom/)).toBeTruthy()
    expect(visibleFields('Title')).toHaveLength(1)
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
  })

  it('shows the models error instead of the worker form, with Retry', async () => {
    fetchDispatchOptionsMock.mockResolvedValueOnce(
      choiceOptions({ engines: {}, tier_models: {}, tier_choices: {}, dispatch_models_error: 'dispatch models: boom' }),
    )
    render(<DispatchView runs={[]} />)
    expect(await screen.findByText(/dispatch models: boom/)).toBeTruthy()
    expect(screen.queryByLabelText('Title')).toBeNull()

    fetchDispatchOptionsMock.mockResolvedValueOnce(choiceOptions())
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(visibleFields('Title')).toHaveLength(1))
  })
})

describe('DispatchView options', () => {
  it('defaults to claude / standard / sonnet / medium and the repo\'s newest crew', async () => {
    await renderLoaded()

    expect(value('Repo')).toBe('/repo/a')
    expect(value('Tier')).toBe('standard')
    expect(value('Engine')).toBe('claude')
    expect(value('Model')).toBe('sonnet')
    expect(value('Effort')).toBe('medium')
    expect(value('Crew')).toBe('200-1')
  })

  it('shows the options error and refetches on retry', async () => {
    fetchDispatchOptionsMock.mockRejectedValueOnce(new Error('fetchDispatchOptions: 500 boom'))
    render(<DispatchView runs={[]} />)
    expect(await screen.findByText('fetchDispatchOptions: 500 boom')).toBeTruthy()

    fetchDispatchOptionsMock.mockResolvedValueOnce(optionsFixture)
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))

    expect(await screen.findByLabelText('Repo')).toBeTruthy()
  })

  it('restores remembered prefs', async () => {
    localStorage.setItem(PREFS_KEY, JSON.stringify({ repo: '/repo/b', engine: 'codex', model: 'gpt-5.6-sol', tier: 'deep', effort: 'xhigh' }))
    await renderLoaded()

    expect(value('Repo')).toBe('/repo/b')
    expect(value('Engine')).toBe('codex')
    expect(value('Model')).toBe('gpt-5.6-sol')
    expect(value('Tier')).toBe('deep')
    expect(value('Effort')).toBe('xhigh')
  })

  it('ignores remembered prefs that are no longer valid', async () => {
    localStorage.setItem(PREFS_KEY, JSON.stringify({ repo: '/gone', engine: 'nope', model: 'gpt-4', tier: 'epic', effort: 'huge' }))
    await renderLoaded()

    expect(value('Repo')).toBe('/repo/a')
    expect(value('Engine')).toBe('claude')
    expect(value('Model')).toBe('sonnet')
    expect(value('Tier')).toBe('standard')
    expect(value('Effort')).toBe('medium')
  })

  it('labels existing crews with their age and always offers New crew', async () => {
    await renderLoaded()

    const labels = within(field('Crew')).getAllByRole('option').map((o) => o.textContent)
    expect(labels[0]).toMatch(/^200-1 · \d+d ago$/)
    expect(labels[1]).toMatch(/^100-2 · \d+d ago$/)
    expect(labels[2]).toBe('New crew')
  })
})

describe('DispatchView field resets', () => {
  it('tier change resets the model to that tier\'s default', async () => {
    await renderLoaded()

    change('Tier', 'deep')

    expect(value('Model')).toBe('opus')
  })

  it('engine change filters the model list and resets to the tier default', async () => {
    await renderLoaded()

    change('Engine', 'codex')

    const modelSelect = field('Model') as HTMLSelectElement
    expect(modelSelect.value).toBe('gpt-5.6-terra')
    expect(within(modelSelect).getAllByRole('option').map((o) => (o as HTMLOptionElement).value)).toEqual([
      'gpt-5.6-sol', 'gpt-5.6-terra',
    ])
  })

  it('a crewless repo selects New crew, hints, and can still submit', async () => {
    await renderLoaded()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/1-x', crew: '300-9' })

    change('Repo', '/repo/b')

    expect(value('Crew')).toBe('new')
    expect(screen.getByText(/No crew yet — dispatching starts a new one/)).toBeTruthy()
    await submitTitle()
    expect(submitDispatchMock.mock.calls[0][0].crew).toBe('new')
  })
})

describe('DispatchView submit', () => {
  it('posts the exact request object', async () => {
    await renderLoaded()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'worker:feat/1-x#s1', branch: 'feat/1-x' })

    change('Title', '  Fix the thing  ')
    change('Task', 'Body text')
    change('Issue (optional)', ' 53 ')
    fireEvent.click(screen.getByRole('button', { name: 'Dispatch' }))

    expect(submitDispatchMock).toHaveBeenCalledWith({
      repo: '/repo/a',
      title: 'Fix the thing',
      spec: 'Body text',
      tier: 'standard',
      engine: 'claude',
      model: 'sonnet',
      effort: 'medium',
      crew: '200-1',
      issue: '53',
    })
    await screen.findByText(/Waiting for it to appear in Fleet/)
  })

  it('produces exactly one submitDispatch call from two rapid clicks', async () => {
    await renderLoaded()
    let resolve!: (o: DispatchOutcome) => void
    submitDispatchMock.mockReturnValue(new Promise((r) => { resolve = r }))
    change('Title', 'go')

    const button = screen.getByRole('button', { name: 'Dispatch' })
    fireEvent.click(button)
    fireEvent.click(button)

    expect(submitDispatchMock).toHaveBeenCalledTimes(1)
    resolve({ kind: 'started', workerId: 'worker:feat/1-x#s1', branch: 'feat/1-x' })
    await screen.findByText(/Waiting for it to appear in Fleet/)
  })

  it('success shows worker_id, branch, crew and issue link, and clears the title', async () => {
    await renderLoaded()
    submitDispatchMock.mockResolvedValue({
      kind: 'started',
      workerId: 'worker:feat/53-x#s1',
      branch: 'feat/53-x',
      issueUrl: 'https://github.com/acme/houston/issues/53',
      crew: '200-1',
    })
    await submitTitle()

    expect(await screen.findByText('worker:feat/53-x#s1')).toBeTruthy()
    expect(screen.getByText('feat/53-x')).toBeTruthy()
    expect(screen.getByText('200-1')).toBeTruthy()
    expect(screen.queryByText(/new crew\)/)).toBeNull()
    const link = screen.getByRole('link', { name: /view issue/i }) as HTMLAnchorElement
    expect(link.href).toBe('https://github.com/acme/houston/issues/53')
    expect(value('Title')).toBe('')
  })

  it('failure shows the server error text verbatim', async () => {
    await renderLoaded()
    submitDispatchMock.mockResolvedValue({ kind: 'failed', status: 422, error: 'dispatch: model not allowed for engine' })
    await submitTitle()

    expect(await screen.findByText('dispatch: model not allowed for engine')).toBeTruthy()
  })

  it('saves prefs only on a started dispatch', async () => {
    await renderLoaded()
    change('Tier', 'deep')
    change('Effort', 'high')

    submitDispatchMock.mockResolvedValue({ kind: 'failed', status: 422, error: 'nope' })
    await submitTitle()
    await screen.findByText('nope')
    expect(localStorage.getItem(PREFS_KEY)).toBeNull()

    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/1-x' })
    fireEvent.click(screen.getByRole('button', { name: 'Dispatch' }))
    await screen.findByText(/Waiting for it to appear in Fleet/)
    expect(JSON.parse(localStorage.getItem(PREFS_KEY)!)).toEqual({
      repo: '/repo/a', engine: 'claude', model: 'opus', tier: 'deep', effort: 'high',
    })
  })

  it('a new-crew success selects the minted crew and lists it for that repo', async () => {
    await renderLoaded()
    change('Repo', '/repo/b')
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/1-x', crew: '300-9' })
    await submitTitle()

    expect(await screen.findByText(/\(new crew\)/)).toBeTruthy()
    expect(value('Crew')).toBe('300-9')
    const values = within(field('Crew')).getAllByRole('option').map((o) => (o as HTMLOptionElement).value)
    expect(values).toEqual(['300-9', 'new'])
    expect(screen.queryByText(/No crew yet/)).toBeNull()
  })

  it('a new-crew timeout still joins the minted crew', async () => {
    await renderLoaded()
    change('Repo', '/repo/b')
    submitDispatchMock.mockResolvedValue({ kind: 'failed', status: 504, error: 'dispatch timed out', crew: '300-9' })
    await submitTitle()

    expect(await screen.findByText('dispatch timed out')).toBeTruthy()
    expect(value('Crew')).toBe('300-9')
    const values = within(field('Crew')).getAllByRole('option').map((o) => (o as HTMLOptionElement).value)
    expect(values).toEqual(['300-9', 'new'])
  })

  it('a new-crew 422 without a minted crew leaves crew as new', async () => {
    await renderLoaded()
    change('Repo', '/repo/b')
    submitDispatchMock.mockResolvedValue({ kind: 'failed', status: 422, error: 'dispatch: bad model' })
    await submitTitle()

    expect(await screen.findByText('dispatch: bad model')).toBeTruthy()
    expect(value('Crew')).toBe('new')
  })

  it('links to the run once it appears in the stream', async () => {
    const { rerender } = await renderLoaded()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/7-x', crew: '200-1' })
    await submitTitle()
    await screen.findByText(/Waiting for it to appear in Fleet/)

    rerender(<DispatchView runs={[run({ id: 'crew:w', branch: 'feat/7-x', crew: { name: '200-1' } })]} />)

    const link = screen.getByRole('link', { name: 'Open run' }) as HTMLAnchorElement
    expect(link.getAttribute('href')).toBe('#/fleet/crew:w')
    expect(screen.queryByText(/Waiting for it to appear/)).toBeNull()
  })

  it('falls back to the run\'s issue link when dispatch minted none', async () => {
    const runs = [run({ id: 'r1', branch: 'feat/8-x', issue: { id: '8', url: 'https://github.com/acme/houston/issues/8' } })]
    await renderLoaded(runs)
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/8-x' })
    await submitTitle()

    const link = (await screen.findByRole('link', { name: /view issue/i })) as HTMLAnchorElement
    expect(link.href).toBe('https://github.com/acme/houston/issues/8')
  })
})

describe('DispatchView URL prefill', () => {
  it('applies repo and crew=new from the hash, then replaces the hash', async () => {
    window.location.hash = '#/dispatch?repo=%2Frepo%2Fb&crew=new'
    await renderLoaded()

    await waitFor(() => expect(value('Repo')).toBe('/repo/b'))
    expect(value('Crew')).toBe('new')
    expect(window.location.hash).toBe('#/dispatch')
  })

  it('applies an existing crew of the linked repo', async () => {
    window.location.hash = '#/dispatch?repo=%2Frepo%2Fa&crew=100-2'
    await renderLoaded()

    await waitFor(() => expect(value('Crew')).toBe('100-2'))
  })

  it('shows a notice for an unknown repo and keeps the default', async () => {
    window.location.hash = '#/dispatch?repo=%2Fnowhere&crew=new'
    await renderLoaded()

    expect(await screen.findByText(/Linked repo isn't one houston knows/)).toBeTruthy()
    expect(value('Repo')).toBe('/repo/a')
    expect(value('Crew')).toBe('200-1')
    expect(window.location.hash).toBe('#/dispatch')
  })

  it('re-applies the same link on each hashchange, leaving the draft alone', async () => {
    await renderLoaded()
    change('Title', 'my draft')
    change('Task', 'draft body')
    change('Tier', 'deep')

    act(() => { window.location.hash = '#/dispatch?repo=%2Frepo%2Fb' })
    await waitFor(() => expect(value('Repo')).toBe('/repo/b'))
    expect(window.location.hash).toBe('#/dispatch')

    change('Repo', '/repo/a')
    act(() => { window.location.hash = '#/dispatch?repo=%2Frepo%2Fb' })
    await waitFor(() => expect(value('Repo')).toBe('/repo/b'))

    expect(value('Title')).toBe('my draft')
    expect(value('Task')).toBe('draft body')
    expect(value('Tier')).toBe('deep')
    expect(value('Model')).toBe('opus')
  })

  it('a bare #/dispatch changes nothing', async () => {
    window.location.hash = '#/dispatch'
    await renderLoaded()

    expect(value('Repo')).toBe('/repo/a')
    expect(value('Crew')).toBe('200-1')
  })
})

describe('DispatchView modes', () => {
  it('switching to New dispatcher shows its form, keeps the shared Repo, and remembers the mode', async () => {
    localStorage.setItem(PREFS_KEY, JSON.stringify({ repo: '/repo/b', engine: 'codex' }))
    await renderLoaded()
    expect(screen.getByRole('button', { name: 'Add worker' }).getAttribute('aria-pressed')).toBe('true')

    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))

    expect(field('Task 1')).toBeTruthy()
    expect(visibleFields('Title')).toHaveLength(0)
    expect(value('Repo')).toBe('/repo/b')
    expect(screen.getByRole('button', { name: 'New dispatcher' }).getAttribute('aria-pressed')).toBe('true')
    expect(JSON.parse(localStorage.getItem(PREFS_KEY)!)).toEqual({ repo: '/repo/b', engine: 'codex', mode: 'dispatcher' })
  })

  it('opens in the remembered mode', async () => {
    localStorage.setItem(PREFS_KEY, JSON.stringify({ mode: 'dispatcher' }))
    await renderLoaded()

    expect(field('Task 1')).toBeTruthy()
  })

  it('a #/dispatch link forces worker mode', async () => {
    localStorage.setItem(PREFS_KEY, JSON.stringify({ mode: 'dispatcher' }))
    window.location.hash = '#/dispatch?repo=%2Frepo%2Fb&crew=new'
    await renderLoaded()

    await waitFor(() => expect(visibleFields('Title')).toHaveLength(1))
    expect(value('Repo')).toBe('/repo/b')
    expect(visibleFields('Task 1')).toHaveLength(0)
  })

  it('a worker dispatch keeps the remembered mode', async () => {
    await renderLoaded()
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add worker' }))
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/1-x' })
    await submitTitle()
    await screen.findByText(/Waiting for it to appear in Fleet/)

    expect(JSON.parse(localStorage.getItem(PREFS_KEY)!)).toEqual({
      mode: 'worker', repo: '/repo/a', engine: 'claude', model: 'sonnet', tier: 'standard', effort: 'medium',
    })
  })
})

describe('DispatchView dispatcher draft', () => {
  const startedOutcome = { kind: 'started', crew: '1-2', session: 'proj', window: '@1', pane: '%7', runId: 'pane-7' }

  it('keeps the dispatcher rows when toggling to Add worker and back', async () => {
    await renderLoaded()
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    change('Task 1', 'first')
    fireEvent.click(screen.getByRole('button', { name: 'Add task' }))
    change('Task 2', 'second')

    fireEvent.click(screen.getByRole('button', { name: 'Add worker' }))
    expect(visibleFields('Task 1')).toHaveLength(0)
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))

    expect(value('Task 1')).toBe('first')
    expect(value('Task 2')).toBe('second')
  })

  it('shows the launch result after toggling away and back mid-flight', async () => {
    await renderLoaded()
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    let resolve!: (o: unknown) => void
    submitDispatcherMock.mockReturnValue(new Promise((r) => { resolve = r }))
    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
    await screen.findByRole('button', { name: 'Starting…' })

    fireEvent.click(screen.getByRole('button', { name: 'Add worker' }))
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    expect(screen.getByRole('button', { name: 'Starting…' })).toBeTruthy()
    await act(async () => { resolve(startedOutcome) })

    expect(await screen.findByText('proj')).toBeTruthy()
    expect(submitDispatcherMock).toHaveBeenCalledTimes(1)
  })

  it('refetches options after a launch so the new crew is listed', async () => {
    await renderLoaded()
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    submitDispatcherMock.mockResolvedValue(startedOutcome)
    expect(fetchDispatchOptionsMock).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))

    await waitFor(() => expect(fetchDispatchOptionsMock).toHaveBeenCalledTimes(2))
  })

  it('keeps a repo chosen while the post-launch refresh is in flight', async () => {
    await renderLoaded()
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    submitDispatcherMock.mockResolvedValue(startedOutcome)
    let resolve!: (o: DispatchOptions) => void
    fetchDispatchOptionsMock.mockReturnValueOnce(new Promise((r) => { resolve = r }))
    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
    await waitFor(() => expect(fetchDispatchOptionsMock).toHaveBeenCalledTimes(2))

    change('Repo', '/repo/b')
    await act(async () => {
      resolve({
        ...structuredClone(optionsFixture),
        repos: [{ path: '/repo/c', name: 'repo-c', crews: [] }, optionsFixture.repos[1]],
      })
    })

    expect(value('Repo')).toBe('/repo/b')
  })
})

describe('DispatchView stale option refreshes', () => {
  it('ignores an older refresh that resolves after a newer one', async () => {
    await renderLoaded()
    const resolvers: ((o: DispatchOptions) => void)[] = []
    fetchDispatchOptionsMock.mockImplementation(() => new Promise((r) => { resolvers.push(r) }))
    addRepoMock.mockResolvedValue({ ok: true, path: '/repo/c' })

    fireEvent.click(screen.getByRole('button', { name: 'Manage repos' }))
    const add = await screen.findByRole('button', { name: 'Add repo-c' })
    fireEvent.click(add)
    await waitFor(() => expect(resolvers).toHaveLength(1))
    await waitFor(() => expect((add as HTMLButtonElement).disabled).toBe(false))
    fireEvent.click(add)
    await waitFor(() => expect(resolvers).toHaveLength(2))

    const withC = {
      ...structuredClone(optionsFixture),
      repos: [...optionsFixture.repos, { path: '/repo/c', name: 'repo-c', crews: [] }],
    }
    await act(async () => { resolvers[1](withC) })
    await waitFor(() => expect(value('Repo')).toBe('/repo/c'))
    await act(async () => { resolvers[0](structuredClone(optionsFixture)) })

    expect(value('Repo')).toBe('/repo/c')
    expect(within(field('Repo')).getAllByRole('option')).toHaveLength(3)
  })

  it('still selects an added repo when a newer refresh without it overtakes', async () => {
    await renderLoaded()
    const resolvers: ((o: DispatchOptions) => void)[] = []
    fetchDispatchOptionsMock.mockImplementation(() => new Promise((r) => { resolvers.push(r) }))
    addRepoMock.mockResolvedValue({ ok: true, path: '/repo/c' })
    submitDispatcherMock.mockResolvedValue({ kind: 'started', crew: '1-2', session: 'proj', window: '@1', pane: '%7', runId: 'pane-7' })

    fireEvent.click(screen.getByRole('button', { name: 'Manage repos' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Add repo-c' }))
    await waitFor(() => expect(resolvers).toHaveLength(1))

    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
    await waitFor(() => expect(resolvers).toHaveLength(2))

    const withC = {
      ...structuredClone(optionsFixture),
      repos: [...optionsFixture.repos, { path: '/repo/c', name: 'repo-c', crews: [] }],
    }
    await act(async () => { resolvers[1](withC) })
    await act(async () => { resolvers[0](withC) })

    await waitFor(() => expect(value('Repo')).toBe('/repo/c'))
  })
})

describe('DispatchView repo picker', () => {
  it('adding a repo refetches the options, selects it, and keeps the draft', async () => {
    await renderLoaded()
    change('Title', 'my draft')
    change('Task', 'draft body')
    fetchDispatchOptionsMock.mockResolvedValue({
      ...structuredClone(optionsFixture),
      repos: [...optionsFixture.repos, { path: '/repo/c', name: 'repo-c', crews: [] }],
    })
    addRepoMock.mockResolvedValue({ ok: true, path: '/repo/c' })

    fireEvent.click(screen.getByRole('button', { name: 'Manage repos' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Add repo-c' }))

    await waitFor(() => expect(value('Repo')).toBe('/repo/c'))
    expect(fetchDispatchOptionsMock).toHaveBeenCalledTimes(2)
    expect(value('Title')).toBe('my draft')
    expect(value('Task')).toBe('draft body')
    expect(value('Crew')).toBe('new')
  })
})

describe('DispatchView task field', () => {
  function stubScrollHeight(el: HTMLElement, h: number): void {
    Object.defineProperty(el, 'scrollHeight', { configurable: true, get: () => h })
  }

  it('grows to the viewport cap, then scrolls internally', async () => {
    vi.stubGlobal('visualViewport', { height: 500, addEventListener: vi.fn(), removeEventListener: vi.fn() })
    await renderLoaded()
    const task = field('Task') as HTMLTextAreaElement
    expect(task.style.touchAction).toBe('pan-y')

    stubScrollHeight(task, 900)
    change('Task', 'long\n'.repeat(80))
    expect(task.style.height).toBe('200px')
    expect(task.style.overflowY).toBe('auto')

    stubScrollHeight(task, 60)
    change('Task', 'short')
    expect(task.style.height).toBe('120px')
    expect(task.style.overflowY).toBe('hidden')
  })

  it('re-grows the cap on a visualViewport resize', async () => {
    let handler: (() => void) | undefined
    const vv = {
      height: 500,
      addEventListener: (_type: string, cb: () => void) => { handler = cb },
      removeEventListener: vi.fn(),
    }
    vi.stubGlobal('visualViewport', vv)
    await renderLoaded()
    const task = field('Task') as HTMLTextAreaElement
    stubScrollHeight(task, 900)
    change('Task', 'long\n'.repeat(80))
    expect(task.style.height).toBe('200px')

    vv.height = 1000
    act(() => { handler?.() })
    expect(task.style.height).toBe('400px')
  })
})

describe('DispatchView host picker', () => {
  const peerHosts: HostHealth[] = [
    { name: 'local', local: true, health: 'connected' },
    { name: 'b', health: 'connected' },
    { name: 'c', health: 'unreachable' },
  ]
  const bOptions: DispatchOptions = {
    ...optionsFixture,
    repos: [
      { path: '/b/one', name: 'b-one', crews: ['500-1'] },
      { path: '/b/two', name: 'b-two', crews: ['700-2'] },
    ],
  }

  function servePerHost(): void {
    fetchDispatchOptionsMock.mockImplementation((h) =>
      Promise.resolve(structuredClone(h === 'b' ? bOptions : optionsFixture)),
    )
  }

  const repoNames = () => within(field('Repo')).getAllByRole('option').map((o) => o.textContent)

  async function renderOnB(runs: Run[] = []) {
    fetchHostsMock.mockResolvedValue(peerHosts)
    servePerHost()
    const utils = render(<DispatchView runs={runs} />)
    await screen.findByLabelText('Host')
    change('Host', 'b')
    await waitFor(() => expect(value('Repo')).toBe('/b/one'))
    return utils
  }

  it('is hidden when only local is known', async () => {
    await renderLoaded()
    await waitFor(() => expect(fetchHostsMock).toHaveBeenCalled())
    await act(async () => {})
    expect(screen.queryByLabelText('Host')).toBeNull()
  })

  it('is hidden when the host list fails', async () => {
    fetchHostsMock.mockRejectedValue(new Error('fetchHosts: 500'))
    await renderLoaded()
    await waitFor(() => expect(fetchHostsMock).toHaveBeenCalled())
    await act(async () => {})
    expect(screen.queryByLabelText('Host')).toBeNull()
  })

  it('lists local then the peers, an unreachable one disabled', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    await renderLoaded()

    const opts = within(await screen.findByLabelText('Host')).getAllByRole('option') as HTMLOptionElement[]
    expect(opts.map((o) => o.textContent)).toEqual(['local', 'b', 'c (unreachable)'])
    expect(opts.map((o) => o.disabled)).toEqual([false, false, true])
  })

  it('fetches only the local options on mount, then the chosen host\'s', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    servePerHost()
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    await screen.findByLabelText('Host')
    expect(fetchDispatchOptionsMock.mock.calls).toEqual([[undefined]])

    change('Host', 'b')

    await waitFor(() => expect(repoNames()).toEqual(['b-one', 'b-two']))
    expect(fetchDispatchOptionsMock.mock.calls).toEqual([[undefined], ['b']])
  })

  it('ignores a local answer that lands after switching to a peer', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    let resolveLocal!: (o: DispatchOptions) => void
    fetchDispatchOptionsMock.mockImplementation((h) =>
      h === 'b' ? Promise.resolve(structuredClone(bOptions)) : new Promise((r) => { resolveLocal = r }),
    )
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Host')

    change('Host', 'b')
    await waitFor(() => expect(value('Repo')).toBe('/b/one'))
    await act(async () => { resolveLocal(structuredClone(optionsFixture)) })

    expect(value('Repo')).toBe('/b/one')
    expect(repoNames()).toEqual(['b-one', 'b-two'])
  })

  it('shows no previous host options after a link switch while a late refresh resolves', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    let resolveRefresh!: (o: DispatchOptions) => void
    let resolveB!: (o: DispatchOptions) => void
    fetchDispatchOptionsMock.mockImplementation((h) =>
      h === 'b' ? new Promise((r) => { resolveB = r }) : Promise.resolve(structuredClone(optionsFixture)),
    )
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    submitDispatcherMock.mockResolvedValue({ kind: 'started', crew: '1-1', session: 's', window: 'w', pane: '%1', runId: 'pane-1' })
    fetchDispatchOptionsMock.mockImplementationOnce(() => new Promise((r) => { resolveRefresh = r }))
    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
    await waitFor(() => expect(resolveRefresh).toBeDefined())

    // React renders outside act() in a later task, so the refresh lands in the
    // gap between the switch and the [host] effect.
    const flag = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
    flag.IS_REACT_ACT_ENVIRONMENT = false
    try {
      // A mutation observer fires right after the switch commits, before its
      // passive [host] effect runs.
      const observer = new MutationObserver(() => {
        observer.disconnect()
        resolveRefresh(structuredClone(optionsFixture))
      })
      observer.observe(document.body, { childList: true, subtree: true })
      window.location.hash = '#/dispatch?host=b'
      window.dispatchEvent(new HashChangeEvent('hashchange'))
      await new Promise((r) => setTimeout(r, 20))
    } finally {
      flag.IS_REACT_ACT_ENVIRONMENT = true
    }

    expect(screen.queryAllByLabelText('Repo')).toHaveLength(0)
    expect(screen.queryByText('repo-a')).toBeNull()
    expect(screen.getByText('Loading dispatch options…')).toBeTruthy()

    await act(async () => { resolveB(structuredClone(bOptions)) })
    await waitFor(() => expect(repoNames()).toEqual(['b-one', 'b-two']))
  })

  it('shows the new host\'s error alone, even when a late refresh of the old host lands first', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    let resolveRefresh!: (o: DispatchOptions) => void
    fetchDispatchOptionsMock.mockImplementation((h) =>
      h === 'b' ? Promise.reject(new Error('peer down')) : Promise.resolve(structuredClone(optionsFixture)),
    )
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    submitDispatcherMock.mockResolvedValue({ kind: 'started', crew: '1-1', session: 's', window: 'w', pane: '%1', runId: 'pane-1' })
    fetchDispatchOptionsMock.mockImplementationOnce(() => new Promise((r) => { resolveRefresh = r }))
    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
    await waitFor(() => expect(resolveRefresh).toBeDefined())

    // React renders outside act() in a later task, so the refresh lands in the
    // gap between the switch and the [host] effect.
    const flag = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
    flag.IS_REACT_ACT_ENVIRONMENT = false
    try {
      // A mutation observer fires right after the switch commits, before its
      // passive [host] effect runs.
      const observer = new MutationObserver(() => {
        observer.disconnect()
        resolveRefresh(structuredClone(optionsFixture))
      })
      observer.observe(document.body, { childList: true, subtree: true })
      window.location.hash = '#/dispatch?host=b'
      window.dispatchEvent(new HashChangeEvent('hashchange'))
      await new Promise((r) => setTimeout(r, 20))
    } finally {
      flag.IS_REACT_ACT_ENVIRONMENT = true
    }

    await screen.findByText('peer down')
    expect(screen.queryAllByLabelText('Repo')).toHaveLength(0)
    expect(screen.queryByText('repo-a')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add worker' })).toBeNull()
  })

  it('submits to the peer and links its run, not a local one on the same branch', async () => {
    await renderOnB([
      run({ id: 'pane-1', branch: 'feat/9-x', started_at: 5 }),
      run({ id: 'peer-b.pane-3', host: 'b', branch: 'feat/9-x', started_at: 1 }),
    ])
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/9-x' })
    await submitTitle()

    expect(submitDispatchMock).toHaveBeenCalledWith(expect.objectContaining({ repo: '/b/one', crew: '500-1' }), 'b')
    const link = (await screen.findByRole('link', { name: 'Open run' })) as HTMLAnchorElement
    expect(link.getAttribute('href')).toBe('#/fleet/peer-b.pane-3')
  })

  it('remembers a peer dispatch under that host only', async () => {
    await renderOnB()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/9-x' })
    await submitTitle()
    await screen.findByText(/Waiting for it to appear in Fleet/)

    expect(JSON.parse(localStorage.getItem(`${PREFS_KEY}@b`)!)).toMatchObject({ repo: '/b/one' })
    expect(JSON.parse(localStorage.getItem(PREFS_KEY) ?? '{}').repo).toBeUndefined()
  })

  it('shows a peer\'s options error with a Retry', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    fetchDispatchOptionsMock.mockImplementation((h) =>
      h === 'b' ? Promise.reject(new Error("Dispatch isn't available on b.")) : Promise.resolve(structuredClone(optionsFixture)),
    )
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Host')

    change('Host', 'b')

    expect(await screen.findByText("Dispatch isn't available on b.")).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy()
  })

  it('a host+crew link selects the host and that crew\'s repo, then replaces the hash', async () => {
    window.location.hash = '#/dispatch?host=b&crew=700-2'
    fetchHostsMock.mockResolvedValue(peerHosts)
    servePerHost()
    render(<DispatchView runs={[]} />)

    await waitFor(() => expect(value('Repo')).toBe('/b/two'))
    expect(value('Host')).toBe('b')
    expect(value('Crew')).toBe('700-2')
    await waitFor(() => expect(window.location.hash).toBe('#/dispatch'))
  })

  it('an unknown linked host shows the options error and no form', async () => {
    window.location.hash = '#/dispatch?host=zzz'
    fetchHostsMock.mockResolvedValue(peerHosts)
    fetchDispatchOptionsMock.mockImplementation((h) =>
      h === 'zzz'
        ? Promise.reject(new Error("Linked host isn't one houston knows."))
        : Promise.resolve(structuredClone(optionsFixture)),
    )
    render(<DispatchView runs={[]} />)

    expect(await screen.findByText("Linked host isn't one houston knows.")).toBeTruthy()
    expect(value('Host')).toBe('zzz')
    expect(screen.queryByLabelText('Repo')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Dispatch' })).toBeNull()
  })

  it('renders a peer\'s issue link only when it is a GitHub issue URL', async () => {
    await renderOnB()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/9-x', issueUrl: 'https://evil.example/x' })
    await submitTitle()
    await screen.findByText(/Waiting for it to appear in Fleet/)
    expect(screen.queryByRole('link', { name: /view issue/i })).toBeNull()

    submitDispatchMock.mockResolvedValue({
      kind: 'started', workerId: 'w2', branch: 'feat/10-x', issueUrl: 'https://github.com/acme/houston/issues/10',
    })
    change('Title', 'again')
    fireEvent.click(screen.getByRole('button', { name: 'Dispatch' }))
    const link = (await screen.findByRole('link', { name: /view issue/i })) as HTMLAnchorElement
    expect(link.href).toBe('https://github.com/acme/houston/issues/10')
  })

  it('ignores a run\'s issue URL that is not a GitHub issue', async () => {
    await renderOnB([run({ id: 'peer-b.pane-3', host: 'b', branch: 'feat/9-x', issue: { id: '9', url: 'javascript:alert(1)' } })])
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/9-x' })
    await submitTitle()
    await screen.findByRole('link', { name: 'Open run' })

    expect(screen.queryByRole('link', { name: /view issue/i })).toBeNull()
  })

  const dispatcherStarted = { kind: 'started', crew: '1-2', session: 'proj', window: '@1', pane: '%7', runId: 'peer-b.pane-7' }

  async function launchPendingOnB(runs: Run[]) {
    const utils = await renderOnB(runs)
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    let resolve!: (o: unknown) => void
    submitDispatcherMock.mockReturnValue(new Promise((r) => { resolve = r }))
    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
    await screen.findByRole('button', { name: 'Starting…' })
    return { ...utils, resolve }
  }

  it('a host link mid-launch switches host at once and the launch lands tagged with its host', async () => {
    const { resolve } = await launchPendingOnB([run({ id: 'peer-b.pane-7', host: 'b' })])

    act(() => { window.location.hash = '#/dispatch?host=local' })
    await waitFor(() => expect(value('Host')).toBe('local'))
    await waitFor(() => expect(value('Repo')).toBe('/repo/a'))
    await act(async () => { resolve(dispatcherStarted) })

    expect(await screen.findByText('on b')).toBeTruthy()
    expect(screen.getByText('proj')).toBeTruthy()
    const link = screen.getByRole('link', { name: 'Open run' }) as HTMLAnchorElement
    expect(link.getAttribute('href')).toBe('#/fleet/peer-b.pane-7')
    expect(submitDispatcherMock).toHaveBeenCalledWith(expect.anything(), 'b')
  })

  it('choosing another host mid-launch keeps the launch result for its host', async () => {
    const { resolve } = await launchPendingOnB([run({ id: 'peer-b.pane-7', host: 'b' })])

    change('Host', 'local')
    await waitFor(() => expect(value('Repo')).toBe('/repo/a'))
    await act(async () => { resolve(dispatcherStarted) })

    expect(await screen.findByText('on b')).toBeTruthy()
    const link = screen.getByRole('link', { name: 'Open run' }) as HTMLAnchorElement
    expect(link.getAttribute('href')).toBe('#/fleet/peer-b.pane-7')
  })

  it('a launch that lands after leaving its host refreshes only the host now chosen', async () => {
    const { resolve } = await launchPendingOnB([])
    change('Host', 'local')
    await waitFor(() => expect(value('Repo')).toBe('/repo/a'))
    const calls = fetchDispatchOptionsMock.mock.calls.length

    await act(async () => { resolve(dispatcherStarted) })
    await screen.findByText('on b')

    expect(fetchDispatchOptionsMock.mock.calls.length).toBe(calls)
  })

  it('a worker dispatch landing after a host switch links the dispatched host\'s run', async () => {
    await renderOnB([
      run({ id: 'pane-1', branch: 'feat/9-x', started_at: 5 }),
      run({ id: 'peer-b.pane-3', host: 'b', branch: 'feat/9-x', started_at: 1 }),
    ])
    let resolve!: (o: DispatchOutcome) => void
    submitDispatchMock.mockReturnValue(new Promise((r) => { resolve = r }))
    await submitTitle()

    change('Host', 'local')
    await waitFor(() => expect(value('Repo')).toBe('/repo/a'))
    await act(async () => { resolve({ kind: 'started', workerId: 'w', branch: 'feat/9-x' }) })

    expect(await screen.findByText('on b')).toBeTruthy()
    const link = screen.getByRole('link', { name: 'Open run' }) as HTMLAnchorElement
    expect(link.getAttribute('href')).toBe('#/fleet/peer-b.pane-3')
  })

  it('a minted crew landing after a host switch is not added to the new host\'s repos', async () => {
    await renderOnB()
    change('Crew', 'new')
    let resolve!: (o: DispatchOutcome) => void
    submitDispatchMock.mockReturnValue(new Promise((r) => { resolve = r }))
    await submitTitle()

    change('Host', 'local')
    await waitFor(() => expect(value('Repo')).toBe('/repo/a'))
    await act(async () => { resolve({ kind: 'started', workerId: 'w', branch: 'feat/9-x', crew: '900-9' }) })
    await screen.findByText('on b')

    expect(value('Crew')).toBe('200-1')
    const values = within(field('Crew')).getAllByRole('option').map((o) => (o as HTMLOptionElement).value)
    expect(values).not.toContain('900-9')
  })

  it('a result that landed on local stays visible after switching host', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    servePerHost()
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Host')
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'worker:feat/1-x#s1', branch: 'feat/1-x' })
    await submitTitle()
    await screen.findByText('worker:feat/1-x#s1')
    expect(screen.queryByText('on local')).toBeNull()

    change('Host', 'b')
    await waitFor(() => expect(value('Repo')).toBe('/b/one'))

    expect(screen.getByText('worker:feat/1-x#s1')).toBeTruthy()
    expect(screen.getByText('on local')).toBeTruthy()
  })

  it('a worker dispatch in flight disables both submits and leaves the host enabled', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    servePerHost()
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Host')
    let resolve!: (o: DispatchOutcome) => void
    submitDispatchMock.mockReturnValue(new Promise((r) => { resolve = r }))
    await submitTitle()

    expect((screen.getByRole('button', { name: 'Dispatching…' }) as HTMLButtonElement).disabled).toBe(true)
    expect((field('Host') as HTMLSelectElement).disabled).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    expect((screen.getByRole('button', { name: 'Start dispatcher' }) as HTMLButtonElement).disabled).toBe(true)

    await act(async () => { resolve({ kind: 'started', workerId: 'w', branch: 'feat/1-x' }) })
    expect((screen.getByRole('button', { name: 'Start dispatcher' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('a dispatcher launch in flight disables both submits and leaves the host enabled', async () => {
    fetchHostsMock.mockResolvedValue(peerHosts)
    servePerHost()
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Host')
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    let resolve!: (o: unknown) => void
    submitDispatcherMock.mockReturnValue(new Promise((r) => { resolve = r }))
    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
    await screen.findByRole('button', { name: 'Starting…' })

    expect((field('Host') as HTMLSelectElement).disabled).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: 'Add worker' }))
    change('Title', 'go')
    const dispatch = screen.getByRole('button', { name: 'Dispatch' }) as HTMLButtonElement
    expect(dispatch.disabled).toBe(true)
    fireEvent.click(dispatch)
    expect(submitDispatchMock).not.toHaveBeenCalled()

    await act(async () => {
      resolve({ kind: 'started', crew: '1-2', session: 'proj', window: '@1', pane: '%7', runId: 'pane-7' })
    })
    expect(dispatch.disabled).toBe(false)
  })

  it('launches a dispatcher on the chosen peer', async () => {
    await renderOnB()
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    submitDispatcherMock.mockResolvedValue({ kind: 'started', crew: '1-2', session: 'proj', window: '@1', pane: '%7', runId: 'peer-b.pane-7' })
    change('Task 1', 'do it')
    fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))

    await waitFor(() => expect(submitDispatcherMock).toHaveBeenCalledTimes(1))
    expect(submitDispatcherMock).toHaveBeenCalledWith(expect.objectContaining({ repo: '/b/one', tasks: ['do it'] }), 'b')
  })

  it('a host+crew link whose crew the host does not list shows a notice', async () => {
    window.location.hash = '#/dispatch?host=b&crew=999-9'
    fetchHostsMock.mockResolvedValue(peerHosts)
    servePerHost()
    render(<DispatchView runs={[]} />)

    expect(await screen.findByText("Linked crew isn't listed on b — pick one below.")).toBeTruthy()
    expect(value('Host')).toBe('b')
    expect(value('Repo')).toBe('/b/one')
    expect(value('Crew')).toBe('500-1')
  })

  it('a crew-only local link whose crew is not listed names local', async () => {
    window.location.hash = '#/dispatch?crew=999-9'
    await renderLoaded()

    expect(await screen.findByText("Linked crew isn't listed on local — pick one below.")).toBeTruthy()
    expect(value('Repo')).toBe('/repo/a')
  })

  it('an unknown linked repo keeps the repo notice even when its crew is unlisted too', async () => {
    window.location.hash = '#/dispatch?repo=%2Fnowhere&crew=999-9'
    await renderLoaded()

    expect(await screen.findByText(/Linked repo isn't one houston knows/)).toBeTruthy()
    expect(screen.queryByText(/Linked crew isn't listed/)).toBeNull()
  })

  it('a host link targets that host even while the host list keeps failing', async () => {
    window.location.hash = '#/dispatch?host=b'
    fetchHostsMock.mockRejectedValue(new Error('fetchHosts: 500'))
    servePerHost()
    render(<DispatchView runs={[]} />)

    await waitFor(() => expect(value('Repo')).toBe('/b/one'))
    expect(value('Host')).toBe('b')
    expect(fetchDispatchOptionsMock).toHaveBeenCalledWith('b')
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/9-x' })
    await submitTitle()

    expect(submitDispatchMock).toHaveBeenCalledWith(expect.objectContaining({ repo: '/b/one' }), 'b')
  })

  it('an unreachable linked host shows the options error with a Retry', async () => {
    window.location.hash = '#/dispatch?host=c'
    fetchHostsMock.mockResolvedValue(peerHosts)
    fetchDispatchOptionsMock.mockImplementation((h) =>
      h === 'c'
        ? Promise.reject(new Error('fetchDispatchOptions: 502 peer unreachable'))
        : Promise.resolve(structuredClone(optionsFixture)),
    )
    render(<DispatchView runs={[]} />)

    expect(await screen.findByText('fetchDispatchOptions: 502 peer unreachable')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy()
    const host = field('Host') as HTMLSelectElement
    expect(host.value).toBe('c')
    const c = within(host).getAllByRole('option').find((o) => (o as HTMLOptionElement).value === 'c') as HTMLOptionElement
    expect(c.disabled).toBe(false)
  })
})

describe('DispatchView worker images', () => {
  const WORKER_HINT = "This host can't attach images to a worker (its dispatch or houston is too old)."
  const DISPATCHER_HINT = "This host's houston can't attach images to a dispatcher."
  const shot = () => new File(['hello'], 'shot.png', { type: 'image/png' })

  async function renderAttach(attach: boolean | 'absent' = true) {
    const o = structuredClone(optionsFixture)
    if (attach !== 'absent') o.dispatch_attach = attach
    fetchDispatchOptionsMock.mockResolvedValue(o)
    const utils = render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    return utils
  }

  const attachInput = (c: HTMLElement) => c.querySelector('#dispatch-attach') as HTMLInputElement
  const attachButtons = () =>
    screen.queryAllByRole('button', { name: 'Attach image', hidden: true }).filter((b) => !b.closest('[hidden]'))
  const attach = (c: HTMLElement) => fireEvent.change(attachInput(c), { target: { files: [shot()] } })
  const dispatch = () => fireEvent.click(screen.getByRole('button', { name: 'Dispatch' }))

  it('sends an attached image in the request, base64 encoded', async () => {
    const { container } = await renderAttach()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/1-x' })
    attach(container)
    await screen.findByText('shot.png')
    await submitTitle()

    expect(submitDispatchMock.mock.calls[0][0].images).toEqual([
      { name: 'shot.png', type: 'image/png', data: btoa('hello') },
    ])
  })

  it('removing the chip leaves it out of the next request', async () => {
    const { container } = await renderAttach()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/1-x' })
    attach(container)
    await screen.findByText('shot.png')
    fireEvent.click(screen.getByRole('button', { name: 'Remove attachment' }))
    await submitTitle()

    expect('images' in submitDispatchMock.mock.calls[0][0]).toBe(false)
  })

  it('a failed dispatch keeps the chip and a retry sends it again', async () => {
    const { container } = await renderAttach()
    submitDispatchMock.mockResolvedValue({ kind: 'failed', status: 422, error: 'nope' })
    attach(container)
    await screen.findByText('shot.png')
    await submitTitle()
    await screen.findByText('nope')
    expect(screen.getByText('shot.png')).toBeTruthy()

    dispatch()
    await waitFor(() => expect(submitDispatchMock).toHaveBeenCalledTimes(2))
    expect(submitDispatchMock.mock.calls[1][0].images).toHaveLength(1)
  })

  it('a started dispatch clears the chip', async () => {
    const { container } = await renderAttach()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/1-x' })
    attach(container)
    await screen.findByText('shot.png')
    await submitTitle()
    await screen.findByText(/Waiting for it to appear in Fleet/)

    expect(screen.queryByText('shot.png')).toBeNull()
  })

  it('without dispatch_attach there is no attach button and the hint says so', async () => {
    for (const flag of [false, 'absent'] as const) {
      const { unmount } = await renderAttach(flag)
      expect(attachButtons()).toHaveLength(0)
      expect(screen.getAllByText(WORKER_HINT).length).toBeGreaterThan(0)
      unmount()
    }
  })

  it('images staged before a switch to an unsupported host stay listed and block submit', async () => {
    fetchHostsMock.mockResolvedValue([
      { name: 'local', local: true, health: 'connected' },
      { name: 'b', local: false, health: 'connected' },
    ])
    const { container } = await renderAttach()
    attach(container)
    await screen.findByText('shot.png')
    fetchDispatchOptionsMock.mockResolvedValue(structuredClone(optionsFixture))
    fireEvent.change(field('Host'), { target: { value: 'b' } })
    await waitFor(() => expect(screen.getAllByText(WORKER_HINT).length).toBeGreaterThan(0))

    expect(screen.getByText('shot.png')).toBeTruthy()
    change('Title', 'go')
    expect((screen.getByRole('button', { name: 'Dispatch' }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByText("Remove the images — this host can't attach them.")).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Remove attachment' }))
    expect((screen.getByRole('button', { name: 'Dispatch' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('a double click while the image is read submits once', async () => {
    const { container } = await renderAttach()
    submitDispatchMock.mockResolvedValue({ kind: 'started', workerId: 'w', branch: 'feat/1-x' })
    attach(container)
    await screen.findByText('shot.png')
    change('Title', 'go')
    const button = screen.getByRole('button', { name: 'Dispatch' })
    fireEvent.click(button)
    fireEvent.click(button)
    await screen.findByText(/Waiting for it to appear in Fleet/)

    expect(submitDispatchMock).toHaveBeenCalledTimes(1)
  })

  it('an unreadable image shows an error, keeps the chip and re-enables submit', async () => {
    const { container } = await renderAttach()
    attach(container)
    await screen.findByText('shot.png')
    change('Title', 'go')
    const read = vi.spyOn(FileReader.prototype, 'readAsDataURL').mockImplementation(function (this: FileReader) {
      queueMicrotask(() => this.onerror?.(new ProgressEvent('error') as ProgressEvent<FileReader>))
    })
    try {
      dispatch()
      await screen.findByText('could not read an image')
    } finally {
      read.mockRestore()
    }

    expect(submitDispatchMock).not.toHaveBeenCalled()
    expect(screen.getByText('shot.png')).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Dispatch' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('holds the one-at-a-time slot while a dispatcher image is still being read', async () => {
    const o = structuredClone(optionsFixture)
    o.dispatcher_attach = true
    o.dispatch_attach = true
    fetchDispatchOptionsMock.mockResolvedValue(o)
    const { container } = render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    change('Task 1', 'do it')
    fireEvent.change(container.querySelector('#dispatcher-attach')!, { target: { files: [shot()] } })
    await screen.findByText('shot.png')
    const read = vi.spyOn(FileReader.prototype, 'readAsDataURL').mockImplementation(() => {})
    try {
      fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
      await screen.findByRole('button', { name: 'Starting…' })

      fireEvent.click(screen.getByRole('button', { name: 'Add worker' }))
      change('Title', 'go')
      const dispatchButton = screen.getByRole('button', { name: 'Dispatch' }) as HTMLButtonElement
      expect(dispatchButton.disabled).toBe(true)
      fireEvent.click(dispatchButton)
      expect(submitDispatchMock).not.toHaveBeenCalled()
    } finally {
      read.mockRestore()
    }
  })

  it('an unreadable dispatcher image shows an error, keeps the chip and re-enables submit', async () => {
    const o = structuredClone(optionsFixture)
    o.dispatcher_attach = true
    fetchDispatchOptionsMock.mockResolvedValue(o)
    const { container } = render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    change('Task 1', 'do it')
    fireEvent.change(container.querySelector('#dispatcher-attach')!, { target: { files: [shot()] } })
    await screen.findByText('shot.png')
    const read = vi.spyOn(FileReader.prototype, 'readAsDataURL').mockImplementation(function (this: FileReader) {
      queueMicrotask(() => this.onerror?.(new ProgressEvent('error') as ProgressEvent<FileReader>))
    })
    try {
      fireEvent.click(screen.getByRole('button', { name: 'Start dispatcher' }))
      await screen.findByText('could not read an image')
    } finally {
      read.mockRestore()
    }

    expect(submitDispatcherMock).not.toHaveBeenCalled()
    expect(screen.getByText('shot.png')).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Start dispatcher' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('names the probe error instead of "too old" when the host could not be checked', async () => {
    const o = structuredClone(optionsFixture)
    o.dispatch_attach = false
    o.dispatch_attach_error = 'exec: dispatch: not found'
    fetchDispatchOptionsMock.mockResolvedValue(o)
    render(<DispatchView runs={[]} />)
    await screen.findByLabelText('Repo')

    expect(screen.getByText("Couldn't check this host's dispatch for image support: exec: dispatch: not found")).toBeTruthy()
    expect(screen.queryByText(WORKER_HINT)).toBeNull()
  })

  it('shows the dispatcher hint when only the dispatcher lacks the capability', async () => {
    await renderAttach(true)
    fireEvent.click(screen.getByRole('button', { name: 'New dispatcher' }))
    expect(screen.getByText(DISPATCHER_HINT)).toBeTruthy()
  })
})
