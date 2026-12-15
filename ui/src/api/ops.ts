// Mirror of server/ops_api.go opsResponse and the crewview types it carries.

export interface UsageWindow {
  key: string
  pool?: string
  used_pct: number
  resets_at?: number // unix seconds
  ahead_pts?: number // used minus elapsed, in points; absent when unknown
  verdict?: string // crew's own advice for the window, verbatim
}

export interface Spend {
  spend_usd?: number
  target_usd?: number
  target_source?: string // where crew took the target from: config or key_limit
  key_limit_usd?: number
  key_limit_left_usd?: number
  elapsed_pct?: number
  projected_usd?: number
  projection?: string
}

export interface EngineUsage {
  name: string
  enabled: boolean
  known: boolean
  plan?: string
  unlimited?: boolean
  limit_reached?: string
  limit_resets_at?: number
  windows: UsageWindow[]
  spend?: Spend
}

export interface Usage {
  fetched_at?: number
  engines: EngineUsage[]
  warnings?: string[]
}

export interface LocalModel {
  id: string
  max_concurrent: number
  in_use: number
}

export interface EngineGate {
  engine: string
  in_budget: boolean
  limit_reached: boolean
  hot_windows: string[]
}

export interface Capacity {
  slot_budget: number
  slot_weight: number
  slot_free: number
  load1?: number
  cores?: number
  load_over: boolean
  local_models: LocalModel[]
  gates: EngineGate[]
}

export interface OpsHost {
  name: string
  online: boolean | null // null: crew has not probed the host
  peer?: boolean
  error?: string
}

export interface RunSettings {
  dispatcher_agent?: string
  model?: string
  effort?: string
  auto_compact?: number
  handoff_warn_tokens?: number
  engines: Record<string, boolean>
}

export interface QueuedTask {
  id: string
  ref?: string
  title?: string
  after: string[]
}

export interface Hold {
  id: string
  ref?: string
  title?: string
  tier?: string
  engine?: string
  window?: string
  resets_at?: number
  fleet?: boolean
}

export interface OpsCrew {
  crew: string
  queue: QueuedTask[]
  queue_error?: string
  holds: Hold[]
  holds_error?: string
}

export interface Policy {
  name: string
  kind: string
  text?: string
  grants?: string[]
}

export interface OpsPolicies {
  project: string
  policies: Policy[]
  error?: string
}

export interface Ops {
  generated_at: number
  usage?: Usage
  usage_error?: string
  capacity?: Capacity
  hosts: OpsHost[]
  capacity_error?: string
  settings?: RunSettings
  settings_error?: string
  crews: OpsCrew[]
  policies: OpsPolicies[]
}

export async function fetchOps(signal?: AbortSignal): Promise<Ops> {
  const res = await fetch('/api/ops', { signal })
  if (!res.ok) throw new Error(`fetchOps: ${res.status} ${(await res.text()).trim()}`)
  return (await res.json()) as Ops
}
