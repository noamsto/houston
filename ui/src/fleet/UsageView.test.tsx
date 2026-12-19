import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/react'
import type { Ops } from '../api/ops'
import { UsageBody, UsageView } from './UsageView'

vi.mock('../api/ops', () => ({ fetchOps: vi.fn() }))
import { fetchOps } from '../api/ops'

afterEach(cleanup)

const nowSec = 1_800_000_000

const ops: Ops = {
  generated_at: nowSec,
  usage: {
    fetched_at: nowSec - 120,
    engines: [
      { name: 'codex', enabled: false, known: false, windows: [] },
      {
        name: 'claude', enabled: true, known: true,
        windows: [
          { key: '5h', used_pct: 28, resets_at: nowSec + 3600, ahead_pts: 12 },
          { key: '7d', used_pct: 29, resets_at: nowSec + 4 * 86400, ahead_pts: -1 },
        ],
      },
      {
        name: 'cursor', enabled: true, known: true, plan: 'Premium', limit_reached: 'plan usage at 100%', limit_resets_at: nowSec + 7200,
        windows: [{ key: '7d', used_pct: 100, resets_at: nowSec + 7200, ahead_pts: 27, verdict: 'binding window; prefer a cheaper burn class or rotate engines' }],
      },
      {
        name: 'pi', enabled: true, known: true,
        windows: [{ key: 'month', used_pct: 70.1, resets_at: nowSec + 86400, ahead_pts: 23 }],
        spend: {
          spend_usd: 35.04, target_usd: 50, target_source: 'key_limit', key_limit_usd: 50, key_limit_left_usd: 14.96,
          elapsed_pct: 46.7, projected_usd: 75.02, projection: 'pi projected $75.02 at month end, over the $50.00 monthly target',
        },
      },
    ],
  },
  capacity: {
    slot_budget: 16, slot_weight: 8, slot_free: 8, load1: 1.87, cores: 32, load_over: false,
    local_models: [{ id: 'lemonade/Qwen4', max_concurrent: 1, in_use: 0 }],
    gates: [{ engine: 'claude', in_budget: true, limit_reached: false, hot_windows: [] }],
  },
  hosts: [{ name: 'mbp', online: false, error: 'ssh: connect' }, { name: 'nas', online: null }],
  crews: [],
  policies: [],
}

function card(name: string): HTMLElement {
  return screen.getByRole('region', { name })
}

describe('UsageBody', () => {
  it('shows a loading line for a section not read yet while another renders', () => {
    render(<UsageBody ops={ops} nowSec={nowSec} loaded={new Set(['capacity'])} />)
    expect(screen.getByText('Reading quota…')).toBeTruthy()
    expect(screen.queryByText('Reading capacity…')).toBeNull()
    expect(screen.getByRole('heading', { name: 'Capacity' })).toBeTruthy()
  })

  it('shows every window with crew\'s used %, burn pace and reset, enabled engines first', () => {
    render(<UsageBody ops={ops} nowSec={nowSec} />)
    const names = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
    expect(names).toEqual(['claude', 'cursorPremium', 'pi', 'codex', 'Capacity'])

    const claude = within(card('claude'))
    expect(claude.getByText('can dispatch')).toBeTruthy()
    expect(claude.getByText('burn 12 ahead')).toBeTruthy()
    expect(claude.getByText('burn 1 behind')).toBeTruthy()
    expect(claude.getByText('resets in 1h')).toBeTruthy()
    expect(claude.getByRole('img', { name: '5h: 28% used' })).toBeTruthy()
    // No state colour or even-burn tick until crew states them.
    expect(card('claude').querySelector('.ops-bar-target')).toBeNull()
    expect(card('claude').querySelector('.ops-bar')?.className).toBe('ops-bar')
  })

  it('flags a limit with when it lifts and crew\'s verdict verbatim', () => {
    render(<UsageBody ops={ops} nowSec={nowSec} />)
    const cursor = within(card('cursor'))
    expect(cursor.getByText('limit reached')).toBeTruthy()
    expect(cursor.getByText('plan usage at 100% · back in 2h')).toBeTruthy()
    expect(cursor.getByText('binding window; prefer a cheaper burn class or rotate engines')).toBeTruthy()
  })

  it('shows pi\'s month as crew states it: spend, target, month elapsed, projection', () => {
    render(<UsageBody ops={ops} nowSec={nowSec} />)
    const pi = within(card('pi'))
    expect(pi.getByText('$35.04 spent this month')).toBeTruthy()
    expect(pi.getByText('target $50.00 · from the key limit')).toBeTruthy()
    expect(pi.getByText('46.7% of the month elapsed')).toBeTruthy()
    expect(pi.getByText('pi projected $75.02 at month end, over the $50.00 monthly target')).toBeTruthy()
    expect(pi.getByRole('img', { name: 'month: 70.1% used' })).toBeTruthy()
    // crew's capacity read names no gate for pi, so houston claims no verdict.
    expect(card('pi').querySelector('.ops-verdict')).toBeNull()
  })

  it('collapses a disabled engine and lists capacity and hosts', () => {
    render(<UsageBody ops={ops} nowSec={nowSec} />)
    expect(within(card('codex')).getByText('disabled')).toBeTruthy()
    expect(card('codex').querySelector('.ops-bar')).toBeNull()
    const cap = within(card('capacity'))
    expect(cap.getByText('8 of 16 in use · 8 free')).toBeTruthy()
    expect(cap.getByText('Qwen4')).toBeTruthy()
    expect(cap.getByText('unreachable')).toBeTruthy()
    expect(cap.getByText('not probed')).toBeTruthy()
  })

  it('keeps the other sections when one crew read failed', () => {
    render(<UsageBody ops={{ ...ops, usage: undefined, usage_error: 'budget unavailable' }} nowSec={nowSec} />)
    expect(screen.getByRole('alert').textContent).toBe('Quota: budget unavailable')
    expect(card('capacity')).toBeTruthy()
  })
})

describe('UsageView', () => {
  it('reads ops while active and says how old the quota is', async () => {
    vi.mocked(fetchOps).mockResolvedValue(ops)
    vi.spyOn(Date, 'now').mockReturnValue(nowSec * 1000)
    render(<UsageView active />)
    expect(await screen.findByText('quota read 2m ago')).toBeTruthy()
    vi.restoreAllMocks()
  })

  it('reads nothing while inactive', () => {
    vi.mocked(fetchOps).mockClear()
    render(<UsageView active={false} />)
    expect(fetchOps).not.toHaveBeenCalled()
  })

  it('shows the error when the first read fails', async () => {
    vi.mocked(fetchOps).mockRejectedValue(new Error('fetchOps: 503 crew is not available'))
    render(<UsageView active />)
    expect(await screen.findByText('fetchOps: 503 crew is not available')).toBeTruthy()
  })
})
