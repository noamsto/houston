// "No houston tab is visible" presence: `POST /api/presence {visible, id}` keeps
// the server's suppression window fresh while this page is on screen, and ends
// it the moment the page goes away. The id is opaque per page load and never
// persisted; nothing here throws, since a failed heartbeat only means a push
// may arrive while the app is open.
const HEARTBEAT_MS = 20_000

type Presence = { visible: boolean; id: string }

function mintID(): string {
  const c = globalThis.crypto
  if (c && typeof c.randomUUID === 'function') return c.randomUUID()
  return Math.random().toString(36).slice(2) + Date.now().toString(36)
}

function post(body: Presence): void {
  try {
    void fetch('/api/presence', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }).catch(() => {
      // Offline, a 401, a proxy error: nothing to report, nothing to retry.
    })
  } catch {
    // A synchronous fetch failure must not break the caller's bootstrap.
  }
}

function isVisible(): boolean {
  return document.visibilityState === 'visible'
}

export function startPresence(): () => void {
  const id = mintID()
  let timer: ReturnType<typeof setInterval> | undefined
  let stopped = false

  const beat = () => post({ visible: true, id })
  const stopTimer = () => {
    if (timer !== undefined) {
      clearInterval(timer)
      timer = undefined
    }
  }
  // The heartbeat runs only while visible: a hidden page posts one `false`
  // instead of a stream of `true`s, and coming back to the page restarts it so
  // the server sees this client again.
  const startTimer = () => {
    stopTimer()
    timer = setInterval(() => {
      if (isVisible()) beat()
    }, HEARTBEAT_MS)
  }

  const onVisibilityChange = () => {
    if (stopped) return
    if (isVisible()) {
      beat()
      startTimer()
    } else {
      stopTimer()
      post({ visible: false, id })
    }
  }
  const onPageHide = () => {
    if (!stopped) post({ visible: false, id })
  }

  // A page that opens in a background tab announces nothing: a `visible` stamp
  // lasts 60s server-side, so an unseen tab would silence the phone with
  // nothing on screen. The `visibilitychange` handler starts the heartbeat when
  // the owner actually looks at it.
  if (isVisible()) {
    beat()
    startTimer()
  }
  document.addEventListener('visibilitychange', onVisibilityChange)
  window.addEventListener('pagehide', onPageHide)

  return () => {
    if (stopped) return
    stopped = true
    stopTimer()
    document.removeEventListener('visibilitychange', onVisibilityChange)
    window.removeEventListener('pagehide', onPageHide)
    post({ visible: false, id })
  }
}
