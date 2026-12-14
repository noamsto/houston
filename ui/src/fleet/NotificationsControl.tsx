import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { fetchVapidKey, isEvents, subscribe, unsubscribe, type PushEvents, type PushSubscriptionJSON } from '../api/push'

// The enable/disable control for Web Push, in the Fleet header. It is the only
// place a browser subscription is created, so it is also the only place that
// asks for permission: iOS rejects requestPermission() outside a tap, and the
// service worker is registered by main.tsx, not here.
//
// The control never claims "on" on the strength of a browser subscription
// alone: "on" means the server accepted the POST, so a failed POST shows the
// error and leaves the enable button in place.

type Events = PushEvents

const DEFAULT_EVENTS: Events = { reply: true, needsYou: true }

// The flags last applied to this endpoint, per device. The server echoes them on
// every POST, but the echo only answers the request that carried them: after a
// reload localStorage is the only thing that can tell the control whether the
// owner switched a trigger off — and the only copy that survives a prune: when a
// push service rejects an endpoint (404/410) the sender deletes the row, so the
// mount-time heal is what re-creates it and `Add` would otherwise fall back to
// both triggers on. The remembered flags are therefore authoritative on a heal;
// only when nothing usable is remembered does the heal omit `events`, which
// leaves an endpoint the server still knows with the flags it holds, and the
// echoed pair then tells the device what those flags are.
function eventsKey(endpoint: string): string {
  return `houston-push-events:${endpoint}`
}

// The remembered flags, or null when this device has no usable pair for the
// endpoint (absent, unparseable, or not two booleans).
function loadRememberedEvents(endpoint: string): Events | null {
  try {
    const raw = localStorage.getItem(eventsKey(endpoint))
    if (!raw) return null
    const parsed: unknown = JSON.parse(raw)
    return isEvents(parsed) ? { reply: parsed.reply, needsYou: parsed.needsYou } : null
  } catch {
    return null
  }
}

// The heal trusts the device copy, so every write reports whether it landed:
// a silent failure would let storage disagree with the server and re-arm a
// trigger the owner switched off.
function saveEvents(endpoint: string, events: Events): boolean {
  try {
    localStorage.setItem(eventsKey(endpoint), JSON.stringify({ reply: events.reply, needsYou: events.needsYou }))
    return true
  } catch {
    // A full or blocked localStorage only costs the remembered flags.
    return false
  }
}

function forgetEvents(endpoint: string): boolean {
  try {
    localStorage.removeItem(eventsKey(endpoint))
    return true
  } catch {
    // As above.
    return false
  }
}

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
  // browser can tell it the endpoint is live again. The POST carries the flags
  // this device remembers: if the row was pruned, this POST re-creates it and
  // the store would otherwise apply both triggers on, disagreeing with the
  // boxes below; when nothing is remembered it omits `events`, so an endpoint the
  // server still knows keeps the flags it holds and opening the app never
  // re-arms a trigger the owner switched off. The echoed pair is what the store
  // holds, so it wins over the device copy (a device that lost its localStorage
  // learns the stored flags instead of showing both on and re-arming one later)
  // and is remembered. The component's own state is deliberately not a
  // dependency: enabling here must not re-POST twice.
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
        const remembered = loadRememberedEvents(saved.endpoint)
        const echo = await subscribe(
          remembered
            ? { endpoint: saved.endpoint, keys: saved.keys, events: remembered }
            : { endpoint: saved.endpoint, keys: saved.keys },
        )
        if (cancelled) return
        setActive({ endpoint: saved.endpoint, keys: saved.keys })
        const applied = echo ?? remembered ?? DEFAULT_EVENTS
        setEvents(applied)
        if (echo) saveEvents(saved.endpoint, echo)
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
      // The browser hands back the subscription it already holds when the
      // options match, so this endpoint may be one the store already knows
      // (reachable when a heal failed): POST the pair remembered for it, not the
      // defaults, or the store would re-arm a trigger the owner switched off.
      const posted = loadRememberedEvents(saved.endpoint) ?? DEFAULT_EVENTS
      const echo = await subscribe({ endpoint: saved.endpoint, keys: saved.keys, events: posted })
      const applied = echo ?? posted
      // Rendered and remembered as the server holds them, so the next open
      // agrees with the store.
      saveEvents(saved.endpoint, applied)
      setActive({ endpoint: saved.endpoint, keys: saved.keys })
      setEvents(applied)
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
    // The heal trusts the device copy, so a toggle the device cannot remember is
    // not sent: storage would disagree with the server and the next open would
    // re-arm the trigger the owner just switched off. Both boxes stay as they
    // were and nothing is POSTed.
    if (!saveEvents(active.endpoint, updated)) {
      setError('this device could not remember the change; nothing was sent')
      return
    }
    setEvents(updated)
    setPending(true)
    setError(null)
    void subscribe({ endpoint: active.endpoint, keys: active.keys, events: updated })
      .then((echo) => {
        if (echo) {
          setEvents(echo)
          saveEvents(active.endpoint, echo)
        }
      })
      .catch((err: unknown) => {
        setEvents(before)
        saveEvents(active.endpoint, before)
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
      // The server row is gone, so the remembered flags go with it; the next
      // enable starts from the defaults.
      const forgotten = forgetEvents(active.endpoint)
      setActive(null)
      setEvents(DEFAULT_EVENTS)
      if (!forgotten) setError('this device could not remember that notifications are off')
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
