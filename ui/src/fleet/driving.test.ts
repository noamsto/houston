import { afterEach, describe, expect, it, vi } from 'vitest'
import { answerBlocksTalk, clock, DRIVING_VOICE_MODE, driveBadges, driveRow, driveStatus, loadDriving, saveDriving, type DriveInput } from './driving'

describe('DRIVING_VOICE_MODE', () => {
  it('names the mode the marker and the stored flag agree on', () => {
    expect(DRIVING_VOICE_MODE).toBe('driving')
  })
})

const base: DriveInput = {
  online: true,
  runState: 'idle',
  stage: 'none',
  count: 0,
  needsYou: false,
  saved: 0,
  narration: 'idle',
  waiting: 0,
  liveWorkers: 0,
}
const status = (over: Partial<DriveInput>) => driveStatus({ ...base, ...over })

describe('driveStatus', () => {
  it.each([
    ['recording', 'listening', 'Listening'],
    ['transcribing', 'transcribing', 'Transcribing…'],
    ['checking', 'transcribing', 'Transcribing…'],
    ['grace', 'sending', 'Sending in 4'],
    ['held', 'held', 'Ready to send'],
    ['sending', 'sending', 'Sending…'],
    ['failed', 'failed', 'Not sent'],
    ['none', 'your-turn', 'Your turn'],
    ['handed-off', 'your-turn', 'Your turn'],
  ])('shows stage %s as %s / %s', (stage, state, label) => {
    expect(status({ stage, count: 4 })).toEqual({ state, label })
  })

  it('never reads a quiet run as a blank Idle', () => {
    expect(status({ runState: 'idle' })).toEqual({ state: 'your-turn', label: 'Your turn' })
    expect(status({ runState: 'review' })).toEqual({ state: 'your-turn', label: 'Your turn' })
  })

  it.each([
    ['loading', 'ready', 'Reply ready'],
    ['playing', 'speaking', 'Speaking'],
    ['paused', 'paused', 'Paused'],
    ['error', 'error', 'Could not speak'],
  ] as const)('shows narration %s as %s / %s', (narration, state, label) => {
    expect(status({ narration })).toEqual({ state, label })
  })

  it.each(['loading', 'paused'] as const)('shows working, not a stale %s reply, while the run works', (narration) => {
    expect(status({ narration, runState: 'running', tool: 'Bash', waiting: 2 })).toEqual({ state: 'working', label: 'Working · Bash' })
  })

  it('keeps the speaking band while narration plays over a working run', () => {
    expect(status({ narration: 'playing', runState: 'running' }).state).toBe('speaking')
  })

  it('shows background tasks running on an idle run, under a finished reply', () => {
    expect(status({ runState: 'idle', background: 2 })).toEqual({ state: 'background', label: 'Background task running' })
    expect(status({ runState: 'idle', background: 2, narration: 'loading' }).state).toBe('ready')
  })

  it('says how many replies wait behind a paused one', () => {
    expect(status({ narration: 'paused', waiting: 1 }).label).toBe('Paused · 1 new')
    expect(status({ narration: 'paused', waiting: 3 }).label).toBe('Paused · 3 new')
  })

  it('shows the working timer and the tool, and drops what it does not know', () => {
    expect(status({ runState: 'running', elapsed: 42, tool: 'Bash' })).toEqual({ state: 'working', label: 'Working 0:42 · Bash' })
    expect(status({ runState: 'thinking', elapsed: 75 }).label).toBe('Working 1:15')
    expect(status({ runState: 'compacting' }).label).toBe('Working')
    expect(status({ runState: 'running', elapsed: 3725 }).label).toBe('Working 1:02:05')
  })

  it('says workers are running only while the run itself is idle', () => {
    expect(status({ liveWorkers: 1 })).toEqual({ state: 'workers', label: '1 worker running — a report may come' })
    expect(status({ liveWorkers: 3 }).label).toBe('3 workers running — a report may come')
    expect(status({ runState: 'running', liveWorkers: 3 }).state).toBe('working')
    expect(status({ runState: 'review', liveWorkers: 3 }).state).toBe('your-turn')
  })

  it('asks for a spoken answer to a turn question only', () => {
    expect(status({ runState: 'blocked', questionKind: 'turn' })).toEqual({ state: 'answer', label: 'Answer by voice' })
    expect(status({ runState: 'blocked', questionKind: 'dialog' }).state).toBe('your-turn')
  })

  it('shows a saved dictation above narration and the agent, and below a Talk stage', () => {
    expect(status({ saved: 1, narration: 'playing', runState: 'running' })).toEqual({ state: 'saved', label: 'Saved offline' })
    expect(status({ saved: 1, stage: 'recording' }).state).toBe('listening')
  })

  it('lets the owner’s own Talk stage win over narration and the agent', () => {
    expect(status({ stage: 'recording', narration: 'playing', runState: 'running' }).state).toBe('listening')
    expect(status({ stage: 'grace', count: 3, narration: 'paused' }).label).toBe('Sending in 3')
  })

  it('follows the fixed precedence: offline, session ended, needs you, then the rest', () => {
    const busy = { stage: 'recording', narration: 'playing', runState: 'running', saved: 1, liveWorkers: 2, needsYou: true } as const
    expect(status({ ...busy })).toEqual({ state: 'needs-you', label: 'Needs you — exit' })
    expect(status({ ...busy, runState: 'done' })).toEqual({ state: 'ended', label: 'Session ended — exit' })
    expect(status({ ...busy, runState: 'failed' }).state).toBe('ended')
    expect(status({ ...busy, runState: 'done', online: false })).toEqual({ state: 'offline', label: 'Offline' })
  })
})

describe('driveRow', () => {
  const row = (over: Partial<Parameters<typeof driveRow>[0]>) => driveRow({ stage: 'none', saved: 0, narration: 'idle', ...over })

  it.each([
    [{ stage: 'failed', saved: 1, narration: 'error' }, 'resend'],
    [{ stage: 'grace', saved: 1, narration: 'playing' }, 'countdown'],
    [{ stage: 'held' }, 'countdown'],
    [{ stage: 'sending' }, 'countdown'],
    [{ saved: 1, narration: 'error' }, 'saved'],
    [{ narration: 'error' }, 'narration-error'],
    [{ narration: 'loading' }, 'speaking'],
    [{ narration: 'playing' }, 'speaking'],
    [{ narration: 'paused' }, 'paused'],
    [{}, 'idle'],
    // Recording and transcribing leave the row to narration: Talk is the action.
    [{ stage: 'recording', narration: 'paused' }, 'paused'],
  ] as const)('%j → %s', (input, want) => {
    expect(row(input)).toBe(want)
  })
})

describe('clock', () => {
  it.each([[0, '0:00'], [9, '0:09'], [59.9, '0:59'], [60, '1:00'], [3599, '59:59'], [3600, '1:00:00'], [-4, '0:00']])('%s s → %s', (seconds, want) => {
    expect(clock(seconds)).toBe(want)
  })
})

describe('answerBlocksTalk', () => {
  it.each<[string, string | undefined, boolean, boolean]>([
    ['blocked', 'dialog', false, true],
    ['blocked', 'ask', false, true],
    ['blocked', 'crew', false, true],
    // An older server sends no kind at all: `blocked` with no kind is still a dialog.
    ['blocked', undefined, false, true],
    // A turn that ended on a question is answered by a plain reply — the mode's job.
    ['blocked', 'turn', false, false],
    ['running', undefined, false, false],
    ['running', undefined, true, true],
    ['idle', undefined, true, true],
  ])('state %s, question %s, pendingAsk %s → %s', (state, questionKind, pendingAsk, want) => {
    expect(answerBlocksTalk({ state, questionKind, pendingAsk })).toBe(want)
  })

  it('does not read a dialog kind from a run that is not blocked', () => {
    expect(answerBlocksTalk({ state: 'idle', questionKind: 'dialog', pendingAsk: false })).toBe(false)
  })
})

describe('loadDriving / saveDriving', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('round-trips the flag per run', () => {
    expect(loadDriving('run-a')).toBe(false)
    saveDriving('run-a', true)
    expect(loadDriving('run-a')).toBe(true)
    expect(loadDriving('run-b')).toBe(false)
    saveDriving('run-a', false)
    expect(loadDriving('run-a')).toBe(false)
  })

  it('treats a malformed flag as off', () => {
    localStorage.setItem('houston-chat-driving:run-a', 'yes')
    expect(loadDriving('run-a')).toBe(false)
  })

  // happy-dom hands out one shared Storage whose methods stop going through
  // Storage.prototype after first use, so the instance is what gets spied on.
  it('survives storage that throws', () => {
    vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new Error('quota')
    })
    expect(() => saveDriving('run-a', true)).not.toThrow()
    expect(localStorage.getItem('houston-chat-driving:run-a')).toBeNull()

    vi.spyOn(localStorage, 'getItem').mockImplementation(() => {
      throw new Error('denied')
    })
    expect(loadDriving('run-a')).toBe(false)
  })
})

describe('driveBadges', () => {
  const badges = (over: Partial<Parameters<typeof driveBadges>[0]>) => driveBadges({ online: true, runState: 'running', ...over })

  it('counts queued messages and background tasks', () => {
    expect(badges({ queued: 3, background: 1 })).toEqual(['3 queued', '1 bg'])
    expect(badges({ queued: 0, background: 0 })).toEqual([])
    expect(badges({})).toEqual([])
  })

  it('says nothing offline or once the session ended', () => {
    expect(badges({ queued: 2, online: false })).toEqual([])
    expect(badges({ queued: 2, runState: 'done' })).toEqual([])
  })
})
