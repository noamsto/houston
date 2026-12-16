// Addresses a terminal by run id; the server resolves the live pane. Every
// terminal consumer (socket path, composer sends) goes through this module.
export type TerminalAddress = { kind: 'run'; id: string }

// Private-use close code: the pane's tmux server changed underneath the
// socket. usePaneSocket must not auto-retry on this code.
export const WS_CLOSE_SERVER_CHANGED = 4409

export function terminalKey(a: TerminalAddress): string {
  return `run:${a.id}`
}

export function terminalSocketPath(a: TerminalAddress): string {
  return `/api/runs/${encodeURIComponent(a.id)}/terminal`
}

// A text or image body can already be in the pane when the client timer fires,
// because the server may have typed it and then failed to answer in time.
const longSendTimeout = 'timed out — the text may have been partly sent; check the agent before resending'

// Resolves to a short reason on failure, null on success.
async function request(url: string, init: RequestInit, onTimeout = 'timed out', timeoutMs = 15000): Promise<string | null> {
  try {
    const res = await fetch(url, { method: 'POST', signal: AbortSignal.timeout(timeoutMs), ...init })
    if (res.ok) return null
    if (res.status === 401) return 'session expired — reload'
    if (res.status === 502) {
      try {
        const body: unknown = await res.json()
        if (body !== null && typeof body === 'object' && 'partial' in body && body.partial === true) {
          return 'may have been partly sent — check the agent before resending'
        }
      } catch {
        // A missing or unreadable body is still a plain 502.
      }
    }
    if (res.status === 409) {
      try {
        const body = (await res.text()).trim()
        if (body) return `can't send: ${body}`
      } catch {
        // An unreadable body is still a plain 409.
      }
    }
    return `HTTP ${res.status}`
  } catch (e) {
    return e instanceof DOMException && e.name === 'TimeoutError' ? onTimeout : 'offline'
  }
}

const runInput = (id: string, body: unknown, onTimeout?: string, timeoutMs?: number) =>
  request(
    `/api/runs/${encodeURIComponent(id)}/input`,
    {
      body: JSON.stringify(body),
      headers: { 'Content-Type': 'application/json' },
    },
    onTimeout,
    timeoutMs,
  )

export interface TerminalImage {
  name: string
  type: string
  data: string
}

export interface SendOpts {
  clearFirst?: boolean
}

export type PendingInput = { ok: true; text: string } | { ok: false }

// Text already typed at the agent's prompt in the terminal. A failed read
// (older peer, offline, unreadable body) is told apart from an empty prompt.
export async function readPendingInput(a: TerminalAddress): Promise<PendingInput> {
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(a.id)}/pending-input`, { signal: AbortSignal.timeout(5000) })
    if (!res.ok) return { ok: false }
    const body: unknown = await res.json()
    if (body === null || typeof body !== 'object') return { ok: false }
    if (!('text' in body)) return { ok: true, text: '' }
    return typeof body.text === 'string' ? { ok: true, text: body.text } : { ok: false }
  } catch {
    return { ok: false }
  }
}

// '' when nothing is typed or when it cannot be read.
export async function fetchPendingInput(a: TerminalAddress): Promise<string> {
  const read = await readPendingInput(a)
  return read.ok ? read.text : ''
}

export function sendText(a: TerminalAddress, text: string, opts?: SendOpts): Promise<string | null> {
  return runInput(a.id, { type: 'text', text, ...(opts?.clearFirst ? { clear_first: true } : {}) }, longSendTimeout)
}

export function sendKey(a: TerminalAddress, key: string): Promise<string | null> {
  return runInput(a.id, { type: 'key', key })
}

// Tens of MiB over a phone connection outlast the default timeout.
const imageSendTimeoutMs = 60000

export function sendImages(a: TerminalAddress, text: string, images: TerminalImage[], opts?: SendOpts): Promise<string | null> {
  return runInput(a.id, { type: 'image', text, images, ...(opts?.clearFirst ? { clear_first: true } : {}) }, longSendTimeout, imageSendTimeoutMs)
}

export type ModelSetting = { model: string } | { effort: string }

// Switches a Claude run's model or effort; the server types the slash command
// only into an idle, empty prompt and answers 409 otherwise.
export function sendModelSetting(a: TerminalAddress, setting: ModelSetting): Promise<string | null> {
  return request(`/api/runs/${encodeURIComponent(a.id)}/model`, {
    body: JSON.stringify(setting),
    headers: { 'Content-Type': 'application/json' },
  })
}

// Delivers the messages queued behind a running Claude turn at once. Claude
// interrupts the current step to do it; the server sends the chord only while
// the pane shows its "send now" hint and answers 409 otherwise.
export function sendNow(a: TerminalAddress): Promise<string | null> {
  return request(`/api/runs/${encodeURIComponent(a.id)}/send-now`, { method: 'POST' })
}
