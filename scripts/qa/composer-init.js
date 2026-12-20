// Check scaffolding for composer-fit.sh, registered after voice-init.js. The
// fixture has no working run, so the run voice-init.js presents as the super
// agent is shown as running (or idle) according to localStorage.composerFitState.
;(() => {
  const state = () => localStorage.getItem('composerFitState') || 'running'
  const patchRun = (run) => {
    if (!run || typeof run !== 'object' || run.id !== sessionStorage.getItem('voiceCheckSuperRunId')) return run
    return { ...run, state: state() }
  }
  const patchBody = (json) => (Array.isArray(json) ? json.map(patchRun) : patchRun(json))
  const isRunsRead = (pathname) => pathname === '/api/runs' || /^\/api\/runs\/[^/]+$/.test(pathname)

  const prevFetch = window.fetch.bind(window)
  window.fetch = async (input, init) => {
    const req = new Request(input, init)
    const res = await prevFetch(req)
    if (!res.ok || req.method !== 'GET' || !isRunsRead(new URL(req.url).pathname)) return res
    const headers = new Headers(res.headers)
    headers.delete('content-length')
    return new Response(JSON.stringify(patchBody(await res.json())), { status: res.status, statusText: res.statusText, headers })
  }

  const PrevEventSource = window.EventSource
  window.EventSource = class extends PrevEventSource {
    constructor(url, init) {
      super(url, init)
      this.__runs = new URL(url, location.href).pathname === '/api/runs/stream'
    }

    addEventListener(type, listener, options) {
      if (!this.__runs || (type !== 'snapshot' && type !== 'update')) {
        return super.addEventListener(type, listener, options)
      }
      return super.addEventListener(
        type,
        (ev) => {
          const data = JSON.stringify(patchBody(JSON.parse(ev.data)))
          const patched = new MessageEvent(ev.type, { data, lastEventId: ev.lastEventId, origin: ev.origin })
          if (typeof listener === 'function') listener.call(this, patched)
          else listener.handleEvent(patched)
        },
        options,
      )
    }
  }
})()
