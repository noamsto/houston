import type { ChatMeta, ChatUpdate } from '../api/chat'

/** Seq-ascending, deduped by id — a later update with the same id wins. */
export function mergeUpdates(existing: ChatUpdate[], incoming: ChatUpdate[]): ChatUpdate[] {
  const byId = new Map<string, ChatUpdate>()
  for (const u of existing) byId.set(u.id, u)
  for (const u of incoming) byId.set(u.id, u)
  return Array.from(byId.values()).sort((a, b) => a.seq - b.seq)
}

/**
 * Ids of the `agent_message_chunk`s that are commentary: explicitly marked
 * so, or sharing a messageId with a later tool_call in the same stream (the
 * reader emits text before the tool call that follows it is known). One
 * backwards pass over seq-ascending `sorted`.
 */
function commentaryIds(sorted: ChatUpdate[]): Set<string> {
  const ids = new Set<string>()
  const laterToolMessageIds = new Set<string>()
  for (let i = sorted.length - 1; i >= 0; i--) {
    const u = sorted[i]
    const meta = u._meta
    if (u.sessionUpdate === 'tool_call') {
      if (meta?.messageId) laterToolMessageIds.add(meta.messageId)
    } else if (u.sessionUpdate === 'agent_message_chunk') {
      if (meta?.phase === 'commentary' || (meta?.messageId && laterToolMessageIds.has(meta.messageId))) ids.add(u.id)
    }
  }
  return ids
}

function textOf(u: ChatUpdate): string {
  return (u.content ?? [])
    .filter((c) => c.type === 'content')
    .map((c) => (c.type === 'content' ? c.content.text : ''))
    .join('')
}

/**
 * A non-empty string-valued `_meta` key. `_meta` is an `unknown` bag and
 * empty ids must never compare equal.
 */
function metaString(meta: ChatMeta | undefined, key: string): string | undefined {
  const v = meta?.[key]
  return typeof v === 'string' && v !== '' ? v : undefined
}

export interface UserItem {
  kind: 'user'
  id: string
  text: string
  seq: number
}

export interface DividerItem {
  kind: 'divider'
  id: string
  text: string
  summary?: string
  seq: number
}

export interface AssistantItem {
  kind: 'assistant'
  id: string
  text: string
  commentary: boolean
  /**
   * `false` when the turn that produced this reply answers harness content
   * rather than the owner's own message. Absent means narrated: an
   * unrecognised shape fails open.
   */
  narrate?: boolean
  seq: number
}

export interface ToolCall {
  toolCallId: string
  tool: string
  title?: string
  kind?: string
  status?: string
  subagent?: string
  seq: number
}

export interface ToolRow {
  tool: string
  kind?: string
  title?: string
  status?: string
  count: number
  failed: boolean
}

export interface ToolsItem {
  kind: 'tools'
  id: string
  calls: ToolCall[]
  rows: ToolRow[]
  seq: number
}

export interface QuestionItem {
  kind: 'question'
  id: string
  call: ToolCall
  seq: number
}

export type ChatItem = UserItem | DividerItem | AssistantItem | ToolsItem | QuestionItem

function isFailed(call: ToolCall): boolean {
  return call.status === 'failed'
}

/** Consecutive calls of the same tool AND same failed-ness merge. */
function toolRows(calls: ToolCall[]): ToolRow[] {
  const rows: ToolRow[] = []
  for (const call of calls) {
    const failed = isFailed(call)
    const last = rows[rows.length - 1]
    if (last && last.tool === call.tool && last.failed === failed) {
      last.title = call.title
      last.status = call.status
      last.count++
    } else {
      rows.push({ tool: call.tool, kind: call.kind, title: call.title, status: call.status, count: 1, failed })
    }
  }
  return rows
}

export function toolRowLabel(row: ToolRow): string {
  return row.count > 1 ? `${row.tool} ×${row.count}` : row.tool
}

const DIVIDER_LABELS = new Map([
  ['task-notification', 'background task finished'],
  ['pi-branch', 'switched branch'],
  ['pi-compaction', 'context compacted'],
  ['claude-compaction', 'context compacted'],
  ['session-start', 'new session'],
])

function clock(ts: number): string {
  const d = new Date(ts)
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

/**
 * Origin classes over a user chunk's `_meta.origin` (see docs/ "Chat"): what
 * the chunk means for the turn it lands in.
 *
 * - owner: no origin at all (a human prompt, a legacy plain prompt, a queued
 *   attachment). An absent origin is the only owner case.
 * - wake: harness-injected input, which starts a turn of its own unless the
 *   engine appended it to a user entry of the current turn.
 * - neutral: a divider that continues the current turn (its owner ids stay).
 * - hidden: harness-injected input that renders nothing but still breaks an
 *   assistant/tool run, like any user chunk.
 */
const WAKE = new Set(['task-notification', 'system-reminder', 'pi-custom'])
const NEUTRAL = new Set(DIVIDER_LABELS.keys())
const HIDDEN = new Set(['system-reminder', 'pi-custom'])

/** A chunk the harness wrote: never the owner's own message. */
function isInjected(origin: string | undefined): boolean {
  return origin !== undefined && (WAKE.has(origin) || NEUTRAL.has(origin))
}

/**
 * Turns the update list into render items in stream order: a user bubble, a
 * divider (task notification, pi branch switch, compaction or a new session),
 * assistant text (consecutive chunks sharing a messageId joined), or a tools
 * row collapsing a run of consecutive tool_calls (tool_call_update never breaks
 * the run — it folds into its call by toolCallId). Each item's `seq` is the
 * minimum seq of its members. An assistant item also carries `narrate: false`
 * when the turn it answers was started by harness content, and a hidden origin
 * chunk (a system reminder, a pi custom message) renders nothing at all while
 * still breaking the run it lands in. A `_meta.hidden` update (a super crew
 * segment's opening handoff turn) is skipped here only: it keeps its seq in the
 * raw list, so reconciliation and bubbles are unaffected.
 */
export function buildItems(updates: ChatUpdate[]): ChatItem[] {
  const sorted = [...updates].sort((a, b) => a.seq - b.seq)
  const commentary = commentaryIds(sorted)
  const items: ChatItem[] = []
  const toolCallsById = new Map<string, ToolCall>()

  let currentTools: ToolsItem | null = null
  let currentAssistant: AssistantItem | null = null
  let currentAssistantMessageId: string | undefined
  // Origin-class fold: whether the current turn answers the owner (narrated) or
  // a harness wake-up (silent), and the `entryId`s of the user chunks emitted in
  // it — what an injected chunk may be parented to. Starts owner, so a stream
  // with no user chunk is narrated. The fold is relative to the loaded window,
  // which can start mid-turn: when no user chunk carrying an `entryId` has been
  // seen yet there is nothing to parent to, so an injected chunk rides and the
  // owner's own reply is never silenced.
  let turn: 'owner' | 'harness' = 'owner'
  let turnEntryIds = new Set<string>()

  for (const u of sorted) {
    if (u._meta?.hidden) continue

    if (u.sessionUpdate === 'user_message_chunk') {
      currentTools = null
      currentAssistant = null
      currentAssistantMessageId = undefined
      const origin = metaString(u._meta, 'origin')
      const parentId = metaString(u._meta, 'parentId')
      const entryId = metaString(u._meta, 'entryId')
      if (origin === undefined) {
        turn = 'owner'
        turnEntryIds = new Set()
      } else if (origin !== undefined && WAKE.has(origin)) {
        // A wake-up rides inside the current owner turn when the engine appended
        // it to a user entry emitted in that turn (a session-start reminder,
        // hookyard's advisory); otherwise it starts a turn of its own. A window
        // that starts mid-turn shows no user entry at all, so an injected chunk
        // with nothing to parent to rides (fail open).
        const rides =
          turn === 'owner' && (turnEntryIds.size === 0 || (parentId !== undefined && turnEntryIds.has(parentId)))
        if (!rides) turn = 'harness'
      }
      // A NEUTRAL origin is a divider that continues the turn: nothing changes.
      // Register the entry id before skipping a hidden-origin chunk: an engine
      // chains injected chunks (the next one's parentId is the previous one's
      // entryId), so a hidden chunk's own id is what the next chunk rides on.
      if (entryId !== undefined) turnEntryIds.add(entryId)
      if (origin !== undefined && HIDDEN.has(origin)) continue
      const label = origin ? DIVIDER_LABELS.get(origin) : undefined
      if (label) {
        // The marker's ts is 0 when the server could not parse it: a clock then
        // would fabricate the local 1970 offset, so the label stands bare.
        const text = origin === 'session-start' && u.ts > 0 ? `${label} · ${clock(u.ts)}` : label
        const summary = origin === 'task-notification' ? '' : textOf(u)
        items.push({ kind: 'divider', id: u.id, text, ...(summary && { summary }), seq: u.seq })
      } else {
        items.push({ kind: 'user', id: u.id, text: textOf(u), seq: u.seq })
      }
      continue
    }

    if (u.sessionUpdate === 'agent_message_chunk') {
      currentTools = null
      const messageId = u._meta?.messageId
      if (currentAssistant && messageId && messageId === currentAssistantMessageId) {
        currentAssistant.text += '\n\n' + textOf(u)
        currentAssistant.commentary = currentAssistant.commentary || commentary.has(u.id)
      } else {
        const item: AssistantItem = { kind: 'assistant', id: u.id, text: textOf(u), commentary: commentary.has(u.id), seq: u.seq }
        // Silent only for a harness turn; absent (narrated) otherwise.
        if (turn === 'harness') item.narrate = false
        currentAssistant = item
        currentAssistantMessageId = messageId
        items.push(item)
      }
      continue
    }

    if (u.sessionUpdate === 'tool_call') {
      currentAssistant = null
      currentAssistantMessageId = undefined
      const call: ToolCall = {
        toolCallId: u.toolCallId ?? u.id,
        tool: u._meta?.tool ?? u.title ?? 'tool',
        title: u.title,
        kind: u.kind,
        status: u.status,
        subagent: u._meta?.subagent,
        seq: u.seq,
      }
      toolCallsById.set(call.toolCallId, call)
      if (call.tool === 'AskUserQuestion') {
        currentTools = null
        items.push({ kind: 'question', id: u.id, call, seq: u.seq })
        continue
      }
      if (!currentTools) {
        currentTools = { kind: 'tools', id: u.id, calls: [], rows: [], seq: u.seq }
        items.push(currentTools)
      }
      currentTools.calls.push(call)
      continue
    }

    if (u.sessionUpdate === 'tool_call_update') {
      const call = u.toolCallId ? toolCallsById.get(u.toolCallId) : undefined
      if (call) {
        if (u.status) call.status = u.status
        if (u.title) call.title = u.title
        if (u._meta?.subagent) call.subagent = u._meta.subagent
      }
      continue
    }
  }

  for (const item of items) {
    if (item.kind === 'tools') item.rows = toolRows(item.calls)
  }

  return items
}

export interface Optimistic {
  localId: string
  text: string
  /** Browser clock; only drives the unconfirmed timer and oldest-first ordering. */
  sentAt: number
  /** Newest transcript `ts` at send (server clock). */
  anchorTs: number
  /** Chat epoch at send; a later, different epoch means a newer session replaced it. */
  epoch: string
  /** `failed`: the send request itself errored (`reason` says why). */
  status?: 'failed'
  reason?: string
}

type Anchored = Pick<Optimistic, 'localId' | 'text' | 'sentAt' | 'anchorTs'> & { status?: Optimistic['status'] }

export interface ReconcileResult<T extends Anchored = Optimistic> {
  confirmed: string[]
  remaining: (T & { unconfirmed: boolean })[]
}

const OPTIMISTIC_UNCONFIRMED_MS = 30000

/** Newest transcript `ts` over all updates (not last-by-seq: ts can be 0 or out of order). */
export function newestTs(updates: ChatUpdate[]): number {
  let max = 0
  for (const u of updates) if (u.ts > max) max = u.ts
  return max
}

/**
 * Match key: every whitespace run removed. A line break the agent's input
 * dropped or altered must not stop a sent message from confirming.
 */
export function normalizeText(s: string): string {
  return s.replace(/\s+/g, '')
}

/**
 * Matches an optimistically-shown bubble to the `user_message_chunk` it
 * became: normalized text equal and chunk `ts` strictly after the bubble's
 * `anchorTs`. The anchor is the newest transcript ts at send, on the server
 * clock, so no browser-vs-server clock comparison exists to skew; a message
 * queued behind a running turn can land arbitrarily late and still matches.
 * The tradeoff: a lost bubble can be confirmed by a later identical message
 * ('yes'). Each chunk matches at most one pending bubble; pending bubbles
 * claim a chunk oldest-sent first. Unmatched after 30s is flagged
 * unconfirmed, not dropped.
 */
export function reconcileOptimistic<T extends Anchored>(pending: T[], updates: ChatUpdate[], now: number): ReconcileResult<T> {
  const chunks = updates
    .filter((u) => u.sessionUpdate === 'user_message_chunk' && !isInjected(metaString(u._meta, 'origin')))
    .map((u) => ({ text: normalizeText(textOf(u)), ts: u.ts }))
    .sort((a, b) => a.ts - b.ts)
  const claimed = new Set<number>()

  const confirmed: string[] = []
  const remaining: (T & { unconfirmed: boolean })[] = []

  // Failed sends claim last: a later live send of the same text owns the chunk.
  const failedLast = (p: Anchored) => (p.status === 'failed' ? 1 : 0)
  for (const p of [...pending].sort((a, b) => failedLast(a) - failedLast(b) || a.sentAt - b.sentAt)) {
    const text = normalizeText(p.text)
    const idx = chunks.findIndex((c, i) => !claimed.has(i) && c.text === text && c.ts > p.anchorTs)
    if (idx >= 0) {
      claimed.add(idx)
      confirmed.push(p.localId)
    } else {
      remaining.push({ ...p, unconfirmed: now - p.sentAt > OPTIMISTIC_UNCONFIRMED_MS })
    }
  }

  return { confirmed, remaining }
}

export interface QueuedMessage {
  id: string
  text: string
  ts: number
}

/**
 * Messages the engine holds in its input queue: FIFO fold over the
 * `queue_operation` rows in seq order. `enqueue` pushes, `dequeue` takes the
 * oldest, `popAll` empties, `remove` deletes the first entry with the same
 * normalized text (no match: no-op).
 */
export function queuedMessages(updates: ChatUpdate[]): QueuedMessage[] {
  const queue: QueuedMessage[] = []
  const sorted = updates.filter((u) => u.sessionUpdate === 'queue_operation').sort((a, b) => a.seq - b.seq)
  for (const u of sorted) {
    const op = u._meta?.operation
    if (op === 'enqueue') {
      queue.push({ id: u.id, text: textOf(u), ts: u.ts })
    } else if (op === 'dequeue') {
      queue.shift()
    } else if (op === 'popAll') {
      queue.length = 0
    } else if (op === 'remove') {
      const key = normalizeText(textOf(u))
      const i = queue.findIndex((q) => normalizeText(q.text) === key)
      if (i >= 0) queue.splice(i, 1)
    }
  }
  return queue
}

export type BubbleState = 'pending' | 'queued' | 'unconfirmed' | 'undelivered' | 'failed'

export interface Bubble {
  /** Optimistic localId, or the enqueue row id for a message typed in the terminal. */
  key: string
  /** The optimistic bubble this is; absent for a terminal-typed queue entry. */
  localId?: string
  /** The enqueue row this bubble is waiting on, if any. */
  queueId?: string
  text: string
  state: BubbleState
  reason?: string
}

export interface BubbleContext {
  now: number
  /** Current chat epoch (null before the first page). */
  epoch: string | null
  /** The run's session is over (done/failed). */
  sessionEnded: boolean
  /** Queue entries already resent or dismissed; they render nothing. */
  hiddenQueueIds?: ReadonlySet<string>
}

/**
 * Everything the transcript has not yet confirmed, as render-ready bubbles:
 * a failed send is `failed` (unless the transcript shows it arrived); one matching a still-queued entry (normalized
 * text, entry ts after the anchor, oldest first, each entry once) is
 * `queued`; an epoch change, or a session end while it is matched to a queue
 * entry, makes it `undelivered`; otherwise `pending`, and `unconfirmed` after 30s. Queue
 * entries no bubble claimed (typed in the terminal) follow as their own bubbles.
 */
export function deriveBubbles(
  pending: Optimistic[],
  updates: ChatUpdate[],
  ctx: BubbleContext,
): { confirmed: string[]; bubbles: Bubble[] } {
  const { confirmed, remaining } = reconcileOptimistic(pending, updates, ctx.now)
  const queue = queuedMessages(updates).filter((q) => !ctx.hiddenQueueIds?.has(q.id) && !q.text.includes('<task-notification>'))
  const claimedQueue = new Set<string>()
  const bubbles: Bubble[] = []

  const epochChanged = (p: Optimistic) => p.epoch !== '' && ctx.epoch !== null && p.epoch !== ctx.epoch

  for (const p of remaining) {
    if (p.status === 'failed') {
      bubbles.push({ key: p.localId, localId: p.localId, text: p.text, state: 'failed', reason: p.reason })
      continue
    }
    const key = normalizeText(p.text)
    const entry = queue.find((q) => !claimedQueue.has(q.id) && normalizeText(q.text) === key && q.ts > p.anchorTs)
    if (entry) claimedQueue.add(entry.id)
    let state: BubbleState
    if (epochChanged(p) || (ctx.sessionEnded && entry)) state = 'undelivered'
    else if (entry) state = 'queued'
    else state = p.unconfirmed ? 'unconfirmed' : 'pending'
    bubbles.push({ key: p.localId, localId: p.localId, queueId: entry?.id, text: p.text, state })
  }

  for (const q of queue) {
    if (claimedQueue.has(q.id)) continue
    bubbles.push({ key: q.id, queueId: q.id, text: q.text, state: ctx.sessionEnded ? 'undelivered' : 'queued' })
  }

  return { confirmed, bubbles }
}

export interface ProvisionalTool {
  tool: string
  hint?: string
}

// hookyard reports pi's `find` tool as `Glob` in live activity.
const normTool = (t: string) => {
  const l = t.toLowerCase()
  return l === 'find' ? 'glob' : l
}

/**
 * A provisional tool row from the run's live activity, shown only while the
 * run is actually working and no confirmed tool_call for that tool has
 * arrived since it was first shown.
 */
export function provisionalTool(
  run: { state: string; activity: { tool?: string; hint?: string } },
  updates: ChatUpdate[],
  shownSince: number,
): ProvisionalTool | null {
  if (run.state !== 'running' && run.state !== 'thinking') return null
  const tool = run.activity.tool
  if (!tool) return null
  const matched = updates.some((u) => u.sessionUpdate === 'tool_call' && u._meta?.tool && normTool(u._meta.tool) === normTool(tool) && u.ts >= shownSince)
  if (matched) return null
  return { tool, hint: run.activity.hint }
}
