import { Icon } from '../components/icons'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import type { Run } from '../api/runs'
import { readPendingInput } from '../api/terminal'
import { TranscribingPanel } from '../components/ComposerControls'
import { COMPOSER_TAP_PX, useVoiceInput } from '../components/composerHooks'
import { appendDraft } from '../components/useComposerDraft'
import type { useNarration } from '../hooks/useNarration'
import { useSuperName } from '../hooks/useSuperName'
import { useTranscribeEnabled } from '../hooks/useTranscribeEnabled'
import { useVoiceGender } from '../hooks/useVoiceGender'
import { useWakeLock } from '../hooks/useWakeLock'
import { BARGE_SETTLE_MS, watchBargeIn } from './bargeIn'
import { holdMic, releaseMic } from './micSession'
import { isNoiseTranscript } from './transcriptFilter'
import { nameLabel } from './format'
import { watchMicLevel } from './micLevel'
import { createTurnDetector, MIN_LEVEL, ON_RATIO, type TurnDetector } from './turnDetector'
import type { PreRoll } from './preRoll'
import { cueError, cueListen, cueReady, cueSent, primeVoiceCues } from './voiceCues'
import { graceSeconds, loadConversationSilence, markVoice, nextConversationSilence } from './voiceTalk'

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
  /** Marks transcripts for a voice mode (`[voice:driving] `) instead of the plain marker. */
  mode?: 'driving'
  /** Hands-free conversation starts on, read once at mount: entering driving with a tap. */
  conversationDefault?: boolean
}

const tapSize = { minWidth: COMPOSER_TAP_PX, minHeight: COMPOSER_TAP_PX }
/** A press-to-talk button must not scroll, select or open the long-press menu under the finger. */
const pressStyle = { ...tapSize, touchAction: 'none' as const, userSelect: 'none' as const, WebkitUserSelect: 'none' as const }
/** Below this a press is a tap. The composer keeps the recording it started (tap-to-toggle); Driving is
 *  hold-to-talk only, so there a press released sooner is an accidental touch and records nothing:
 *  no clip is made, saved for retry or reported. */
export const MIN_HOLD_MS = 300
/** Sliding this far off the button before release cancels the recording. */
const SLIDE_OFF_PX = 60
/** Hands-free: quiet after narration or a cancelled transcript before the mic opens again; rides over the blink between two queued replies. */
export const REOPEN_MS = 600
/** Hands-free: after a send, how long the mic stays closed for the reply's speech before it opens anyway. */
export const REPLY_WAIT_MS = 20_000
/** Hands-free: listening this long without hearing speech restarts the clip quietly, so silence is never uploaded. */
export const LISTEN_IDLE_MS = 60_000
/** Hands-free: this many turns in a row that transcribe to nothing stop the mode rather than loop. */
export const MAX_EMPTY_TURNS = 3
/** How long "Didn't catch that" stays up. */
export const DROPPED_NOTICE_MS = 2000
export const NEEDS_TRANSCRIPTION = 'needs server transcription'

type Phase = 'none' | 'checking' | 'grace' | 'held' | 'sending' | 'failed' | 'handed-off'

// Hands-free bookkeeping read by callbacks that outlive a render: the meter, timers, page-hide listeners.
interface Conversation {
  /** Mirrors whether the mode is running. */
  live: boolean
  detector: TurnDetector | null
  /** The noise floor carried from one turn to the next, so only the first turn calibrates. */
  floor: number | undefined
  stopMeter: (() => void) | null
  idle: ReturnType<typeof setTimeout> | undefined
  /** Silence ended the open turn: its transcript, or an error, is owed. */
  ended: boolean
  /** A send left: the mic waits for the reply's speech, or REPLY_WAIT_MS. */
  awaitingReply: boolean
  /** The next open is a restart after an idle turn, which gets no cue. */
  quiet: boolean
  emptyTurns: number
  /** Voiced speech heard in the turn silence ended, read when its transcript arrives. */
  voiceMs: number | undefined
  /** How long the pre-roll prepended to the open turn's clip was loud: its words count as voice too. */
  preRollVoiceMs: number
  preRoll: PreRoll | null
}

interface ConversationActions {
  stop: (reason: string | null, opts?: { keepClip?: boolean }) => void
  endTurn: () => void
  openMic: () => void
  preempt: () => void
  barge: () => void
}

function stopMeter(c: Conversation): void {
  c.stopMeter?.()
  c.stopMeter = null
  c.detector = null
  clearTimeout(c.idle)
}

// One transcript's life; replacing or clearing the ref's value orphans every
// timer and promise that still holds the old one.
interface Transcript {
  text: string
  sending: boolean
}

/** Hands-free conversation: listen, end the turn on silence, send after the
 *  countdown, read the reply, listen again. */
export interface ConversationMechanics {
  on: boolean
  /** Why the mode cannot start on this browser or server; null when it can (or is not known yet). */
  unavailable: string | null
  /** Why the mode last stopped by itself; cleared when it is turned on again. */
  reason: string | null
  /** The microphone is open for a turn. */
  listening: boolean
  /** Speech was heard in the open turn: silence will end it. */
  heard: boolean
  /** One line for the owner while on, or null while the countdown panel speaks for itself. */
  status: string | null
  toggle: () => void
  /** Ends the open turn now, as silence would. */
  endTurn: () => void
  silenceMs: number
  cycleSilence: () => void
}

/** The hold-to-talk machine, the countdown and its actions, for a caller that
 *  renders its own large controls over the same behaviour the composer uses. */
export interface VoiceTalkMechanics {
  stage: string
  count: number
  text: string
  error: string | null
  supported: boolean
  unavailable: string | null
  recording: boolean
  handedOff: boolean
  canTalk: boolean
  busy: boolean
  press: {
    down: (e: React.PointerEvent<HTMLButtonElement>) => void
    move: (e: React.PointerEvent<HTMLButtonElement>) => void
    up: (e: React.PointerEvent<HTMLButtonElement>) => void
    cancel: (e: React.PointerEvent<HTMLButtonElement>) => void
    click: (e: React.MouseEvent<HTMLButtonElement>) => void
  }
  act: {
    sendNow: () => void
    holdNow: () => void
    editInDraft: () => void
    cancel: () => void
  }
  conversation: ConversationMechanics
}

export interface VoiceTalk {
  /** Icon toggle for narrating replies hands-free; null when the server cannot narrate. */
  listen: ReactNode
  /** Microphone button that records a message for the agent. */
  talk: ReactNode
  /** Transcript countdown, notes and errors; null when there is nothing to show. */
  panel: ReactNode
  /** Toggle for hands-free conversation. */
  converse: ReactNode
  /** The same machine behind `talk`/`panel`, for a caller that renders its own controls. */
  mechanics: VoiceTalkMechanics
}

/** Listen toggle for narrating replies hands-free, and Talk to speak a message to the agent; the composer places the parts. */
export function useVoiceTalk({ run, narration, narrationEnabled, questionMode, enabled, onSend, onHold, mode, conversationDefault }: VoiceTalkProps): VoiceTalk | null {
  const superName = useSuperName()
  const gender = useVoiceGender()
  const [phase, setPhase] = useState<Phase>('none')
  const [text, setText] = useState('')
  const [count, setCount] = useState(graceSeconds(''))
  const [error, setError] = useState<string | null>(null)
  const [reasonShown, setReasonShown] = useState(false)
  const current = useRef<Transcript | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  // Set once the recorder has reported activity for the current press; starting the microphone is asynchronous.
  const recorderSeen = useRef(false)
  // When the last pointer release landed, so its trailing click cannot toggle a second time.
  const lastPointerUp = useRef(0)
  // The press in flight: a quick release keeps the toggle, a long one stops and
  // transcribes, sliding off the button cancels.
  const pressHold = useRef<{ id: number; x: number; y: number; at: number; wasRecording: boolean; cancelled: boolean } | null>(null)
  // Hands-free conversation. `converse` is the owner's switch; the mode runs only while
  // the browser can record clips (`conversationOn` below).
  const [converse, setConverse] = useState(conversationDefault === true)
  const [conversationReason, setConversationReason] = useState<string | null>(null)
  const [heard, setHeard] = useState(false)
  // Mirrors `conversation.awaitingReply` for render: a sent turn's reply has not started speaking.
  const [awaiting, setAwaiting] = useState(false)
  // The owner cut a reply off by speaking: it was dropped, and Replay is how to hear it again.
  const [interrupted, setInterrupted] = useState(false)
  // A turn the transcript filter dropped, shown briefly.
  const [dropped, setDropped] = useState(false)
  const droppedTimer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const [silenceMs, setSilenceMs] = useState(loadConversationSilence)
  const conversation = useRef<Conversation>({ live: false, detector: null, floor: undefined, stopMeter: null, idle: undefined, ended: false, awaitingReply: false, quiet: false, emptyTurns: 0, voiceMs: undefined, preRollVoiceMs: 0, preRoll: null })
  const transcribeKnown = useTranscribeEnabled() !== null
  // The meter, timers, listeners and effects reach the newest render's recorder state and
  // actions through these, never a stale closure; both are set after every render.
  const voiceRef = useRef<ReturnType<typeof useVoiceInput> | null>(null)
  const act = useRef<ConversationActions | null>(null)
  const latest = useRef({ onSend, onHold, playing: narration.state.phase === 'playing', speaking: narration.state.phase === 'playing' || narration.state.phase === 'loading', paused: narration.state.phase === 'paused', pause: narration.pause, resume: narration.resume, skip: narration.skip, gender, mode, silenceMs: loadConversationSilence() })
  useEffect(() => {
    latest.current = { onSend, onHold, playing: narration.state.phase === 'playing', speaking: narration.state.phase === 'playing' || narration.state.phase === 'loading', paused: narration.state.phase === 'paused', pause: narration.pause, resume: narration.resume, skip: narration.skip, gender, mode, silenceMs }
  })
  const draftKey = `chat:${run.draft_key ?? run.id}`
  const address = { kind: 'run', id: run.id } as const
  // Whether this hook has ever been active, so a fresh mount with `active` already
  // false cancels nothing: the store's live capture belongs to the composer's key.
  const wasActive = useRef(false)


  // A cue is a nicety: a broken or blocked tone must never fail the send it announces.
  const cue = (play: () => void) => {
    if (latest.current.playing) return
    try {
      play()
    } catch { /* a broken cue is silent, never a failed send */ }
  }

  // Set while this hook holds a clip paused for a recording: only it resumes that clip,
  // so a pause the owner chose themselves stays theirs.
  const pausedForTalk = useRef(false)

  // The end of a recording, sent or not: the hold lifts and a clip paused for it plays on.
  const release = () => {
    latest.current.onHold(false)
    if (!pausedForTalk.current) return
    pausedForTalk.current = false
    latest.current.resume()
  }

  // Everything that ends a transcript without sending it goes through here; `keepError`
  // leaves a microphone error that is already on screen up.
  const discard = (opts?: { keepError?: boolean }) => {
    current.current = null
    recorderSeen.current = false
    clearTimeout(timer.current)
    setPhase('none')
    if (!opts?.keepError) setError(null)
    release()
  }

  const send = (t: Transcript) => {
    if (current.current !== t || t.sending) return
    t.sending = true
    setError(null)
    clearTimeout(timer.current)
    setPhase('sending')
    void latest.current.onSend(markVoice(t.text, latest.current.gender, latest.current.mode)).then((err) => {
      if (current.current !== t) return
      const talkPaused = pausedForTalk.current
      if (err) {
        t.sending = false
        setError(err)
        setPhase('failed')
        if (latest.current.mode === 'driving') cue(cueError)
        if (conversation.current.live) act.current?.stop('the message was not sent')
        return
      }
      // Eyes-off: the tone is the only confirmation that it left.
      discard()
      setInterrupted(false)
      cue(cueSent)
      if (conversation.current.live) {
        conversation.current.awaitingReply = true
        setAwaiting(true)
      }
      // The owner has answered a reply they paused themselves: drop it and speak what waits behind it.
      // A clip paused only for the recording was resumed by `discard`.
      if (latest.current.paused && !talkPaused) latest.current.skip()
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
    const c = conversation.current
    if (c.live && c.ended && isNoiseTranscript(spoken, (c.voiceMs ?? Infinity) + (c.preRoll?.prepended ? c.preRollVoiceMs : 0))) {
      // Words nobody said, or too little voice for the words: nothing is sent, listening goes on.
      setDropped(true)
      clearTimeout(droppedTimer.current)
      droppedTimer.current = setTimeout(() => setDropped(false), DROPPED_NOTICE_MS)
      return onVoiceError('no speech detected')
    }
    recorderSeen.current = false
    conversation.current.ended = false
    conversation.current.emptyTurns = 0
    setDropped(false)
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
      release()
      // The handed-off note says why; listening on would type over the owner's text.
      if (conversation.current.live) act.current?.stop(null)
    }
    void readPendingInput(address).then((pending) => {
      if (current.current !== t) return
      if (!pending.ok || pending.text !== '') return handOff()
      const grace = graceSeconds(spoken)
      setCount(grace)
      setPhase('grace')
      // Eyes-off: the countdown is silent, so the transcript landing gets a tone.
      countdown(t, grace)
      cue(cueReady)
    }, handOff)
  }

  const onVoiceError = (message: string) => {
    discard()
    const c = conversation.current
    if (!c.live) {
      setError(message)
      return
    }
    c.ended = false
    // An empty turn is noise the floor took for speech: listen again, but never loop on it.
    if (message === 'no speech detected' && ++c.emptyTurns < MAX_EMPTY_TURNS) return
    act.current?.stop(message === 'no speech detected' ? 'no speech heard' : message)
  }

  // A turn under the minimum length is dropped by the store with no word: listen on.
  const onDropped = () => {
    if (conversation.current.live) conversation.current.ended = false
  }

  // Silence ended the turn: the clip stops and is transcribed like a released Talk.
  const endTurn = () => {
    if (!voiceRef.current?.listening) return
    const c = conversation.current
    c.voiceMs = c.detector?.voiceMs()
    stopMeter(conversation.current)
    conversation.current.ended = true
    voiceRef.current?.toggle()
  }

  const onStream = (stream: MediaStream, preRoll?: PreRoll | null) => {
    const c = conversation.current
    if (!c.live) return
    c.preRoll = preRoll ?? null
    c.preRollVoiceMs = preRoll ? preRoll.loudMs(Math.max((c.floor ?? 0) * ON_RATIO, MIN_LEVEL)) : 0
    stopMeter(conversation.current)
    const detector = createTurnDetector({ endSilenceMs: latest.current.silenceMs, floor: c.floor })
    c.detector = detector
    setHeard(false)
    try {
      c.stopMeter = watchMicLevel(stream, {
        onLevel: (level, at, voiced) => {
          if (c.detector !== detector) return
          const event = detector.push(level, at, voiced)
          c.floor = detector.floor() ?? c.floor
          if (event === 'speech') {
            clearTimeout(c.idle)
            setHeard(true)
          }
          if (event === 'end') act.current?.endTurn()
        },
        onLost: () => act.current?.stop('the microphone was lost'),
        onSuspended: () => act.current?.stop('audio was interrupted — turn it on again'),
      })
    } catch {
      act.current?.stop("can't measure the microphone in this browser")
      return
    }
    c.idle = setTimeout(() => {
      if (c.detector !== detector || detector.heard()) return
      stopMeter(conversation.current)
      c.quiet = true
      voiceRef.current?.cancel()
      discard()
    }, LISTEN_IDLE_MS)
  }

  const voice = useVoiceInput(onTranscript, onVoiceError, draftKey, nameLabel(run), onStream, onDropped)
  const { cancel: cancelVoice } = voice
  useEffect(() => {
    voiceRef.current = voice
  })
  const conversationOn = enabled && converse && voice.supported && voice.recorded
  const conversationUnavailable = voice.supported && voice.recorded ? null : (voice.unavailable ?? (transcribeKnown ? NEEDS_TRANSCRIPTION : null))

  // Ends the mode. The open clip is dropped unheard (nothing is transcribed or sent) unless
  // `keepClip`: a page being hidden lets the store finish the owner's words into the draft.
  // A transcript already in the countdown is the caller's to place.
  const stopConversationNow = (reason: string | null, opts?: { keepClip?: boolean }) => {
    const c = conversation.current
    c.live = false
    c.ended = false
    c.awaitingReply = false
    setAwaiting(false)
    c.quiet = false
    c.emptyTurns = 0
    stopMeter(conversation.current)
    setConverse(false)
    setConversationReason(reason)
    setHeard(false)
    setInterrupted(false)
    const v = voiceRef.current
    if (opts?.keepClip || !v || !(v.listening || v.transcribing)) return
    v.cancel()
    discard({ keepError: true })
  }

  const openMic = () => {
    const c = conversation.current
    if (!c.live) return
    c.awaitingReply = false
    setAwaiting(false)
    c.ended = false
    if (!c.quiet) cue(cueListen)
    c.quiet = false
    latest.current.onHold(true)
    setError(null)
    voiceRef.current?.toggle()
  }

  const preempt = () => {
    stopMeter(conversation.current)
    voiceRef.current?.cancel()
    discard()
  }

  // The owner spoke over a reply: it stops and is dropped for good (the queue behind it too, never
  // resumed), and the mic opens at once for the turn.
  const barge = () => {
    if (!conversation.current.live) return
    // Nothing to replay when the reply had not started or been queued yet.
    setInterrupted(latest.current.speaking || narration.waiting > 0)
    narration.interrupt()
    openMic()
  }

  useEffect(() => {
    act.current = { stop: stopConversationNow, endTurn, openMic, preempt, barge }
  })

  // A hold must never outlive the bar, or queued narration would wait forever.
  useEffect(() => () => release(), [])

  // Entering question mode drops whatever is recording or waiting to send; the
  // panel is derived hidden meanwhile. Listen has no say: Talk works without it.
  const active = enabled && !questionMode
  useEffect(() => {
    if (active) {
      wasActive.current = true
      return
    }
    // Only a true→false transition drops what this hook held; a fresh mount where the
    // composer is off (a draft_key change remounts it) must leave the store's capture alive.
    if (!wasActive.current) return
    wasActive.current = false
    // Hands-free only pauses for a question: the turn it drops owes no transcript.
    conversation.current.ended = false
    cancelVoice()
    // Question mode keeps today's cancel, without moving the text into the draft.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    discard()
  }, [active, cancelVoice])

  // A recording that ends with no transcript and no error would otherwise leave the hold taken.
  useEffect(() => {
    if (voice.listening || voice.transcribing) {
      recorderSeen.current = true
      return
    }
    if (!recorderSeen.current || phase !== 'none') return
    recorderSeen.current = false
    release()
  }, [voice.listening, voice.transcribing, phase])

  // Driving pauses the clip so Resume can bring it back; the composer has no Resume, so it still stops.
  const silenceNarration = () => {
    if (latest.current.mode !== 'driving') return narration.interrupt()
    // Only a clip that is on its way out is paused for the recording; it resumes when the recording ends.
    if (latest.current.speaking) pausedForTalk.current = true
    narration.pause()
  }

  const press = () => {
    if (!voice.supported) return setReasonShown(true)
    primeVoiceCues()
    silenceNarration()
    latest.current.onHold(true)
    setError(null)
    setPhase('none')
    voice.toggle()
  }

  // Hold-to-talk: the press starts the recording, so a release after more than
  // MIN_HOLD_MS stops it and the transcript follows; a quicker one keeps today's
  // tap-to-start toggle.
  const pressDown = (e: React.PointerEvent<HTMLButtonElement>) => {
    if (!voice.supported) return setReasonShown(true)
    if (e.button !== 0) return
    if (!run.caps.terminal || questionMode) return
    primeVoiceCues()
    pressHold.current = { id: e.pointerId, x: e.clientX, y: e.clientY, at: Date.now(), wasRecording: voice.listening, cancelled: false }
    if (typeof e.currentTarget.setPointerCapture === 'function') e.currentTarget.setPointerCapture(e.pointerId)
    silenceNarration()
    latest.current.onHold(true)
    setError(null)
    if (voice.listening) return
    setPhase('none')
    voice.toggle()
  }

  const pressMove = (e: React.PointerEvent<HTMLButtonElement>) => {
    const held = pressHold.current
    if (!held || held.id !== e.pointerId || held.cancelled) return
    if (Math.hypot(e.clientX - held.x, e.clientY - held.y) <= SLIDE_OFF_PX) return
    // Slid off the button: the finger meant to cancel, so no transcript and no send.
    held.cancelled = true
    cancelVoice()
    discard()
  }

  const pressUp = (e: React.PointerEvent<HTMLButtonElement>) => {
    lastPointerUp.current = Date.now()
    const held = pressHold.current
    if (!held || held.id !== e.pointerId) return
    pressHold.current = null
    if (held.cancelled) return
    if (!held.wasRecording && Date.now() - held.at < MIN_HOLD_MS) {
      if (latest.current.mode !== 'driving') return
      // Driving has no tap-to-start: a touch this short is accidental, so the recording it began is dropped unheard.
      held.cancelled = true
      cancelVoice()
      discard()
      return
    }
    // In the composer, a recording this press started stays on when the press was a tap.
    // A clip that already ended, or a transcript that already arrived while the finger
    // stayed down, is not waiting on getUserMedia: the release must leave it alone, or
    // canceling would throw its transcript away.
    if (voice.transcribing || current.current) return
    // Still waiting on getUserMedia: no audio exists, so the release cancels the attempt.
    // `keepError` holds on to an error getUserMedia already reported (a denied permission,
    // no audio device) under the finger.
    if (!voice.listening) {
      held.cancelled = true
      cancelVoice()
      discard({ keepError: true })
      return
    }
    voice.toggle()
  }

  const pressCancel = (e: React.PointerEvent<HTMLButtonElement>) => {
    lastPointerUp.current = Date.now()
    const held = pressHold.current
    if (!held || held.id !== e.pointerId) return
    pressHold.current = null
    if (held.cancelled) return
    held.cancelled = true
    cancelVoice()
    discard()
  }

  // The keyboard's click: it carries no detail count, and a click that trails a
  // pointer release must not toggle a second time.
  const pressClick = (e: React.MouseEvent<HTMLButtonElement>) => {
    if (e.detail !== 0) return
    if (Date.now() - lastPointerUp.current < 500) return
    press()
  }

  const holdNow = () => {
    if (!current.current || phase !== 'grace') return
    clearTimeout(timer.current)
    setPhase('held')
  }

  // Moving a transcript to the draft means the owner wants to type: hands-free stops.
  const editInDraft = () => {
    if (current.current) appendDraft(draftKey, current.current.text)
    discard()
    if (conversation.current.live) stopConversationNow(null)
  }

  // The composer went away or the page was backgrounded with a transcript that had not
  // left yet: its text belongs in this run's draft, and nothing is sent. `current` is a
  // ref, so this reads the live transcript; the `sending` guard keeps a sent text out.
  const saveToDraft = () => {
    if (current.current && !current.current.sending) appendDraft(draftKey, current.current.text)
    current.current = null
    clearTimeout(timer.current)
    setPhase('none')
    setError(null)
    release()
  }

  // `saveToDraft` closes over this render's draftKey; the effects below reach it through a
  // ref so their deps stay on the draft key alone and they never re-run on every render.
  const saveDraft = useRef(saveToDraft)
  useEffect(() => {
    saveDraft.current = saveToDraft
  })

  // Unmount only, never per render or per state change: a remounting composer (a
  // draft_key change) or a run switch must not throw the transcript away.
  useEffect(() => () => saveDraft.current(), [draftKey])

  // A hidden page never arms or keeps a countdown; the owner returns to the text in the composer.
  useEffect(() => {
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') saveDraft.current()
    }
    // `pagehide` carries no visibilityState and fires where `visibilitychange` may not
    // (Safari's back/forward cache, older iOS app switch), so it always saves.
    const onPageHide = () => saveDraft.current()
    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('pagehide', onPageHide)
    return () => {
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('pagehide', onPageHide)
    }
  }, [draftKey])

  const stage = !active ? 'idle' : voice.listening ? 'recording' : voice.transcribing ? 'transcribing' : phase
  const panel = stage === 'grace' || stage === 'held' || stage === 'sending' || stage === 'failed'
  const busy = stage === 'transcribing' || stage === 'checking'
  // Hands-free owns the microphone while it is on: Talk stands aside.
  const canTalk = run.caps.terminal && !questionMode && !conversationOn && (stage === 'idle' || stage === 'recording' || stage === 'handed-off' || stage === 'none')

  useWakeLock(conversationOn)

  useEffect(() => {
    conversation.current.live = conversationOn
  })

  // One microphone stream for the whole conversation, so the phone asks for permission once.
  // Leaving the mode (or the app being hidden, which stops it) stops the stream with it.
  useEffect(() => {
    if (!conversationOn) return
    holdMic()
    return releaseMic
  }, [conversationOn])

  useEffect(() => () => clearTimeout(droppedTimer.current), [])

  // Every way out of a recording stops the meter with it: a cancel, a question, a lost device.
  useEffect(() => {
    if (voice.listening) return
    stopMeter(conversation.current)
  }, [voice.listening])

  // Leaving (a run switch remounts ChatTab, exiting driving unmounts its view) drops the
  // open clip: the store keeps a capture alive across unmounts, so it must be cancelled here.
  useEffect(() => {
    const c = conversation.current
    const voiceNow = voiceRef
    return () => {
      if (!c.live) return
      c.live = false
      stopMeter(c)
      const v = voiceNow.current
      if (v?.listening || v?.transcribing) v.cancel()
    }
  }, [])

  // A hidden page never keeps the microphone. Registered at mount, before the dictation store
  // installs its own hide listener for a capture, so the clip is dropped here first.
  useEffect(() => {
    const hide = () => {
      if (!conversation.current.live) return
      const c = conversation.current
      // A finished turn still uploading, or a sentence under way, is the owner's words: the store puts them in the draft.
      act.current?.stop('the app was hidden', { keepClip: c.ended || c.detector?.heard() === true })
    }
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') hide()
    }
    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('pagehide', hide)
    return () => {
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('pagehide', hide)
    }
  }, [])

  const narrationPhase = narration.state.phase
  const narrationQuiet = (narrationPhase === 'idle' || narrationPhase === 'error') && narration.waiting === 0
  // The reply's speech began: the mic now waits for it to finish, not for REPLY_WAIT_MS.
  useEffect(() => {
    if (!narrationQuiet) {
      conversation.current.awaitingReply = false
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setAwaiting(false)
    }
  }, [narrationQuiet])

  // Half-duplex: the mic opens only when nothing is being recorded, transcribed, counted
  // down, sent or spoken, after REOPEN_MS of that (or REPLY_WAIT_MS right after a send).
  const wantMic = conversationOn && active && run.caps.terminal && stage === 'none' && narrationQuiet
  useEffect(() => {
    if (!wantMic) return
    const t = setTimeout(() => act.current?.openMic(), conversation.current.awaitingReply ? REPLY_WAIT_MS : REOPEN_MS)
    return () => clearTimeout(t)
  }, [wantMic])

  // While a reply is pending or plays the mic is closed to the recorder, so a separate echo-cancelled
  // stream listens for the owner cutting in. Pending covers the wait after a send, the speech being
  // fetched and the replies queued behind a clip. Playing calibrates on the playback itself, which is
  // what keeps it from counting as speech; pending has no playback, so it starts from the room floor
  // the conversation's own turns measured. A restart at the playing edge never lets one meet the other's baseline.
  const replyPlaying = narrationPhase === 'playing'
  const replyPending = narrationPhase === 'loading' || narration.waiting > 0 || awaiting
  const watchingBarge = conversationOn && active && run.caps.terminal && stage === 'none' && (replyPlaying || replyPending)
  useEffect(() => {
    if (!watchingBarge) return
    const floor = replyPlaying ? undefined : conversation.current.floor
    // No room floor yet (no turn measured): calibrating on silence would make any noise speech, so stay unarmed.
    if (!replyPlaying && floor === undefined) return
    return watchBargeIn({ onSpeech: () => act.current?.barge() }, replyPlaying ? {} : { floor, settleMs: BARGE_SETTLE_MS })
  }, [watchingBarge, replyPlaying])

  // A reply queued behind the open mic, before the owner said anything, goes first: the
  // clip is dropped, narration plays, and the mic reopens after it.
  useEffect(() => {
    if (!conversationOn || !voice.listening || heard || narration.waiting === 0) return
    act.current?.preempt()
  }, [conversationOn, voice.listening, heard, narration.waiting])

  // A turn silence ended that brought back neither a transcript nor an error: the store kept
  // the clip for a retry (offline, a timeout). Looping on would only pile up saved clips.
  useEffect(() => {
    const c = conversation.current
    if (!c.live || !c.ended || voice.listening || voice.transcribing || phase !== 'none') return
    act.current?.stop("couldn't transcribe — the clip was saved to retry")
  }, [voice.listening, voice.transcribing, phase])

  const toggleConversation = () => {
    if (conversationOn) {
      // A transcript still being checked or counting down goes to the draft, never out.
      if (phase === 'checking' || phase === 'grace' || phase === 'held') saveToDraft()
      stopConversationNow(null)
      return
    }
    if (!voice.supported || !voice.recorded) {
      setConversationReason(conversationUnavailable)
      return
    }
    // Inside the tap: iOS only starts audio, cues and the meter's context from a gesture.
    primeVoiceCues()
    narration.prime()
    if (narrationEnabled && !narration.listening) narration.toggleListen()
    conversation.current.floor = undefined
    setConversationReason(null)
    setConverse(true)
  }

  const conversationStatus = !conversationOn
    ? null
    : !active
      ? 'Paused — a question needs you'
      : dropped && stage !== 'grace' && stage !== 'sending'
        ? "Didn't catch that"
        : stage === 'recording'
        ? heard ? 'Heard you — pause to send' : interrupted && narrationQuiet ? 'Reply stopped — Replay brings it back' : 'Listening…'
        : stage === 'transcribing' || stage === 'checking' || panel || stage === 'handed-off'
          ? null
          : narrationPhase === 'paused'
            ? 'Reply paused — resume or stop it to talk again'
            : !narrationQuiet ? 'Speaking…' : 'Waiting for the reply…'
  const unavailable = voice.supported ? null : voice.unavailable
  const reasonId = `chat-voice-reason-${run.id}`
  const name = run.crew?.super === true ? ` ${superName}` : ''
  const talkLabel = busy ? 'Transcribing…' : stage === 'recording' ? 'Stop' : `Talk${name ? ` to${name}` : ''}`
  const talkTitle = unavailable ?? (busy ? talkLabel : stage === 'recording' ? 'Talk: recording' : 'Talk: off')
  const showReason = unavailable && reasonShown

  const mechanics: VoiceTalkMechanics = {
    stage,
    count,
    text,
    error,
    supported: voice.supported,
    unavailable,
    recording: stage === 'recording',
    handedOff: stage === 'handed-off',
    canTalk,
    busy,
    press: { down: pressDown, move: pressMove, up: pressUp, cancel: pressCancel, click: pressClick },
    act: {
      sendNow: () => {
        if (current.current) send(current.current)
      },
      holdNow,
      editInDraft,
      cancel: discard,
    },
    conversation: {
      on: conversationOn,
      unavailable: conversationUnavailable,
      reason: conversationReason,
      listening: conversationOn && stage === 'recording',
      heard: conversationOn && stage === 'recording' && heard,
      status: conversationStatus,
      toggle: toggleConversation,
      endTurn: () => {
        if (conversationOn) endTurn()
      },
      silenceMs,
      cycleSilence: () => setSilenceMs(nextConversationSilence),
    },
  }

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
        <Icon name="speaker" size={22} />
      </button>
    ),
    talk: (
      <button
        type="button"
        className={`composer-btn${stage === 'recording' ? ' composer-btn--recording' : ''}`}
        style={pressStyle}
        title={talkTitle}
        aria-label={talkLabel}
        aria-pressed={stage === 'recording'}
        // aria-disabled keeps the tap alive so it can reveal why voice is off.
        aria-disabled={!voice.supported || undefined}
        disabled={!canTalk || busy}
        aria-describedby={showReason ? reasonId : undefined}
        data-unavailable={!voice.supported || undefined}
        // Press and hold records, release stops; the click is the keyboard's alone
        // (a pointer click carries a detail count), so it keeps the old toggle.
        onPointerDown={pressDown}
        onPointerMove={pressMove}
        onPointerUp={pressUp}
        onPointerCancel={pressCancel}
        onContextMenu={(e) => e.preventDefault()}
        onClick={(e) => {
          // A pointer click carries a detail count; the keyboard's does not, and a
          // click that trails a release must not toggle a second time.
          if (e.detail !== 0) return
          if (Date.now() - lastPointerUp.current < 500) return
          press()
        }}
      >
        <Icon name="mic" size={22} />
      </button>
    ),
    panel: (
      <>
        {showReason && <p id={reasonId} className="chat-voice-reason" role="status">{unavailable}</p>}
        {active && stage === 'handed-off' && (
          <p className="chat-voice-note" role="status">The terminal already has typed text — review and send</p>
        )}
        {active && stage === 'transcribing' && <TranscribingPanel />}
        {active && error && stage !== 'failed' && <p className="chat-voice-error" role="alert">{error}</p>}
        {!conversationOn && conversationReason && <p className="chat-voice-error" role="alert">Conversation off — {conversationReason}</p>}
        {conversationStatus && (
          <div className="chat-voice-conversation">
            <p className="chat-voice-count" aria-live="polite">{conversationStatus}</p>
            <div className="chat-voice-actions">
              {stage === 'recording' && <button type="button" onClick={endTurn}>Send now</button>}
              <button type="button" title="How long a pause ends your turn" onClick={() => setSilenceMs(nextConversationSilence)}>Pause {silenceMs / 1000} s</button>
            </div>
          </div>
        )}
        {panel && (
          <div className="chat-voice-grace">
            <button type="button" className="chat-voice-transcript" dir="auto" title="Hold the countdown" onClick={holdNow}>{text}</button>
            {stage === 'grace' && <p className="chat-voice-count" aria-live="polite">Sending in {count}</p>}
            {stage === 'held' && <p className="chat-voice-count" aria-live="polite">Held — send when you are ready</p>}
            {stage === 'sending' && <p className="chat-voice-count" aria-live="polite">Sending…</p>}
            {stage === 'failed' && error && <p className="chat-voice-error" role="alert">{error}</p>}
            <div className="chat-voice-actions">
              <button type="button" disabled={stage === 'sending'} onClick={() => current.current && send(current.current)}>Send now</button>
              {stage === 'grace' && <button type="button" onClick={holdNow}>Hold</button>}
              <button type="button" disabled={stage === 'sending'} onClick={editInDraft}>Edit</button>
              <button type="button" disabled={stage === 'sending'} onClick={() => discard()}>Cancel</button>
            </div>
          </div>
        )}
      </>
    ),
    converse: (
      <button
        type="button"
        className={`composer-btn${conversationOn ? ' composer-btn--on' : ''}`}
        style={tapSize}
        title={conversationUnavailable ?? `Conversation: ${conversationOn ? 'on' : 'off'}`}
        aria-label="Conversation"
        aria-pressed={conversationOn}
        // aria-disabled keeps the tap alive so it can say why the mode cannot start.
        aria-disabled={conversationUnavailable !== null || undefined}
        disabled={!run.caps.terminal || questionMode || (!conversationOn && stage !== 'none' && stage !== 'handed-off')}
        onClick={toggleConversation}
      >
        <Icon name="talk" size={22} />
      </button>
    ),
    mechanics,
  }
}
