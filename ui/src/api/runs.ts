// Mirror of runs.State (Go). Exactly one state means "a human is required".
// Can also be '' on the wire: a crew layer that has nothing left to say (R5)
// publishes no state opinion, and runtime already tolerates the empty value.
export type RunState =
  | 'thinking'
  | 'running'
  | 'blocked'
  | 'compacting'
  | 'review'
  | 'done'
  | 'failed'
  | 'idle'

export interface TmuxRef {
  session: string
  window: number
  pane_id: string
}

export interface IssueRef {
  id: string
  title?: string
  url?: string
  provider?: string
}

export interface PRRef {
  number: string
  state?: string
  check_state?: string
  mergeable?: string
  draft?: boolean
  url?: string
}

export interface CrewRef {
  name: string // crew id; '' when only tmux knows this run — such a run belongs to no crew group
  codename?: string
  color?: string // always '#rrggbb' when present; never a tmux colour name
  tier?: string
  title?: string // task title from the dispatch record
  model?: string
  detail?: string // latest status detail — the live phase
  super?: boolean // the super agent's run
  inferred?: boolean // named from local evidence, not crew's registry: display only, crew-scoped actions are refused
  history?: boolean // one of this worker's past or extra sessions, not the worker itself
  sessions?: number // dispatch + resume rows seen for this worker
  home?: string // project of the repo whose bus holds this crew's dir; absent when none or several do
  origin?: string // 'local' | 'remote_worker' | 'peer' from crew's view; absent when crew did not say
  host?: string // crew's host name for a remote_worker or peer row
  attention?: CrewAttention[] // crew's attention items for this worker (a dispatcher run: its crew-scoped items)
  live_workers?: number // dispatcher runs: the crew's unfinished workers; absent when none
  view_notice?: string // dispatcher runs: why crew's view is unavailable or unsupported; a held worker (stale): crew could not read its roster
}

export interface CrewAttention {
  id: string
  kind: string
  severity: string
  message: string
  since: number // unix seconds the item has been open since
  command?: string // display-only text for an item houston will not run
  action?: CrewAction
}

export interface CrewAction {
  verb: string
  label: string
  command: string
  needs_input: boolean
  pr?: number
}

export interface TrailChip {
  tool: string
  hint?: string
  done: boolean
  error?: boolean
}

export interface Activity {
  tool?: string
  hint?: string
  message?: string
  task?: string
  trail?: TrailChip[]
  turn?: number
}

export interface BackgroundTask {
  id: string
  kind: string // "shell" | "monitor"
  hint?: string
  since?: number // unix seconds
}

export interface ContextUsage {
  used: number
  limit?: number // absent when the model's window is unknown
}

export interface Question {
  text: string
  via: string // "pane" | "crew" (legacy "watchdog" is no longer produced)
  // "turn": the turn ended on a question the transcript already shows;
  // "dialog" | "ask" | "crew" need their own surface. Absent on older servers.
  kind?: 'turn' | 'dialog' | 'ask' | 'crew'
}

export interface Tokens {
  input: number
  output: number
}

export interface Caps {
  terminal: boolean
  reply: boolean
  kill: boolean
  chat?: boolean
}

// Mirror of runs.Attention (Go). Absent means nothing to flag. `needs-you` is
// exactly state === 'blocked'; `stuck`, `done` and `standby` (a dispatcher idle
// while its workers run) are calmer, never urgent.
export type Attention = 'needs-you' | 'stuck' | 'done' | 'standby'

// Mirror of runs.Run.
//
// A removal arrives as an ordinary `update` event carrying only `id` and
// `removed: true` — every other field is empty, so consumers must check
// `removed` before reading anything else.
export interface Run {
  id: string
  host?: string
  agent: string
  state: RunState
  attention?: Attention
  attention_note?: string // houston-worded reason, set for stuck
  repo?: string
  project?: string // main repo name, stable across a repo's worktrees
  role?: 'dispatcher' | 'worker' // absent = solo
  branch?: string
  worktree?: string
  draft_key?: string // opaque id of the session behind a pane run; keys unsent composer drafts; kept across a same-pane session handoff
  continued_from?: string // id of the run holding the earlier session this one replaced on the same pane
  tmux?: TmuxRef
  issue?: IssueRef
  pr?: PRRef
  crew?: CrewRef
  activity: Activity
  question?: Question
  tokens: Tokens
  context?: ContextUsage // Claude Code and pi: how full the context window is
  model?: string // latest assistant message's model id, from the transcript
  effort?: string // Claude only: the effort that message recorded
  spend_usd?: number // pi only: sum of the cost pi recorded per message
  background?: BackgroundTask[] // outstanding background shells/monitors (Claude only)
  started_at?: number // unix seconds the run was first seen; never changes while it lives (`since` is when its current state began)
  since?: number
  updated_at: number
  stale?: boolean
  super_pane?: boolean // the pane carries @crew_role=super: a spoofable hint that hides restart/close and labels a dispatcher, never pins
  caps: Caps
  removed?: boolean
}

// Mirror of server/runs_reply.go's response contract. `refused` (409, the
// worker's own stderr) and `failed` (502/504/network, houston's fault) must
// stay distinct — collapsing them is what makes "surface the failure
// honestly" untestable.
export type ReplyOutcome =
  | { kind: 'delivered' }
  | { kind: 'refused'; reason: string }
  | { kind: 'rejected'; reason: string }
  | { kind: 'failed'; reason: string }

export async function replyRun(id: string, text: string): Promise<ReplyOutcome> {
  let res: Response
  try {
    res = await fetch(`/api/runs/${id}/reply`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text }),
    })
  } catch {
    return { kind: 'failed', reason: 'network error' }
  }
  if (res.status === 204) return { kind: 'delivered' }
  // http.Error appends a trailing newline server-side; trim it, not the text itself.
  const reason = (await res.text()).trim()
  if (res.status === 409) return { kind: 'refused', reason }
  if (res.status === 400 || res.status === 404 || res.status === 413) return { kind: 'rejected', reason }
  return { kind: 'failed', reason }
}
