// The browser half of the Web Push routes (`GET /api/push/vapid`, `POST` and
// `DELETE /api/push/subscribe`). Same-origin fetch only: the token is the
// same-origin cookie, exactly like `crewAction.ts`, so there is no auth header.
export interface PushEvents {
  reply: boolean
  needsYou: boolean
}

export interface PushSubscriptionJSON {
  endpoint: string
  keys: { p256dh: string; auth: string }
  events?: PushEvents
}

export function isEvents(value: unknown): value is PushEvents {
  if (!value || typeof value !== 'object') return false
  const flags = value as { reply?: unknown; needsYou?: unknown }
  return typeof flags.reply === 'boolean' && typeof flags.needsYou === 'boolean'
}

// The pair the store now holds, from the route's `{"events":{…}}` body; null
// when the route answered without one.
function echoedEvents(body: unknown): PushEvents | null {
  if (!body || typeof body !== 'object') return null
  const events = (body as { events?: unknown }).events
  return isEvents(events) ? { reply: events.reply, needsYou: events.needsYou } : null
}

function reasonOrStatus(text: string, status: number, what: string): Error {
  const reason = text.trim()
  // The server answers 400 with the reason as a plain-text body, so the reason
  // is shown verbatim. Anything else (a proxy page, an empty body) keeps its
  // status, which is what the caller reports.
  if (status === 400 && reason !== '') return new Error(reason)
  return new Error(`${what} failed: HTTP ${status}${reason ? `: ${reason}` : ''}`)
}

export async function fetchVapidKey(): Promise<string> {
  const res = await fetch('/api/push/vapid')
  if (!res.ok) throw new Error(`vapid key request failed: HTTP ${res.status}`)
  const body: unknown = await res.json()
  const publicKey = typeof body === 'object' && body !== null ? (body as { publicKey?: unknown }).publicKey : undefined
  if (typeof publicKey !== 'string' || publicKey === '') throw new Error('vapid key request failed: malformed response')
  return publicKey
}

// The POST succeeds when the server accepted the subscription; the resolved pair
// is what the store actually holds for it (the add may have applied the posted
// flags, or kept those of a row it already knew). A missing, 204 or unreadable
// body is not a failure: it resolves null, and the caller must not invent a pair
// from it — the store's echo is the only confirmation of what it holds, so the
// caller falls back to the pair this device remembered, or treats the pair as
// unknown.
export async function subscribe(sub: PushSubscriptionJSON): Promise<PushEvents | null> {
  const res = await fetch('/api/push/subscribe', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(sub),
  })
  if (!res.ok) {
    let text = ''
    try {
      text = await res.text()
    } catch {
      // A body read failure on an error response still carries the status.
    }
    throw reasonOrStatus(text, res.status, 'subscribe')
  }
  try {
    return echoedEvents(await res.json())
  } catch {
    // As above: a 204 or a body that is not JSON leaves the posted pair.
    return null
  }
}

export async function unsubscribe(endpoint: string): Promise<void> {
  const res = await fetch('/api/push/subscribe', {
    method: 'DELETE',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ endpoint }),
  })
  if (res.ok) return
  let text = ''
  try {
    text = await res.text()
  } catch {
    // As above: fall back to the status.
  }
  throw reasonOrStatus(text, res.status, 'unsubscribe')
}
