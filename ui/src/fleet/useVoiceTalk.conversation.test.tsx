import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useEffect } from 'react'
import { LISTEN_IDLE_MS, MAX_EMPTY_TURNS, REOPEN_MS, REPLY_WAIT_MS, useVoiceTalk, type VoiceTalkMechanics } from './useVoiceTalk'
import { readPendingInput } from '../api/terminal'
import { appendDraft } from '../components/useComposerDraft'
import type { Run } from '../api/runs'
import type { useNarration } from '../hooks/useNarration'

// The recorder as the dictation store reports it: an external store, so a toggle from a
// timer re-renders the hook the way the real snapshot does.
const voice = vi.hoisted(() => {
  const listeners = new Set<() => void>()
  const state = {
    supported: true,
    recorded: true,
    snap: { listening: false, transcribing: false },
    toggle: (() => {}) as () => void,
    cancel: (() => {}) as () => void,
    onTranscript: undefined as unknown as (t: string) => void,
    onError: undefined as unknown as (m: string) => void,
    onStream: undefined as undefined | ((s: MediaStream, preRoll?: { loudMs(t: number): number; prepended?: boolean } | null) => void),
    onDropped: undefined as undefined | (() => void),
    set(next: Partial<{ listening: boolean; transcribing: boolean }>) {
      state.snap = { ...state.snap, ...next }
      listeners.forEach((l) => l())
    },
    subscribe(l: () => void) {
      listeners.add(l)
      return () => listeners.delete(l)
    },
  }
  return state
})
vi.mock('../components/composerHooks', async (importActual) => {
  const { useSyncExternalStore } = await import('react')
  return {
    ...(await importActual<typeof import('../components/composerHooks')>()),
    useVoiceInput: (onTranscript: (t: string) => void, onError: (m: string) => void, _key: string, _label?: string, onStream?: (s: MediaStream, preRoll?: { loudMs(t: number): number; prepended?: boolean } | null) => void, onDropped?: () => void) => {
      voice.onTranscript = onTranscript
      voice.onError = onError
      voice.onStream = onStream
      voice.onDropped = onDropped
      const snap = useSyncExternalStore(voice.subscribe, () => voice.snap)
      return { supported: voice.supported, unavailable: null, recorded: voice.recorded, ...snap, toggle: voice.toggle, cancel: voice.cancel }
    },
  }
})
vi.mock('../api/terminal', () => ({ readPendingInput: vi.fn() }))
vi.mock('../components/useComposerDraft', () => ({ appendDraft: vi.fn() }))
vi.mock('../hooks/useVoiceGender', () => ({ useVoiceGender: () => null }))
vi.mock('../hooks/useTranscribeEnabled', () => ({ useTranscribeEnabled: () => true }))

// The analyser reads back whatever level the test sets: a constant frame's RMS is that level.
const mic = vi.hoisted(() => ({ level: 0, state: 'running' }))
const cues = vi.hoisted(() => ({ ready: vi.fn(), sent: vi.fn(), error: vi.fn(), listen: vi.fn(), prime: vi.fn() }))
vi.mock('./voiceCues', () => ({
  cueReady: cues.ready,
  cueSent: cues.sent,
  cueError: cues.error,
  cueListen: cues.listen,
  primeVoiceCues: cues.prime,
  voiceAudioContext: () => ({
    get state() { return mic.state },
    resume: () => Promise.resolve(),
    createMediaStreamSource: () => ({ connect: () => {}, disconnect: () => {} }),
    createAnalyser: () => ({
      fftSize: 32,
      getFloatTimeDomainData: (buf: Float32Array) => buf.fill(mic.level),
      disconnect: () => {},
    }),
  }),
}))

const NOISE = 0.02
const SPEECH = 0.2

let track: EventTarget & { stop: ReturnType<typeof vi.fn> }
let stream: MediaStream
const sentinel = { release: vi.fn(() => Promise.resolve()) }
const getUserMedia = vi.fn(() => Promise.resolve(stream))
const wakeRequest = vi.fn(() => Promise.resolve(sentinel))
const visibility = Object.getOwnPropertyDescriptor(document, 'visibilityState')

beforeEach(() => {
  vi.useFakeTimers()
  localStorage.clear()
  voice.supported = true
  voice.recorded = true
  voice.snap = { listening: false, transcribing: false }
  // The store: a toggle starts a clip, or stops the open one for transcription.
  voice.toggle = vi.fn(() => {
    if (voice.snap.listening) voice.set({ listening: false, transcribing: true })
    else voice.set({ listening: true })
  })
  voice.cancel = vi.fn(() => voice.set({ listening: false, transcribing: false }))
  mic.level = NOISE
  mic.state = 'running'
  for (const c of Object.values(cues)) c.mockClear()
  // `MediaStreamTrack.stop()` does not fire `ended`; only a real loss does.
  track = Object.assign(new EventTarget(), { stop: vi.fn() })
  stream = { getAudioTracks: () => [track], getTracks: () => [track] } as unknown as MediaStream
  sentinel.release.mockClear()
  wakeRequest.mockClear()
  getUserMedia.mockClear()
  vi.stubGlobal('navigator', { ...navigator, wakeLock: { request: wakeRequest }, mediaDevices: { getUserMedia } })
  vi.mocked(readPendingInput).mockResolvedValue({ ok: true, text: '' })
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  if (visibility) Object.defineProperty(document, 'visibilityState', visibility)
  else delete (document as unknown as Record<string, unknown>).visibilityState
})

function narration(p: Partial<ReturnType<typeof useNarration>> = {}): ReturnType<typeof useNarration> {
  return {
    state: { id: null, phase: 'idle' },
    play: vi.fn(), stop: vi.fn(), listening: true, toggleListen: vi.fn(), interrupt: vi.fn(),
    pause: vi.fn(), resume: vi.fn(), skip: vi.fn(), waiting: 0, position: () => null, prime: vi.fn(),
    ...p,
  }
}

const run = { id: 'r1', agent: 'claude', state: 'idle', caps: { terminal: true, reply: true, kill: true, chat: true } } as Run
const probe: { mechanics?: VoiceTalkMechanics } = {}

interface Opts {
  narration?: ReturnType<typeof useNarration>
  onSend?: (text: string) => Promise<string | null>
  questionMode?: boolean
}

function Harness({ o }: { o: Opts }) {
  const t = useVoiceTalk({
    run,
    narration: o.narration ?? narration(),
    narrationEnabled: true,
    questionMode: o.questionMode ?? false,
    enabled: true,
    onSend: o.onSend ?? (() => Promise.resolve(null)),
    onHold: () => {},
  })
  useEffect(() => {
    probe.mechanics = t?.mechanics
  })
  return <>{t?.converse}{t?.talk}{t?.panel}</>
}

function setup(o: Opts = {}) {
  const view = render(<Harness o={o} />)
  return { ...view, update: (next: Opts) => view.rerender(<Harness o={{ ...o, ...next }} />) }
}

const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
const conversation = () => screen.getByRole('button', { name: 'Conversation' })

/** Turns the mode on and lets the mic open with its stream metered. */
async function listen() {
  fireEvent.click(conversation())
  await tick(REOPEN_MS)
  expect(voice.snap.listening).toBe(true)
  act(() => voice.onStream?.(stream))
}

/** Calibrates on noise, speaks for `ms`, then goes quiet. */
async function speak(ms = 800) {
  await tick(500)
  mic.level = SPEECH
  await tick(ms)
  mic.level = NOISE
}

/** The store finishes the transcription and delivers it. */
async function deliver(text: string) {
  act(() => {
    voice.set({ transcribing: false })
    voice.onTranscript(text)
  })
  await tick(0)
}

describe('hands-free conversation', () => {
  it('ends the turn on silence after speech and sends after the grace countdown', async () => {
    const onSend = vi.fn<(text: string) => Promise<string | null>>(() => Promise.resolve(null))
    setup({ onSend })
    await listen()
    expect(cues.listen).toHaveBeenCalledTimes(1)
    await speak()
    // 2 s is the default pause: just short of it the turn is still open.
    await tick(1900)
    expect(voice.snap.listening).toBe(true)
    await tick(200)
    expect(voice.snap).toEqual({ listening: false, transcribing: true })

    await deliver('merge the pull request')
    expect(screen.getByText('Sending in 3')).toBeTruthy()
    expect(onSend).not.toHaveBeenCalled()
    await tick(3000)
    expect(onSend).toHaveBeenCalledWith('[voice] merge the pull request')
  })

  it('drops a hallucinated transcript, says so, sends nothing and keeps listening', async () => {
    const onSend = vi.fn<(text: string) => Promise<string | null>>(() => Promise.resolve(null))
    setup({ onSend })
    await listen()
    await speak()
    await tick(2100)
    await deliver('Thank you.')
    expect(screen.getByText("Didn't catch that")).toBeTruthy()
    expect(vi.mocked(readPendingInput)).not.toHaveBeenCalled()
    await tick(REOPEN_MS)
    expect(voice.snap.listening).toBe(true)
    await tick(5000)
    expect(onSend).not.toHaveBeenCalled()
  })

  it('keeps a pause shorter than the threshold inside the same turn', async () => {
    setup()
    await listen()
    await speak()
    await tick(1500)
    mic.level = SPEECH
    await tick(600)
    mic.level = NOISE
    await tick(1500)
    expect(voice.snap.listening).toBe(true)
    expect(voice.toggle).toHaveBeenCalledTimes(1)
    await tick(600)
    expect(voice.snap.listening).toBe(false)
  })

  it('never starts a turn on a steady noise floor, and restarts an idle clip without sending it', async () => {
    const onSend = vi.fn<(text: string) => Promise<string | null>>(() => Promise.resolve(null))
    setup({ onSend })
    await listen()
    mic.level = NOISE * 1.2
    await tick(LISTEN_IDLE_MS - 100)
    expect(voice.snap.listening).toBe(true)
    expect(voice.toggle).toHaveBeenCalledTimes(1)
    expect(screen.getByText('Listening…')).toBeTruthy()

    await tick(100)
    expect(voice.cancel).toHaveBeenCalledTimes(1)
    await tick(REOPEN_MS)
    // A fresh clip, quietly: no second cue.
    expect(voice.toggle).toHaveBeenCalledTimes(2)
    expect(cues.listen).toHaveBeenCalledTimes(1)
    expect(onSend).not.toHaveBeenCalled()
  })

  it('keeps the mic closed while the reply is narrated and reopens it after', async () => {
    const view = setup()
    await listen()
    await speak()
    await tick(2100)
    await deliver('what changed')
    await tick(3000)
    // Sent: the mic waits for the reply's speech.
    view.update({ narration: narration({ state: { id: 'a1', phase: 'loading' } }) })
    await tick(REPLY_WAIT_MS + 5000)
    view.update({ narration: narration({ state: { id: 'a1', phase: 'playing' } }) })
    await tick(30_000)
    expect(voice.toggle).toHaveBeenCalledTimes(2)
    expect(screen.getByText('Speaking…')).toBeTruthy()

    view.update({ narration: narration() })
    await tick(REOPEN_MS - 1)
    expect(voice.snap.listening).toBe(false)
    await tick(1)
    expect(voice.snap.listening).toBe(true)
    expect(voice.toggle).toHaveBeenCalledTimes(3)
    expect(cues.listen).toHaveBeenCalledTimes(2)
  })

  it('reopens after the reply wait when no reply speech comes', async () => {
    setup()
    await listen()
    await speak()
    await tick(2100)
    await deliver('anything new')
    await tick(3000)
    await tick(REPLY_WAIT_MS - 1)
    expect(voice.snap.listening).toBe(false)
    await tick(1)
    expect(voice.snap.listening).toBe(true)
  })

  it('lets a waiting reply go first when the owner has not started speaking', async () => {
    const view = setup()
    await listen()
    await tick(1000)
    view.update({ narration: narration({ waiting: 1 }) })
    expect(voice.cancel).toHaveBeenCalledTimes(1)
    expect(voice.snap.listening).toBe(false)
  })

  it('stops recording and releases the wake lock when turned off', async () => {
    setup()
    await listen()
    expect(wakeRequest).toHaveBeenCalledWith('screen')
    fireEvent.click(conversation())
    await tick(0)
    expect(voice.cancel).toHaveBeenCalledTimes(1)
    expect(voice.snap.listening).toBe(false)
    expect(sentinel.release).toHaveBeenCalled()
    expect(conversation().getAttribute('aria-pressed')).toBe('false')
    await tick(REPLY_WAIT_MS)
    expect(voice.toggle).toHaveBeenCalledTimes(1)
  })

  it('stops recording and releases the wake lock when the page is hidden', async () => {
    setup()
    await listen()
    sentinel.release.mockClear()
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' })
    act(() => { document.dispatchEvent(new Event('visibilitychange')) })
    await tick(0)
    expect(voice.cancel).toHaveBeenCalledTimes(1)
    expect(sentinel.release).toHaveBeenCalled()
    expect(screen.getByRole('alert').textContent).toBe('Conversation off — the app was hidden')
    await tick(REPLY_WAIT_MS)
    expect(voice.toggle).toHaveBeenCalledTimes(1)
  })

  it('leaves a sentence already under way to the store when the page is hidden', async () => {
    setup()
    await listen()
    await speak()
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' })
    act(() => { document.dispatchEvent(new Event('visibilitychange')) })
    // The store finishes it into the draft; the mode is off either way.
    expect(voice.cancel).not.toHaveBeenCalled()
    expect(conversation().getAttribute('aria-pressed')).toBe('false')
  })

  it('keeps a finished turn that is still transcribing when the page is hidden', async () => {
    setup()
    await listen()
    await speak()
    await tick(2100)
    expect(voice.snap.transcribing).toBe(true)
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' })
    act(() => { document.dispatchEvent(new Event('visibilitychange')) })
    expect(voice.cancel).not.toHaveBeenCalled()
    expect(conversation().getAttribute('aria-pressed')).toBe('false')
  })

  it('only pauses for a question that arrives while a turn transcribes', async () => {
    const view = setup()
    await listen()
    await speak()
    await tick(2100)
    view.update({ questionMode: true })
    await tick(0)
    expect(voice.cancel).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.getByText('Paused — a question needs you')).toBeTruthy()

    view.update({ questionMode: false })
    await tick(REOPEN_MS)
    expect(voice.snap.listening).toBe(true)
    expect(conversation().getAttribute('aria-pressed')).toBe('true')
  })

  it('sends nothing once turned off while the transcript is being checked', async () => {
    const onSend = vi.fn<(text: string) => Promise<string | null>>(() => Promise.resolve(null))
    let answer: (v: { ok: true; text: string }) => void = () => {}
    vi.mocked(readPendingInput).mockReturnValue(new Promise((resolve) => { answer = resolve }))
    setup({ onSend })
    await listen()
    await speak()
    await tick(2100)
    await deliver('ship it')
    fireEvent.click(conversation())
    await act(async () => { answer({ ok: true, text: '' }) })
    await tick(10_000)
    expect(onSend).not.toHaveBeenCalled()
    expect(appendDraft).toHaveBeenCalledWith('chat:r1', 'ship it')
  })

  it('stops with a reason when the audio context will not run', async () => {
    setup()
    await listen()
    mic.state = 'interrupted'
    await tick(1000)
    expect(voice.cancel).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('alert').textContent).toBe('Conversation off — audio was interrupted — turn it on again')
  })

  it('stops with a reason when the microphone fails', async () => {
    setup()
    await listen()
    act(() => {
      voice.set({ listening: false })
      voice.onError('microphone permission denied')
    })
    expect(screen.getByRole('alert').textContent).toBe('Conversation off — microphone permission denied')
    await tick(REPLY_WAIT_MS)
    expect(voice.toggle).toHaveBeenCalledTimes(1)
  })

  it('stops with a reason when the microphone is lost mid-turn', async () => {
    setup()
    await listen()
    act(() => { track.dispatchEvent(new Event('ended')) })
    expect(voice.cancel).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('alert').textContent).toBe('Conversation off — the microphone was lost')
  })

  it('stops rather than loop when a turn brings back no transcript', async () => {
    setup()
    await listen()
    await speak()
    await tick(2100)
    // A retryable failure: the store saved the clip and reported nothing.
    act(() => voice.set({ transcribing: false }))
    expect(screen.getByRole('alert').textContent).toBe("Conversation off — couldn't transcribe — the clip was saved to retry")
  })

  it('counts the voice in the pre-roll when judging a short transcript of the longer clip', async () => {
    setup()
    fireEvent.click(conversation())
    await tick(REOPEN_MS)
    act(() => voice.onStream?.(stream, { loudMs: () => 400, prepended: true }))
    await speak(300)
    await tick(2100)
    // One word is trusted only with 600 ms of voice: 300 ms heard live plus 400 ms before the recorder.
    act(() => {
      voice.set({ transcribing: false })
      voice.onTranscript('yes')
    })
    expect(probe.mechanics?.text).toBe('yes')
  })

  it('drops a turn under the minimum length quietly and keeps listening', async () => {
    setup()
    await listen()
    await speak()
    await tick(2100)
    // The store dropped the clip: no transcript, no error, nothing saved.
    act(() => {
      voice.set({ transcribing: false })
      voice.onDropped?.()
    })
    expect(screen.queryByRole('alert')).toBeNull()
    await tick(REOPEN_MS)
    expect(voice.snap.listening).toBe(true)
  })

  it('listens again after an empty turn, but stops after several in a row', async () => {
    setup()
    await listen()
    for (let i = 1; i <= MAX_EMPTY_TURNS; i++) {
      await speak()
      await tick(2100)
      act(() => {
        voice.set({ transcribing: false })
        voice.onError('no speech detected')
      })
      if (i === MAX_EMPTY_TURNS) break
      await tick(REOPEN_MS)
      expect(voice.snap.listening).toBe(true)
      act(() => voice.onStream?.(stream))
    }
    expect(screen.getByRole('alert').textContent).toBe('Conversation off — no speech heard')
  })

  it('cannot start without server transcription, and says why', async () => {
    voice.recorded = false
    setup()
    expect(conversation().getAttribute('aria-disabled')).toBe('true')
    fireEvent.click(conversation())
    await tick(REPLY_WAIT_MS)
    expect(voice.toggle).not.toHaveBeenCalled()
    expect(wakeRequest).not.toHaveBeenCalled()
    expect(screen.getByRole('alert').textContent).toBe('Conversation off — needs server transcription')
  })

  it('stands Talk aside while it owns the microphone', async () => {
    setup()
    await listen()
    expect(probe.mechanics?.canTalk).toBe(false)
    expect(probe.mechanics?.conversation.listening).toBe(true)
  })

  describe('barge-in', () => {
    const playing = () => narration({ state: { id: 'a1', phase: 'playing' } })
    // The playback leaking back through the speaker, well under the owner's voice.
    const LEAK = 0.04

    async function startPlaying(n = playing()) {
      mic.level = LEAK
      const view = setup({ narration: n })
      fireEvent.click(conversation())
      await tick(0)
      return view
    }

    it('stops the reply and opens the turn when the owner speaks over it', async () => {
      const n = playing()
      await startPlaying(n)
      expect(getUserMedia).toHaveBeenCalledTimes(1)
      expect(voice.snap.listening).toBe(false)
      await tick(1000)
      mic.level = SPEECH
      await tick(300)
      expect(n.interrupt).not.toHaveBeenCalled()
      await tick(300)
      expect(n.interrupt).toHaveBeenCalledTimes(1)
      expect(voice.snap.listening).toBe(true)
      // The conversation's one stream stays open for the turn and the next barge-in watch.
      expect(track.stop).not.toHaveBeenCalled()
      expect(getUserMedia).toHaveBeenCalledTimes(1)
    })

    it('never resumes the interrupted reply after the new turn is sent', async () => {
      const n = playing()
      const onSend = vi.fn<(text: string) => Promise<string | null>>(() => Promise.resolve(null))
      const view = await startPlaying(n)
      await tick(1000)
      mic.level = SPEECH
      await tick(700)
      view.update({ narration: { ...n, state: { id: null, phase: 'idle' } }, onSend })
      act(() => voice.onStream?.(stream))
      await speak()
      await tick(2100)
      await deliver('do it differently')
      await tick(3000)
      expect(onSend).toHaveBeenCalledWith('[voice] do it differently')
      expect(n.interrupt).toHaveBeenCalledTimes(1)
      expect(n.resume).not.toHaveBeenCalled()
      expect(n.skip).not.toHaveBeenCalled()
      expect(n.play).not.toHaveBeenCalled()
    })

    it('does not fire on the playback alone, or on a short bump', async () => {
      const n = playing()
      await startPlaying(n)
      // The reply's own speech has pauses: the baseline must hold through them.
      for (let i = 0; i < 40; i++) {
        mic.level = LEAK
        await tick(700)
        mic.level = 0.001
        await tick(250)
      }
      mic.level = LEAK
      await tick(1000)
      mic.level = SPEECH
      await tick(300)
      mic.level = LEAK
      await tick(5000)
      expect(n.interrupt).not.toHaveBeenCalled()
      expect(voice.snap.listening).toBe(false)
    })

    it('listens only while a reply plays, and keeps the one mic stream until the mode ends', async () => {
      const view = await startPlaying()
      expect(getUserMedia).toHaveBeenCalledTimes(1)
      view.update({ narration: narration() })
      await tick(0)
      expect(track.stop).not.toHaveBeenCalled()
      fireEvent.click(conversation())
      await tick(0)
      expect(track.stop).toHaveBeenCalled()
    })

    it('reuses one stream across barge-in watches and releases it when the app is hidden', async () => {
      const n = playing()
      const view = await startPlaying(n)
      view.update({ narration: narration() })
      await tick(0)
      view.update({ narration: n })
      await tick(0)
      expect(getUserMedia).toHaveBeenCalledTimes(1)
      Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' })
      act(() => document.dispatchEvent(new Event('visibilitychange')))
      await tick(0)
      expect(track.stop).toHaveBeenCalled()
    })

    describe('while the reply is still pending', () => {
      /** A turn sent, so the reply is awaited with nothing playing yet. */
      async function sentAndWaiting(n = narration()) {
        const view = setup({ narration: n })
        await listen()
        await speak()
        await tick(2100)
        await deliver('what changed')
        await tick(3000)
        return view
      }

      it('opens a turn when the owner speaks before any reply speech exists', async () => {
        const n = narration()
        await sentAndWaiting(n)
        expect(voice.snap.listening).toBe(false)
        await tick(1000)
        mic.level = SPEECH
        await tick(700)
        expect(voice.snap.listening).toBe(true)
        expect(n.interrupt).toHaveBeenCalledTimes(1)
        // Nothing had played or queued: there is no reply to replay.
        act(() => voice.onStream?.(stream))
        expect(screen.queryByText('Reply stopped — Replay brings it back')).toBeNull()
      })

      it('cuts a reply whose speech is still loading and keeps it replayable', async () => {
        const n = narration({ state: { id: 'a1', phase: 'loading' } })
        const view = await sentAndWaiting()
        view.update({ narration: n })
        await tick(1000)
        mic.level = SPEECH
        await tick(700)
        expect(n.interrupt).toHaveBeenCalledTimes(1)
        expect(voice.snap.listening).toBe(true)
        view.update({ narration: { ...n, state: { id: null, phase: 'idle' } } })
        act(() => voice.onStream?.(stream))
        expect(screen.getByText('Reply stopped — Replay brings it back')).toBeTruthy()
      })

      it('cuts a reply queued behind nothing audible yet', async () => {
        const n = narration({ waiting: 1 })
        const view = await sentAndWaiting()
        view.update({ narration: n })
        await tick(1000)
        mic.level = SPEECH
        await tick(700)
        expect(n.interrupt).toHaveBeenCalledTimes(1)
        expect(voice.snap.listening).toBe(true)
      })

      it('does not fire on room noise, a short bump, or in the settle window', async () => {
        const n = narration()
        await sentAndWaiting(n)
        await tick(1000)
        mic.level = SPEECH
        await tick(300)
        mic.level = NOISE
        await tick(5000)
        expect(n.interrupt).not.toHaveBeenCalled()
        expect(voice.snap.listening).toBe(false)
      })
    })

    it('keeps the stopped reply replayable when the turn turns out to be a false start', async () => {
      const n = playing()
      const view = await startPlaying(n)
      await tick(1000)
      mic.level = SPEECH
      await tick(700)
      view.update({ narration: { ...n, state: { id: null, phase: 'idle' } } })
      act(() => voice.onStream?.(stream))
      expect(screen.getByText('Reply stopped — Replay brings it back')).toBeTruthy()
      act(() => voice.set({ listening: false }))
      act(() => voice.onError('no speech detected'))
      await tick(REOPEN_MS)
      expect(voice.snap.listening).toBe(true)
      expect(n.resume).not.toHaveBeenCalled()
      expect(screen.getByText('Reply stopped — Replay brings it back')).toBeTruthy()
    })
  })
})
