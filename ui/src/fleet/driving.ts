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

export type DriveState = 'idle' | 'listening' | 'transcribing' | 'sending' | 'held' | 'speaking' | 'loading' | 'working' | 'failed'

export interface DriveStatus {
  state: DriveState
  label: string
  canSendNow: boolean
}

const STAGE_STATUS: Record<string, DriveStatus> = {
  recording: { state: 'listening', label: 'Listening', canSendNow: false },
  transcribing: { state: 'transcribing', label: 'Transcribing…', canSendNow: false },
  checking: { state: 'transcribing', label: 'Transcribing…', canSendNow: false },
  held: { state: 'held', label: 'Ready to send', canSendNow: true },
  sending: { state: 'sending', label: 'Sending…', canSendNow: false },
  failed: { state: 'failed', label: 'Not sent', canSendNow: true },
}

/** One row per `useVoiceTalk` stage; narration and the run's own state only fill
 *  the otherwise idle ones, so a reply never covers the recording or send the
 *  owner is watching. `loading` is a clip being fetched, which Stop can cancel. */
export function driveStatus(input: { stage: string; count: number; speaking: boolean; loading?: boolean; working?: boolean }): DriveStatus {
  if (input.stage === 'grace') {
    return { state: 'sending', label: `Sending in ${input.count}`, canSendNow: true }
  }
  const known = STAGE_STATUS[input.stage]
  if (known) return { ...known }
  if (input.speaking) return { state: 'speaking', label: 'Speaking', canSendNow: false }
  if (input.loading) return { state: 'loading', label: 'Loading', canSendNow: false }
  if (input.working) return { state: 'working', label: 'Working', canSendNow: false }
  return { state: 'idle', label: 'Idle', canSendNow: false }
}
