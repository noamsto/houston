import { describe, expect, it } from 'vitest'
import type { Run } from '../api/runs'
import { activeTab, offeredTabs, terminalTarget } from './runTabs'

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'pane-1', agent: 'claude', state: 'idle',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: 1,
    ...p,
  } as Run
}

describe('offeredTabs', () => {
  const peerCaps = { terminal: true, chat: true, reply: false, kill: false }

  it('offers a peer run Chat, Media and Terminal from its forwarded caps, no tmux needed', () => {
    const peer = run({ host: 'b', caps: peerCaps })
    expect(offeredTabs(peer, 'dispatcher')).toEqual(['chat', 'media', 'terminal'])
  })

  it('offers a peer dispatcher its Crew tab in dispatcher mode only', () => {
    const peerDispatcher = run({ host: 'b', role: 'dispatcher', crew: { name: '1700-1' }, caps: peerCaps })
    expect(offeredTabs(peerDispatcher, 'dispatcher')).toEqual(['crew', 'chat', 'media', 'terminal'])
    expect(offeredTabs(peerDispatcher, 'tmux')).toEqual(['chat', 'media', 'terminal'])
  })

  it('offers a stale peer run (caps cleared) no Chat, Media or Terminal tab', () => {
    const stale = run({ host: 'b', stale: true, caps: { terminal: false, chat: false, reply: false, kill: false } })
    expect(offeredTabs(stale, 'dispatcher')).toEqual([])
  })

  it('offers Media from the chat cap, so no caps.chat means no Media', () => {
    expect(offeredTabs(run({ caps: { terminal: true, chat: true, reply: false, kill: false } }), null)).toEqual(['chat', 'media', 'terminal'])
    expect(offeredTabs(run({ caps: { terminal: true, chat: false, reply: false, kill: false } }), null)).toEqual(['terminal'])
  })

  it('still offers a local dispatcher its Crew tab', () => {
    const local = run({ role: 'dispatcher', crew: { name: '1700-1' } })
    expect(offeredTabs(local, 'dispatcher')).toEqual(['crew', 'terminal'])
  })
})

describe('terminalTarget', () => {
  it('is true for a local pane or a peer run, false for neither', () => {
    expect(terminalTarget(run({ tmux: { session: 's', window: 0, pane_id: '%1' } }))).toBe(true)
    expect(terminalTarget(run({ host: 'b' }))).toBe(true)
    expect(terminalTarget(run())).toBe(false)
  })
})

describe('activeTab: super agent', () => {
  const superRun = (caps: Run['caps']) => run({ role: 'dispatcher', crew: { name: 's1', super: true }, caps })

  it('opens on Chat whether or not chat is offered yet', () => {
    expect(activeTab(superRun({ terminal: true, chat: true, reply: false, kill: false }), 'dispatcher', undefined)).toBe('chat')
    expect(activeTab(superRun({ terminal: true, reply: false, kill: false }), 'dispatcher', undefined)).toBe('chat')
  })

  it('honours an explicit terminal tab', () => {
    expect(activeTab(superRun({ terminal: true, reply: false, kill: false }), 'dispatcher', 'terminal')).toBe('terminal')
  })

  it('honours an explicit crew tab', () => {
    const r = superRun({ terminal: true, chat: true, reply: false, kill: false })
    expect(activeTab(r, 'dispatcher', 'crew')).toBe('crew')
  })

  it('honours an explicit media tab when chat is offered', () => {
    expect(activeTab(superRun({ terminal: true, chat: true, reply: false, kill: false }), 'dispatcher', 'media')).toBe('media')
    // A chatless run degrades like the terminal case: Chat, not an empty gallery.
    expect(activeTab(superRun({ terminal: true, reply: false, kill: false }), 'dispatcher', 'media')).toBe('chat')
  })

  it('leaves an ordinary dispatcher on Crew', () => {
    const r = run({ role: 'dispatcher', crew: { name: '1700-1' }, caps: { terminal: true, chat: true, reply: false, kill: false } })
    expect(activeTab(r, 'dispatcher', undefined)).toBe('crew')
  })
})
