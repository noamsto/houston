import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { ConsoleShell } from './ConsoleShell'
import { fetchDispatchOptions } from '../api/dispatch'
import { fetchOps } from '../api/ops'
import type { Run } from '../api/runs'
import { dictation, resetDictationForTest } from '../components/dictation'
import { memoryBackend, pendingClips, resetPendingClipsForTest, setPendingClipsBackendForTest } from '../components/pendingClips'

const now = 1_800_000_000_000 // fixed ms
const nowSec = Math.floor(now / 1000)

vi.mock('../api/ops', () => ({
  fetchOps: vi.fn(() => Promise.resolve({ generated_at: 1, hosts: [], crews: [], policies: [] })),
}))
vi.mock('../hooks/usePaneSocket', () => ({
  usePaneSocket: () => ({ connected: true, sendInput: vi.fn(), sendScroll: vi.fn(), sendResize: vi.fn() }),
}))
// DispatchView is kept mounted inside the Crew section, so it fetches on every
// render of this shell — never a real fetch in tests.
vi.mock('../api/dispatch', () => ({
  NEW_CREW: 'new',
  fetchDispatchOptions: vi.fn(() => Promise.resolve({
    repos: [{ path: '/repo', name: 'repo', crews: ['1-1'] }],
    tiers: ['trivial', 'standard', 'deep'],
    efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    plans: ['required', 'provided'],
    engines: { claude: ['opus', 'sonnet', 'haiku', 'fable'] },
    engine_order: ['claude'],
    tier_models: { claude: { trivial: 'haiku', standard: 'sonnet', deep: 'opus' } },
  })),
  submitDispatch: vi.fn(),
}))
vi.mock('../api/hosts', () => ({ hostAPI: (_h: string | undefined, p: string) => `/api/${p}`, fetchHosts: () => Promise.resolve([]) }))
// A capture stopped here posts its clip through the real client; nothing in this file wants a request.
vi.mock('../api/transcribe', () => ({
  fetchTranscribeEnabled: () => Promise.resolve(false),
  transcribeClip: vi.fn(() => new Promise(() => {})),
}))

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'pane-1', agent: 'claude', state: 'running',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: nowSec,
    ...p,
  } as Run
}

function cardFor(container: HTMLElement, label: string): HTMLElement {
  return within(container).getByText(label).closest('.run-card') as HTMLElement
}

afterEach(() => {
  // The store keeps a capture alive across unmounts by design, so a leftover one would leak into the next test.
  resetDictationForTest()
  cleanup()
  localStorage.clear()
  vi.unstubAllGlobals()
  window.location.hash = ''
})

describe('ConsoleShell layout', () => {
  it('renders the three regions and an empty detail state with an empty hash', () => {
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="dispatcher" />)
    expect(screen.getByLabelText('rail')).toBeTruthy()
    expect(screen.getByLabelText('list')).toBeTruthy()
    const detail = screen.getByLabelText('detail')
    expect(within(detail).getByText('Select a run')).toBeTruthy()
  })

  it('preselects a run from the hash and marks its card selected', () => {
    window.location.hash = '#/fleet/b'
    const runs = [
      run({ id: 'a', repo: 'repo-a', branch: 'branch-a' }),
      run({ id: 'b', repo: 'repo-b', branch: 'branch-b' }),
    ]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const detail = screen.getByLabelText('detail')
    expect(within(detail).getByText('branch-b')).toBeTruthy()

    const list = screen.getByLabelText('fleet list')
    expect(cardFor(list, 'branch-b').getAttribute('aria-current')).toBe('true')
  })

  it('clicking a card writes the hash and the detail follows on hashchange', () => {
    const runs = [
      run({ id: 'a', repo: 'repo-a', branch: 'branch-a' }),
      run({ id: 'b', repo: 'repo-b', branch: 'branch-b' }),
    ]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const list = screen.getByLabelText('fleet list')
    fireEvent.click(cardFor(list, 'branch-a'))
    expect(window.location.hash).toBe('#/fleet/a')

    act(() => { window.dispatchEvent(new HashChangeEvent('hashchange')) })

    const detail = screen.getByLabelText('detail')
    expect(within(detail).getByText('branch-a')).toBeTruthy()
    expect(cardFor(list, 'branch-a').getAttribute('aria-current')).toBe('true')
    expect(cardFor(list, 'branch-b').getAttribute('aria-current')).toBeNull()
  })

  it('shows global rail counts over all runs', () => {
    const runs = [
      run({ id: 'fresh-blocked', state: 'blocked' }),
      run({ id: 'stale-blocked', state: 'blocked', updated_at: nowSec - 2 * 3600 }),
      run({ id: 'stale-done', state: 'done', updated_at: nowSec - 2 * 3600 }),
      run({ id: 'running', state: 'running' }),
    ]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const rail = screen.getByLabelText('rail')
    expect(within(rail).getByRole('button', { name: '1 needs you' })).toBeTruthy()
    expect(within(rail).getByRole('button', { name: /^Active/ }).querySelector('.console-count')?.textContent).toBe('3')
    expect(within(rail).getByRole('button', { name: /^Needs you/ }).querySelector('.console-count')?.textContent).toBe('2')
    expect(within(rail).getByRole('button', { name: /^All/ }).querySelector('.console-count')?.textContent).toBe('4')
  })

  it('shows the standby chip and counts a standby dispatcher only under Active', () => {
    const runs = [run({ id: 'd', role: 'dispatcher', state: 'idle', attention: 'standby' })]
    const { container } = render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)
    const rail = screen.getByLabelText('rail')
    expect(within(rail).queryByRole('button', { name: /needs you/ })).toBeNull()
    expect(within(rail).getByRole('button', { name: /^Active/ }).querySelector('.console-count')?.textContent).toBe('1')
    expect(within(rail).getByRole('button', { name: /^Needs you/ }).querySelector('.console-count')?.textContent).toBe('0')
    expect(container.querySelector('.run-chip.standby')?.textContent).toBe('standby')
  })

  it('shows Stuck and Done rail entries with their counts', () => {
    const runs = [
      run({ id: 'stuck-a', attention: 'stuck' }),
      run({ id: 'stuck-b', attention: 'stuck', updated_at: nowSec - 2 * 3600 }),
      run({ id: 'done-a', state: 'done', attention: 'done' }),
      run({ id: 'ended', state: 'done' }),
    ]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const rail = screen.getByLabelText('rail')
    expect(within(rail).getByRole('button', { name: /^Stuck/ }).querySelector('.console-count')?.textContent).toBe('2')
    expect(within(rail).getByRole('button', { name: /^Done/ }).querySelector('.console-count')?.textContent).toBe('1')

    fireEvent.click(within(rail).getByRole('button', { name: /^Stuck/ }))
    const list = screen.getByLabelText('fleet list')
    expect(within(list).getByRole('heading', { name: 'Stuck' })).toBeTruthy()
  })

  it('drops a crew from the rail once its only run has aged into history', () => {
    const runs = [
      run({
        id: 'dead',
        role: 'worker',
        crew: { name: 'DEAD' },
        state: 'review',
        updated_at: nowSec - 7 * 24 * 3600,
        caps: { terminal: false, reply: true, kill: false },
      }),
      run({ id: 'live', role: 'worker', crew: { name: 'LIVE' } }),
    ]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const rail = screen.getByLabelText('rail')
    expect(within(rail).queryByTitle('DEAD')).toBeNull()
    expect(within(rail).getByTitle('LIVE')).toBeTruthy()
    expect(within(rail).getByRole('button', { name: /^Active/ }).querySelector('.console-count')?.textContent).toBe('1')
  })

  it('counts only non-history runs as rail members, and lists a crew whose only fresh run is a blocked history run', () => {
    const runs = [
      run({ id: 'a', role: 'worker', crew: { name: 'A' } }),
      run({ id: 'a-h', role: 'worker', state: 'done', crew: { name: 'A', history: true } }),
      run({ id: 'b-h', role: 'worker', state: 'blocked', attention: 'needs-you', crew: { name: 'B', history: true } }),
    ]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const rail = screen.getByLabelText('rail')
    expect(within(rail).getByTitle('A').querySelector('.console-count')?.textContent).toBe('1')
    expect(within(rail).getByTitle('B').querySelector('.console-count')?.textContent).toBe('0 · 1 blocked')
  })

  it('narrows the fleet list to one crew and shows a clearable "N of M" chip', () => {
    const runs = [
      run({ id: 'x1', role: 'worker', crew: { name: 'X' }, repo: 'r-x1', branch: 'b-x1' }),
      run({ id: 'y1', role: 'worker', crew: { name: 'Y' }, repo: 'r-y1', branch: 'b-y1' }),
      run({ id: 'y2', role: 'worker', crew: { name: 'Y' }, repo: 'r-y2', branch: 'b-y2' }),
      run({ id: 'n1', repo: 'r-n1', branch: 'b-n1' }),
    ]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const rail = screen.getByLabelText('rail')
    fireEvent.click(within(rail).getByTitle('X'))

    const list = screen.getByLabelText('fleet list')
    expect(within(list).getByText('b-x1')).toBeTruthy()
    expect(within(list).queryByText('b-y1')).toBeNull()
    expect(within(list).queryByText('b-y2')).toBeNull()
    expect(within(list).queryByText('b-n1')).toBeNull()
    expect(within(list).getByText('1 of 4')).toBeTruthy()
    expect(within(list).getByRole('button', { name: 'Clear crew filter' })).toBeTruthy()
    expect(within(rail).getByRole('button', { name: /^Active/ }).querySelector('.console-count')?.textContent).toBe('4')

    fireEvent.click(within(list).getByRole('button', { name: 'Clear crew filter' }))
    expect(within(list).getByText('b-x1')).toBeTruthy()
    expect(within(list).getByText('b-y1')).toBeTruthy()
    expect(within(list).getByText('b-y2')).toBeTruthy()
    expect(within(list).getByText('b-n1')).toBeTruthy()
    expect(within(list).queryByText(/ of /)).toBeNull()
  })

  it('invariant: the needs-you badge always clears the crew filter, so stale-blocked runs are never hidden behind it', () => {
    const runs = [
      run({ id: 'x1', role: 'worker', crew: { name: 'X' }, branch: 'x1', state: 'running' }),
      run({ id: 'y-fresh', role: 'worker', crew: { name: 'Y' }, branch: 'y-fresh', state: 'blocked' }),
      run({ id: 'y-stale', role: 'worker', crew: { name: 'Y' }, branch: 'y-stale', state: 'blocked', updated_at: nowSec - 2 * 3600 }),
      run({ id: 'n-stale', state: 'blocked', updated_at: nowSec - 2 * 3600 }),
    ]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const rail = screen.getByLabelText('rail')
    const list = screen.getByLabelText('fleet list')

    fireEvent.click(within(rail).getByTitle('X'))
    // Proves the crew filter is on and would hide the blocked runs.
    expect(within(list).getByText('x1')).toBeTruthy()
    expect(within(list).queryByText('y-fresh')).toBeNull()
    expect(within(list).queryByText('y-stale')).toBeNull()
    expect(within(list).queryByText('n-stale')).toBeNull()

    fireEvent.click(within(rail).getByRole('button', { name: '1 needs you' }))
    expect(within(list).queryByText('x1')).toBeNull()
    expect(within(list).getByText('y-fresh')).toBeTruthy()
    expect(within(list).getByText('y-stale')).toBeTruthy()
    expect(within(list).getByText('n-stale')).toBeTruthy()
    expect(within(list).queryByText(/ of /)).toBeNull()
    expect(within(list).queryByRole('button', { name: 'Clear crew filter' })).toBeNull()
  })

  it('switches the list column between Fleet, Crew and Usage', async () => {
    const runs = [run({ id: 'a' })]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const rail = screen.getByLabelText('rail')

    fireEvent.click(within(rail).getByRole('button', { name: 'Usage' }))
    expect(screen.getByRole('heading', { level: 1, name: 'Usage' })).toBeTruthy()
    expect(screen.queryByRole('heading', { level: 1, name: 'Active' })).toBeNull()

    fireEvent.click(within(rail).getByRole('button', { name: 'Crew' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Crew' })).toBeTruthy()

    fireEvent.click(within(rail).getByRole('button', { name: /^Active/ }))
    expect(screen.getByRole('heading', { level: 1, name: 'Active' })).toBeTruthy()
  })

  it('opens the Crew section on its hand-dispatch page for a dispatch link', async () => {
    window.location.hash = '#/dispatch?repo=%2Frepo&crew=new'
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="dispatcher" />)

    const rail = screen.getByLabelText('rail')
    expect(within(rail).getByRole('button', { name: 'Crew' }).getAttribute('aria-pressed')).toBe('true')
    expect(await screen.findByLabelText('Title')).toBeTruthy()
  })

  it('switches to Crew when the hash becomes a dispatch link', () => {
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="dispatcher" />)
    const rail = screen.getByLabelText('rail')
    expect(within(rail).getByRole('button', { name: 'Crew' }).getAttribute('aria-pressed')).toBe('false')

    // happy-dom fires hashchange itself on a changing hash assignment.
    act(() => { window.location.hash = '#/dispatch?repo=%2Frepo' })

    expect(within(rail).getByRole('button', { name: 'Crew' }).getAttribute('aria-pressed')).toBe('true')
  })
})

describe('ConsoleShell project grouping', () => {
  const runs = [
    run({ id: 'w1', project: 'houston', branch: 'w-one', role: 'worker', state: 'blocked', crew: { name: 'X' } }),
    run({ id: 'o1', project: 'other', branch: 'o-one' }),
    run({ id: 'd', project: 'houston', branch: 'main', role: 'dispatcher', crew: { name: 'X' } }),
    run({ id: 'w2', project: 'houston', branch: 'w-two', role: 'worker', crew: { name: 'Y' } }),
  ]

  it('shows the project chip in the default flat list', () => {
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)
    const list = screen.getByLabelText('fleet list')
    expect(list.querySelectorAll('.fleet-project-group').length).toBe(0)
    expect(cardFor(list, 'main').querySelector('.run-project')?.textContent).toBe('houston')
    expect(cardFor(list, 'o-one').querySelector('.run-project')?.textContent).toBe('other')
  })

  it('nests the workers under their dispatcher and under a header when no dispatcher owns the crew', () => {
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)
    const list = screen.getByLabelText('fleet list')

    const card = cardFor(list, 'main').closest('.fleet-group-card') as HTMLElement
    expect(within(card).getByText('w-one').closest('.worker-row')).toBeTruthy()
    expect(within(card).queryByText('w-two')).toBeNull()
    const orphan = within(list).getByText('w-two').closest('.fleet-group-card') as HTMLElement
    expect(orphan.querySelector('.fleet-group-id')?.textContent).toBe('Y')
  })

  it('groups by project with counts and dispatcher before its workers', () => {
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)
    const list = screen.getByLabelText('fleet list')
    fireEvent.click(within(list).getByRole('button', { name: 'Group by project' }))

    const headers = Array.from(list.querySelectorAll('.fleet-project-group'))
    expect(headers.map((h) => h.querySelector('.fleet-project-name')?.textContent)).toEqual(['houston', 'other'])
    expect(headers[0].textContent).toContain('3')
    expect(headers[0].textContent).toContain('1 need you')
    const names = Array.from(list.querySelectorAll('.run-name, .worker-row-title')).map((e) => e.textContent)
    expect(names).toEqual(['main', 'w-one', 'w-two', 'o-one'])
  })

  it('narrows to a crew while keeping its dispatcher card as the container', () => {
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)
    fireEvent.click(within(screen.getByLabelText('rail')).getByTitle('X'))
    const list = screen.getByLabelText('fleet list')
    expect(within(list).queryByText('w-two')).toBeNull()
    expect(within(list).queryByText('o-one')).toBeNull()
    expect(within(list).getByText('w-one').closest('.fleet-group-card')).toBe(cardFor(list, 'main').closest('.fleet-group-card'))
    expect(cardFor(list, 'main').querySelector('.run-crew')?.textContent).toBe('1 worker · 1 need you')
    expect(within(list).getByText('2 of 4')).toBeTruthy()
  })

  it('keeps the pinned super agent above a crew narrowing and counts it', () => {
    const superRuns = [
      run({ id: 'S', role: 'dispatcher', state: 'idle', repo: 'r-s', branch: 'b-super', crew: { name: 's1', super: true } }),
      run({ id: 'sw', role: 'worker', repo: 'r-sw', branch: 'b-sw', crew: { name: 's1' } }),
      run({ id: 'x1', role: 'worker', crew: { name: 'X' }, repo: 'r-x1', branch: 'b-x1' }),
      run({ id: 'y1', role: 'worker', crew: { name: 'Y' }, repo: 'r-y1', branch: 'b-y1' }),
    ]
    render(<ConsoleShell runs={superRuns} connected hasSnapshot now={now} mode="dispatcher" />)
    fireEvent.click(within(screen.getByLabelText('rail')).getByTitle('X'))
    const list = screen.getByLabelText('fleet list')
    expect(list.querySelector('.fleet-pinned .run-super')).toBeTruthy()
    expect(within(list).queryByText('b-y1')).toBeNull()
    expect(within(list).getByText('3 of 4')).toBeTruthy()
  })

  it('shows the pinned super agent, not the empty state, when narrowed to the super crew', () => {
    const superRuns = [
      run({ id: 'S', role: 'dispatcher', state: 'idle', repo: 'r-s', branch: 'b-super', crew: { name: 's1', super: true } }),
      run({ id: 'sw', role: 'worker', repo: 'r-sw', branch: 'b-sw', crew: { name: 's1' } }),
      run({ id: 'x1', role: 'worker', crew: { name: 'X' }, repo: 'r-x1', branch: 'b-x1' }),
    ]
    render(<ConsoleShell runs={superRuns} connected hasSnapshot now={now} mode="dispatcher" />)
    fireEvent.click(within(screen.getByLabelText('rail')).getByTitle('s1'))
    const list = screen.getByLabelText('fleet list')
    expect(list.querySelector('.fleet-pinned .run-super')).toBeTruthy()
    expect(screen.queryByText(/No runs match/)).toBeNull()
  })

  it('counts workers only in the rail crews list, keeping the blocked count', () => {
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)
    const rail = screen.getByLabelText('rail')
    expect(within(rail).getByTitle('X').querySelector('.console-count')?.textContent).toBe('1 · 1 blocked')
    expect(within(rail).getByTitle('Y').querySelector('.console-count')?.textContent).toBe('1')
  })

  it('renders the flat list in tmux mode', () => {
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="tmux" />)
    const list = screen.getByLabelText('fleet list')
    expect(list.querySelector('.fleet-group-card')).toBeNull()
    expect(list.querySelectorAll('.run-card').length).toBe(4)
  })
})

describe('ConsoleShell tab routes', () => {
  const runs = [run({ id: 'b', repo: 'repo-b', branch: 'branch-b' })]

  it('keeps the detail pane when a rail filter is chosen', () => {
    window.location.hash = '#/fleet/b'
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    fireEvent.click(within(screen.getByLabelText('rail')).getByRole('button', { name: /^All/ }))

    expect(window.location.hash).toBe('#/fleet/b')
    expect(within(screen.getByLabelText('detail')).getByText('branch-b')).toBeTruthy()
  })

  it('switches the list to Usage while the detail stays open', () => {
    window.location.hash = '#/fleet/b'
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)

    const usageButton = within(screen.getByLabelText('rail')).getByRole('button', { name: 'Usage' })
    fireEvent.click(usageButton)

    expect(usageButton.getAttribute('aria-pressed')).toBe('true')
    expect(within(screen.getByLabelText('detail')).getByText('branch-b')).toBeTruthy()
  })

  it('the detail back button returns to the current section', () => {
    window.location.hash = '#/fleet/b'
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)
    fireEvent.click(within(screen.getByLabelText('rail')).getByRole('button', { name: 'Usage' }))

    fireEvent.click(
      within(screen.getByLabelText('detail').querySelector<HTMLElement>('.run-detail-header')!).getByRole('button', {
        name: 'Back to Usage',
      }),
    )

    expect(window.location.hash).toBe('#/usage')
  })

  it.each(['#/crews', '#/workspace'])('has no retired view in the rail and lands %s on Fleet', (hash) => {
    window.location.hash = hash
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="dispatcher" />)

    expect(within(screen.getByLabelText('rail')).queryByRole('button', { name: 'Crews' })).toBeNull()
    expect(within(screen.getByLabelText('rail')).queryByRole('button', { name: 'Workspace' })).toBeNull()
    expect(window.location.hash).toBe('#/fleet')
    expect(screen.getByLabelText('fleet list').hasAttribute('hidden')).toBe(false)
  })
})

describe('ConsoleShell modes', () => {
  beforeEach(() => {
    vi.mocked(fetchDispatchOptions).mockClear()
  })

  it('tmux mode has no Views and never loads dispatch options or ops', async () => {
    vi.mocked(fetchOps).mockClear()
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="tmux" />)
    await act(async () => {})

    const rail = within(screen.getByLabelText('rail'))
    expect(rail.queryByRole('heading', { name: 'Views' })).toBeNull()
    expect(rail.queryByRole('button', { name: 'Crew' })).toBeNull()
    expect(rail.queryByRole('button', { name: 'Usage' })).toBeNull()
    expect(rail.getByRole('button', { name: /^Active/ })).toBeTruthy()
    expect(fetchDispatchOptions).not.toHaveBeenCalled()
    expect(fetchOps).not.toHaveBeenCalled()
  })

  it.each(['#/dispatch', '#/dispatch?repo=/r&crew=new', '#/crew', '#/usage'])('tmux mode redirects %s to Fleet', (hash) => {
    window.location.hash = hash
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="tmux" />)

    expect(window.location.hash).toBe('#/fleet')
    expect(screen.getByLabelText('fleet list').hasAttribute('hidden')).toBe(false)
    expect(screen.queryByLabelText('Title')).toBeNull()
  })

  it.each(['#/crews', '#/dispatch?repo=/r&crew=new'])('tmux mode sends a later hashchange to %s back to Fleet', async (hash) => {
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="tmux" />)

    await act(async () => {
      window.location.hash = hash
      window.dispatchEvent(new HashChangeEvent('hashchange'))
    })

    expect(window.location.hash).toBe('#/fleet')
    expect(screen.getByLabelText('fleet list').hasAttribute('hidden')).toBe(false)
  })

  it('an unknown mode rewrites #/crews to Fleet at once and loads no dispatch options', () => {
    window.location.hash = '#/crews'
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode={null} />)
    expect(window.location.hash).toBe('#/fleet')
    expect(fetchDispatchOptions).not.toHaveBeenCalled()
  })

  it('dispatcher mode stays on #/dispatch', () => {
    window.location.hash = '#/dispatch'
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="dispatcher" />)

    expect(window.location.hash).toBe('#/dispatch')
  })
})

describe('ConsoleShell crew view notice', () => {
  it('shows a dispatcher crew view notice above the fleet list', () => {
    const runs = [run({ id: 'd', role: 'dispatcher', branch: 'main', crew: { name: 'c', view_notice: 'crew is too old' } })]
    render(<ConsoleShell runs={runs} connected hasSnapshot now={now} mode="dispatcher" />)
    const list = screen.getByLabelText('fleet list')
    expect(within(list).getByRole('status').textContent).toBe('crew is too old')
  })
})

  describe('ConsoleShell stuck badge', () => {
    const blockedRun = run({ id: 'b', state: 'blocked' })
    const stuckRun = run({ id: 's', state: 'idle', attention: 'stuck' })
    const show = (rs: Run[]) => {
      render(<ConsoleShell runs={rs} connected hasSnapshot now={now} mode="dispatcher" />)
      return screen.getByLabelText('rail')
    }

    it('shows only a stuck badge, never all quiet, when only stuck runs exist', () => {
      const s = show([stuckRun])
      expect(within(s).getByRole('button', { name: '1 stuck' })).toBeTruthy()
      expect(within(s).queryByText('all quiet')).toBeNull()
      expect(within(s).queryByRole('button', { name: /needs you/ })).toBeNull()
    })

    it('shows both badges and keeps the needs-you count', () => {
      const s = show([blockedRun, stuckRun])
      expect(within(s).getByRole('button', { name: '1 needs you' })).toBeTruthy()
      expect(within(s).getByRole('button', { name: '1 stuck' })).toBeTruthy()
    })

    it('shows all quiet when neither exists', () => {
      const s = show([run({ id: 'r' })])
      expect(within(s).getByText('all quiet')).toBeTruthy()
      expect(within(s).queryByRole('button', { name: /stuck/ })).toBeNull()
    })

    it('selects the Stuck filter when the stuck badge is clicked', () => {
      const s = show([stuckRun, run({ id: 'r2', branch: 'plain' })])
      fireEvent.click(within(s).getByRole('button', { name: '1 stuck' }))
      expect(screen.getAllByRole('button', { name: /^Stuck/, pressed: true }).length).toBe(1)
    })
  })

describe('ConsoleShell dictation elsewhere', () => {
  // A recorder that hands over one chunk on stop, so the store's clip path runs end to end.
  function stubRecorder() {
    vi.stubGlobal('navigator', {
      ...navigator,
      mediaDevices: { getUserMedia: vi.fn(() => Promise.resolve({ getTracks: () => [{ stop: vi.fn() }] })) },
    })
    vi.stubGlobal('MediaRecorder', class {
      static isTypeSupported = () => true
      mimeType = 'audio/webm'
      ondataavailable: ((e: { data: Blob }) => void) | null = null
      onstop: (() => void) | null = null
      start() {}
      stop() {
        this.ondataavailable?.({ data: new Blob(['audio']) })
        this.onstop?.()
      }
    })
  }

  it('names a live capture started on a run in the rail, and stops it from there', async () => {
    stubRecorder()
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="dispatcher" />)
    // A handle nobody subscribed: no composer on this view holds the capture.
    const handle = { key: 'chat:x', sink: { onTranscript() {}, onError() {} } }
    await act(async () => {
      dictation.start(handle, { label: 'houston/main', capture: 'clip' })
    })

    // No run open: the detail cell is the empty state and no composer exists, so the rail says it.
    const note = within(screen.getByLabelText('rail')).getByText(/Recording for houston\/main/)
    expect(note.closest('.console-dictation')).toBeTruthy()
    expect(within(screen.getByLabelText('detail')).getByText('Select a run')).toBeTruthy()

    await act(async () => {
      fireEvent.click(screen.getByTitle('Stop the recording for houston/main'))
    })

    expect(dictation.getSnapshot().recording).toBeNull()
    expect(screen.queryByText(/Recording for/)).toBeNull()
    expect(screen.queryByTitle('Stop the recording for houston/main')).toBeNull()
  })

  it('keeps the note on a run detail whose tab mounts no composer, and yields it to its owner', async () => {
    stubRecorder()
    window.location.hash = '#/fleet/r'
    const bare = run({ id: 'r', state: 'idle', caps: { terminal: false, reply: false, kill: false, chat: false } })
    render(<ConsoleShell runs={[bare]} connected hasSnapshot now={now} mode="dispatcher" />)
    // A handle nobody subscribed: no composer on this view holds the capture.
    const handle = { key: 'chat:r', sink: { onTranscript() {}, onError() {} } }
    await act(async () => {
      dictation.start(handle, { label: 'houston/main', capture: 'clip' })
    })

    // The status card holds no composer, so the rail keeps the only Stop there is.
    expect(document.querySelector('.run-detail .run-status-card')).toBeTruthy()
    const rail = () => within(screen.getByLabelText('rail'))
    expect(rail().getByText(/Recording for houston\/main/).closest('.console-dictation')).toBeTruthy()
    expect(rail().getByTitle('Stop the recording for houston/main')).toBeTruthy()

    // A composer mounting for that key names the capture itself, so the note yields.
    let unsubscribe: () => void = () => {}
    act(() => {
      unsubscribe = dictation.subscribe({ key: 'chat:r', sink: { onTranscript() {}, onError() {} } })
    })
    expect(rail().queryByText(/Recording for/)).toBeNull()
    expect(rail().queryByTitle('Stop the recording for houston/main')).toBeNull()

    // Its composer goes away again: the capture is still live and the rail speaks for it.
    act(() => unsubscribe())
    expect(rail().getByText(/Recording for houston\/main/).closest('.console-dictation')).toBeTruthy()
  })
})

describe('ConsoleShell saved dictation', () => {
  beforeEach(() => {
    setPendingClipsBackendForTest(memoryBackend())
  })
  afterEach(() => {
    resetPendingClipsForTest()
  })

  // The clips go in through the engine's own backend, so the rail gets them from its snapshot.
  async function saveClips(count: number) {
    await act(async () => {
      for (let i = 0; i < count; i += 1) {
        await pendingClips.save({ key: 'chat:A', label: 'houston/main', blob: new Blob(['audio'], { type: 'audio/webm' }) })
      }
    })
  }

  it('shows a saved clip with Retry and Discard in the rail, and Discard clears it', async () => {
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="dispatcher" />)
    await saveClips(1)

    const rail = within(screen.getByLabelText('rail'))
    expect(rail.getByText('Saved offline — will send when back online').closest('.console-dictation')).toBeTruthy()
    expect(rail.getByLabelText('Saved dictation for houston/main')).toBeTruthy()
    expect(rail.getByRole('button', { name: 'Retry' })).toBeTruthy()

    await act(async () => {
      fireEvent.click(rail.getByRole('button', { name: 'Discard' }))
    })

    expect(rail.queryByText('Saved offline — will send when back online')).toBeNull()
    expect(pendingClips.clips()).toEqual([])
  })

  it('shows the cap notice and clears it on Dismiss', async () => {
    // Saved before the rail mounts, so its activation is what prunes them and sets the notice.
    await saveClips(11)
    render(<ConsoleShell runs={[]} connected hasSnapshot now={now} mode="dispatcher" />)
    await act(async () => {})

    const rail = within(screen.getByLabelText('rail'))
    expect(rail.getByText('Saved clips were cleared — a day old or storage full')).toBeTruthy()

    await act(async () => {
      fireEvent.click(rail.getByRole('button', { name: 'Dismiss' }))
    })

    expect(rail.queryByText('Saved clips were cleared — a day old or storage full')).toBeNull()
    expect(dictation.getSnapshot().pendingNotice).toBeNull()
  })
})
