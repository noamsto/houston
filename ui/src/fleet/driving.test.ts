import { afterEach, describe, expect, it, vi } from 'vitest'
import { answerBlocksTalk, DRIVING_VOICE_MODE, driveStatus, loadDriving, saveDriving } from './driving'

describe('DRIVING_VOICE_MODE', () => {
  it('names the mode the marker and the stored flag agree on', () => {
    expect(DRIVING_VOICE_MODE).toBe('driving')
  })
})

describe('driveStatus', () => {
  it.each([
    ['recording', 'listening', 'Listening'],
    ['transcribing', 'transcribing', 'Transcribing…'],
    ['checking', 'transcribing', 'Transcribing…'],
    ['grace', 'sending', 'Sending in 4'],
    ['held', 'held', 'Ready to send'],
    ['sending', 'sending', 'Sending…'],
    ['failed', 'failed', 'Not sent'],
    ['idle', 'idle', 'Idle'],
    ['none', 'idle', 'Idle'],
    ['handed-off', 'idle', 'Idle'],
  ])('shows %s as %s / %s', (stage, state, label) => {
    expect(driveStatus({ stage, count: 4, speaking: false })).toEqual({
      state,
      label,
      canSendNow: stage === 'grace' || stage === 'held' || stage === 'failed',
    })
  })

  it('counts the grace seconds down in its label', () => {
    expect(driveStatus({ stage: 'grace', count: 1, speaking: false }).label).toBe('Sending in 1')
  })

  it('says Speaking over an otherwise quiet stage', () => {
    expect(driveStatus({ stage: 'idle', count: 0, speaking: true })).toEqual({
      state: 'speaking',
      label: 'Speaking',
      canSendNow: false,
    })
    expect(driveStatus({ stage: 'handed-off', count: 0, speaking: true }).state).toBe('speaking')
  })

  it('says Loading while a clip is fetched, and Working while the run is mid-turn', () => {
    expect(driveStatus({ stage: 'idle', count: 0, speaking: false, loading: true }).label).toBe('Loading')
    expect(driveStatus({ stage: 'idle', count: 0, speaking: false, working: true }).label).toBe('Working')
    expect(driveStatus({ stage: 'idle', count: 0, speaking: true, working: true }).state).toBe('speaking')
    expect(driveStatus({ stage: 'recording', count: 0, speaking: false, loading: true }).state).toBe('listening')
  })

  it('never lets narration talk over the recording or sending stages', () => {
    expect(driveStatus({ stage: 'recording', count: 0, speaking: true }).state).toBe('listening')
    expect(driveStatus({ stage: 'grace', count: 3, speaking: true }).label).toBe('Sending in 3')
  })

  it('lets a failed send be retried by hand', () => {
    expect(driveStatus({ stage: 'failed', count: 0, speaking: false }).canSendNow).toBe(true)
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
