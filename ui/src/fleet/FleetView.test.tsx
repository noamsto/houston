import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { FleetView } from './FleetView'
import { resetCrewReposCache } from './useCrewRepos'
import { fetchDispatchOptions } from '../api/dispatch'
import { COLLAPSE_OVER, MEMBER_CAP } from './fleetEntries'
import { needsYou } from './staleness'
import type { Run } from '../api/runs'
import { fetchMode, setSuperAgentNameForTest } from '../api/mode'

vi.mock('../api/dispatch', () => ({ fetchDispatchOptions: vi.fn() }))

const now = 1_800_000_000_000 // fixed ms
const nowSec = Math.floor(now / 1000)

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'pane-1', agent: 'claude', state: 'running',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: nowSec,
    ...p,
  } as Run
}

const runs = [
  run({ id: 'w1', project: 'houston', branch: 'w-one', role: 'worker', state: 'blocked' }),
  run({ id: 'o1', started_at: 3, project: 'other', branch: 'o-one' }),
  run({ id: 'd', started_at: 2, project: 'houston', branch: 'main', role: 'dispatcher' }),
  run({ id: 'w2', started_at: 1, project: 'houston', branch: 'w-two', role: 'worker' }),
]

beforeEach(() => {
  resetCrewReposCache()
  vi.mocked(fetchDispatchOptions).mockReset()
  vi.mocked(fetchDispatchOptions).mockResolvedValue({ repos: [] } as never)
})

afterEach(() => {
  cleanup()
  localStorage.clear()
  vi.unstubAllGlobals()
  setSuperAgentNameForTest(null)
})

function cardOrder(container: HTMLElement): string[] {
  return Array.from(container.querySelectorAll('.run-name')).map((e) => e.textContent ?? '')
}

describe('FleetView project grouping', () => {
  it('is flat by default with the project chip on every card and no headers', () => {
    const { container } = render(<FleetView runs={runs} connected now={now} mode="dispatcher" />)
    expect(container.querySelectorAll('.fleet-project-group').length).toBe(0)
    expect(Array.from(container.querySelectorAll('.run-project')).map((e) => e.textContent))
      .toEqual(['houston', 'other', 'houston', 'houston'])
    expect(cardOrder(container)).toEqual(['w-one', 'o-one', 'main', 'w-two'])
    expect(screen.getByRole('button', { name: 'Group by project' }).getAttribute('aria-pressed')).toBe('false')
  })

  it('groups plain runs by project, ranked within the group as in the flat list', () => {
    const { container } = render(<FleetView runs={runs} connected now={now} mode="dispatcher" />)
    fireEvent.click(screen.getByRole('button', { name: 'Group by project' }))

    const headers = Array.from(container.querySelectorAll('.fleet-project-group'))
    expect(headers[0].textContent).toContain('3')
    expect(headers[0].textContent).toContain('1 need you')
    expect(cardOrder(container)).toEqual(['w-one', 'main', 'w-two', 'o-one'])
  })

  it('groups by project with counts, attention and the dispatcher first', () => {
    const crew = { name: '1700000000-11' }
    const joined = [
      run({ id: 'w1', project: 'houston', branch: 'w-one', role: 'worker', state: 'blocked', crew }),
      run({ id: 'o1', started_at: 3, project: 'other', branch: 'o-one' }),
      run({ id: 'd', started_at: 2, project: 'houston', branch: 'main', role: 'dispatcher', crew }),
      run({ id: 'w2', started_at: 1, project: 'houston', branch: 'w-two', role: 'worker', crew }),
    ]
    const { container } = render(<FleetView runs={joined} connected now={now} mode="dispatcher" />)
    fireEvent.click(screen.getByRole('button', { name: 'Group by project' }))

    expect(screen.getByRole('button', { name: 'Group by project' }).getAttribute('aria-pressed')).toBe('true')
    const headers = Array.from(container.querySelectorAll('.fleet-project-group'))
    expect(headers.map((h) => h.querySelector('.fleet-project-name')?.textContent)).toEqual(['houston', 'other'])
    expect(headers[0].textContent).toContain('3')
    expect(headers[0].textContent).toContain('1 need you')
    expect(headers[1].textContent).not.toContain('need you')
    expect(cardOrder(container)).toEqual(['main', 'o-one'])
  })

  it('remembers the choice across a re-mount', () => {
    const first = render(<FleetView runs={runs} connected now={now} mode="dispatcher" />)
    fireEvent.click(screen.getByRole('button', { name: 'Group by project' }))
    first.unmount()

    const { container } = render(<FleetView runs={runs} connected now={now} mode="dispatcher" />)
    expect(container.querySelectorAll('.fleet-project-group').length).toBe(2)
  })
})

describe('FleetView attention filters', () => {
  const mixed = [
    run({ id: 'b-fresh', branch: 'blocked-fresh', state: 'blocked' }),
    run({ id: 'b-stale', branch: 'blocked-stale', state: 'blocked', updated_at: nowSec - 2 * 3600 }),
    run({ id: 's', branch: 'stuck-one', state: 'idle', attention: 'stuck', attention_note: 'no output for 20 min' }),
    run({ id: 'e', branch: 'ended-one', state: 'done' }),
  ]

  it('counts only fresh blocked runs in the header badge', () => {
    render(<FleetView runs={mixed} connected now={now} mode="dispatcher" />)
    expect(screen.getByRole('button', { name: '1 needs you' })).toBeTruthy()
  })

  it('offers Active, Needs you, Stuck, Done and All', () => {
    const { container } = render(<FleetView runs={mixed} connected now={now} mode="dispatcher" />)
    const nav = container.querySelector('.fleet-filters') as HTMLElement
    expect(Array.from(nav.querySelectorAll('button')).map((b) => b.textContent))
      .toEqual(['Active', 'Needs you', 'Stuck', 'Done', 'All', 'Group'])
    expect(within(nav).getByRole('button', { name: 'Group by project' })).toBeTruthy()
  })

  it('Stuck shows only the stuck card', () => {
    const { container } = render(<FleetView runs={mixed} connected now={now} mode="dispatcher" />)
    fireEvent.click(screen.getByRole('button', { name: 'Stuck' }))
    expect(cardOrder(container)).toEqual(['stuck-one'])
  })

  it('keeps a fresh ended run out of Active and in All', () => {
    const { container } = render(<FleetView runs={mixed} connected now={now} mode="dispatcher" />)
    expect(cardOrder(container)).not.toContain('ended-one')
    fireEvent.click(screen.getByRole('button', { name: 'All' }))
    expect(cardOrder(container)).toContain('ended-one')
  })
})

describe('FleetView standby dispatcher', () => {
  it('shows the standby chip and keeps the needs-you count at zero', () => {
    const standby = [run({ id: 'd', branch: 'main', role: 'dispatcher', state: 'idle', attention: 'standby' })]
    const { container } = render(<FleetView runs={standby} connected now={now} mode="dispatcher" />)
    expect(container.querySelector('.run-chip.standby')?.textContent).toBe('standby')
    expect(screen.queryByRole('button', { name: /needs you/ })).toBeNull()
    expect(cardOrder(container)).toEqual(['main'])
  })
})

describe('FleetView dispatcher mode', () => {
  const crew = { name: '1700000000-11' }
  const group = [
    run({ id: 'd', started_at: 2, project: 'houston', branch: 'main', role: 'dispatcher', state: 'idle', crew: { name: crew.name, codename: 'dispatcher' } }),
    run({ id: 'w1', started_at: 5, project: 'houston', branch: 'w-one', role: 'worker', state: 'blocked', crew: { ...crew, codename: 'blush', title: 'Fix the thing', tier: 'standard', model: 'sonnet' } }),
    run({ id: 'w2', started_at: 4, project: 'houston', branch: 'w-two', role: 'worker', crew: { ...crew, codename: 'amber' } }),
    run({ id: 'solo', started_at: 1, project: 'other', branch: 'o-one' }),
  ]

  function names(container: HTMLElement): string[] {
    return Array.from(container.querySelectorAll('.run-name')).map((e) => e.textContent ?? '')
  }

  it('nests the workers under the dispatcher card with the exact crew line and a need-you badge', () => {
    const { container } = render(<FleetView runs={group} connected now={now} mode="dispatcher" />)

    const card = container.querySelector('.fleet-group-card') as HTMLElement
    expect(card.classList.contains('needs-you')).toBe(true)
    expect(card.querySelector('.run-crew')?.textContent).toBe('2 workers · 1 need you')
    expect(card.querySelector('.fleet-group-badge')?.textContent).toBe('1 need you')
    expect(Array.from(card.querySelectorAll('.worker-row-codename')).map((e) => e.textContent)).toEqual(['blush', 'amber'])
    // Workers are rows, not top-level cards.
    expect(names(container)).toEqual(['main', 'o-one'])
    expect(card.querySelector('.run-card .worker-row')).toBeNull()
  })

  it('leaves the header badge at the flat needs-you count', () => {
    render(<FleetView runs={group} connected now={now} mode="dispatcher" />)
    expect(group.filter((r) => needsYou(r, now)).length).toBe(1)
    expect(screen.getByRole('button', { name: '1 needs you' })).toBeTruthy()
  })

  it('shows no badge and no need-you count while no worker needs you', () => {
    const quiet = group.map((r) => (r.id === 'w1' ? { ...r, state: 'running' as const } : r))
    const { container } = render(<FleetView runs={quiet} connected now={now} mode="dispatcher" />)
    expect(container.querySelector('.fleet-group-badge')).toBeNull()
    expect(container.querySelector('.fleet-group-card')?.classList.contains('needs-you')).toBe(false)
    expect(container.querySelector('.run-crew')?.textContent).toBe('2 workers')
  })

  it('counts the host header and project groups as head plus shown members', () => {
    const { container } = render(<FleetView runs={group} connected now={now} mode="dispatcher" />)
    expect(container.querySelector('.fleet-group')?.textContent).toContain('4')

    fireEvent.click(screen.getByRole('button', { name: 'Group by project' }))
    const headers = Array.from(container.querySelectorAll('.fleet-project-group'))
    expect(headers.map((h) => h.querySelector('.fleet-project-name')?.textContent)).toEqual(['houston', 'other'])
    expect(headers[0].textContent).toContain('3')
    expect(headers[0].textContent).toContain('1 need you')
    expect(headers[1].textContent).toContain('1')
  })

  it('counts only the members a filter shows, but keeps the head', () => {
    const { container } = render(<FleetView runs={group} connected now={now} mode="dispatcher" />)
    fireEvent.click(screen.getByRole('button', { name: 'Needs you' }))
    expect(container.querySelector('.fleet-group')?.textContent).toContain('2')
    expect(container.querySelectorAll('.worker-row').length).toBe(1)
    expect(names(container)).toEqual(['main'])
  })

  it('opens a worker from its row and not from its PR link', () => {
    const onOpen = vi.fn()
    const withPR = group.map((r) => (r.id === 'w2' ? { ...r, pr: { number: '7', url: 'https://example.com/pull/7' } } : r))
    const { container } = render(<FleetView runs={withPR} connected now={now} mode="dispatcher" onOpen={onOpen} />)

    const link = container.querySelector('a.run-chip.pr') as HTMLAnchorElement
    expect(link.closest('button')).toBeNull()
    expect(link.href).toBe('https://example.com/pull/7')
    link.addEventListener('click', (e) => e.preventDefault())
    fireEvent.click(link)
    expect(onOpen).not.toHaveBeenCalled()

    fireEvent.click(within(container).getByText('amber').closest('button') as HTMLElement)
    expect(onOpen).toHaveBeenCalledTimes(1)
    expect(onOpen.mock.calls[0][0].id).toBe('w2')
  })

  describe('collapse', () => {
    const many = (n: number) => [
      run({ id: 'd', started_at: 100, role: 'dispatcher', project: 'p', branch: 'main', crew: { name: crew.name } }),
      ...Array.from({ length: n }, (_, i) =>
        run({ id: `w${i}`, started_at: 50 - i, role: 'worker', project: 'p', branch: `b${i}`, crew: { ...crew, codename: `cn${i}` } }),
      ),
    ]

    it('renders every row up to COLLAPSE_OVER', () => {
      const { container } = render(<FleetView runs={many(COLLAPSE_OVER)} connected now={now} mode="dispatcher" />)
      expect(container.querySelectorAll('.worker-row').length).toBe(COLLAPSE_OVER)
      expect(screen.queryByRole('button', { name: /^Show/ })).toBeNull()
    })

    it('renders only MEMBER_CAP rows past it, and toggles the rest', () => {
      const n = COLLAPSE_OVER + 3
      const { container } = render(<FleetView runs={many(n)} connected now={now} mode="dispatcher" />)
      expect(container.querySelectorAll('.worker-row').length).toBe(MEMBER_CAP)
      expect(screen.queryByText('cn' + MEMBER_CAP)).toBeNull()

      fireEvent.click(screen.getByRole('button', { name: `Show ${n - MEMBER_CAP} more` }))
      expect(container.querySelectorAll('.worker-row').length).toBe(n)
      expect(screen.getByText('cn' + MEMBER_CAP)).toBeTruthy()

      fireEvent.click(screen.getByRole('button', { name: 'Show less' }))
      expect(container.querySelectorAll('.worker-row').length).toBe(MEMBER_CAP)
    })
  })

  describe('crew without a dispatcher', () => {
    const orphans = [
      run({ id: 'a', project: 'repo', role: 'worker', branch: 'wa', state: 'blocked', attention: 'needs-you', crew: { name: '1700000000-11-extra-long-id', codename: 'one' } }),
      run({ id: 'b', project: 'repo', role: 'worker', branch: 'wb', crew: { name: '1700000000-11-extra-long-id', codename: 'two' } }),
    ]

    it('renders a header with the short id, counts and a Dispatch here link for a resolvable repo', async () => {
      vi.mocked(fetchDispatchOptions).mockResolvedValue({
        repos: [{ name: 'repo', path: '/g/repo', home: ['1700000000-11-extra-long-id'] }],
      } as never)
      const { container } = render(<FleetView runs={orphans} connected now={now} mode="dispatcher" />)
      await act(async () => {})

      const head = container.querySelector('.fleet-group-head') as HTMLElement
      const id = head.querySelector('.fleet-group-id') as HTMLElement
      expect(id.textContent).toBe('1700000000…')
      expect(id.title).toBe('1700000000-11-extra-long-id')
      expect(head.querySelector('.fleet-group-repo')?.textContent).toBe('repo')
      expect(head.querySelector('.fleet-group-counts')?.textContent).toBe('1 working · 1 needs you')
      const link = within(head).getByRole('link', { name: 'Dispatch here' }) as HTMLAnchorElement
      expect(link.getAttribute('href')).toBe('#/dispatch?repo=%2Fg%2Frepo&crew=1700000000-11-extra-long-id')
      expect(container.querySelectorAll('.worker-row').length).toBe(2)
    })

    it('omits the link when the repo does not resolve', async () => {
      const { container } = render(<FleetView runs={orphans} connected now={now} mode="dispatcher" />)
      await act(async () => {})

      expect(container.querySelector('.fleet-group-repo')?.textContent).toBe('repo')
      expect(screen.queryByRole('link', { name: 'Dispatch here' })).toBeNull()
    })
  })
})

describe('FleetView tmux mode', () => {
  const crew = { name: '1700000000-11' }
  const crewed = [
    run({ id: 'd', started_at: 2, project: 'houston', branch: 'main', role: 'dispatcher', crew: { name: crew.name } }),
    run({ id: 'w1', started_at: 5, project: 'houston', branch: 'w-one', role: 'worker', state: 'blocked', crew }),
  ]

  it.each(['tmux', null] as const)('renders the flat list with workers as top-level cards in mode %s', (mode) => {
    const { container } = render(<FleetView runs={crewed} connected now={now} mode={mode} />)

    expect(container.querySelector('.fleet-group-card')).toBeNull()
    expect(container.querySelector('.worker-row')).toBeNull()
    expect(container.querySelector('.run-crew')).toBeNull()
    expect(Array.from(container.querySelectorAll('.run-name')).map((e) => e.textContent)).toEqual(['w-one', 'main'])
    expect(container.querySelectorAll('.run-card').length).toBe(2)
    expect(fetchDispatchOptions).not.toHaveBeenCalled()
  })
})

describe('FleetView peer runs', () => {
  const peerCrew = { name: '1700000000-11' }
  const peerRuns = (stale: boolean) => [
    run({ id: 'l1', branch: 'local-one', project: 'houston' }),
    run({ id: 'b:d', host: 'b', started_at: 2, project: 'houston', branch: 'main', role: 'dispatcher', state: 'idle', crew: peerCrew, caps: { terminal: false, reply: false, kill: false }, stale }),
    run({ id: 'b:w', host: 'b', started_at: 1, project: 'houston', branch: 'peer-w', role: 'worker', state: 'blocked', crew: peerCrew, caps: { terminal: false, reply: false, kill: false }, stale }),
    run({ id: 'b:p', host: 'b', project: 'other', branch: 'peer-solo', caps: { terminal: false, reply: false, kill: false }, stale }),
  ]

  it('renders a host group for the peer whose card carries the host chip', () => {
    const { container } = render(<FleetView runs={peerRuns(false)} connected now={now} mode="dispatcher" />)
    const heads = Array.from(container.querySelectorAll('.fleet-group')).map((e) => e.firstElementChild?.textContent)
    expect([...heads].sort()).toEqual(['b', 'local'])
    const card = Array.from(container.querySelectorAll('.run-card')).find((c) => c.textContent?.includes('peer-solo'))
    expect(Array.from(card!.querySelectorAll('.run-chip')).map((c) => c.textContent)).toContain('b')
    expect(container.querySelector('.run-card .run-chip.host')?.textContent).toBe('b')
  })

  it('counts a reachable peer blocked worker', () => {
    const { container } = render(<FleetView runs={peerRuns(false)} connected now={now} mode="dispatcher" />)
    expect(screen.getByRole('button', { name: '1 needs you' })).toBeTruthy()
    expect(container.querySelector('.fleet-group-badge')?.textContent).toBe('1 need you')
    expect(container.querySelector('.worker-row')?.classList.contains('muted')).toBe(false)
  })

  it('does not count the same worker while the peer is stale, and mutes its row', () => {
    const { container } = render(<FleetView runs={peerRuns(true)} connected now={now} mode="dispatcher" />)
    expect(screen.queryByRole('button', { name: /^\d+ needs you$/ })).toBeNull()
    expect(container.querySelector('.fleet-group-badge')).toBeNull()
    expect(container.querySelector('.worker-row')?.classList.contains('muted')).toBe(true)
  })

  it('keeps counting a local transport-stale blocked run', () => {
    render(<FleetView runs={[run({ id: 'l', state: 'blocked', stale: true })]} connected now={now} mode="dispatcher" />)
    expect(screen.getByRole('button', { name: '1 needs you' })).toBeTruthy()
  })
})

describe('FleetView All history cap', () => {
  const many = [
    run({ id: 'live', branch: 'live-one' }),
    run({ id: 'stuck', branch: 'stuck-one', state: 'failed', attention: 'stuck' }),
    ...Array.from({ length: 40 }, (_, i) => run({ id: `e${i}`, branch: `ended-${i}`, state: 'done', started_at: 100 - i })),
  ]

  it('lists 30 ended runs, then reveals the rest with Show more; header keeps the full count', () => {
    const { container } = render(<FleetView runs={many} connected now={now} mode="dispatcher" />)
    fireEvent.click(screen.getByRole('button', { name: 'All' }))
    expect(container.querySelectorAll('.run-card').length).toBe(32)
    expect(container.querySelector('.fleet-group')?.textContent).toContain('42')
    fireEvent.click(screen.getByRole('button', { name: 'Show 10 more' }))
    expect(container.querySelectorAll('.run-card').length).toBe(42)
    expect(screen.queryByRole('button', { name: /Show \d+ more/ })).toBeNull()
  })
})

describe('FleetView crew view notice', () => {
  it('shows unique dispatcher view notices', () => {
    render(
      <FleetView
        runs={[
          run({ id: 'd1', role: 'dispatcher', crew: { name: 'a', view_notice: 'crew view unavailable' } }),
          run({ id: 'd2', role: 'dispatcher', crew: { name: 'b', view_notice: 'crew view unavailable' } }),
        ]}
        connected
        now={now}
        mode={null}
      />,
    )
    expect(screen.getAllByText('crew view unavailable')).toHaveLength(1)
  })
})

  describe('FleetView stuck badge', () => {
    const blockedRun = run({ id: 'b', state: 'blocked' })
    const stuckRun = run({ id: 's', state: 'idle', attention: 'stuck' })
    const show = (rs: Run[]) => {
      render(<FleetView runs={rs} connected  now={now} mode="dispatcher" />)
      return document.body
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

describe('FleetView super agent', () => {
  const superRuns = [
    run({ id: 'S', started_at: 1, project: 'noamsto', branch: 'main', role: 'dispatcher', state: 'idle', crew: { name: 's1', super: true } }),
    run({ id: 'w1', started_at: 5, project: 'houston', branch: 'feat/a', role: 'worker', crew: { name: 's1', codename: 'moss' } }),
    run({ id: 'w2', started_at: 4, project: 'dispatcher', role: 'worker', crew: { name: 's1', codename: 'coral' } }),
    run({ id: 'D', started_at: 9, project: 'houston', branch: 'dmain', role: 'dispatcher', crew: { name: 'd1' } }),
    run({ id: 'dw', started_at: 8, project: 'houston', branch: 'dw-one', role: 'worker', state: 'blocked', crew: { name: 'd1' } }),
  ]

  function expectSuperFirst(container: HTMLElement) {
    const card = container.querySelector('.fleet-group-card') as HTMLElement
    expect(card.querySelector('.run-super')?.textContent).toBe('Super')
    expect(Array.from(card.querySelectorAll('.worker-row-project')).map((e) => e.textContent).sort())
      .toEqual(['dispatcher', 'houston'])
    const pinned = container.querySelector('.fleet-pinned') as HTMLElement
    expect(pinned.contains(card)).toBe(true)
    const header = container.querySelector('.fleet-group') as HTMLElement
    expect(pinned.compareDocumentPosition(header) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  }

  it('pins the super group above the local host section with every member repo chip', () => {
    const { container } = render(<FleetView runs={superRuns} connected now={now} mode="dispatcher" />)
    expectSuperFirst(container)
  })

  it('keeps the super group first when grouping by project', () => {
    localStorage.setItem('houston-fleet-group-by-project', 'true')
    const { container } = render(<FleetView runs={superRuns} connected now={now} mode="dispatcher" />)
    expectSuperFirst(container)
  })

  it('shows the name the server serves once /api/mode resolves', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({
      ok: true, status: 200, json: () => Promise.resolve({ mode: 'dispatcher', super_name: 'Nova' }),
    } as Response)))
    const { container } = render(<FleetView runs={superRuns} connected now={now} mode="dispatcher" />)
    expect(container.querySelector('.run-super')?.textContent).toBe('Super')

    await act(async () => {
      await fetchMode()
    })

    expect(container.querySelector('.run-super')?.textContent).toBe('Nova')
  })
})
