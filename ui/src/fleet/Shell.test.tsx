import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import { Shell } from './Shell'
import { installFakeEventSource } from '../testing/fakeEventSource'
import type { Run } from '../api/runs'

const now = 1_800_000_000_000 // fixed ms

vi.mock('../api/ops', () => ({
  fetchOps: () => Promise.resolve({ generated_at: 1, hosts: [], crews: [], policies: [] }),
}))
const modeRef = vi.hoisted(() => ({ value: 'dispatcher' as 'dispatcher' | 'tmux' }))
vi.mock('../hooks/useMode', () => ({ useMode: () => modeRef.value }))
// DispatchView is kept mounted like Fleet in both shells, so it
// fetches on mount — never a real fetch in tests.
vi.mock('../api/dispatch', () => ({
  fetchDispatchOptions: () => Promise.resolve({
    repos: [{ path: '/repo', name: 'repo', crews: ['1-1'] }],
    tiers: ['trivial', 'standard', 'deep'],
    efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    plans: ['required', 'provided'],
    engines: { claude: ['opus', 'sonnet', 'haiku', 'fable'] },
    engine_order: ['claude'],
  }),
  submitDispatch: vi.fn(),
}))
vi.mock('../api/hosts', () => ({ hostAPI: (_h: string | undefined, p: string) => `/api/${p}`, fetchHosts: () => Promise.resolve([]) }))

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'pane-1', agent: 'claude', state: 'running',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: Math.floor(now / 1000),
    ...p,
  } as Run
}

let mql: { matches: boolean; addEventListener: (type: string, h: (e: { matches: boolean }) => void) => void; removeEventListener: () => void }
let handler: ((e: { matches: boolean }) => void) | undefined
let originalMatchMedia: typeof window.matchMedia

function stubMatchMedia(matches: boolean): void {
  mql = {
    matches,
    addEventListener: (_type, h) => { handler = h },
    removeEventListener: () => {},
  }
  window.matchMedia = vi.fn(() => mql) as unknown as typeof window.matchMedia
}

function flip(matches: boolean): void {
  mql.matches = matches
  act(() => { handler?.({ matches }) })
}

afterEach(() => {
  cleanup()
  modeRef.value = 'dispatcher'
  window.location.hash = ''
  window.matchMedia = originalMatchMedia
  handler = undefined
})

describe('Shell layout selection', () => {
  it('renders MobileShell below the breakpoint', () => {
    originalMatchMedia = window.matchMedia
    stubMatchMedia(false)
    const events = installFakeEventSource()
    try {
      render(<Shell />)
      expect(screen.getByLabelText('sections')).toBeTruthy()
      expect(screen.queryByLabelText('console')).toBeNull()
    } finally {
      events.uninstall()
    }
  })

  it('offers Crew and Usage, and no retired Crews tab, in dispatcher mode', async () => {
    originalMatchMedia = window.matchMedia
    stubMatchMedia(false)
    const events = installFakeEventSource()
    try {
      render(<Shell />)
      const tabs = within(screen.getByLabelText('sections'))
      expect(await tabs.findByRole('button', { name: /usage/i })).toBeTruthy()
      expect(tabs.getByRole('button', { name: /^.?Crew$/ })).toBeTruthy()
      expect(tabs.queryByRole('button', { name: /crews/i })).toBeNull()
    } finally {
      events.uninstall()
    }
  })

  it('renders ConsoleShell at/above the breakpoint', () => {
    originalMatchMedia = window.matchMedia
    stubMatchMedia(true)
    const events = installFakeEventSource()
    try {
      render(<Shell />)
      expect(screen.getByLabelText('console')).toBeTruthy()
      expect(screen.queryByLabelText('sections')).toBeNull()
    } finally {
      events.uninstall()
    }
  })

  it('swaps layout on a breakpoint change without reopening the EventSource', () => {
    originalMatchMedia = window.matchMedia
    stubMatchMedia(false)
    const events = installFakeEventSource()
    try {
      render(<Shell />)
      const r = run({ id: 'a', repo: 'repo-a', branch: 'branch-a' })
      act(() => { events.instances[0].emit('snapshot', [r]) })

      flip(true)

      expect(screen.getByLabelText('console')).toBeTruthy()
      expect(screen.getByText('branch-a').closest('.run-card')).toBeTruthy()
      expect(events.instances.length).toBe(1)
      expect(events.instances[0].closed).toBe(false)
    } finally {
      events.uninstall()
    }
  })
})

describe('Shell super-first launch', () => {
  const sup = run({ id: 's', role: 'dispatcher', branch: 'main', crew: { name: '9-9', codename: 'nova', super: true }, caps: { terminal: true, reply: true, kill: true, chat: true } })
  const other = run({ id: 'o', role: 'dispatcher', branch: 'repo', crew: { name: '1-1', codename: 'ada' } })

  function mount(hash: string, matches = false) {
    window.location.hash = hash
    originalMatchMedia = window.matchMedia
    stubMatchMedia(matches)
    const events = installFakeEventSource()
    render(<Shell />)
    return events
  }

  it.each(['', '#/', '#/fleet'])('opens the super chat for a launch at %j', (hash) => {
    const events = mount(hash)
    act(() => { events.instances[0].emit('snapshot', [other, sup]) })
    expect(window.location.hash).toBe('#/fleet/s/chat')
    expect(screen.getByRole('tablist', { name: 'run tabs' })).toBeTruthy()
    events.uninstall()
  })

  it('keeps the Fleet list with no super run, in tmux mode, and for a deep link or another tab', () => {
    let events = mount('#/fleet')
    act(() => { events.instances[0].emit('snapshot', [other]) })
    expect(window.location.hash).toBe('#/fleet')
    events.uninstall()
    cleanup()

    modeRef.value = 'tmux'
    events = mount('#/fleet')
    act(() => { events.instances[0].emit('snapshot', [other, sup]) })
    expect(window.location.hash).toBe('#/fleet')
    events.uninstall()
    cleanup()

    modeRef.value = 'dispatcher'
    events = mount('#/fleet/o/chat')
    act(() => { events.instances[0].emit('snapshot', [other, sup]) })
    expect(window.location.hash).toBe('#/fleet/o/chat')
    events.uninstall()
    cleanup()

    events = mount('#/usage')
    act(() => { events.instances[0].emit('snapshot', [other, sup]) })
    expect(window.location.hash).toBe('#/usage')
    events.uninstall()
  })

  it('never yanks later: a super that appears after the first snapshot, or a layout flip', () => {
    const events = mount('#/fleet')
    act(() => { events.instances[0].emit('snapshot', [other]) })
    act(() => { events.instances[0].emit('snapshot', [other, sup]) })
    expect(window.location.hash).toBe('#/fleet')

    flip(true)
    flip(false)
    expect(window.location.hash).toBe('#/fleet')
    events.uninstall()
  })

  it('a layout flip after the decision does not redirect a desktop launch', () => {
    const events = mount('#/fleet', true)
    act(() => { events.instances[0].emit('snapshot', [other, sup]) })
    expect(window.location.hash).toBe('#/fleet')

    flip(false)
    expect(window.location.hash).toBe('#/fleet')
    events.uninstall()
  })
})
