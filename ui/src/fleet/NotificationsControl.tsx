import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { fetchVapidKey, subscribe, unsubscribe, type PushSubscriptionJSON } from '../api/push'

// The enable/disable control for Web Push, in the Fleet header. It is the only
// place a browser subscription is created, so it is also the only place that
// asks for permission: iOS rejects requestPermission() outside a tap, and the
// service worker is registered by main.tsx, not here.
//
// The control never claims "on" on the strength of a browser subscription
// alone: "on" means the server accepted the POST, so a failed POST shows the
// error and leaves the enable button in place.

type Events = { reply: boolean; needsYou: boolean }

const DEFAULT_EVENTS: Events = { reply: true, needsYou: true }

interface StandaloneNavigator {
  standalone?: boolean
}

// Everything a browser needs for Web Push: the service worker container, the
// PushManager interface and the Notification permission API. A missing one is
// a browser where the control must not appear at all (the desktop console
// shell, a jsdom test) rather than a button that cannot work.
function supportsPush(): boolean {
  return typeof window.Notification !== 'undefined'
    && typeof window.PushManager !== 'undefined'
    && 'serviceWorker' in navigator
}

// An installed app is the display-mode media query, or navigator.standalone on
// iOS Safari, which never sets the query.
function isInstalled(): boolean {
  if (typeof window.matchMedia === 'function' && window.matchMedia('(display-mode: standalone)').matches) return true
  return (navigator as Navigator & StandaloneNavigator).standalone === true
}

// The VAPID public key is base64url; subscribe() wants the raw bytes.
function decodeBase64Url(value: string): Uint8Array<ArrayBuffer> {
  const b64 = value.replace(/-/g, '+').replace(/_/g, '/')
  const padded = b64 + '='.repeat((4 - (b64.length % 4)) % 4)
  const binary = atob(padded)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i)
  return bytes
}

// The browser's subscription as the POST route takes it, or null when the
// browser handed back something without an endpoint or keys.
function subscriptionJSON(sub: PushSubscription): PushSubscriptionJSON | null {
  const json = typeof sub.toJSON === 'function' ? sub.toJSON() : null
  const endpoint = json?.endpoint ?? sub.endpoint
  const keys = json?.keys
  if (!endpoint || !keys?.p256dh || !keys.auth) return null
  return { endpoint, keys: { p256dh: keys.p256dh, auth: keys.auth } }
}

async function currentSubscription(): Promise<PushSubscription | null> {
  const registration = await navigator.serviceWorker.ready
  return registration.pushManager.getSubscription()
}

function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}

interface ActiveSubscription {
  endpoint: string
  keys: PushSubscriptionJSON['keys']
}

export function NotificationsControl() {
  const [supported] = useState(supportsPush)
  const [insecure] = useState(() => window.isSecureContext === false)
  const [installed] = useState(isInstalled)
  const [permission, setPermission] = useState<NotificationPermission>(() =>
    supportsPush() ? Notification.permission : 'default',
  )
  const [active, setActive] = useState<ActiveSubscription | null>(null)
  const [events, setEvents] = useState<Events>(DEFAULT_EVENTS)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // On mount, if this browser already holds a subscription, re-POST it. The
  // server prunes an endpoint a push service rejected (404/410), and only the
  // browser can tell it the endpoint is live again. The component's own state
  // is deliberately not a dependency: enabling here must not re-POST twice.
  useEffect(() => {
    if (!supportsPush() || window.isSecureContext === false) return
    if (Notification.permission !== 'granted') return
    let cancelled = false
    void (async () => {
      try {
        const existing = await currentSubscription()
        if (!existing || cancelled) return
        const saved = subscriptionJSON(existing)
        if (!saved) return
        await subscribe({ ...saved, events: DEFAULT_EVENTS })
        if (cancelled) return
        setActive({ endpoint: saved.endpoint, keys: saved.keys })
        setEvents(DEFAULT_EVENTS)
      } catch (err) {
        if (!cancelled) setError(errorText(err))
      }
    })()
    return () => {
      cancelled = true
    }
  }, [])

  async function enable() {
    setPending(true)
    setError(null)
    try {
      // Inside the tap handler: iOS requires the gesture, and a prompt that
      // resolves 'denied' leaves the Settings hint in place.
      const granted = await Notification.requestPermission()
      setPermission(granted)
      if (granted !== 'granted') return
      const key = await fetchVapidKey()
      const registration = await navigator.serviceWorker.ready
      const created = await registration.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: decodeBase64Url(key),
      })
      const saved = subscriptionJSON(created)
      if (!saved) throw new Error('the browser returned no endpoint or keys')
      await subscribe({ endpoint: saved.endpoint, keys: saved.keys, events })
      setActive({ endpoint: saved.endpoint, keys: saved.keys })
    } catch (err) {
      setError(errorText(err))
    } finally {
      setPending(false)
    }
  }

  function toggleEvent(name: keyof Events, next: boolean) {
    if (!active) return
    const before = events
    const updated = { ...events, [name]: next }
    setEvents(updated)
    setPending(true)
    setError(null)
    void subscribe({ endpoint: active.endpoint, keys: active.keys, events: updated })
      .catch((err: unknown) => {
        setEvents(before)
        setError(errorText(err))
      })
      .finally(() => setPending(false))
  }

  async function disable() {
    if (!active) return
    setPending(true)
    setError(null)
    try {
      await unsubscribe(active.endpoint)
      const existing = await currentSubscription()
      if (existing) await existing.unsubscribe()
      setActive(null)
      setEvents(DEFAULT_EVENTS)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setPending(false)
    }
  }

  if (!supported) return null

  let body: ReactNode
  if (insecure) {
    body = <p className="fleet-notify-hint">Notifications need https or loopback; open houston on a secure connection.</p>
  } else if (!installed) {
    body = <p className="fleet-notify-hint">Add to Home Screen, then enable notifications</p>
  } else if (permission === 'denied') {
    body = <p className="fleet-notify-hint">Notifications are off in Settings (Settings → Notifications → houston).</p>
  } else if (active) {
    body = (
      <div className="fleet-notify-on">
        <span className="fleet-notify-state">Notifications are on</span>
        <label className="fleet-notify-toggle">
          <input
            type="checkbox"
            checked={events.reply}
            disabled={pending}
            onChange={(e) => toggleEvent('reply', e.target.checked)}
          />
          Reply finished
        </label>
        <label className="fleet-notify-toggle">
          <input
            type="checkbox"
            checked={events.needsYou}
            disabled={pending}
            onChange={(e) => toggleEvent('needsYou', e.target.checked)}
          />
          Needs me
        </label>
        <button type="button" className="fleet-notify-off" disabled={pending} onClick={() => void disable()}>
          Turn off
        </button>
      </div>
    )
  } else {
    body = (
      <button type="button" className="fleet-badge" disabled={pending} onClick={() => void enable()}>
        Enable notifications
      </button>
    )
  }

  return (
    <div className="fleet-notify">
      {body}
      {error !== null && (
        <p className="fleet-notify-error" role="alert">
          {error}
        </p>
      )}
    </div>
  )
}
