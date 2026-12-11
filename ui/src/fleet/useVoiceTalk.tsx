import { useEffect, useRef, useState, type ReactNode } from 'react'
import type { Run } from '../api/runs'
import { readPendingInput } from '../api/terminal'
import { COMPOSER_TAP_PX, useVoiceInput } from '../components/composerHooks'
import { appendDraft } from '../components/useComposerDraft'
import type { useNarration } from '../hooks/useNarration'
import { useSuperName } from '../hooks/useSuperName'

export interface VoiceTalkProps {
  run: Run
  narration: ReturnType<typeof useNarration>
  /** False when the server cannot narrate: Talk stays, Listen goes. */
  narrationEnabled: boolean
  questionMode: boolean
  /** False when this run shows no voice controls (peer runs, no narration and not the super run). */
  enabled: boolean
  onSend: (text: string) => Promise<string | null>
  onHold: (hold: boolean) => void
}

const GRACE_SECONDS = 3
const tapSize = { minWidth: COMPOSER_TAP_PX, minHeight: COMPOSER_TAP_PX }

type Phase = 'none' | 'checking' | 'grace' | 'sending' | 'failed' | 'handed-off'

// One transcript's life; replacing or clearing the ref's value orphans every
// timer and promise that still holds the old one.
interface Transcript {
  text: string
  sending: boolean
}

export interface VoiceTalk {
  /** Icon toggle for narrating replies hands-free; null when the server cannot narrate. */
  listen: ReactNode
  /** Microphone button that records a message for the agent. */
  talk: ReactNode
  /** Transcript countdown, notes and errors; null when there is nothing to show. */
  panel: ReactNode
}

/** Listen toggle for narrating replies hands-free, and Talk to speak a message to the agent; the composer places the parts. */
export function useVoiceTalk({ run, narration, narrationEnabled, questionMode, enabled, onSend, onHold }: VoiceTalkProps): VoiceTalk | null {
  const superName = useSuperName()
  const [phase, setPhase] = useState<Phase>('none')
  const [text, setText] = useState('')
  const [count, setCount] = useState(GRACE_SECONDS)
  const [error, setError] = useState<string | null>(null)
  const [reasonShown, setReasonShown] = useState(false)
  const current = useRef<Transcript | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  // Set once the recorder has reported activity for the current press; starting the microphone is asynchronous.
  const recorderSeen = useRef(false)
  const latest = useRef({ onSend, onHold })
  useEffect(() => {
    latest.current = { onSend, onHold }
  })
  const draftKey = `chat:${run.draft_key ?? run.id}`
  const address = { kind: 'run', id: run.id } as const

  // Everything that ends a transcript without sending it goes through here.
  const discard = () => {
    current.current = null
    recorderSeen.current = false
    clearTimeout(timer.current)
    setPhase('none')
    setError(null)
    latest.current.onHold(false)
  }

  const send = (t: Transcript) => {
    if (current.current !== t || t.sending) return
    t.sending = true
    setError(null)
    clearTimeout(timer.current)
    setPhase('sending')
    void latest.current.onSend(t.text).then((err) => {
      if (current.current !== t) return
      if (err) {
        t.sending = false
        setError(err)
        setPhase('failed')
        return
      }
      discard()
    })
  }

  const countdown = (t: Transcript, left: number) => {
    timer.current = setTimeout(() => {
      if (current.current !== t) return
      setCount(left - 1)
      if (left > 1) countdown(t, left - 1)
      else send(t)
    }, 1000)
  }

  const onTranscript = (spoken: string) => {
    if (spoken.trim() === '') return onVoiceError('no speech detected')
    recorderSeen.current = false
    const t: Transcript = { text: spoken, sending: false }
    clearTimeout(timer.current)
    current.current = t
    setText(spoken)
    setError(null)
    setPhase('checking')
    const handOff = () => {
      if (current.current !== t) return
      appendDraft(draftKey, spoken)
      current.current = null
      setPhase('handed-off')
      latest.current.onHold(false)
    }
    void readPendingInput(address).then((pending) => {
      if (current.current !== t) return
      if (!pending.ok || pending.text !== '') return handOff()
      setCount(GRACE_SECONDS)
      setPhase('grace')
      countdown(t, GRACE_SECONDS)
    }, handOff)
  }

  const onVoiceError = (message: string) => {
    discard()
    setError(message)
  }

  const voice = useVoiceInput(onTranscript, onVoiceError)
  const { cancel: cancelVoice } = voice

  // A hold must never outlive the bar, or queued narration would wait forever.
  useEffect(() => () => latest.current.onHold(false), [])

  // Entering question mode drops whatever is recording or waiting to send; the
  // panel is derived hidden meanwhile. Listen has no say: Talk works without it.
  const active = enabled && !questionMode
  useEffect(() => {
    if (!active) return
    return () => {
      cancelVoice()
      current.current = null
      clearTimeout(timer.current)
      setPhase('none')
      setError(null)
      latest.current.onHold(false)
    }
  }, [active, cancelVoice])

  // A recording that ends with no transcript and no error would otherwise leave the hold taken.
  useEffect(() => {
    if (voice.listening || voice.transcribing) {
      recorderSeen.current = true
      return
    }
    if (!recorderSeen.current || phase !== 'none') return
    recorderSeen.current = false
    latest.current.onHold(false)
  }, [voice.listening, voice.transcribing, phase])

  const press = () => {
    if (!voice.supported) return setReasonShown(true)
    narration.interrupt()
    latest.current.onHold(true)
    setError(null)
    setPhase('none')
    voice.toggle()
  }

  const editInDraft = () => {
    if (current.current) appendDraft(draftKey, current.current.text)
    discard()
  }

  const stage = !active ? 'idle' : voice.listening ? 'recording' : voice.transcribing ? 'transcribing' : phase
  const panel = stage === 'grace' || stage === 'sending' || stage === 'failed'
  const busy = stage === 'transcribing' || stage === 'checking'
  const canTalk = run.caps.terminal && !questionMode && (stage === 'idle' || stage === 'recording' || stage === 'handed-off' || stage === 'none')
  const unavailable = voice.supported ? null : voice.unavailable
  const reasonId = `chat-voice-reason-${run.id}`
  const name = run.crew?.super === true ? ` ${superName}` : ''
  const talkLabel = busy ? 'Transcribing…' : stage === 'recording' ? 'Stop' : `Talk${name ? ` to${name}` : ''}`
  // The title carries the on/off state; the button's name keeps the action (Talk / Stop / Transcribing…).
  const talkTitle = unavailable ?? (busy ? talkLabel : stage === 'recording' ? 'Talk: recording' : 'Talk: off')
  const showReason = unavailable && reasonShown

  if (!enabled) return null
  return {
    listen: narrationEnabled && (
      <button
        type="button"
        className={`composer-btn${narration.listening ? ' composer-btn--on' : ''}${narration.state.phase === 'playing' ? ' composer-btn--speaking' : ''}`}
        style={tapSize}
        title={`Listen${name ? ` to${name}` : ''}: ${narration.listening ? 'on' : 'off'}`}
        aria-label={`Listen${name ? ` to${name}` : ''}`}
        aria-pressed={narration.listening}
        onClick={narration.toggleListen}
      >
        <span aria-hidden="true">🔊</span>
      </button>
    ),
    talk: (
      <button
        type="button"
        className={`composer-btn${stage === 'recording' ? ' composer-btn--recording' : ''}`}
        style={tapSize}
        title={talkTitle}
        aria-label={talkLabel}
        aria-pressed={stage === 'recording'}
        // aria-disabled keeps the tap alive so it can reveal why voice is off.
        aria-disabled={!voice.supported || undefined}
        disabled={!canTalk || busy}
        aria-describedby={showReason ? reasonId : undefined}
        data-unavailable={!voice.supported || undefined}
        onClick={press}
      >
        <span aria-hidden="true">🎤</span>
      </button>
    ),
    panel: (
      <>
        {showReason && <p id={reasonId} className="chat-voice-reason" role="status">{unavailable}</p>}
        {active && stage === 'handed-off' && (
          <p className="chat-voice-note" role="status">The terminal already has typed text — review and send</p>
        )}
        {active && error && stage !== 'failed' && <p className="chat-voice-error" role="alert">{error}</p>}
        {panel && (
          <div className="chat-voice-grace">
            <p className="chat-voice-transcript" dir="auto">{text}</p>
            {stage === 'grace' && <p className="chat-voice-count" aria-live="polite">Sending in {count}</p>}
            {stage === 'sending' && <p className="chat-voice-count" aria-live="polite">Sending…</p>}
            {stage === 'failed' && error && <p className="chat-voice-error" role="alert">{error}</p>}
            <div className="chat-voice-actions">
              <button type="button" disabled={stage === 'sending'} onClick={() => current.current && send(current.current)}>Send now</button>
              <button type="button" disabled={stage === 'sending'} onClick={editInDraft}>Edit</button>
              <button type="button" disabled={stage === 'sending'} onClick={discard}>Cancel</button>
            </div>
          </div>
        )}
      </>
    ),
  }
}
