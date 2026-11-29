import { hostAPI } from './hosts'

// Mirror of server/dispatch.go's dispatchOptions/dispatchRequest contract.
export interface DispatchRepo {
  path: string
  name: string
  crews: string[] // newest first, never empty-vs-missing ambiguity: always an array
  home?: string[] // subset of crews whose dispatcher pane lives in this repo — see server/dispatch.go's dispatchHomeCrews
  registered?: boolean
}

export interface TierChoice {
  default?: string
  trial?: string
  models: string[]
}

export interface DispatchOptions {
  repos: DispatchRepo[]
  tiers: string[]
  efforts: string[]
  plans: string[]
  engines: Record<string, string[]> // union across tiers
  // Models selectable per engine+tier; absent from older peers, which fall back to `engines`.
  tier_choices?: Record<string, Record<string, TierChoice>>
  dispatch_models_error?: string // why the CLI's model listing failed; engines/tier_models are then empty
  engine_order: string[] // display order; engines is a map and has none of its own
  tier_models: Record<string, Record<string, string>> // default model per engine+tier
  repo_roots?: string[]
  dispatcher_engines?: string[]
  dispatcher_engines_error?: string
  dispatch_attach?: boolean
  dispatch_attach_error?: string // why the `dispatch --help` probe failed
  dispatcher_attach?: boolean
}

export interface ImageUpload {
  name: string
  type: string
  data: string // bare base64
}

export const NEW_CREW = 'new'

export interface DispatchRequest {
  repo: string
  title: string
  spec?: string
  tier: string
  engine: string
  model: string
  effort: string
  plan?: string // server defaults to "required" when omitted; the form never sets it
  crew: string
  issue?: string
  images?: ImageUpload[]
}

// Mirror of the POST /api/dispatch response contract. `failed` covers every
// non-200 status: `error` is dispatch's own stderr on 422, or
// houston's own reason otherwise, always shown verbatim.
export type DispatchOutcome =
  | { kind: 'started'; workerId: string; branch: string; issueUrl?: string; crew?: string }
  | { kind: 'failed'; status: number; error: string; output?: string; workerId?: string; crew?: string }

export async function fetchDispatchOptions(host?: string): Promise<DispatchOptions> {
  const res = await fetch(hostAPI(host, 'dispatch/options'))
  if (!res.ok) {
    const text = await res.text()
    if (host && host !== 'local' && res.status === 404) {
      if (text.startsWith('no such host')) throw new Error("Linked host isn't one houston knows.")
      throw new Error(`Dispatch isn't available on ${host}.`)
    }
    throw new Error(`fetchDispatchOptions: ${res.status} ${text}`)
  }
  return (await res.json()) as DispatchOptions
}

interface DispatchSuccessBody {
  worker_id: string
  branch: string
  issue_url?: string
  output: string
  crew?: string
}

interface DispatchErrorBody {
  error: string
  output?: string
  worker_id?: string
  crew?: string
}

export async function submitDispatch(req: DispatchRequest, host?: string): Promise<DispatchOutcome> {
  let res: Response
  try {
    res = await fetch(hostAPI(host, 'dispatch'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(req),
    })
  } catch {
    return { kind: 'failed', status: 0, error: 'network error' }
  }
  let text: string
  try {
    text = await res.text()
  } catch {
    return { kind: 'failed', status: 0, error: 'network error' }
  }
  if (res.ok) {
    try {
      const body = JSON.parse(text) as DispatchSuccessBody
      return { kind: 'started', workerId: body.worker_id, branch: body.branch, issueUrl: body.issue_url, crew: body.crew }
    } catch {
      return { kind: 'failed', status: res.status, error: 'malformed response: ' + text.trim() }
    }
  }
  try {
    const body = JSON.parse(text) as DispatchErrorBody
    return { kind: 'failed', status: res.status, error: body.error, output: body.output, workerId: body.worker_id, crew: body.crew }
  } catch {
    return { kind: 'failed', status: res.status, error: text.trim() }
  }
}

export interface DispatcherRequest {
  repo: string
  tasks: string[]
  engine?: string
  model?: string
  effort?: string
  images?: ImageUpload[]
}

export type DispatcherOutcome =
  | { kind: 'started'; crew: string; session: string; window: string; pane: string; runId: string | undefined }
  | {
      kind: 'failed'
      status: number
      error: string
      output?: string
      crew?: string
      session?: string
      window?: string
      pane?: string
      busy?: boolean // restart only: the dispatcher is mid-turn and force was not set
      oldEnded?: boolean // restart only: the server had already ended the old dispatcher's pane
    }

interface DispatcherSuccessBody {
  crew: string
  session: string
  window: string
  pane: string
  run_id?: unknown
}

interface DispatcherErrorBody extends DispatchErrorBody {
  session?: string
  window?: string
  pane?: string
  busy?: boolean
  old_ended?: boolean
}

async function parseDispatcherResponse(res: Response): Promise<DispatcherOutcome> {
  let text: string
  try {
    text = await res.text()
  } catch {
    return { kind: 'failed', status: 0, error: 'network error' }
  }
  if (res.ok) {
    try {
      const body = JSON.parse(text) as DispatcherSuccessBody
      return {
        kind: 'started',
        crew: body.crew,
        session: body.session,
        window: body.window,
        pane: body.pane,
        runId: typeof body.run_id === 'string' ? body.run_id : undefined,
      }
    } catch {
      return { kind: 'failed', status: res.status, error: 'malformed response: ' + text.trim() }
    }
  }
  try {
    const body = JSON.parse(text) as DispatcherErrorBody
    return {
      kind: 'failed',
      status: res.status,
      error: body.error,
      output: body.output,
      crew: body.crew,
      session: body.session,
      window: body.window,
      pane: body.pane,
      busy: body.busy,
      oldEnded: body.old_ended,
    }
  } catch {
    return { kind: 'failed', status: res.status, error: text.trim() }
  }
}

async function postDispatcher(url: string, req: object): Promise<DispatcherOutcome> {
  let res: Response
  try {
    res = await fetch(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(req),
    })
  } catch {
    return { kind: 'failed', status: 0, error: 'network error' }
  }
  return parseDispatcherResponse(res)
}

export function submitDispatcher(req: DispatcherRequest, host?: string): Promise<DispatcherOutcome> {
  return postDispatcher(hostAPI(host, 'dispatch/dispatcher'), req)
}

export interface RestartRequest {
  engine?: string
  model?: string
  effort?: string
  force?: boolean
}

export function restartDispatcher(runId: string, req: RestartRequest): Promise<DispatcherOutcome> {
  return postDispatcher(`/api/runs/${encodeURIComponent(runId)}/restart`, req)
}

export interface CloseRequest {
  force?: boolean
}

export type CloseOutcome =
  | { kind: 'closed'; crew: string; liveWorkers: number }
  | { kind: 'failed'; status: number; error: string; busy?: boolean }

interface CloseBody {
  error?: string
  busy?: boolean
  crew?: string
  live_workers?: number
}

export async function closeDispatcher(runId: string, req: CloseRequest): Promise<CloseOutcome> {
  let res: Response
  let text: string
  try {
    res = await fetch(`/api/runs/${encodeURIComponent(runId)}/close`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(req),
    })
    text = await res.text()
  } catch {
    return { kind: 'failed', status: 0, error: 'network error' }
  }
  let body: CloseBody
  try {
    body = JSON.parse(text) as CloseBody
  } catch {
    return { kind: 'failed', status: res.status, error: text.trim() || `HTTP ${res.status}` }
  }
  if (res.ok) return { kind: 'closed', crew: body.crew ?? '', liveWorkers: body.live_workers ?? 0 }
  return { kind: 'failed', status: res.status, error: body.error ?? `HTTP ${res.status}`, busy: body.busy }
}
