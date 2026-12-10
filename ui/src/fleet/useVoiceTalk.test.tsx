import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useVoiceTalk } from './useVoiceTalk'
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
    return { supported: voice.supported, unavailable: voice.unavailable, listening: voice.listening, transcribing: voice.transcribing, toggle: voice.toggle, cancel: voice.cancel }
  },
}))
vi.mock('../api/terminal', () => ({ readPendingInput: vi.fn() }))
vi.mock('../components/useComposerDraft', () => ({ appendDraft: vi.fn() }))

beforeEach(() => {
  voice.supported = true
  voice.unavailable = null
  voice.listening = false
  voice.transcribing = false
  voice.toggle = vi.fn()
  voice.cancel = vi.fn()
  vi.mocked(readPendingInput).mockResolvedValue({ ok: true, text: '' })
  vi.mocked(appendDraft).mockClear()
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  setSuperAgentNameForTest(null)
})

function narration(p: Partial<ReturnType<typeof useNarration>> = {}): ReturnType<typeof useNarration> {
  return {
    state: { id: null, phase: 'idle' },
    play: vi.fn(),
    stop: vi.fn(),
    listening: false,
    toggleListen: vi.fn(),
    interrupt: vi.fn(),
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
}

function Harness({ o }: { o: BarOpts }) {
  const t = useVoiceTalk({
    run: o.run ?? run(),
    narration: o.narration ?? narration(),
    narrationEnabled: o.narrationEnabled ?? true,
    questionMode: o.questionMode ?? false,
    enabled: true,
    onSend: o.onSend ?? (() => Promise.resolve(null)),
    onHold: o.onHold ?? (() => {}),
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
      expect(onSend).toHaveBeenCalledWith('merge the thing')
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
      const n = narration({ listening: true, interrupt: vi.fn(() => { order.push('interrupt') }) })
      voice.toggle = vi.fn(() => { order.push('toggle') })
      const onHold = vi.fn()
      renderBar({ narration: n, onHold })
      fireEvent.click(talk())
      expect(order).toEqual(['interrupt', 'toggle'])
      expect(onHold).toHaveBeenCalledWith(true)
      expect(onHold).not.toHaveBeenCalledWith(false)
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
      expect(onSend).toHaveBeenCalledWith('merge the thing')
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

    it('never sends after unmounting during the countdown', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      const onHold = vi.fn()
      const r = renderBar({ narration: on(), onSend, onHold })
      fireEvent.click(talk())
      await say()
      r.unmount()
      expect(onHold).toHaveBeenLastCalledWith(false)
      await tick(10_000)
      expect(onSend).not.toHaveBeenCalled()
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
      expect(onSend).toHaveBeenCalledWith('second')
    })

    it('sends each of two successive transcripts exactly once', async () => {
      const onSend = vi.fn(() => Promise.resolve(null))
      renderBar({ narration: on(), onSend })
      await say('one')
      await tick(3000)
      await say('two')
      await tick(3000)
      expect(onSend.mock.calls).toEqual([['one'], ['two']])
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
  })
})
