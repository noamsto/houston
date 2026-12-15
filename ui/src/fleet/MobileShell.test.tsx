import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { MobileShell } from './MobileShell'
import { fetchDispatchOptions } from '../api/dispatch'
import { fetchOps } from '../api/ops'
import type { Run } from '../api/runs'
import { installFakeHistory, settle, type FakeHistory } from '../testing/fakeHistory'
import { openRun } from './nav'
import { dictation, resetDictationForTest } from '../components/dictation'
import { memoryBackend, pendingClips, resetPendingClipsForTest, setPendingClipsBackendForTest } from '../components/pendingClips'

vi.mock('../api/ops', () => ({
  fetchOps: vi.fn(() => Promise.resolve({ generated_at: 1, hosts: [], crews: [], policies: [] })),
}))
// DispatchView is kept mounted inside the Crew tab, so it fetches as soon as
// MobileShell renders — never a real fetch in tests.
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

function fakeVisualViewport(height: number) {
  const listeners = new Set<() => void>()
  const vv = {
    height,
    offsetTop: 0,
    scale: 1,
    addEventListener: (_t: string, fn: () => void) => listeners.add(fn),
    removeEventListener: (_t: string, fn: () => void) => listeners.delete(fn),
    emit: () => listeners.forEach((fn) => fn()),
  }
  vi.stubGlobal('visualViewport', vv)
  return vv
}

afterEach(() => {
  // The store keeps a capture alive across unmounts by design, so a leftover one would leak into the next test.
  resetDictationForTest()
  cleanup()
  vi.unstubAllGlobals()
  window.location.hash = ''
})

function sectionTab(name: RegExp): HTMLElement {
  return within(screen.getByRole('navigation', { name: 'sections' })).getByRole('button', { name })
}

describe('MobileShell on-screen keyboard', () => {
  it('shortens the shell above the keyboard and yields the tab bar, then restores', () => {
    const vv = fakeVisualViewport(window.innerHeight)
    const { container } = render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    const shell = container.querySelector('.shell') as HTMLElement
    expect(shell.classList.contains('keyboard-open')).toBe(false)
    expect(shell.style.bottom).toBe('')

    act(() => {
      vv.height = window.innerHeight - 300
      vv.emit()
    })
    expect(shell.classList.contains('keyboard-open')).toBe(true)
    expect(shell.style.bottom).toBe('300px')

    act(() => {
      vv.height = window.innerHeight
      vv.emit()
    })
    expect(shell.classList.contains('keyboard-open')).toBe(false)
    expect(shell.style.bottom).toBe('')
  })
})

describe('MobileShell composer focus', () => {
  function renderChat(coarse: boolean) {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: coarse && q === '(pointer: coarse)', addEventListener() {}, removeEventListener() {} }))
    const { container } = render(
      <MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />,
    )
    const shell = container.querySelector('.shell') as HTMLElement
    const field = document.createElement('textarea')
    const composer = document.createElement('div')
    composer.className = 'composer'
    composer.append(field)
    document.body.append(composer)
    return { shell, field, composer }
  }

  it('drops the tab bar on composer focus with a zero inset, and restores it on blur', () => {
    fakeVisualViewport(window.innerHeight)
    const { shell, field, composer } = renderChat(true)
    expect(shell.classList.contains('keyboard-open')).toBe(false)
    act(() => field.focus())
    expect(shell.classList.contains('keyboard-open')).toBe(true)
    expect(shell.style.bottom).toBe('')
    act(() => field.blur())
    expect(shell.classList.contains('keyboard-open')).toBe(false)
    composer.remove()
  })

  it('clears when the focused composer is removed without a blur event', () => {
    fakeVisualViewport(window.innerHeight)
    const { shell, field, composer } = renderChat(true)
    act(() => field.focus())
    expect(shell.classList.contains('keyboard-open')).toBe(true)
    act(() => {
      composer.remove()
      fireEvent.pointerDown(document.body)
    })
    expect(shell.classList.contains('keyboard-open')).toBe(false)
  })

  it('leaves the tab bar alone on a fine pointer', () => {
    fakeVisualViewport(window.innerHeight)
    const { shell, field, composer } = renderChat(false)
    act(() => field.focus())
    expect(shell.classList.contains('keyboard-open')).toBe(false)
    composer.remove()
  })
})

describe('MobileShell tabs', () => {
  it('bars Fleet, Crew and Usage in dispatcher mode', () => {
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    const labels = within(screen.getByRole('navigation', { name: 'sections' })).getAllByRole('button').map((b) => b.textContent)
    expect(labels).toEqual(['Fleet', 'Crew', 'Usage'])
  })

  it('shows the Crew view on the Crew tab and reads ops only while it is on screen', async () => {
    vi.mocked(fetchOps).mockClear()
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    expect(fetchOps).not.toHaveBeenCalled()

    fireEvent.click(sectionTab(/crew/i))

    expect(await screen.findByRole('heading', { name: 'Crew' })).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Dispatch by hand…' }).getAttribute('href')).toBe('#/dispatch')
    expect(fetchOps).toHaveBeenCalledTimes(1)
  })

  it('opens the Crew tab on its hand-dispatch page for a dispatch link', async () => {
    window.location.hash = '#/dispatch?repo=%2Frepo&crew=new'
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)

    expect(sectionTab(/crew/i).getAttribute('aria-current')).toBe('true')
    expect(await screen.findByLabelText('Title')).toBeTruthy()
  })

  it('switches to Crew when the hash becomes a dispatch link', () => {
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    expect(sectionTab(/crew/i).getAttribute('aria-current')).toBeNull()

    // happy-dom fires hashchange itself on a changing hash assignment.
    act(() => { window.location.hash = '#/dispatch?repo=%2Frepo' })

    expect(sectionTab(/crew/i).getAttribute('aria-current')).toBe('true')
  })

  it('keeps a half-typed task across a switch to Fleet and back', async () => {
    window.location.hash = '#/dispatch'
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    fireEvent.change(await screen.findByLabelText('Task'), { target: { value: 'half a thought' } })

    fireEvent.click(sectionTab(/fleet/i))
    act(() => { window.location.hash = '#/dispatch' })

    expect((screen.getByLabelText('Task') as HTMLTextAreaElement).value).toBe('half a thought')
  })

  it('leaves hand dispatch for the Crew view by Back or by re-tapping Crew', async () => {
    window.location.hash = '#/dispatch'
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    await screen.findByLabelText('Title')

    fireEvent.click(screen.getByRole('button', { name: 'Back to Crew' }))
    expect(window.location.hash).toBe('#/crew')
    expect(await screen.findByRole('heading', { name: 'Crew' })).toBeTruthy()

    act(() => { window.location.hash = '#/dispatch' })
    fireEvent.click(sectionTab(/crew/i))
    expect(window.location.hash).toBe('#/crew')
  })

  it('follows Back to the empty hash and returns to Fleet', () => {
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    fireEvent.click(sectionTab(/usage/i))
    act(() => { window.dispatchEvent(new HashChangeEvent('hashchange')) })
    expect(window.location.hash).toBe('#/usage')

    act(() => { window.location.hash = '' })

    expect(sectionTab(/fleet/i).getAttribute('aria-current')).toBe('true')
  })

  it('restores the tab from the hash on load', () => {
    window.location.hash = '#/usage'
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)

    expect(sectionTab(/usage/i).getAttribute('aria-current')).toBe('true')
  })

  it('keeps the prior tab under a run detail and Back returns to it', () => {
    window.location.hash = '#/usage'
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)

    act(() => { window.location.hash = '#/fleet/gone/activity' })
    // The bar belongs to the run while a detail is open; the tab underneath is the one Back names.
    expect(screen.queryByRole('navigation', { name: 'sections' })).toBeNull()
    expect(document.querySelector('.run-tabs-back')?.getAttribute('aria-label')).toBe('Back to Usage')

    fireEvent.click(screen.getAllByRole('button', { name: 'Back to Usage' })[0])
    expect(window.location.hash).toBe('#/usage')
  })
})

describe('MobileShell modes', () => {
  beforeEach(() => {
    vi.mocked(fetchDispatchOptions).mockClear()
    vi.mocked(fetchOps).mockClear()
  })

  it.each(['#/crews', '#/workspace'])('dispatcher mode lands the retired %s on Fleet', (hash) => {
    window.location.hash = hash
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)

    expect(window.location.hash).toBe('#/fleet')
    expect(sectionTab(/fleet/i).getAttribute('aria-current')).toBe('true')
  })

  it('tmux mode has only Fleet, no tab bar, and never loads dispatch options or ops', async () => {
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="tmux" />)
    await act(async () => {})

    expect(screen.queryByRole('navigation', { name: 'sections' })).toBeNull()
    expect(fetchDispatchOptions).not.toHaveBeenCalled()
    expect(fetchOps).not.toHaveBeenCalled()
  })

  it.each(['#/dispatch', '#/dispatch?repo=/r&crew=new', '#/crew', '#/usage', '#/workspace'])('tmux mode redirects %s to Fleet', (hash) => {
    window.location.hash = hash
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="tmux" />)

    expect(window.location.hash).toBe('#/fleet')
    expect(screen.queryByLabelText('Title')).toBeNull()
  })

  it.each(['#/crews', '#/dispatch?repo=/r&crew=new', '#/usage'])('tmux mode sends a later hashchange to %s back to Fleet', async (hash) => {
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="tmux" />)

    await act(async () => {
      window.location.hash = hash
      window.dispatchEvent(new HashChangeEvent('hashchange'))
    })

    expect(window.location.hash).toBe('#/fleet')
  })

  it('an unknown mode rewrites #/crews to Fleet at once and loads no dispatch options', () => {
    window.location.hash = '#/crews'
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode={null} />)
    expect(window.location.hash).toBe('#/fleet')
    expect(fetchDispatchOptions).not.toHaveBeenCalled()
  })

  it('dispatcher mode stays on #/dispatch', () => {
    window.location.hash = '#/dispatch'
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)

    expect(window.location.hash).toBe('#/dispatch')
  })
})

describe('MobileShell fleet entries', () => {
  const nowSec = 1_800_000_000
  const base = { agent: 'claude', activity: {}, tokens: { input: 0, output: 0 }, caps: { terminal: true, reply: true, kill: true }, updated_at: nowSec }
  const runs = [
    { ...base, id: 'd', state: 'idle', role: 'dispatcher', branch: 'main', crew: { name: '1-1' } },
    { ...base, id: 'w', state: 'blocked', role: 'worker', branch: 'w-one', crew: { name: '1-1', codename: 'blush' } },
  ] as Run[]

  it('passes the mode down: dispatcher mode nests the worker, tmux mode lists it flat', () => {
    const { container, rerender } = render(<MobileShell runs={runs} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)
    expect(container.querySelectorAll('.fleet-group-card .worker-row').length).toBe(1)
    expect(container.querySelectorAll('.run-card').length).toBe(1)

    rerender(<MobileShell runs={runs} connected hasSnapshot now={nowSec * 1000} mode="tmux" />)
    expect(container.querySelector('.fleet-group-card')).toBeNull()
    expect(container.querySelectorAll('.run-card').length).toBe(2)
  })

  it('opens a worker row by writing its run hash', () => {
    const { container } = render(<MobileShell runs={runs} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)
    fireEvent.click(container.querySelector('.worker-row-main') as HTMLElement)
    expect(window.location.hash).toBe('#/fleet/w')
  })
})

describe('MobileShell run tabs', () => {
  const nowSec = 1_800_000_000
  const run = {
    id: 'r', agent: 'claude', state: 'idle', branch: 'b', activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true, chat: true }, updated_at: nowSec,
  } as Run
  const bar = () => screen.getByRole('tablist', { name: 'run tabs' })

  it('swaps the shell tabs for the run tabs while a run is open, and back', () => {
    window.location.hash = '#/fleet/r/chat'
    const { container } = render(<MobileShell runs={[run]} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)

    expect(within(bar()).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Chat', 'Media', 'Terminal'])
    expect(within(bar()).getByRole('tab', { name: /chat/i }).getAttribute('aria-selected')).toBe('true')
    expect(screen.queryByRole('navigation', { name: 'sections' })).toBeNull()
    expect(container.querySelector('.run-detail-tabs')).toBeNull()

    fireEvent.click(within(bar()).getByRole('tab', { name: /terminal/i }))
    expect(window.location.hash).toBe('#/fleet/r/terminal')

    act(() => { window.location.hash = '#/fleet' })
    expect(screen.queryByRole('tablist', { name: 'run tabs' })).toBeNull()
    expect(screen.getByRole('navigation', { name: 'sections' })).toBeTruthy()
  })

  it('opens the Media tab from the bar and routes to #/fleet/<id>/media', () => {
    // The gallery fetches on mount; a relative URL under happy-dom aborts at
    // teardown, so answer it with an empty listing.
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({
      ok: true, status: 200, json: async () => ({ media: [] }), text: async () => '',
    } as Response)))
    window.location.hash = '#/fleet/r/chat'
    const { container } = render(<MobileShell runs={[run]} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)

    fireEvent.click(within(bar()).getByRole('tab', { name: /media/i }))
    expect(window.location.hash).toBe('#/fleet/r/media')
    expect(within(bar()).getByRole('tab', { name: /media/i }).getAttribute('aria-selected')).toBe('true')
    expect(container.querySelector('.run-detail-tabs')).toBeNull()
  })

  it('draws every bar button, including Back, with one aria-hidden svg icon', () => {
    window.location.hash = '#/fleet/d/crew'
    const d = { ...run, id: 'd', role: 'dispatcher', crew: { name: '1-1' } } as Run
    const { unmount } = render(<MobileShell runs={[d]} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)
    const tabs = within(bar()).getAllByRole('tab')
    expect(tabs.map((t) => t.textContent)).toEqual(['Crew', 'Chat', 'Media', 'Terminal'])
    const buttons = [...tabs, document.querySelector('.run-tabs-back') as HTMLElement]
    for (const b of buttons) {
      const icons = b.querySelectorAll('svg')
      expect(icons).toHaveLength(1)
      expect(icons[0].getAttribute('aria-hidden')).toBe('true')
    }
    unmount()

    window.location.hash = '#/fleet'
    render(<MobileShell runs={[d]} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)
    const sections = within(screen.getByRole('navigation', { name: 'sections' })).getAllByRole('button')
    expect(sections.map((b) => b.textContent)).toEqual(['Fleet', 'Crew', 'Usage'])
    for (const b of sections) {
      const icons = b.querySelectorAll('svg')
      expect(icons).toHaveLength(1)
      expect(icons[0].getAttribute('aria-hidden')).toBe('true')
    }
  })

  it('a joined dispatcher defaults to the Crew tab; a run with no tabs shows only Back in the bar', () => {
    window.location.hash = '#/fleet/d'
    const d = { ...run, id: 'd', role: 'dispatcher', crew: { name: '1-1' } } as Run
    const { unmount } = render(<MobileShell runs={[d]} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)
    expect(within(bar()).getByRole('tab', { name: /crew/i }).getAttribute('aria-selected')).toBe('true')
    unmount()

    const bare = { ...run, caps: { terminal: false, reply: false, kill: false } } as Run
    render(<MobileShell runs={[bare]} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)
    act(() => { window.location.hash = '#/fleet/r' })
    expect(within(bar()).queryAllByRole('tab')).toEqual([])
    expect(document.querySelector('.shell-tabs.run-tabs .run-tabs-back')).toBeTruthy()
    expect(screen.queryByRole('navigation', { name: 'sections' })).toBeNull()
  })

  it('hides the bar while the keyboard is up', () => {
    const vv = fakeVisualViewport(window.innerHeight)
    window.location.hash = '#/fleet/r/chat'
    render(<MobileShell runs={[run]} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)
    const shell = bar().closest('.shell') as HTMLElement
    expect(shell.classList.contains('keyboard-open')).toBe(false)

    act(() => {
      vv.height = window.innerHeight - 300
      vv.emit()
    })
    expect(shell.classList.contains('keyboard-open')).toBe(true)
    expect(bar().closest('.shell-tabs')).toBeTruthy()
  })
})

describe('MobileShell navigation stack', () => {
  const nowSec = 1_800_000_000
  const base = {
    agent: 'claude', state: 'idle', activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true, chat: true }, updated_at: nowSec,
  }
  const runs = [
    { ...base, id: 'd', role: 'dispatcher', branch: 'main', crew: { name: '1-1', codename: 'ada' } },
    { ...base, id: 'w', role: 'worker', branch: 'w-one', crew: { name: '1-1', codename: 'iris' } },
  ] as Run[]
  let fake: FakeHistory
  let uninstall: () => void

  beforeEach(() => {
    window.location.hash = '#/fleet'
    ;({ history: fake, uninstall } = installFakeHistory())
  })
  afterEach(() => {
    cleanup()
    vi.useRealTimers()
    uninstall()
  })

  const renderShell = () => render(<MobileShell runs={runs} connected hasSnapshot now={nowSec * 1000} mode="dispatcher" />)
  const open = (id: string) => act(() => { openRun(id) })
  const settled = () => act(async () => { await settle() })
  const selectedTab = () => screen.getByRole('tab', { selected: true }).textContent
  const barBack = () => document.querySelector('.run-tabs-back') as HTMLElement

  it('Dispatch by hand pushes one entry above Crew, and its Back pops it', async () => {
    window.history.replaceState(null, '', '#/crew')
    renderShell()
    const length = fake.length
    fireEvent.click(await screen.findByRole('link', { name: 'Dispatch by hand…' }))
    expect(window.location.hash).toBe('#/dispatch')
    expect(fake.length).toBe(length + 1)

    const back = vi.spyOn(fake, 'back')
    fireEvent.click(screen.getByRole('button', { name: 'Back to Crew' }))
    expect(back).toHaveBeenCalledTimes(1)
    await settled()
    expect(window.location.hash).toBe('#/crew')
    expect(fake.length).toBe(length + 1)
  })

  it('header Back, bar Back and the edge swipe all go through history.back()', async () => {
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    renderShell()
    open('d')
    open('w')
    const back = vi.spyOn(fake, 'back')

    expect(screen.getAllByRole('button', { name: 'Back to ada' }).length).toBe(2)

    fireEvent.click(document.querySelector('.run-detail-back') as HTMLElement)
    expect(back).toHaveBeenCalledTimes(1)
    await settled()
    expect(window.location.hash).toBe('#/fleet/d')

    open('w')
    fireEvent.click(barBack())
    expect(back).toHaveBeenCalledTimes(2)
    await settled()
    expect(window.location.hash).toBe('#/fleet/d')

    open('w')
    const overlay = document.querySelector('.run-detail') as HTMLElement
    Object.defineProperty(overlay, 'clientWidth', { value: 400 })
    fireEvent.touchStart(overlay, { touches: [{ clientX: 5, clientY: 300 }] })
    fireEvent.touchMove(overlay, { touches: [{ clientX: 200, clientY: 302 }] })
    fireEvent.touchEnd(overlay, { touches: [] })
    expect(back).toHaveBeenCalledTimes(3)
    await settled()
    expect(window.location.hash).toBe('#/fleet/d')
  })

  it('a native back shows the same screen as houston Back: the dispatcher with its Crew tab', async () => {
    renderShell()
    open('d')
    open('w')
    expect(selectedTab()).toContain('Chat')

    fake.back()
    await settled()

    expect(window.location.hash).toBe('#/fleet/d')
    expect(selectedTab()).toContain('Crew')
    expect(barBack().getAttribute('aria-label')).toBe('Back to Fleet')
  })

  it('offers the Fleet jump in the header only from depth 2', () => {
    renderShell()
    open('d')
    expect(document.querySelector('.run-detail-root')).toBeNull()

    open('w')
    expect(document.querySelector('.run-detail-root')?.textContent).toBe('Fleet')
  })

  it('a long press on the bar Back pops to the root and the release click does not also go back', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    renderShell()
    open('d')
    open('w')
    const back = vi.spyOn(fake, 'back')
    const go = vi.spyOn(fake, 'go')

    fireEvent.pointerDown(barBack())
    act(() => { vi.advanceTimersByTime(500) })
    expect(go).toHaveBeenCalledWith(-2)

    fireEvent.pointerUp(barBack())
    fireEvent.click(barBack())
    expect(back).not.toHaveBeenCalled()
  })

  it('re-tapping the current shell tab scrolls its list to the top and adds no entry', () => {
    renderShell()
    const list = document.querySelector('[data-shell-tab="fleet"] > *') as HTMLElement
    list.scrollTop = 120
    const length = fake.length

    fireEvent.click(screen.getByRole('button', { name: /^.?Fleet/ }))

    expect(list.scrollTop).toBe(0)
    expect(fake.length).toBe(length)
  })
})

describe('MobileShell dictation elsewhere', () => {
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

  it('names a live capture started on a run above the tab bar, and stops it from there', async () => {
    stubRecorder()
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    // A handle nobody subscribed: no composer on this view holds the capture.
    const handle = { key: 'chat:x', sink: { onTranscript() {}, onError() {} } }
    await act(async () => {
      dictation.start(handle, { label: 'houston/main', capture: 'clip' })
    })

    // No composer is mounted on this view, so the shell itself has to say a capture is live.
    const note = screen.getByText(/Recording for houston\/main/)
    expect(note.closest('.shell-dictation')).toBeTruthy()
    expect(screen.getByRole('navigation', { name: 'sections' })).toBeTruthy()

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
    const bare = {
      id: 'r', agent: 'claude', state: 'idle', activity: {}, tokens: { input: 0, output: 0 },
      caps: { terminal: false, reply: false, kill: false, chat: false }, updated_at: 1_800_000_000,
    } as Run
    render(<MobileShell runs={[bare]} connected hasSnapshot now={1_800_000_000_000} mode="dispatcher" />)
    const handle = { key: 'chat:r', sink: { onTranscript() {}, onError() {} } }
    await act(async () => {
      dictation.start(handle, { label: 'houston/main', capture: 'clip' })
    })

    // The status card holds no composer, so the shell keeps the only Stop there is.
    expect(document.querySelector('.run-detail .run-status-card')).toBeTruthy()
    expect(screen.getByText(/Recording for houston\/main/).closest('.shell-dictation')).toBeTruthy()
    expect(screen.getByTitle('Stop the recording for houston/main')).toBeTruthy()

    // A composer mounting for that key names the capture itself, so the note yields.
    let unsubscribe: () => void = () => {}
    act(() => {
      unsubscribe = dictation.subscribe({ key: 'chat:r', sink: { onTranscript() {}, onError() {} } })
    })
    expect(screen.queryByText(/Recording for/)).toBeNull()
    expect(screen.queryByTitle('Stop the recording for houston/main')).toBeNull()

    // Its composer goes away again: the capture is still live and the shell speaks for it.
    act(() => unsubscribe())
    expect(screen.getByText(/Recording for houston\/main/).closest('.shell-dictation')).toBeTruthy()
  })
})

describe('MobileShell saved dictation', () => {
  beforeEach(() => {
    setPendingClipsBackendForTest(memoryBackend())
  })
  afterEach(() => {
    resetPendingClipsForTest()
  })

  // The clips go in through the engine's own backend, so the shell gets them from its snapshot.
  async function saveClips(count: number) {
    await act(async () => {
      for (let i = 0; i < count; i += 1) {
        await pendingClips.save({ key: 'chat:A', label: 'houston/main', blob: new Blob(['audio'], { type: 'audio/webm' }) })
      }
    })
  }

  it('shows a saved clip with Retry and Discard in the dictation slot, and Discard clears it', async () => {
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    await saveClips(1)

    const note = screen.getByText('Saved offline — will send when back online')
    expect(note.closest('.shell-dictation')).toBeTruthy()
    expect(screen.getByLabelText('Saved dictation for houston/main')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy()

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Discard' }))
    })

    expect(screen.queryByText('Saved offline — will send when back online')).toBeNull()
    expect(pendingClips.clips()).toEqual([])
  })

  it('shows the cap notice and clears it on Dismiss', async () => {
    // Saved before the shell mounts, so its activation is what prunes them and sets the notice.
    await saveClips(11)
    render(<MobileShell runs={[]} connected hasSnapshot now={0} mode="dispatcher" />)
    await act(async () => {})

    const notice = screen.getByText('Saved clips were cleared — a day old or storage full')
    expect(notice.closest('.shell-dictation')).toBeTruthy()

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    })

    expect(screen.queryByText('Saved clips were cleared — a day old or storage full')).toBeNull()
    expect(dictation.getSnapshot().pendingNotice).toBeNull()
  })
})

describe('MobileShell super-first landing', () => {
  const nowSec = 1_800_000_000
  const base = {
    agent: 'claude', state: 'idle', activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true, chat: true }, updated_at: nowSec,
  }
  const sup = { ...base, id: 's', role: 'dispatcher', branch: 'main', crew: { name: '9-9', codename: 'nova', super: true } } as Run
  const other = { ...base, id: 'o', role: 'dispatcher', branch: 'repo', crew: { name: '1-1', codename: 'ada' } } as Run
  let fake: FakeHistory
  let uninstall: () => void

  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: false, status: 404, json: async () => ({}), text: async () => '' } as Response)))
    ;({ history: fake, uninstall } = installFakeHistory())
  })
  afterEach(() => {
    cleanup()
    uninstall()
  })

  const shell = (runs: Run[], mode: 'dispatcher' | 'tmux' = 'dispatcher', hasSnapshot = true) => (
    <MobileShell runs={runs} connected hasSnapshot={hasSnapshot} now={nowSec * 1000} mode={mode} />
  )
  const settled = () => act(async () => { await settle() })
  const bar = () => screen.getByRole('tablist', { name: 'run tabs' })

  it.each(['', '#/', '#/fleet'])('launching at %j with a super run opens its chat in place of the entry', (hash) => {
    window.history.replaceState(null, '', hash || '#')
    window.location.hash = hash
    const length = fake.length
    render(shell([sup, other]))

    expect(window.location.hash).toBe('#/fleet/s/chat')
    expect(fake.length).toBe(length)
    expect(within(bar()).getByRole('tab', { name: /chat/i }).getAttribute('aria-selected')).toBe('true')
  })

  it('shows the Fleet list when there is no super run, or in tmux mode', () => {
    window.location.hash = '#/fleet'
    const { unmount } = render(shell([other]))
    expect(window.location.hash).toBe('#/fleet')
    expect(sectionTab(/fleet/i).getAttribute('aria-current')).toBe('true')
    unmount()

    render(shell([sup], 'tmux'))
    expect(window.location.hash).toBe('#/fleet')
    expect(screen.queryByRole('tablist', { name: 'run tabs' })).toBeNull()
  })

  it('waits for the first snapshot, and does not yank the owner when the super appears later', () => {
    window.location.hash = '#/fleet'
    const { rerender } = render(shell([], 'dispatcher', false))
    expect(window.location.hash).toBe('#/fleet')

    rerender(shell([other]))
    expect(window.location.hash).toBe('#/fleet')

    rerender(shell([other, sup]))
    expect(window.location.hash).toBe('#/fleet')
    expect(sectionTab(/fleet/i).getAttribute('aria-current')).toBe('true')
  })

  it('leaves a deep link, and a launch on another tab, alone', () => {
    window.location.hash = '#/fleet/o/chat'
    const { unmount } = render(shell([sup, other]))
    expect(window.location.hash).toBe('#/fleet/o/chat')
    unmount()

    window.location.hash = '#/usage'
    render(shell([sup, other]))
    expect(window.location.hash).toBe('#/usage')
  })

  it('reaches the Fleet list from the super with one tap, and Back returns to the super', async () => {
    window.location.hash = '#/fleet'
    render(shell([sup, other]))
    const hatch = document.querySelector('.run-tabs-back') as HTMLElement
    expect(hatch.getAttribute('aria-label')).toBe('Back to Fleet')

    fireEvent.click(hatch)
    expect(window.location.hash).toBe('#/fleet')
    expect(screen.getByRole('navigation', { name: 'sections' })).toBeTruthy()

    // Crew and Usage sit behind the Fleet list, with the super's own item to return.
    const labels = within(screen.getByRole('navigation', { name: 'sections' })).getAllByRole('button').map((b) => b.textContent)
    expect(labels).toEqual(['Super', 'Fleet', 'Crew', 'Usage'])

    fireEvent.click(within(screen.getByRole('navigation', { name: 'sections' })).getByRole('button', { name: /super chat/i }))
    await settled()
    expect(window.location.hash).toBe('#/fleet/s/chat')
  })

  it('opening a run from that Fleet list replaces it, so Back returns to the super', async () => {
    window.location.hash = '#/fleet'
    render(shell([sup, other]))
    fireEvent.click(document.querySelector('.run-tabs-back') as HTMLElement)
    const length = fake.length

    fireEvent.click(screen.getByRole('button', { name: /^unknown repo/ }))
    expect(window.location.hash).toBe('#/fleet/o')
    expect(fake.length).toBe(length)

    expect(document.querySelector('.run-tabs-back')?.getAttribute('aria-label')).toBe('Back to nova')
    fireEvent.click(document.querySelector('.run-tabs-back') as HTMLElement)
    await settled()
    expect(window.location.hash).toBe('#/fleet/s/chat')
  })
})
