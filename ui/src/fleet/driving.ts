import { WORKING_STATES } from './narration'

/** The voice mode Driving sends with: the marker's `[voice:driving]`. The
 *  storage key below is its own literal and the value it stores is `'true'` /
 *  `'false'`, so neither follows this constant. */
export const DRIVING_VOICE_MODE = 'driving'

const KEY = 'houston-chat-driving:'

/** Whether this run was left in Driving mode, remembered per device. */
export function loadDriving(runId: string): boolean {
  try {
    return localStorage.getItem(KEY + runId) === 'true'
  } catch {
    return false
  }
}

/** Whether any run on this device was left in Driving mode. */
export function anyDriving(): boolean {
  try {
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i)
      if (k?.startsWith(KEY) && localStorage.getItem(k) === 'true') return true
    }
  } catch {
    // ignore
  }
  return false
}

export function saveDriving(runId: string, on: boolean): void {
  try {
    localStorage.setItem(KEY + runId, String(on))
  } catch {
    // ignore
  }
}

/** True when the run is waiting on an answer a spoken transcript must not
 *  type into: a permission/elicitation dialog, a crew-bus question, or a
 *  pending AskUserQuestion picker. A `turn` question is answered by a plain
 *  reply, which is exactly what the mode is for. */
export function answerBlocksTalk(input: { state: string; questionKind: string | undefined; pendingAsk: boolean }): boolean {
  if (input.pendingAsk) return true
  if (input.state !== 'blocked') return false
  return input.questionKind !== 'turn'
}

export type DriveState =
  | 'offline' | 'ended' | 'needs-you'
  | 'listening' | 'transcribing' | 'sending' | 'held' | 'failed'
  | 'saved' | 'error' | 'ready' | 'speaking' | 'paused'
  | 'answer' | 'working' | 'background' | 'workers' | 'your-turn'

export interface DriveStatus {
  state: DriveState
  label: string
}

const STAGE_STATUS: Record<string, DriveStatus> = {
  recording: { state: 'listening', label: 'Listening' },
  transcribing: { state: 'transcribing', label: 'Transcribing…' },
  checking: { state: 'transcribing', label: 'Transcribing…' },
  held: { state: 'held', label: 'Ready to send' },
  sending: { state: 'sending', label: 'Sending…' },
  failed: { state: 'failed', label: 'Not sent' },
}

export interface DriveInput {
  /** The runs stream, already debounced: a reopen is not an outage. */
  online: boolean
  runState: string
  /** The `useVoiceTalk` stage. */
  stage: string
  count: number
  /** A dialog, picker or crew question that Talk must not type into. */
  needsYou: boolean
  /** Dictations saved offline and not yet sent. */
  saved: number
  narration: 'idle' | 'loading' | 'playing' | 'paused' | 'error'
  /** Replies queued behind the current one. */
  waiting: number
  questionKind?: string
  tool?: string
  /** Seconds the run has been in its current state; undefined when unknown. */
  elapsed?: number
  liveWorkers: number
  /** Messages queued behind the running turn. */
  queued?: number
  /** Background shells and monitors still running. */
  background?: number
}

/** When the current working stretch began, in ms: kept across running, thinking and tool
 *  changes, dropped on idle or blocked. A stretch already under way when first seen starts at
 *  the server's `since`, unless that is in the future (the phone's clock is behind): then it
 *  is unknown, and one entered while watching starts at the phone's own clock. */
export function workingStart(prev: number | null | undefined, state: string, since: number | undefined, nowMs: number, seen: boolean): number | null {
  if (!WORKING_STATES.has(state)) return null
  if (prev !== undefined && prev !== null) return prev
  if (seen) return nowMs
  return since !== undefined && since * 1000 <= nowMs ? since * 1000 : null
}

/** Seconds of working time to show, or undefined (hide the clock) when unknown or negative. */
export function workingSeconds(start: number | null, nowMs: number): number | undefined {
  if (start === null || nowMs < start) return undefined
  return (nowMs - start) / 1000
}

/** `m:ss`, or `h:mm:ss` from the hour. */
export function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds))
  const ss = String(s % 60).padStart(2, '0')
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}:${ss}`
  return `${Math.floor(m / 60)}:${String(m % 60).padStart(2, '0')}:${ss}`
}

/** The one-glance state for the status band, by fixed precedence: the owner's own
 *  action (a Talk stage) wins over narration, narration over what the agent is
 *  doing, and an outage or a finished session over everything else. */
export function driveStatus(input: DriveInput): DriveStatus {
  if (!input.online) return { state: 'offline', label: 'Offline' }
  if (input.runState === 'done' || input.runState === 'failed') return { state: 'ended', label: 'Session ended — exit' }
  if (input.needsYou) return { state: 'needs-you', label: 'Needs you — exit' }
  if (input.stage === 'grace') return { state: 'sending', label: `Sending in ${input.count}` }
  const stage = STAGE_STATUS[input.stage]
  if (stage) return { ...stage }
  if (input.saved > 0) return { state: 'saved', label: 'Saved offline' }
  switch (input.narration) {
    case 'error': return { state: 'error', label: 'Could not speak' }
    case 'playing': return { state: 'speaking', label: 'Speaking' }
  }
  const working = WORKING_STATES.has(input.runState)
  // A reply that is only loaded or paused is stale once the agent works again: the
  // band says so, and only audio actually playing keeps it.
  if (!working) {
    if (input.narration === 'loading') return { state: 'ready', label: 'Reply ready' }
    if (input.narration === 'paused') return { state: 'paused', label: input.waiting > 0 ? `Paused · ${input.waiting} new` : 'Paused' }
  }
  if (input.runState === 'blocked' && input.questionKind === 'turn') return { state: 'answer', label: 'Answer by voice' }
  if (working) {
    const parts = ['Working']
    if (input.elapsed !== undefined) parts[0] += ` ${clock(input.elapsed)}`
    if (input.tool) parts.push(input.tool)
    return { state: 'working', label: parts.join(' · ') }
  }
  if (input.runState === 'idle' && (input.background ?? 0) > 0) return { state: 'background', label: 'Background task running' }
  if (input.runState === 'idle' && input.liveWorkers > 0) {
    return { state: 'workers', label: `${input.liveWorkers} worker${input.liveWorkers === 1 ? '' : 's'} running — a report may come` }
  }
  return { state: 'your-turn', label: 'Your turn' }
}

/** Big words for what is going on behind the status: queued messages and background tasks. */
export function driveBadges(input: Pick<DriveInput, 'online' | 'runState' | 'queued' | 'background'>): string[] {
  if (!input.online || input.runState === 'done' || input.runState === 'failed') return []
  const badges: string[] = []
  if ((input.queued ?? 0) > 0) badges.push(`${input.queued} queued`)
  if ((input.background ?? 0) > 0) badges.push(`${input.background} bg`)
  return badges
}

export type DriveRow = 'resend' | 'countdown' | 'saved' | 'narration-error' | 'speaking' | 'paused' | 'idle'

/** Which pair of 72 px buttons the action row shows, by priority. The countdown
 *  panel and the saved clip take the row over instead of stacking above Talk. */
export function driveRow(input: { stage: string; saved: number; narration: DriveInput['narration'] }): DriveRow {
  if (input.stage === 'failed') return 'resend'
  if (input.stage === 'grace' || input.stage === 'held' || input.stage === 'sending') return 'countdown'
  if (input.saved > 0) return 'saved'
  switch (input.narration) {
    case 'error': return 'narration-error'
    case 'loading':
    case 'playing': return 'speaking'
    case 'paused': return 'paused'
    default: return 'idle'
  }
}
