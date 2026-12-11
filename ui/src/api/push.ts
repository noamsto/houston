// The browser half of the Web Push routes (`GET /api/push/vapid`, `POST` and
// `DELETE /api/push/subscribe`). Same-origin fetch only: the token is the
// same-origin cookie, exactly like `crewAction.ts`, so there is no auth header.
export interface PushSubscriptionJSON {
  endpoint: string
  keys: { p256dh: string; auth: string }
  events?: { reply: boolean; needsYou: boolean }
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

export async function subscribe(sub: PushSubscriptionJSON): Promise<void> {
  const res = await fetch('/api/push/subscribe', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(sub),
  })
  if (res.ok) return
  let text = ''
  try {
    text = await res.text()
  } catch {
    // A body read failure on an error response still carries the status.
  }
  throw reasonOrStatus(text, res.status, 'subscribe')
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
