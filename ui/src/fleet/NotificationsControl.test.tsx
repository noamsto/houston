import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { NotificationsControl } from './NotificationsControl'
import { fetchVapidKey, subscribe, unsubscribe } from '../api/push'

// The control's localStorage parsing reuses `isEvents`, so the real module is
// kept for the helpers and only the three network functions are mocked.
vi.mock('../api/push', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/push')>()
  return { ...actual, fetchVapidKey: vi.fn(), subscribe: vi.fn(), unsubscribe: vi.fn() }
})

const vapid = vi.mocked(fetchVapidKey)
const post = vi.mocked(subscribe)
const del = vi.mocked(unsubscribe)

// A push-service endpoint, 65-byte and 16-byte key material: enough shape for
// the component, which never validates either (the server does).
const ENDPOINT = 'https://web.push.apple.com/QGxhbXBsZQ'
const KEYS = { p256dh: 'p256dh-key', auth: 'auth-key' }
// The per-endpoint key the control remembers the applied flags under.
const EVENTS_KEY = `houston-push-events:${ENDPOINT}`

const originalMatchMedia = window.matchMedia

interface FakeBrowser {
  notification: { permission: NotificationPermission; requestPermission: ReturnType<typeof vi.fn> }
  pushManager: {
    subscribe: ReturnType<typeof vi.fn>
    getSubscription: ReturnType<typeof vi.fn>
  }
  browserSub: { endpoint: string; toJSON: () => unknown; unsubscribe: ReturnType<typeof vi.fn> }
}

// Installs exactly the globals a push-capable browser has: Notification,
// PushManager and navigator.serviceWorker. Everything here is a local fake;
// nothing dials out.
function fakeBrowser(opts: { permission?: NotificationPermission; existing?: boolean } = {}): FakeBrowser {
  const browserSub = {
    endpoint: ENDPOINT,
    toJSON: () => ({ endpoint: ENDPOINT, expirationTime: null, keys: KEYS }),
    unsubscribe: vi.fn(async () => true),
  }
  const pushManager = {
    subscribe: vi.fn<(init: PushSubscriptionOptionsInit) => Promise<unknown>>(async () => browserSub),
    getSubscription: vi.fn<() => Promise<unknown>>(async () => (opts.existing ? browserSub : null)),
  }
  Object.defineProperty(navigator, 'serviceWorker', {
    configurable: true,
    value: { ready: Promise.resolve({ pushManager }) },
  })
  const notification = {
    permission: opts.permission ?? 'default',
    requestPermission: vi.fn(async () => opts.permission ?? 'granted'),
  }
  vi.stubGlobal('Notification', notification)
  vi.stubGlobal('PushManager', class PushManager {})
  return { notification, pushManager, browserSub }
}

// The installed-app check: the display-mode media query, plus (iOS)
// navigator.standalone.
function setInstalled(installed: boolean) {
  window.matchMedia = vi.fn((query: string) => ({
    matches: installed && query === '(display-mode: standalone)',
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia
}

function setStandalone(value: boolean) {
  Object.defineProperty(navigator, 'standalone', { configurable: true, value })
}

const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
const toggle = (name: string) => fireEvent.click(screen.getByLabelText(name))

beforeEach(() => {
  localStorage.clear()
  vapid.mockReset().mockResolvedValue('AQID') // base64url of [1, 2, 3]
  // The POST resolves the pair the store holds; the default fakes a server that
  // echoes the pair, which is the only confirmation the control may render.
  post.mockReset().mockResolvedValue({ reply: true, needsYou: true })
  del.mockReset().mockResolvedValue(undefined)
})

afterEach(() => {
  cleanup()
  vi.resetAllMocks()
  vi.unstubAllGlobals()
  localStorage.clear()
  window.matchMedia = originalMatchMedia
  Reflect.deleteProperty(navigator, 'serviceWorker')
  Reflect.deleteProperty(navigator, 'standalone')
})

describe('NotificationsControl', () => {
  // (1) No Notification / PushManager / serviceWorker
  it('renders nothing when the browser has no push API', () => {
    setInstalled(true)
    const { container } = render(<NotificationsControl />)
    expect(container.firstChild).toBeNull()
  })

  it('renders nothing when only PushManager is missing', () => {
    fakeBrowser()
    Reflect.deleteProperty(window, 'PushManager')
    setInstalled(true)
    const { container } = render(<NotificationsControl />)
    expect(container.firstChild).toBeNull()
  })

  // (2) Insecure context
  it('explains an insecure context instead of offering a button that cannot work', () => {
    fakeBrowser()
    setInstalled(true)
    vi.stubGlobal('isSecureContext', false)
    render(<NotificationsControl />)
    expect(screen.getByText(/needs? https or loopback/i)).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.queryByText('Add to Home Screen, then enable notifications')).toBeNull()
  })

  // (3) Not installed
  it('asks for Add to Home Screen when it is not installed', () => {
    fakeBrowser()
    setInstalled(false)
    render(<NotificationsControl />)
    expect(screen.getByText('Add to Home Screen, then enable notifications')).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('counts navigator.standalone as installed (iOS)', () => {
    fakeBrowser()
    setInstalled(false)
    setStandalone(true)
    render(<NotificationsControl />)
    expect(screen.queryByText('Add to Home Screen, then enable notifications')).toBeNull()
    expect(screen.getByRole('button', { name: 'Enable notifications' })).toBeTruthy()
  })

  // (4) default -> enable
  it('asks permission inside the tap handler and POSTs no events when nothing is remembered', async () => {
    const browser = fakeBrowser()
    setInstalled(true)
    render(<NotificationsControl />)
    expect(browser.notification.requestPermission).not.toHaveBeenCalled()

    press('Enable notifications')
    await screen.findByText('Notifications are on')

    expect(browser.notification.requestPermission).toHaveBeenCalledTimes(1)
    expect(vapid).toHaveBeenCalledTimes(1)
    expect(browser.pushManager.subscribe).toHaveBeenCalledTimes(1)
    const init = browser.pushManager.subscribe.mock.calls[0][0] as PushSubscriptionOptionsInit
    expect(init.userVisibleOnly).toBe(true)
    expect(init.applicationServerKey).toBeInstanceOf(Uint8Array)
    expect(Array.from(init.applicationServerKey as Uint8Array)).toEqual([1, 2, 3])
    // Nothing is remembered for this endpoint, so the POST omits `events`: the
    // store's own default applies, and the echoed pair is what the boxes show.
    expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS })
    expect(post.mock.calls[0][0]).not.toHaveProperty('events')
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: true, needsYou: true })
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(true)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(true)
  })

  it('enable omits events when nothing is remembered and renders the echoed pair', async () => {
    const browser = fakeBrowser()
    setInstalled(true)
    // A store that holds one trigger off: the echo is the only thing that can
    // tell the control, and it must win over anything the device might assume.
    post.mockResolvedValue({ reply: false, needsYou: true })
    render(<NotificationsControl />)
    press('Enable notifications')
    await screen.findByText('Notifications are on')

    expect(browser.pushManager.subscribe).toHaveBeenCalledTimes(1)
    // No `events` in the body at all: a new endpoint takes the store's default,
    // and a known endpoint keeps what it holds.
    expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS })
    expect(post.mock.calls[0][0]).not.toHaveProperty('events')
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(true)
    // Remembered as the store holds it, so the next toggle starts from the pair
    // the server confirmed instead of a both-on guess.
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: true })
  })

  it('renders no toggles when the store\u2019s pair is unknown', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    // The route answered without a pair and nothing is remembered: the control
    // knows notifications are on but not which triggers are, and a checkbox
    // would serialise a guess back to the store on the first tap.
    post.mockResolvedValue(null)
    render(<NotificationsControl />)
    expect(await screen.findByText('Notifications are on')).toBeTruthy()
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(screen.queryByLabelText('Reply finished')).toBeNull()
    expect(screen.queryByLabelText('Needs me')).toBeNull()
    expect(screen.getByText(/Couldn.t read your notification triggers/)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Turn off' })).toBeTruthy()
    // Nothing was confirmed, so nothing is remembered for the next open.
    expect(localStorage.getItem(EVENTS_KEY)).toBeNull()
  })

  it('a denied prompt shows the Settings hint and subscribes nothing', async () => {
    const browser = fakeBrowser()
    browser.notification.requestPermission.mockResolvedValueOnce('denied')
    setInstalled(true)
    render(<NotificationsControl />)
    press('Enable notifications')
    expect(await screen.findByText(/Notifications are off in Settings/)).toBeTruthy()
    expect(vapid).not.toHaveBeenCalled()
    expect(browser.pushManager.subscribe).not.toHaveBeenCalled()
    expect(post).not.toHaveBeenCalled()
  })

  // (4) failures
  it('a failed POST shows an error and never says notifications are on', async () => {
    const browser = fakeBrowser()
    setInstalled(true)
    post.mockRejectedValue(new Error('subscribe failed: HTTP 500'))
    render(<NotificationsControl />)
    press('Enable notifications')
    expect((await screen.findByRole('alert')).textContent).toBe('subscribe failed: HTTP 500')
    expect(screen.queryByText('Notifications are on')).toBeNull()
    expect(browser.pushManager.subscribe).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('button', { name: 'Enable notifications' })).toBeTruthy()
  })

  it('a failed browser subscribe shows an error and POSTs nothing', async () => {
    const browser = fakeBrowser()
    browser.pushManager.subscribe.mockRejectedValueOnce(new Error('permission policy'))
    setInstalled(true)
    render(<NotificationsControl />)
    press('Enable notifications')
    expect((await screen.findByRole('alert')).textContent).toBe('permission policy')
    expect(post).not.toHaveBeenCalled()
    expect(screen.queryByText('Notifications are on')).toBeNull()
  })

  it('a failed VAPID key request shows an error', async () => {
    fakeBrowser()
    setInstalled(true)
    vapid.mockRejectedValue(new Error('vapid key request failed: HTTP 404'))
    render(<NotificationsControl />)
    press('Enable notifications')
    expect((await screen.findByRole('alert')).textContent).toBe('vapid key request failed: HTTP 404')
    expect(post).not.toHaveBeenCalled()
  })

  // (5) granted -> on, checkboxes, off
  it('re-POSTs the same endpoint with the new events when a checkbox changes', async () => {
    const browser = fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    render(<NotificationsControl />)
    await screen.findByText('Notifications are on')
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))

    post.mockClear()
    // The store echoes the pair it was sent, so the boxes keep following the
    // echo rather than the optimistic copy.
    post.mockImplementation(async (sub) => sub.events ?? null)
    toggle('Reply finished')
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS, events: { reply: false, needsYou: true } }),
    )
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false)
    // The applied flags are remembered, so the next open shows them.
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: true })
    await waitFor(() => expect((screen.getByLabelText('Needs me') as HTMLInputElement).disabled).toBe(false))

    toggle('Needs me')
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS, events: { reply: false, needsYou: false } }),
    )
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(false)
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: false })
    expect(browser.pushManager.subscribe).not.toHaveBeenCalled()
  })

  it('a toggle whose response is lost is retried and keeps the toggled pair, not the pre-toggle pair', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    render(<NotificationsControl />)
    await screen.findByText('Notifications are on')
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))

    // The store wrote the toggle, then the connection dropped: fetch rejects
    // without a response, so the control cannot tell whether the write landed.
    post.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    post.mockResolvedValueOnce({ reply: false, needsYou: true })
    toggle('Reply finished')
    await waitFor(() => expect((screen.getByLabelText('Reply finished') as HTMLInputElement).disabled).toBe(false))
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(true)
    // The next heal POSTs this copy, so it must be the stored pair: the
    // pre-toggle pair here would re-arm the trigger the owner switched off.
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: true })
    expect(post).toHaveBeenCalledTimes(3)
    expect(post.mock.calls[1][0]).toEqual({ endpoint: ENDPOINT, keys: KEYS, events: { reply: false, needsYou: true } })
    expect(post.mock.calls[2][0]).toEqual({ endpoint: ENDPOINT, keys: KEYS, events: { reply: false, needsYou: true } })
    // The retry landed, so the toggle took effect and there is nothing to report.
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('retries a failed toggle with the owner’s pair, so a pruned row is not re-created both-on', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    localStorage.setItem(EVENTS_KEY, JSON.stringify({ reply: true, needsYou: false }))
    // The store as `Store.Add` behaves: a POST with `events` stores them, and one
    // without them on a row the sender pruned re-creates it with both triggers on.
    post.mockImplementation(async (sub) => sub.events ?? { reply: true, needsYou: true })
    render(<NotificationsControl />)
    await screen.findByText('Notifications are on')
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))

    // The row was pruned while the app sat in the background, and the toggle
    // never reached the server.
    post.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    toggle('Reply finished')
    await waitFor(() => expect(post).toHaveBeenCalledTimes(3))
    expect(post.mock.calls[2][0]).toEqual({ endpoint: ENDPOINT, keys: KEYS, events: { reply: false, needsYou: false } })
    await waitFor(() => expect((screen.getByLabelText('Needs me') as HTMLInputElement).disabled).toBe(false))
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(false)
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: false })
  })

  it('a failed toggle whose retry also fails shows the pair as unknown and remembers the owner’s choice', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    render(<NotificationsControl />)
    await screen.findByText('Notifications are on')
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))

    post.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    post.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    toggle('Reply finished')
    expect(await screen.findByText(/Couldn.t read your notification triggers/)).toBeTruthy()
    expect(post).toHaveBeenCalledTimes(3)
    expect(screen.getByRole('alert').textContent).toBe('Failed to fetch')
    expect(screen.queryByLabelText('Reply finished')).toBeNull()
    expect(screen.queryByLabelText('Needs me')).toBeNull()
    expect(screen.getByRole('button', { name: 'Turn off' })).toBeTruthy()
    // The store may hold either pair, but the device keeps the one the owner
    // chose, so the next heal sends it instead of omitting `events` (which
    // re-creates a pruned row with both triggers on).
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: true })
  })

  it('keeps the toggled pair when the toggle POST succeeds without an echo', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    render(<NotificationsControl />)
    await screen.findByText('Notifications are on')
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))

    // The store accepted the pair; the device copy written before the POST is
    // what the control renders, not an unknown state and not the old pair.
    post.mockResolvedValueOnce(null)
    toggle('Needs me')
    await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
    await waitFor(() => expect((screen.getByLabelText('Needs me') as HTMLInputElement).disabled).toBe(false))
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(true)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(false)
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: true, needsYou: false })
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('turning off unsubscribes the server and the browser, then offers to enable again', async () => {
    const browser = fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    render(<NotificationsControl />)
    await screen.findByText('Notifications are on')

    press('Turn off')
    await waitFor(() => expect(browser.browserSub.unsubscribe).toHaveBeenCalledTimes(1))
    expect(del).toHaveBeenCalledWith(ENDPOINT)
    expect(del.mock.invocationCallOrder[0]).toBeLessThan(browser.browserSub.unsubscribe.mock.invocationCallOrder[0])
    expect(await screen.findByRole('button', { name: 'Enable notifications' })).toBeTruthy()
    expect(screen.queryByText('Notifications are on')).toBeNull()
    expect(localStorage.getItem(EVENTS_KEY)).toBeNull()
    expect(post).toHaveBeenCalledTimes(1) // the mount heal only
  })

  it('a failed off POST keeps the subscription and shows the error', async () => {
    const browser = fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    render(<NotificationsControl />)
    await screen.findByText('Notifications are on')
    del.mockRejectedValueOnce(new Error('unsubscribe failed: HTTP 500'))

    press('Turn off')
    expect((await screen.findByRole('alert')).textContent).toBe('unsubscribe failed: HTTP 500')
    expect(browser.browserSub.unsubscribe).not.toHaveBeenCalled()
    expect(screen.getByText('Notifications are on')).toBeTruthy()
  })

  // (6) mount-time heal of a pruned server entry
  it('re-POSTs an existing subscription on mount without re-arming any trigger', async () => {
    const browser = fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    render(<NotificationsControl />)
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    // No `events`: a known endpoint keeps the flags the server already stored.
    expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS })
    expect(post.mock.calls[0][0]).not.toHaveProperty('events')
    expect(browser.pushManager.subscribe).not.toHaveBeenCalled()
    expect(await screen.findByText('Notifications are on')).toBeTruthy()
  })

  it('heals a pruned entry with the remembered triggers and shows them', async () => {
    const browser = fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    localStorage.setItem(EVENTS_KEY, JSON.stringify({ reply: false, needsYou: true }))
    // The server echoes the pair it holds, which after this POST is what it was
    // sent: the remembered pair.
    post.mockResolvedValue({ reply: false, needsYou: true })
    render(<NotificationsControl />)
    expect(await screen.findByText('Notifications are on')).toBeTruthy()
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(true)
    // The sender pruned the row (404/410), so this POST is what re-creates it:
    // without `events` the store would apply both triggers on and the re-added
    // row would disagree with the boxes above.
    expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS, events: { reply: false, needsYou: true } })
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: true })
    expect(browser.pushManager.subscribe).not.toHaveBeenCalled()
  })

  it('a heal echo that lands after the owner enabled and toggled does not overwrite the toggle', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    // The heal's POST is held open, so its echo can arrive after the owner acts.
    let releaseHeal: (pair: { reply: boolean; needsYou: boolean }) => void = () => undefined
    post.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          releaseHeal = resolve
        }),
    )
    render(<NotificationsControl />)
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))

    // The control still offers Enable while the heal is in flight.
    post.mockImplementation(async (sub) => sub.events ?? { reply: true, needsYou: true })
    press('Enable notifications')
    await screen.findByText('Notifications are on')
    toggle('Reply finished')
    await waitFor(() => expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false))
    await waitFor(() => expect((screen.getByLabelText('Needs me') as HTMLInputElement).disabled).toBe(false))

    // The heal's stale echo (sent before the toggle) arrives last.
    releaseHeal({ reply: true, needsYou: true })
    await Promise.resolve()
    await Promise.resolve()

    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false)
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: true })
  })

  it('lets the heal\u2019s echo win over a different remembered pair', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    localStorage.setItem(EVENTS_KEY, JSON.stringify({ reply: false, needsYou: true }))
    // The store answers with a pair other than the one this device sent: what
    // it holds is the truth, and the device copy follows it.
    post.mockResolvedValue({ reply: true, needsYou: false })
    render(<NotificationsControl />)
    expect(await screen.findByText('Notifications are on')).toBeTruthy()
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS, events: { reply: false, needsYou: true } })
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(true)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(false)
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: true, needsYou: false })
  })

  it('shows and remembers the server\u2019s echoed pair when the device remembers nothing', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    // No remembered pair at all: a device that lost or never had its
    // localStorage. The heal omits `events`, so the store keeps what it holds
    // and the echo is the only way the device learns it.
    post.mockResolvedValue({ reply: false, needsYou: false })
    render(<NotificationsControl />)
    expect(await screen.findByText('Notifications are on')).toBeTruthy()
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS })
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(false)
    // Remembered as the server holds them, so the next toggle does not re-arm a
    // trigger from a stale both-on default.
    await waitFor(() =>
      expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: false }),
    )
  })

  it('POSTs the pair remembered for an endpoint the store already knows when enabling', async () => {
    const browser = fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    // The browser still holds the subscription and its remembered pair, but the
    // heal failed, so the control offers the enable button.
    localStorage.setItem(EVENTS_KEY, JSON.stringify({ reply: true, needsYou: false }))
    post.mockRejectedValueOnce(new Error('subscribe failed: HTTP 500'))
    post.mockResolvedValue({ reply: true, needsYou: false })
    render(<NotificationsControl />)
    expect((await screen.findByRole('alert')).textContent).toBe('subscribe failed: HTTP 500')
    await screen.findByRole('button', { name: 'Enable notifications' })

    press('Enable notifications')
    await screen.findByText('Notifications are on')
    expect(browser.pushManager.subscribe).toHaveBeenCalledTimes(1)
    // Not the defaults: pushManager.subscribe() returns the existing
    // subscription, so this is the same endpoint and the store may already hold
    // its remembered pair.
    await waitFor(() =>
      expect(post).toHaveBeenLastCalledWith({ endpoint: ENDPOINT, keys: KEYS, events: { reply: true, needsYou: false } }),
    )
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(true)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(false)
  })

  it('refuses a toggle with an error, and POSTs nothing, when the device cannot remember it', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    render(<NotificationsControl />)
    expect(await screen.findByText('Notifications are on')).toBeTruthy()
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))

    // A full or blocked localStorage.
    const storedBefore = localStorage.getItem(EVENTS_KEY)
    const setItem = vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new Error('quota exceeded')
    })
    try {
      toggle('Reply finished')
      expect((await screen.findByRole('alert')).textContent).toMatch(/could not remember/)
      // The box did not move and nothing was sent, so the store still agrees
      // with the device: the pair the heal remembered is untouched.
      expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(true)
      expect(localStorage.getItem(EVENTS_KEY)).toBe(storedBefore)
      expect(post).toHaveBeenCalledTimes(1)
    } finally {
      setItem.mockRestore()
    }
  })

  it('treats an unusable remembered value as unknown, and the echo decides', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    localStorage.setItem(EVENTS_KEY, 'not json')
    // The unusable value is no pair at all, so the heal omits `events` and the
    // server keeps the flags it stored; the echo is what the boxes show.
    post.mockResolvedValue({ reply: false, needsYou: true })
    render(<NotificationsControl />)
    expect(await screen.findByText('Notifications are on')).toBeTruthy()
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS })
    expect(post.mock.calls[0][0]).not.toHaveProperty('events')
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(false)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(true)
    // The echoed pair is remembered, so the next open starts from what the store
    // holds rather than from a guess.
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: false, needsYou: true })
  })

  it('treats a remembered value that is not boolean flags as unknown, and the echo decides', async () => {
    fakeBrowser({ permission: 'granted', existing: true })
    setInstalled(true)
    // `isEvents` needs two real booleans: 'yes' is not true, so the whole value
    // is no pair and the heal omits `events` — never a both-on default.
    localStorage.setItem(EVENTS_KEY, JSON.stringify({ reply: 'yes', needsYou: false }))
    post.mockResolvedValue({ reply: true, needsYou: false })
    render(<NotificationsControl />)
    expect(await screen.findByText('Notifications are on')).toBeTruthy()
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith({ endpoint: ENDPOINT, keys: KEYS })
    expect(post.mock.calls[0][0]).not.toHaveProperty('events')
    // The server keeps what it stored and says so, so the boxes follow the echo
    // and not the unusable value or a default.
    expect((screen.getByLabelText('Reply finished') as HTMLInputElement).checked).toBe(true)
    expect((screen.getByLabelText('Needs me') as HTMLInputElement).checked).toBe(false)
    expect(JSON.parse(localStorage.getItem(EVENTS_KEY) ?? 'null')).toEqual({ reply: true, needsYou: false })
  })

  it('offers to enable, without POSTing, when granted but no subscription exists', async () => {
    const browser = fakeBrowser({ permission: 'granted', existing: false })
    setInstalled(true)
    render(<NotificationsControl />)
    expect(screen.getByRole('button', { name: 'Enable notifications' })).toBeTruthy()
    await waitFor(() => expect(browser.pushManager.getSubscription).toHaveBeenCalled())
    expect(post).not.toHaveBeenCalled()
    expect(screen.queryByText('Notifications are on')).toBeNull()
  })

  // (7) denied
  it('points at Settings when permission is denied', () => {
    const browser = fakeBrowser({ permission: 'denied' })
    setInstalled(true)
    render(<NotificationsControl />)
    expect(screen.getByText(/Notifications are off in Settings/)).toBeTruthy()
    expect(screen.getByText(/Settings → Notifications → houston/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Enable notifications' })).toBeNull()
    expect(browser.notification.requestPermission).not.toHaveBeenCalled()
    expect(browser.pushManager.getSubscription).not.toHaveBeenCalled()
  })
})
