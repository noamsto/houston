// Check scaffolding, injected before the app loads (the browser side of
// voice-check.sh). It stubs only what fixture data cannot supply:
//   - navigator.mediaDevices.getUserMedia: a synthetic tone stream, so the
//     real MediaRecorder records a real clip with no microphone.
//   - run shape: the first live chat-capable run in /api/runs* responses and
//     the /api/runs/stream events is presented as the super agent, with a
//     terminal.
//   - that run's terminal: GET .../pending-input answers an empty prompt and
//     POST .../input answers 204, recording the body in
//     window.__voiceCheckInputs.
// Every other request and stream reaches houston untouched.
;(() => {
  const KEY = 'voiceCheckSuperRunId'
  const ENDED = new Set(['done', 'failed', 'ended'])
  window.__voiceCheckInputs = []

  // A plain-http origin has no mediaDevices, and the app would throw before it
  // loads.
  if (!navigator.mediaDevices) {
    Object.defineProperty(navigator, 'mediaDevices', { value: {}, configurable: true })
  }
  // The context is made and resumed inside the call: it runs in the Talk tap,
  // and a context made earlier starts suspended and records silence.
  navigator.mediaDevices.getUserMedia = async () => {
    const ctx = new AudioContext()
    await ctx.resume()
    const osc = ctx.createOscillator()
    const dest = ctx.createMediaStreamDestination()
    osc.connect(dest)
    osc.start()
    return dest.stream
  }

  const superId = () => sessionStorage.getItem(KEY)

  function patchRun(run) {
    if (!run || typeof run !== 'object' || typeof run.id !== 'string' || run.removed) return run
    let id = superId()
    if (!id && run.caps?.chat === true && !ENDED.has(run.state)) {
      id = run.id
      sessionStorage.setItem(KEY, id)
    }
    if (run.id !== id) return run
    return {
      ...run,
      role: 'dispatcher',
      crew: { ...(run.crew ?? {}), name: run.crew?.name ?? '', super: true },
      caps: { ...run.caps, terminal: true },
    }
  }

  function patchBody(json) {
    if (Array.isArray(json)) return json.map(patchRun)
    return patchRun(json)
  }

  const isRunsRead = (pathname) => pathname === '/api/runs' || /^\/api\/runs\/[^/]+$/.test(pathname)

  const realFetch = window.fetch.bind(window)
  window.fetch = async (input, init) => {
    const req = new Request(input, init)
    const url = new URL(req.url)
    const id = superId()
    const own = id && url.pathname.startsWith(`/api/runs/${encodeURIComponent(id)}/`)
    if (own && url.pathname.endsWith('/pending-input') && req.method === 'GET') {
      return Response.json({ text: '' })
    }
    if (own && url.pathname.endsWith('/input') && req.method === 'POST') {
      window.__voiceCheckInputs.push(await req.json())
      return new Response(null, { status: 204 })
    }
    const res = await realFetch(req)
    if (!res.ok || req.method !== 'GET' || !isRunsRead(url.pathname)) return res
    const patched = patchBody(await res.json())
    const headers = new Headers(res.headers)
    headers.delete('content-length')
    return new Response(JSON.stringify(patched), { status: res.status, statusText: res.statusText, headers })
  }

  const RealEventSource = window.EventSource
  window.EventSource = class extends RealEventSource {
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
