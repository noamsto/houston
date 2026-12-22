import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useEffect, type MouseEvent } from 'react'
import { MIN_HOLD_MS, useVoiceTalk, type VoiceTalkMechanics } from './useVoiceTalk'
import { graceSeconds } from './voiceTalk'
import { setSuperAgentNameForTest } from '../api/mode'
import { readPendingInput } from '../api/terminal'
import { appendDraft } from '../components/useComposerDraft'
import type { Run } from '../api/runs'
import type { useNarration } from '../hooks/useNarration'

const voice = vi.hoisted(() => ({
  supported: true,
  unavailable: null as string | null,
  listening: false,
  transcribing: false,
  toggle: vi.fn(),
  cancel: vi.fn(),
  onTranscript: undefined as unknown as (t: string) => void,
  onError: undefined as unknown as (m: string) => void,
}))
vi.mock('../components/composerHooks', async (importActual) => ({
  ...(await importActual<typeof import('../components/composerHooks')>()),
  useVoiceInput: (onTranscript: (t: string) => void, onError: (m: string) => void) => {
    voice.onTranscript = onTranscript
    voice.onError = onError
    return { supported: voice.supported, unavailable: voice.unavailable, listening: voice.listening, transcribing: voice.transcribing, toggle: voice.toggle, cancel: voice.cancel, elsewhere: null }
  },
}))
vi.mock('../api/terminal', () => ({ readPendingInput: vi.fn() }))
vi.mock('../components/useComposerDraft', () => ({ appendDraft: vi.fn() }))
const gender = vi.hoisted(() => ({ value: null as 'f' | 'm' | null }))
vi.mock('../hooks/useVoiceGender', () => ({ useVoiceGender: () => gender.value }))
const cues = vi.hoisted(() => ({ ready: vi.fn(), sent: vi.fn(), error: vi.fn(), prime: vi.fn() }))
vi.mock('./voiceCues', () => ({ cueReady: cues.ready, cueSent: cues.sent, cueError: cues.error, primeVoiceCues: cues.prime }))

beforeEach(() => {
  voice.supported = true
  voice.unavailable = null
  voice.listening = false
  voice.transcribing = false
  voice.toggle = vi.fn()
  voice.cancel = vi.fn()
  gender.value = null
  cues.ready.mockClear()
  cues.sent.mockClear()
  cues.error.mockClear()
  cues.prime.mockReset()
  vi.mocked(readPendingInput).mockResolvedValue({ ok: true, text: '' })
  vi.mocked(appendDraft).mockClear()
})

// happy-dom keeps the getter on Document.prototype, so the hide-page override is an own property.
const visibilityDescriptor = Object.getOwnPropertyDescriptor(document, 'visibilityState')

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  setSuperAgentNameForTest(null)
  if (visibilityDescriptor) Object.defineProperty(document, 'visibilityState', visibilityDescriptor)
  else delete (document as unknown as Record<string, unknown>).visibilityState
})

function narration(p: Partial<ReturnType<typeof useNarration>> = {}): ReturnType<typeof useNarration> {
  return {
    state: { id: null, phase: 'idle' },
    play: vi.fn(),
    stop: vi.fn(),
    listening: false,
    toggleListen: vi.fn(),
    interrupt: vi.fn(),
    pause: vi.fn(),
    resume: vi.fn(),
    skip: vi.fn(),
    waiting: 0,
    position: () => null,
    prime: vi.fn(),
    ...p,
  }
}

function run(p: Partial<Run> = {}): Run {
  return { id: 'r1', agent: 'claude', state: 'idle', caps: { terminal: true, reply: true, kill: true, chat: true }, ...p } as Run
}

interface BarOpts {
  run?: Run
  narration?: ReturnType<typeof useNarration>
  narrationEnabled?: boolean
  onHold?: (h: boolean) => void
  onSend?: (text: string) => Promise<string | null>
  questionMode?: boolean
  mode?: 'driving'
}

/** Set by `Harness` on every render: the hook's `mechanics`, so a caller can drive it. */
const probe: { mechanics?: VoiceTalkMechanics } = {}

function Harness({ o }: { o: BarOpts }) {
  const t = useVoiceTalk({
    run: o.run ?? run(),
    narration: o.narration ?? narration(),
    narrationEnabled: o.narrationEnabled ?? true,
    questionMode: o.questionMode ?? false,
    enabled: true,
    onSend: o.onSend ?? (() => Promise.resolve(null)),
    onHold: o.onHold ?? (() => {}),
    mode: o.mode,
  })
  useEffect(() => {
    probe.mechanics = t?.mechanics
  })
  return <>{t?.listen}{t?.talk}{t?.panel}</>
}

function bar(o: BarOpts) {
  return <Harness o={o} />
}

function renderBar(o: BarOpts = {}) {
  const view = render(bar(o))
  return { ...view, update: (next: BarOpts) => view.rerender(bar({ ...o, ...next })) }
}

describe('useVoiceTalk', () => {
  it('names the toggle Listen on an ordinary run', () => {
    renderBar()
    expect(screen.getByRole('button', { name: 'Listen' })).toBeTruthy()
  })

  it('names the toggle after the super agent on its run', () => {
    setSuperAgentNameForTest('Nova')
    renderBar({ run: run({ crew: { name: 'c', super: true } }) })
    expect(screen.getByRole('button', { name: 'Listen to Nova' })).toBeTruthy()
  })

  it.each([true, false])('reports aria-pressed %s from the narration state', (listening) => {
    renderBar({ narration: narration({ listening }) })
    expect(screen.getByRole('button', { name: 'Listen' }).getAttribute('aria-pressed')).toBe(String(listening))
  })

  it('toggles listening on click', () => {
    const n = narration()
    renderBar({ narration: n })
    fireEvent.click(screen.getByRole('button', { name: 'Listen' }))
    expect(n.toggleListen).toHaveBeenCalledTimes(1)
  })

  it('releases the hold when it unmounts', () => {
    const onHold = vi.fn()
    const { unmount } = renderBar({ onHold })
    expect(onHold).not.toHaveBeenCalled()
    unmount()
    expect(onHold).toHaveBeenCalledWith(false)
  })

  describe('talk', () => {
    const on = () => narration({ listening: true })
    const talk = () => screen.getByRole('button', { name: /^(Talk|Stop)/ }) as HTMLButtonElement
    const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
    const settle = () => act(async () => {})
    // Delivers a transcript and lets the pending-input read finish.
    async function say(text = 'merge the thing') {
      act(() => voice.onTranscript(text))
      await settle()
    }

    beforeEach(() => vi.useFakeTimers())

    it('is rendered with Listen off, and with no Listen toggle when narration is off', () => {
      renderBar()
      expect(talk().disabled).toBe(false)
      cleanup()
      renderBar({ narrationEnabled: false })
      expect(talk().disabled).toBe(false)
      expect(screen.queryByRole('button', { name: /^Listen/ })).toBeNull()
    })

    it('sends a transcript spoken with Listen off through onSend, once', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ onSend })
      fireEvent.click(talk())
      await say()
      await tick(3000)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(onSend).toHaveBeenCalledWith('[voice] merge the thing')
    })

    it('is dimmed with the reason as a tooltip, shown as a hint only after a tap', () => {
      voice.supported = false
      voice.unavailable = 'needs https for the microphone'
      renderBar()
      expect(talk().getAttribute('aria-disabled')).toBe('true')
      expect(talk().title).toBe('needs https for the microphone')
      expect(document.querySelector('.chat-voice-reason')).toBeNull()
      fireEvent.click(talk())
      const reason = screen.getByText('needs https for the microphone')
      expect(talk().getAttribute('aria-describedby')).toBe(reason.id)
      expect(voice.toggle).not.toHaveBeenCalled()
    })

    it('shows no reason while support is still being checked', () => {
      voice.supported = false
      renderBar()
      expect(talk().getAttribute('aria-disabled')).toBe('true')
      fireEvent.click(talk())
      expect(document.querySelector('.chat-voice-reason')).toBeNull()
    })

    it('is disabled without a live terminal and in question mode', () => {
      renderBar({ narration: on(), run: run({ caps: { terminal: false, reply: true, kill: true, chat: true } }) })
      expect(talk().disabled).toBe(true)
      cleanup()
      renderBar({ narration: on(), questionMode: true })
      expect(talk().disabled).toBe(true)
    })

    it('names the button after the super agent only on its run, and Stop while recording', () => {
      setSuperAgentNameForTest('Nova')
      renderBar({ narration: on(), run: run({ crew: { name: 'c', super: true } }) })
      expect(talk().getAttribute('aria-label')).toBe('Talk to Nova')
      cleanup()
      renderBar({ narration: on() })
      expect(talk().getAttribute('aria-label')).toBe('Talk')
      cleanup()
      voice.listening = true
      renderBar({ narration: on() })
      expect(talk().getAttribute('aria-label')).toBe('Stop')
    })

    it('interrupts narration then toggles the recorder in the press, and holds', () => {
      const order: string[] = []
      cues.prime.mockImplementation(() => { order.push('prime') })
      const n = narration({ listening: true, interrupt: vi.fn(() => { order.push('interrupt') }) })
      voice.toggle = vi.fn(() => { order.push('toggle') })
      const onHold = vi.fn()
      renderBar({ narration: n, onHold })
      fireEvent.click(talk())
      expect(order).toEqual(['prime', 'interrupt', 'toggle'])
      expect(onHold).toHaveBeenCalledWith(true)
      expect(onHold).not.toHaveBeenCalledWith(false)
    })

    it('pauses narration on a driving press, so Resume can bring the clip back, and never stops it', () => {
      const n = narration({ listening: true, state: { id: 'a1', phase: 'playing' } })
      renderBar({ narration: n, mode: 'driving' })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      expect(n.pause).toHaveBeenCalledTimes(1)
      expect(n.interrupt).not.toHaveBeenCalled()
      expect(n.stop).not.toHaveBeenCalled()
    })

    it('drops a paused reply once the message that answers it has been sent, and keeps it when the send fails', async () => {
      const n = narration({ listening: true, state: { id: 'a1', phase: 'paused' } })
      const onSend = vi.fn().mockResolvedValueOnce('HTTP 500').mockResolvedValue(null)
      renderBar({ narration: n, onSend, mode: 'driving' })
      await say()
      await tick(3000)
      expect(screen.getByText('HTTP 500')).toBeTruthy()
      expect(n.skip).not.toHaveBeenCalled()
      expect(cues.error).toHaveBeenCalledTimes(1)

      act(() => probe.mechanics?.act.sendNow())
      await settle()
      expect(n.skip).toHaveBeenCalledTimes(1)
    })

    const down = (id = 1) => fireEvent.pointerDown(talk(), { pointerId: id, clientX: 10, clientY: 10 })

    it('resumes a clip it paused for the recording once the message is sent, and never skips it', async () => {
      const n = narration({ listening: true, state: { id: 'a1', phase: 'playing' } })
      const onSend = vi.fn().mockResolvedValue(null)
      const view = renderBar({ narration: n, onSend, mode: 'driving' })
      down()
      expect(n.pause).toHaveBeenCalledTimes(1)
      await tick(400)
      // The recorder reports itself on in the next render.
      voice.listening = true
      view.update({})
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      await say()
      expect(n.resume).not.toHaveBeenCalled()
      await tick(3000)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(n.resume).toHaveBeenCalledTimes(1)
      expect(n.skip).not.toHaveBeenCalled()
    })

    it('resumes a clip it paused when the recording is cancelled, and leaves a pause the owner chose alone', async () => {
      const n = narration({ listening: true, state: { id: 'a1', phase: 'loading' } })
      renderBar({ narration: n, mode: 'driving' })
      down()
      fireEvent.pointerCancel(talk(), { pointerId: 1 })
      expect(n.pause).toHaveBeenCalledTimes(1)
      expect(n.resume).toHaveBeenCalledTimes(1)
      cleanup()

      const own = narration({ listening: true, state: { id: 'a1', phase: 'paused' } })
      renderBar({ narration: own, mode: 'driving' })
      down()
      fireEvent.pointerCancel(talk(), { pointerId: 1 })
      expect(own.resume).not.toHaveBeenCalled()
    })

    it('treats a driving press shorter than the minimum hold as a touch: nothing is recorded, sent or reported', async () => {
      const n = narration({ listening: true, state: { id: 'a1', phase: 'playing' } })
      const onSend = vi.fn().mockResolvedValue(null)
      const onHold = vi.fn()
      renderBar({ narration: n, onSend, onHold, mode: 'driving' })
      down()
      await tick(MIN_HOLD_MS - 50)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      await settle()
      expect(voice.cancel).toHaveBeenCalledTimes(1)
      expect(onHold).toHaveBeenLastCalledWith(false)
      expect(n.resume).toHaveBeenCalledTimes(1)
      expect(onSend).not.toHaveBeenCalled()
      expect(document.querySelector('[role="alert"]')).toBeNull()
      // The click that trails the release starts nothing.
      voice.toggle = vi.fn()
      fireEvent.click(talk(), { detail: 0 })
      expect(voice.toggle).not.toHaveBeenCalled()
    })

    it('stops and transcribes a driving press held for the minimum, and keeps the composer tap toggle', async () => {
      const view = renderBar({ narration: on(), mode: 'driving' })
      down()
      voice.listening = true
      view.update({})
      await tick(MIN_HOLD_MS)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.cancel).not.toHaveBeenCalled()
      expect(voice.toggle).toHaveBeenCalledTimes(2)
      cleanup()

      voice.toggle = vi.fn()
      voice.listening = false
      renderBar({ narration: on() })
      down()
      await tick(MIN_HOLD_MS - 50)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.cancel).not.toHaveBeenCalled()
      expect(voice.toggle).toHaveBeenCalledTimes(1)
    })

    it('leaves a clip that is not paused alone when a message is sent, and sounds no error cue outside driving', async () => {
      const n = narration({ listening: true })
      renderBar({ narration: n, onSend: vi.fn().mockResolvedValue('boom') })
      await say()
      await tick(3000)
      expect(cues.error).not.toHaveBeenCalled()
      cleanup()
      const m = narration({ listening: true })
      renderBar({ narration: m, onSend: () => Promise.resolve(null), mode: 'driving' })
      await say()
      await tick(3000)
      expect(m.skip).not.toHaveBeenCalled()
    })

    it('primes the cue context inside the pointer gesture, before it toggles the recorder', () => {
      const order: string[] = []
      cues.prime.mockImplementation(() => { order.push('prime') })
      voice.toggle = vi.fn(() => { order.push('toggle') })
      renderBar({ narration: on() })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      expect(cues.prime).toHaveBeenCalledTimes(1)
      expect(order).toEqual(['prime', 'toggle'])
    })

    it('counts down 3 seconds and sends once at 0, then is ready for the next turn', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold })
      fireEvent.click(talk())
      await say()

      expect(screen.getByText('merge the thing')).toBeTruthy()
      expect(screen.getByText('Sending in 3')).toBeTruthy()
      await tick(1000)
      expect(screen.getByText('Sending in 2')).toBeTruthy()
      await tick(1000)
      expect(screen.getByText('Sending in 1')).toBeTruthy()
      expect(onSend).not.toHaveBeenCalled()
      await tick(1000)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(onSend).toHaveBeenCalledWith('[voice] merge the thing')
      expect(onHold).toHaveBeenLastCalledWith(false)
      expect(screen.queryByText('merge the thing')).toBeNull()
      expect(talk().disabled).toBe(false)
      await tick(10_000)
      expect(onSend).toHaveBeenCalledTimes(1)
    })

    it('Send now sends immediately, once, and the countdown does not send again', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say()
      fireEvent.click(screen.getByRole('button', { name: 'Send now' }))
      expect(onSend).toHaveBeenCalledTimes(1)
      await tick(10_000)
      expect(onSend).toHaveBeenCalledTimes(1)
    })

    it('never sends twice when Send now lands at the moment the countdown reaches 0', async () => {
      const onSend = vi.fn(() => new Promise<string | null>(() => {}))
      renderBar({ narration: on(), onSend })
      await say()
      await tick(2000)
      const sendNow = screen.getByRole('button', { name: 'Send now' })
      fireEvent.click(sendNow)
      fireEvent.click(sendNow)
      await tick(1000)
      fireEvent.click(sendNow)
      await tick(10_000)
      expect(onSend).toHaveBeenCalledTimes(1)
    })

    it('never sends after Cancel', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold })
      fireEvent.click(talk())
      await say()
      await tick(1000)
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(appendDraft).not.toHaveBeenCalled()
      expect(screen.queryByText('merge the thing')).toBeNull()
      expect(onHold).toHaveBeenLastCalledWith(false)
    })

    it('never sends after Edit, and moves the transcript to the composer draft', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold, run: run({ draft_key: 'dk' }) })
      fireEvent.click(talk())
      await say()
      fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(appendDraft).toHaveBeenCalledTimes(1)
      expect(appendDraft).toHaveBeenCalledWith('chat:dk', 'merge the thing')
      expect(onHold).toHaveBeenLastCalledWith(false)
    })

    it('keys the draft by run id without a draft key', async () => {
      renderBar({ narration: on() })
      await say()
      fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
      expect(appendDraft).toHaveBeenCalledWith('chat:r1', 'merge the thing')
    })

    it.each([
      ['pending terminal text', { ok: true, text: 'typed' }],
      ['a failed pending-input read', { ok: false }],
    ] as const)('never sends with %s: hands the transcript to the draft with a notice', async (_n, read) => {
      vi.mocked(readPendingInput).mockResolvedValue(read)
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold })
      fireEvent.click(talk())
      await say()
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(screen.queryByText(/Sending in/)).toBeNull()
      expect(appendDraft).toHaveBeenCalledWith('chat:r1', 'merge the thing')
      const notice = screen.getByRole('status')
      expect(notice.textContent).toBe('The terminal already has typed text — review and send')
      expect(onHold).toHaveBeenLastCalledWith(false)
    })

    it('never sends when the pending-input read rejects', async () => {
      vi.mocked(readPendingInput).mockRejectedValue(new Error('boom'))
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say()
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
    })

    it('shows a failed send as an alert, keeps the transcript, and Send now retries', async () => {
      const onSend = vi.fn().mockResolvedValueOnce('terminal gone').mockResolvedValueOnce(null)
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold })
      fireEvent.click(talk())
      await say()
      fireEvent.click(screen.getByRole('button', { name: 'Send now' }))
      await settle()
      expect(screen.getByRole('alert').textContent).toBe('terminal gone')
      expect(screen.getByText('merge the thing')).toBeTruthy()
      expect(onHold).not.toHaveBeenLastCalledWith(false)
      await tick(10_000)
      expect(onSend).toHaveBeenCalledTimes(1)

      fireEvent.click(screen.getByRole('button', { name: 'Send now' }))
      await settle()
      expect(onSend).toHaveBeenCalledTimes(2)
      expect(screen.queryByText('merge the thing')).toBeNull()
      expect(onHold).toHaveBeenLastCalledWith(false)
    })

    it('leaves no alert behind once a failed send is retried, cancelled or edited', async () => {
      const failOnce = async () => {
        let release: (v: string | null) => void = () => {}
        const onSend = vi.fn().mockResolvedValueOnce('terminal gone').mockReturnValueOnce(new Promise((r) => { release = r }))
        const view = renderBar({ narration: on(), onSend })
        fireEvent.click(talk())
        await say()
        fireEvent.click(screen.getByRole('button', { name: 'Send now' }))
        await settle()
        expect(screen.getByRole('alert').textContent).toBe('terminal gone')
        return { release: (v: string | null) => release(v), view }
      }

      const retry = await failOnce()
      fireEvent.click(screen.getByRole('button', { name: 'Send now' }))
      await settle()
      expect(screen.queryByRole('alert')).toBeNull()
      retry.release(null)
      await settle()
      expect(screen.queryByRole('alert')).toBeNull()
      retry.view.unmount()

      const cancelled = await failOnce()
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      expect(screen.queryByRole('alert')).toBeNull()
      cancelled.view.unmount()

      await failOnce()
      fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
      expect(screen.queryByRole('alert')).toBeNull()
    })

    it('releases the hold when a failed send panel is cancelled', async () => {
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend: () => Promise.resolve('nope'), onHold })
      fireEvent.click(talk())
      await say()
      fireEvent.click(screen.getByRole('button', { name: 'Send now' }))
      await settle()
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      expect(onHold).toHaveBeenLastCalledWith(false)
      expect(screen.queryByText('merge the thing')).toBeNull()
    })

    it('shows a voice error as an alert and releases the hold', async () => {
      const onHold = vi.fn()
      renderBar({ narration: on(), onHold })
      fireEvent.click(talk())
      act(() => voice.onError('microphone permission denied'))
      expect(screen.getByRole('alert').textContent).toBe('microphone permission denied')
      expect(onHold).toHaveBeenLastCalledWith(false)
    })

    it('still sends when Listen is turned off during the countdown', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const r = renderBar({ narration: on(), onSend })
      fireEvent.click(talk())
      await say()
      await tick(1000)
      r.update({ narration: narration({ listening: false }) })
      expect(voice.cancel).not.toHaveBeenCalled()
      expect(screen.getByText('merge the thing')).toBeTruthy()
      await tick(2000)
      expect(onSend).toHaveBeenCalledTimes(1)
    })

    it('never sends after question mode begins during the countdown, and cancels the recorder', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      const r = renderBar({ narration: on(), onSend, onHold })
      fireEvent.click(talk())
      await say()
      r.update({ questionMode: true })
      expect(voice.cancel).toHaveBeenCalled()
      expect(onHold).toHaveBeenLastCalledWith(false)
      expect(screen.queryByText('merge the thing')).toBeNull()
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
    })

    it('never sends when question mode begins while the pending-input read is in flight', async () => {
      let read: (v: { ok: true; text: string }) => void = () => {}
      vi.mocked(readPendingInput).mockReturnValue(new Promise((r) => { read = r }))
      const onSend = vi.fn(() => Promise.resolve(null))
      const r = renderBar({ narration: on(), onSend })
      await say()
      r.update({ questionMode: true })
      await act(async () => read({ ok: true, text: '' }))
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(appendDraft).not.toHaveBeenCalled()
    })

    it('never sends after unmounting during the countdown, and keeps the transcript in the draft', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      const r = renderBar({ narration: on(), onSend, onHold })
      fireEvent.click(talk())
      await say()
      r.unmount()
      expect(onHold).toHaveBeenLastCalledWith(false)
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(appendDraft).toHaveBeenCalledTimes(1)
      expect(appendDraft).toHaveBeenCalledWith('chat:r1', 'merge the thing')
    })

    it('never sends when the page goes hidden during the countdown, and keeps the transcript in the draft', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      fireEvent.click(talk())
      await say()
      expect(screen.getByText('Sending in 3')).toBeTruthy()
      Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' })
      act(() => document.dispatchEvent(new Event('visibilitychange')))
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(appendDraft).toHaveBeenCalledTimes(1)
      expect(appendDraft).toHaveBeenCalledWith('chat:r1', 'merge the thing')
      expect(screen.queryByText('merge the thing')).toBeNull()
    })

    it('never sends when only pagehide fires during the countdown, and keeps the transcript in the draft', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      fireEvent.click(talk())
      await say()
      expect(screen.getByText('Sending in 3')).toBeTruthy()
      act(() => window.dispatchEvent(new Event('pagehide')))
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(appendDraft).toHaveBeenCalledTimes(1)
      expect(appendDraft).toHaveBeenCalledWith('chat:r1', 'merge the thing')
      expect(screen.queryByText('merge the thing')).toBeNull()
    })

    it('keeps a pending-input read that finishes after Listen is turned off', async () => {
      let read: (v: { ok: true; text: string }) => void = () => {}
      vi.mocked(readPendingInput).mockReturnValue(new Promise((r) => { read = r }))
      const onSend = vi.fn(() => Promise.resolve(null))
      const r = renderBar({ narration: on(), onSend })
      await say()
      r.update({ narration: narration({ listening: false }) })
      await act(async () => read({ ok: true, text: '' }))
      await tick(3000)
      expect(onSend).toHaveBeenCalledTimes(1)
    })

    it('sends only the newest transcript when a second arrives during the first grace panel', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say('first')
      await tick(1000)
      await say('second')
      expect(screen.queryByText('first')).toBeNull()
      expect(screen.getByText('Sending in 3')).toBeTruthy()
      await tick(10_000)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(onSend).toHaveBeenCalledWith('[voice] second')
    })

    it('sends each of two successive transcripts exactly once', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say('one')
      await tick(3000)
      await say('two')
      await tick(3000)
      expect(onSend.mock.calls).toEqual([['[voice] one'], ['[voice] two']])
    })

    it.each(['', '   \n'])('treats the transcript %j as no speech detected', async (spoken) => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold })
      fireEvent.click(talk())
      await say(spoken)
      expect(screen.getByRole('alert').textContent).toBe('no speech detected')
      expect(onHold).toHaveBeenLastCalledWith(false)
      expect(readPendingInput).not.toHaveBeenCalled()
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(appendDraft).not.toHaveBeenCalled()
      expect(talk().disabled).toBe(false)
    })

    it('releases the hold when the recorder ends with neither a transcript nor an error', () => {
      const onHold = vi.fn()
      const r = renderBar({ narration: on(), onHold })
      fireEvent.click(talk())
      voice.listening = true
      r.update({})
      expect(onHold).not.toHaveBeenCalledWith(false)
      voice.listening = false
      r.update({})
      expect(onHold).toHaveBeenLastCalledWith(false)
      expect(talk().disabled).toBe(false)
    })

    it('keeps the hold between the press and the recorder starting', () => {
      const onHold = vi.fn()
      const r = renderBar({ narration: on(), onHold })
      fireEvent.click(talk())
      r.update({})
      expect(onHold).toHaveBeenCalledWith(true)
      expect(onHold).not.toHaveBeenCalledWith(false)
    })

    const words = (n: number) => Array.from({ length: n }, (_, i) => `w${i}`).join(' ')

    it.each([
      [5, 3],
      [20, 5],
      [40, 7],
      [200, 7],
    ])('gives a %i word transcript a %i second countdown', async (n, seconds) => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say(words(n))
      expect(screen.getByText(`Sending in ${seconds}`)).toBeTruthy()
      await tick((seconds - 1) * 1000)
      expect(onSend).not.toHaveBeenCalled()
      await tick(1000)
      expect(onSend).toHaveBeenCalledTimes(1)
    })

    it('stops the countdown on Hold and sends nothing until Send now', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say()
      await tick(1000)
      fireEvent.click(screen.getByRole('button', { name: 'Hold' }))
      expect(screen.queryByText(/Sending in/)).toBeNull()
      expect(screen.getByText(/Held/)).toBeTruthy()
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(screen.getByText('merge the thing')).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: 'Send now' }))
      expect(onSend).toHaveBeenCalledTimes(1)
      await tick(10_000)
      expect(onSend).toHaveBeenCalledTimes(1)
    })

    it('holds when the transcript text is tapped', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say()
      await tick(1000)
      fireEvent.click(screen.getByTitle('Hold the countdown'))
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(screen.getByText('merge the thing')).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      expect(screen.queryByText('merge the thing')).toBeNull()
    })

    it('shows a transcribing panel from the moment the clip stops until the transcript lands', () => {
      voice.transcribing = true
      const r = renderBar({ narration: on() })
      const panel = screen.getByText('Transcribing…')
      expect(panel.getAttribute('aria-live')).toBe('polite')
      voice.transcribing = false
      r.update({})
      expect(screen.queryByText('Transcribing…')).toBeNull()
    })

    it('sounds a ready cue when the countdown starts and a sent cue when the message leaves', async () => {
      renderBar({ narration: on(), onSend: () => Promise.resolve(null) })
      await say()
      expect(cues.ready).toHaveBeenCalledTimes(1)
      expect(cues.sent).not.toHaveBeenCalled()
      await tick(3000)
      expect(cues.sent).toHaveBeenCalledTimes(1)
    })

    it('stays silent and never marks the transcript when no countdown starts', async () => {
      vi.mocked(readPendingInput).mockResolvedValue({ ok: true, text: 'typed' })
      renderBar({ narration: on() })
      await say()
      expect(cues.ready).not.toHaveBeenCalled()
      expect(cues.sent).not.toHaveBeenCalled()
    })

    it('sounds no cue while narration audio is playing', async () => {
      renderBar({ narration: narration({ state: { id: 'a1', phase: 'playing' } }), onSend: () => Promise.resolve(null) })
      await say()
      await tick(3000)
      expect(cues.ready).not.toHaveBeenCalled()
      expect(cues.sent).not.toHaveBeenCalled()
    })

    it('records on press, and the release of a long hold stops it and transcribes', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const r = renderBar({ narration: on(), onSend })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      voice.listening = true
      r.update({ narration: on(), onSend })
      await tick(400)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.toggle).toHaveBeenCalledTimes(2)
      voice.listening = false
      voice.transcribing = true
      r.update({ narration: on(), onSend })
      await say('merge the thing')
      await tick(3000)
      expect(onSend).toHaveBeenCalledTimes(1)
    })

    it('cancels the recording when the finger slides off the button', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      fireEvent.pointerMove(talk(), { pointerId: 1, clientX: 40, clientY: 40 })
      expect(voice.cancel).not.toHaveBeenCalled()
      fireEvent.pointerMove(talk(), { pointerId: 1, clientX: 10, clientY: 90 })
      expect(voice.cancel).toHaveBeenCalledTimes(1)
      expect(onHold).toHaveBeenLastCalledWith(false)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(readPendingInput).not.toHaveBeenCalled()
    })

    it('keeps the tap toggle when the press is shorter than a tap', async () => {
      const r = renderBar({ narration: on() })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      voice.listening = true
      r.update({ narration: on() })
      fireEvent.pointerDown(talk(), { pointerId: 2, clientX: 10, clientY: 10 })
      fireEvent.pointerUp(talk(), { pointerId: 2 })
      expect(voice.toggle).toHaveBeenCalledTimes(2)
    })

    it('cancels the recording when the pointer is cancelled', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      fireEvent.pointerCancel(talk(), { pointerId: 1 })
      expect(voice.cancel).toHaveBeenCalledTimes(1)
      expect(onHold).toHaveBeenLastCalledWith(false)
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
      expect(readPendingInput).not.toHaveBeenCalled()
    })

    it('ignores a cancel or a release that belongs to another pointer', async () => {
      const r = renderBar({ narration: on() })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      voice.listening = true
      r.update({ narration: on() })
      await tick(400)
      fireEvent.pointerCancel(talk(), { pointerId: 2 })
      fireEvent.pointerUp(talk(), { pointerId: 2 })
      expect(voice.cancel).not.toHaveBeenCalled()
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.toggle).toHaveBeenCalledTimes(2)
    })

    it('cancels a long hold whose release finds the voice not listening', async () => {
      // The `!voice.listening` branch of pressUp: the mocked voice never reports listening,
      // so the release finds no recorder to stop and discards the attempt.
      const onHold = vi.fn()
      const onSend = vi.fn(() => Promise.resolve(null))
      const r = renderBar({ narration: on(), onHold, onSend })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      await tick(400)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      // No audio exists before the recorder listens, so the release discards the attempt.
      expect(voice.cancel).toHaveBeenCalledTimes(1)
      expect(onHold).toHaveBeenLastCalledWith(false)

      voice.listening = true
      r.update({ narration: on(), onHold, onSend })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      expect(voice.cancel).toHaveBeenCalledTimes(1)
      await tick(10_000)
      expect(readPendingInput).not.toHaveBeenCalled()
      expect(onSend).not.toHaveBeenCalled()
    })

    it('keeps a finished clip when a hold is released while it is transcribing', async () => {
      const r = renderBar({ narration: on() })
      const button = talk()
      fireEvent.pointerDown(button, { pointerId: 1, clientX: 10, clientY: 10 })
      await tick(400)
      // The clip ended on its own (the 180 s cap, a headset unplugged): the recorder is
      // done, so the release must not cancel the transcription it is waiting on.
      voice.listening = false
      voice.transcribing = true
      r.update({ narration: on() })
      fireEvent.pointerUp(button, { pointerId: 1 })
      expect(voice.cancel).not.toHaveBeenCalled()
      expect(voice.toggle).toHaveBeenCalledTimes(1)
    })

    it('keeps a transcript that already arrived when a long hold is released', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const r = renderBar({ narration: on(), onSend })
      const button = talk()
      fireEvent.pointerDown(button, { pointerId: 1, clientX: 10, clientY: 10 })
      await tick(400)
      // The clip ended on its own and the transcription resolved while the finger was
      // still down: the release holds a transcript, not an attempt to cancel.
      voice.listening = false
      r.update({ narration: on(), onSend })
      await say('merge the thing')
      fireEvent.pointerUp(button, { pointerId: 1 })
      expect(voice.cancel).not.toHaveBeenCalled()
      expect(screen.getByText('Sending in 3')).toBeTruthy()
      await tick(3000)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(onSend).toHaveBeenCalledWith('[voice] merge the thing')
    })

    it('keeps a microphone error up when the press that failed is released', async () => {
      renderBar({ narration: on() })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      // getUserMedia failed fast, while the finger is still down.
      act(() => voice.onError('microphone permission denied'))
      await tick(400)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(screen.getByText('microphone permission denied')).toBeTruthy()
    })

    it('toggles once when a press is followed by its own click', () => {
      renderBar({ narration: on() })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      fireEvent.click(talk(), { detail: 1 })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
    })

    it('ignores a click that trails a pointer release', () => {
      renderBar({ narration: on() })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      fireEvent.click(talk(), { detail: 0 })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
    })

    it('sends and clears the transcript even when a cue throws', async () => {
      cues.sent.mockImplementationOnce(() => {
        throw new Error('boom')
      })
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      renderBar({ narration: on(), onSend, onHold })
      await say()
      await tick(3000)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(screen.queryByText('merge the thing')).toBeNull()
      expect(onHold).toHaveBeenLastCalledWith(false)
    })

    it('keeps the panel on Sending when the transcript text is tapped mid-send', async () => {
      const onSend = vi.fn(() => new Promise<string | null>(() => {}))
      renderBar({ narration: on(), onSend })
      await say()
      fireEvent.click(screen.getByRole('button', { name: 'Send now' }))
      fireEvent.click(screen.getByTitle('Hold the countdown'))
      expect(screen.getByText('Sending…')).toBeTruthy()
      expect(screen.queryByText(/Held/)).toBeNull()
    })

    it('marks a Talk message with the narrator voice gender', async () => {
      gender.value = 'f'
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say()
      await tick(3000)
      expect(onSend).toHaveBeenCalledWith('[voice f] merge the thing')
    })

    it('marks it with the bare voice marker when the gender is unknown', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say()
      await tick(3000)
      expect(onSend).toHaveBeenCalledWith('[voice] merge the thing')
    })
  })

  describe('mechanics', () => {
    const on = () => narration({ listening: true })
    const talk = () => screen.getByRole('button', { name: /^(Talk|Stop)/ }) as HTMLButtonElement
    const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
    const settle = () => act(async () => {})
    const click = (detail: number) => ({ detail } as MouseEvent<HTMLButtonElement>)

    beforeEach(() => vi.useFakeTimers())

    it('exposes the machine and marks a driving send with the driving voice', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      const r = renderBar({ narration: on(), onSend, onHold, mode: 'driving' })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      expect(onHold).toHaveBeenCalledWith(true)
      voice.listening = true
      r.update({})
      await tick(400)
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.toggle).toHaveBeenCalledTimes(2)
      voice.listening = false
      voice.transcribing = true
      r.update({})
      expect(probe.mechanics?.stage).toBe('transcribing')
      expect(probe.mechanics?.busy).toBe(true)
      act(() => voice.onTranscript('merge the thing'))
      await settle()
      voice.transcribing = false
      r.update({})

      expect(probe.mechanics?.stage).toBe('grace')
      expect(probe.mechanics?.count).toBe(graceSeconds('merge the thing'))
      expect(probe.mechanics?.text).toBe('merge the thing')
      expect(probe.mechanics?.recording).toBe(false)
      act(() => probe.mechanics?.act.holdNow())
      expect(probe.mechanics?.stage).toBe('held')
      act(() => probe.mechanics?.act.sendNow())
      await settle()
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(onSend).toHaveBeenCalledWith('[voice:driving] merge the thing')
      expect(onHold).toHaveBeenLastCalledWith(false)
      await tick(10_000)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(probe.mechanics?.stage).toBe('none')
    })

    it('mirrors the recording state and carries the unsupported reason', () => {
      const r = renderBar()
      expect(probe.mechanics?.recording).toBe(false)
      expect(probe.mechanics?.supported).toBe(true)
      expect(probe.mechanics?.unavailable).toBeNull()
      voice.listening = true
      r.update({})
      expect(probe.mechanics?.recording).toBe(true)
      voice.listening = false
      voice.supported = false
      voice.unavailable = 'needs https for the microphone'
      r.update({})
      expect(probe.mechanics?.recording).toBe(false)
      expect(probe.mechanics?.supported).toBe(false)
      expect(probe.mechanics?.unavailable).toBe('needs https for the microphone')
    })

    it('ignores the click that trails a pointer release, and keeps the keyboard click', async () => {
      renderBar({ narration: on() })
      fireEvent.pointerDown(talk(), { pointerId: 1, clientX: 10, clientY: 10 })
      fireEvent.pointerUp(talk(), { pointerId: 1 })
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      act(() => probe.mechanics?.press.click(click(0)))
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      act(() => probe.mechanics?.press.click(click(1)))
      expect(voice.toggle).toHaveBeenCalledTimes(1)
      await tick(500)
      act(() => probe.mechanics?.press.click(click(0)))
      expect(voice.toggle).toHaveBeenCalledTimes(2)
      act(() => probe.mechanics?.press.click(click(1)))
      expect(voice.toggle).toHaveBeenCalledTimes(2)
    })
  })
})
