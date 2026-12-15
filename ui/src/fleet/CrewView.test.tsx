import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { Ops } from '../api/ops'
import type { Run } from '../api/runs'
import { fetchOps } from '../api/ops'
import { CrewView } from './CrewView'

vi.mock('../api/ops', () => ({ fetchOps: vi.fn() }))
// DispatchView stays mounted under the Crew view; never a real fetch in tests.
vi.mock('../api/dispatch', () => ({
  NEW_CREW: 'new',
  fetchDispatchOptions: vi.fn(() => new Promise(() => {})),
  submitDispatch: vi.fn(),
}))
vi.mock('../api/hosts', () => ({ hostAPI: (_h: string | undefined, p: string) => `/api/${p}`, fetchHosts: () => Promise.resolve([]) }))

afterEach(() => {
  cleanup()
  window.location.hash = ''
})

const nowSec = Math.floor(Date.now() / 1000)

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'r', agent: 'claude', state: 'running',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: nowSec,
    ...p,
  } as Run
}

const runs = [
  run({ id: 'd', role: 'dispatcher', state: 'idle', attention: 'standby', project: 'houston', crew: { name: '1796128187-2191556', super: true } }),
  run({ id: 'w1', role: 'worker', project: 'houston', issue: { id: '498', title: 'replace the Dispatch tab' }, crew: { name: '1796128187-2191556', codename: 'slate', model: 'opus', tier: 'deep' } }),
  run({ id: 'w2', role: 'worker', state: 'blocked', attention: 'needs-you', branch: 'fix/x', crew: { name: '1796128187-2191556', codename: 'iris' } }),
]

const ops: Ops = {
  generated_at: nowSec,
  hosts: [],
  settings: { dispatcher_agent: 'claude', model: 'opus', effort: 'high', auto_compact: 400_000, engines: { claude: true, codex: false } },
  crews: [{
    crew: '1796128187-2191556',
    queue: [1, 2, 3, 4, 5].map((n) => ({ id: `q${n}`, title: `queued ${n}`, after: n === 1 ? ['498'] : [] })),
    holds: [{ id: 'h1', title: 'held task', engine: 'claude', window: '5h', resets_at: nowSec + 3600 }],
  }],
  policies: [{ project: 'houston', policies: [{ name: 'merge-on-green', kind: 'text', text: 'merge green PRs' }] }],
}

describe('CrewView', () => {
  it('lists the crew\'s workers needs-you first, its holds and the queue, and opens a run', async () => {
    vi.mocked(fetchOps).mockResolvedValue(ops)
    const onOpen = vi.fn()
    render(<CrewView runs={runs} active onOpen={onOpen} />)

    const card = within(screen.getByRole('region', { name: 'crew 1796128187-2191556' }))
    expect(card.getByRole('heading', { level: 2 }).textContent).toContain('super crew')
    const workers = card.getAllByRole('button').filter((b) => b.classList.contains('ops-worker'))
    expect(workers.map((b) => b.querySelector('.ops-worker-title')?.textContent)).toEqual(['iris · fix/x', 'slate · #498 replace the Dispatch tab'])
    expect(await card.findByText('held · waiting on claude 5h, resets in 1h')).toBeTruthy()

    fireEvent.click(workers[0])
    expect(onOpen).toHaveBeenCalledWith('w2')
    fireEvent.click(card.getByRole('button', { name: 'dispatcher standing by' }))
    expect(onOpen).toHaveBeenCalledWith('d')

    const queue = within(screen.getByRole('region', { name: 'queue 1796128187-2191556' }))
    expect(queue.getByText('after 498')).toBeTruthy()
    expect(queue.queryByText('queued 4')).toBeNull()
    fireEvent.click(queue.getByRole('button', { name: '2 more' }))
    expect(queue.getByText('queued 5')).toBeTruthy()
  })

  it('shows the run settings and standing policies, with hand dispatch a link away', async () => {
    vi.mocked(fetchOps).mockResolvedValue(ops)
    render(<CrewView runs={runs} active onOpen={vi.fn()} />)

    const rules = within(screen.getByRole('region', { name: 'rules and settings' }))
    expect(await rules.findByText('claude · opus · high')).toBeTruthy()
    expect(rules.getByText('400k tokens')).toBeTruthy()
    expect(rules.getByText('claude')).toBeTruthy()
    expect(rules.getByText('codex')).toBeTruthy()
    expect(rules.getByText('merge-on-green')).toBeTruthy()
    expect(rules.getByRole('link', { name: 'Dispatch by hand…' }).getAttribute('href')).toBe('#/dispatch')
  })

  it('swaps to the hand-dispatch page on #/dispatch and reads no ops there', () => {
    vi.mocked(fetchOps).mockClear()
    window.location.hash = '#/dispatch'
    render(<CrewView runs={runs} active onOpen={vi.fn()} />)

    expect(screen.getByRole('heading', { level: 1, name: 'Dispatch by hand' })).toBeTruthy()
    expect(screen.queryByRole('heading', { level: 1, name: 'Crew' })).toBeNull()
    expect(fetchOps).not.toHaveBeenCalled()
  })

  it('keeps the roster when the ops read fails, and says so', async () => {
    vi.mocked(fetchOps).mockRejectedValue(new Error('fetchOps: 503 crew is not available'))
    render(<CrewView runs={runs} active onOpen={vi.fn()} />)

    expect((await screen.findByRole('alert')).textContent).toBe('fetchOps: 503 crew is not available')
    expect(screen.getByRole('region', { name: 'crew 1796128187-2191556' })).toBeTruthy()
  })

  it('says when no dispatcher runs here', () => {
    vi.mocked(fetchOps).mockResolvedValue({ ...ops, crews: [] })
    render(<CrewView runs={[]} active onOpen={vi.fn()} />)
    expect(screen.getByText('No dispatcher is running here.')).toBeTruthy()
  })
})
