import { useEffect, useRef, useState } from 'react'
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

// The pair last applied to this endpoint on this device, mirroring what the
// store holds. It outlives a prune — when a push service rejects an endpoint
// (404/410) the sender deletes the row, and only this copy still knows which
// triggers the owner wanted — so the mount heal re-creates the row from it.
//
// From then on the store's echo is the confirmation: a rendered or posted pair
// is one the echo or this copy supplied, never a default, since a guess would be
// stored (an omitted `events` field fills with `true`) and a checkbox would
// serialise it back on the first tap.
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
  // null means the pair is unknown: neither the store nor this device has told
  // the control which triggers are on.
  const [events, setEvents] = useState<Events | null>(null)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // Counts the owner's writes (enable, toggle, disable). A request that started
  // earlier applies its echo only if no later write has begun: the mount heal
  // and a toggle are in flight while the controls stay live, and a late, stale
  // echo must not overwrite what the owner just chose.
  const writeGen = useRef(0)

  // On mount, if this browser already holds a subscription, re-POST it: the
  // server prunes an endpoint a push service rejected (404/410), and only the
  // browser can tell it the endpoint is live again. The POST carries the flags
  // this device remembers, or omits `events` when it remembers none, which is
  // how it says "keep what you hold". The echoed pair is what the store holds,
  // so it wins and is remembered in turn; with neither an echo nor a remembered
  // pair the pair stays unknown and no checkbox is shown. The component's own
  // state is deliberately not a dependency: enabling here must not re-POST twice.
  useEffect(() => {
    if (!supportsPush() || window.isSecureContext === false) return
    if (Notification.permission !== 'granted') return
    let cancelled = false
    const gen = writeGen.current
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
        if (cancelled || writeGen.current !== gen) return
        setActive({ endpoint: saved.endpoint, keys: saved.keys })
        const applied = echo ?? remembered
        setEvents(applied)
        if (applied && echo) saveEvents(saved.endpoint, echo)
      } catch (err) {
        if (!cancelled && writeGen.current === gen) setError(errorText(err))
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
      // The browser hands back the subscription it already holds when the options
      // match, so this endpoint may be one the store already knows: POST the pair
      // remembered for it, or nothing at all — never a default, which would
      // re-arm a trigger the owner switched off.
      const remembered = loadRememberedEvents(saved.endpoint)
      const echo = await subscribe(
        remembered
          ? { endpoint: saved.endpoint, keys: saved.keys, events: remembered }
          : { endpoint: saved.endpoint, keys: saved.keys },
      )
      const applied = echo ?? remembered
      // Bumped only here, once enable has something to apply: a failed enable
      // must leave a heal that succeeded free to show the subscription.
      writeGen.current++
      // Rendered and remembered as the server holds them, so the next open
      // agrees with the store; with no echo the remembered pair is all there is.
      setActive({ endpoint: saved.endpoint, keys: saved.keys })
      setEvents(applied)
      if (applied && echo) saveEvents(saved.endpoint, echo)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setPending(false)
    }
  }

  function toggleEvent(name: keyof Events, next: boolean) {
    // An unknown pair has no box to toggle: a checkbox over a guess would
    // serialise that guess to the store.
    if (!active || !events) return
    const updated = { ...events, [name]: next }
    // The heal trusts the device copy, so a toggle this device cannot remember
    // is not sent: storage would disagree with the server and the next open
    // would re-arm the trigger the owner just switched off. Both boxes stay as
    // they were and nothing is POSTed.
    if (!saveEvents(active.endpoint, updated)) {
      setError('this device could not remember the change; nothing was sent')
      return
    }
    const gen = ++writeGen.current
    setEvents(updated)
    setPending(true)
    setError(null)
    const send = () => subscribe({ endpoint: active.endpoint, keys: active.keys, events: updated })
    // A lost response rejects like a refused one, and the store writes before
    // it answers, so a failed POST may have landed. Re-sending the same pair is
    // safe either way; omitting `events` would re-create a pruned row with both
    // triggers on. If the retry fails too, the store's pair is unknown, but the
    // device copy keeps the owner's choice for the next heal to send.
    void send()
      .catch(send)
      .then((echo) => {
        if (echo && writeGen.current === gen) {
          setEvents(echo)
          saveEvents(active.endpoint, echo)
        }
      })
      .catch((err: unknown) => {
        if (writeGen.current !== gen) return
        setEvents(null)
        setError(errorText(err))
      })
      .finally(() => setPending(false))
  }

  async function disable() {
    if (!active) return
    writeGen.current++
    setPending(true)
    setError(null)
    try {
      await unsubscribe(active.endpoint)
      const existing = await currentSubscription()
      if (existing) await existing.unsubscribe()
      // The server row is gone, so the remembered flags go with it; the next
      // enable starts from what the store answers, not from a guess.
      const forgotten = forgetEvents(active.endpoint)
      setActive(null)
      setEvents(null)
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
  } else if (active && events === null) {
    // On, but the store never told this device which triggers it holds. Showing
    // both boxes ticked would be a guess that the first tap serialises, so the
    // control says what it knows and only offers to turn notifications off.
    body = (
      <div className="fleet-notify-on">
        <span className="fleet-notify-state">Notifications are on</span>
        <p className="fleet-notify-hint">
          Couldn't read your notification triggers from houston; reopen the app to reload them.
        </p>
        <button type="button" className="fleet-notify-off" disabled={pending} onClick={() => void disable()}>
          Turn off
        </button>
      </div>
    )
  } else if (active && events) {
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
