import { useEffect, useRef, useSyncExternalStore } from 'react'
import { Icon, type IconName } from '../components/icons'
import { dictation } from '../components/dictation'
import type { Run } from '../api/runs'
import type { useNarration } from '../hooks/useNarration'
import { useWakeLock } from '../hooks/useWakeLock'
import type { AssistantItem } from './chatModel'
import { DRIVING_VOICE_MODE, driveBadges, driveRow, driveStatus, type DriveState } from './driving'
import { useDriveCues, useOnline, useWorkingClock } from './useDriveActivity'
import { useVoiceTalk } from './useVoiceTalk'

interface DrivingViewProps {
  run: Run
  narration: ReturnType<typeof useNarration>
  narrationEnabled: boolean
  /** False while `/api/speech` is still silent: unknown is not unavailable. */
  narrationKnown: boolean
  /** ChatTab's gate: the super, non-peer run with a live terminal. */
  voiceOn: boolean
  latest: AssistantItem | null
  /** The reply narration is on, shown instead of `latest` so it can be followed. */
  reading: AssistantItem | null
  /** A live dialog a transcript must not be typed into (see `answerBlocksTalk`). */
  talkBlocked: boolean
  onSend: (text: string) => Promise<string | null>
  onHold: (hold: boolean) => void
  onExit: () => void
  /** The runs stream's `connected` flag, raw: the view debounces it. */
  connected: boolean
  /** Hands-free conversation starts on (the owner tapped into driving). */
  handsFree: boolean
  /** Messages queued behind the running turn. */
  queued: number
}

/** One icon per state, so the band reads without its words. */
const STATE_ICON: Record<DriveState, IconName> = {
  offline: 'offline', ended: 'square', 'needs-you': 'alert', listening: 'dot', transcribing: 'dots', sending: 'send', held: 'pause', failed: 'cross',
  saved: 'download', error: 'cross', ready: 'speaker', speaking: 'play', paused: 'pause', answer: 'help', working: 'loader', background: 'dots', workers: 'dots', 'your-turn': 'check',
}

/** The overlay is a modal `<dialog>`: the top layer paints it above every
 *  ancestor's stacking and clipping (an iOS home-screen web app otherwise draws
 *  the shell's tab bar over a fixed overlay and routes taps to it), and makes the
 *  rest of the page inert. Esc leaves the mode like the Exit button. */
function DriveDialog({ onExit, children }: { onExit: () => void; children: React.ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = ref.current
    if (dialog && !dialog.open) dialog.showModal()
  }, [])
  return (
    <dialog ref={ref} className="drive" aria-label="Driving mode" onCancel={(e) => { e.preventDefault(); onExit() }}>
      {children}
    </dialog>
  )
}

/** Full-screen, eyes-off Chat view for one run in three fixed zones that never
 *  reflow: a status band, the reply (the only scrolling zone) and a dock of one
 *  action row over one big hold-to-talk button. It renders the same
 *  `useVoiceTalk` machine the composer uses, over its own controls. */
export function DrivingView({ run, narration, narrationEnabled, narrationKnown, voiceOn, latest, reading, talkBlocked, onSend, onHold, onExit, connected, handsFree, queued }: DrivingViewProps) {
  // The phone is propped up in a car: it must not sleep while the mode is on.
  useWakeLock(voiceOn)
  const talk = useVoiceTalk({ run, narration, narrationEnabled, questionMode: talkBlocked, enabled: voiceOn, onSend, onHold, mode: DRIVING_VOICE_MODE, conversationDefault: handsFree })

  // The header holding the Driving toggle unmounts in the same commit that mounts this
  // dialog, and removing the focused toggle would take the focus to <body> — so focus
  // Exit after mount instead of relying on autoFocus during mount.
  const exitRef = useRef<HTMLButtonElement>(null)
  useEffect(() => { exitRef.current?.focus() }, [])
  const saved = useSyncExternalStore(dictation.subscribeStore, dictation.getSnapshot).pending
  const online = useOnline(connected)
  const phase = narration.state.phase
  const shown = reading ?? latest
  const questionKind = run.question?.kind
  const background = run.background?.length ?? 0
  const workingFor = useWorkingClock(run.state, run.since)
  useDriveCues({ online, runState: run.state, stage: talk?.mechanics.stage ?? 'none', needsYou: talkBlocked, narration: phase, waiting: narration.waiting, questionKind })

  // `useVoiceTalk` returns null when it is disabled; TS cannot narrow on `voiceOn`.
  if (!talk) {
    return (
      <DriveDialog onExit={onExit}>
        <div className="drive-top">
          <h1 className="drive-title">Driving</h1>
          <button type="button" className="drive-exit" ref={exitRef} onClick={onExit}>Exit</button>
        </div>
        <p className="drive-note" role="status">Voice controls are not available for this run — exit to review it.</p>
      </DriveDialog>
    )
  }

  const mechanics = talk.mechanics
  const converse = mechanics.conversation
  const stage = mechanics.stage
  const status = driveStatus({
    online,
    runState: run.state,
    stage,
    count: mechanics.count,
    needsYou: talkBlocked,
    saved: saved.length,
    narration: phase,
    waiting: narration.waiting,
    questionKind,
    tool: run.activity.tool,
    elapsed: workingFor,
    liveWorkers: run.crew?.live_workers ?? 0,
    queued,
    background,
  })
  const badges = driveBadges({ online, runState: run.state, queued, background })
  const row = driveRow({ stage, saved: saved.length, narration: phase })
  const sending = stage === 'sending'
  const showTranscript = stage === 'grace' || stage === 'held' || sending || stage === 'failed'
  const talkLabel = converse.on
    ? converse.listening ? converse.heard ? 'Heard you — pause or tap to send' : 'Listening — speak' : (converse.status ?? 'Hands-free')
    : mechanics.recording ? 'Listening — release to send' : mechanics.busy ? 'Transcribing…' : 'Hold to talk'
  const clip = saved[0]
  const clipName = clip?.label || 'another run'
  const soundOff = narration.state.error === 'tap play to allow audio'

  // Leaving unmounts the voice machine, whose cleanup drops the transcript and its
  // timer: a transcript still waiting to go out is handed to the draft instead, so
  // exiting the mode costs the owner nothing. `sending` has already left.
  const exit = () => {
    if (stage === 'grace' || stage === 'held' || stage === 'failed') mechanics.act.editInDraft()
    onExit()
  }

  const button = (label: string, onClick: () => void, opts?: { disabled?: boolean; title?: string }) => (
    <button type="button" className="drive-btn" onClick={onClick} disabled={opts?.disabled} title={opts?.title}>{label}</button>
  )

  return (
    <DriveDialog onExit={exit}>
      <div className="drive-top">
        <p className="drive-status" role="status" aria-live="polite" data-state={status.state} ><Icon name={STATE_ICON[status.state]} size={22} /><span className="drive-status-label">{status.label}</span>{badges.map((b) => <span key={b} className="drive-chip">{b}</span>)}</p>
        <button
          type="button"
          className="drive-handsfree"
          aria-label="Hands-free"
          aria-pressed={converse.on}
          aria-disabled={converse.unavailable !== null || undefined}
          title={converse.unavailable ?? `Hands-free: ${converse.on ? 'on' : 'off'}`}
          disabled={!converse.on && !mechanics.canTalk}
          onClick={converse.toggle}
        >
          <Icon name="talk" size={22} />
          <span className="drive-handsfree-label">Hands-free</span>
        </button>
        <button type="button" className="drive-exit" ref={exitRef} onClick={exit}>Exit</button>
      </div>

      <div className="drive-reply" dir="auto" aria-live="off">
        {/* Only once the capability is known: a narration-capable server would otherwise
            wear the "unavailable" note for the one round trip it takes to answer. */}
        {narrationKnown && !narrationEnabled && <p className="drive-note" role="status">Narration is unavailable on this server — replies are not spoken</p>}
        {clip && <p className="drive-note">Saved dictation for {clipName} — will send when back online</p>}
        {mechanics.handedOff && <p className="drive-note" role="status">The terminal already has typed text — exit to review</p>}
        {talkBlocked && <p className="drive-note" role="status">A question is waiting — exit driving to answer</p>}
        {!mechanics.supported && <p className="drive-note" role="status">{mechanics.unavailable}</p>}
        {!converse.on && converse.reason && <p className="drive-error" role="alert">Hands-free off — {converse.reason}</p>}
        {showTranscript ? (
          <>
            {stage === 'grace'
              ? <button type="button" className="drive-transcript" dir="auto" onClick={mechanics.act.holdNow}>{mechanics.text}</button>
              : <p className="drive-transcript" dir="auto">{mechanics.text}</p>}
            {stage === 'grace' && <p className="drive-note">Tap the text to hold it</p>}
            {mechanics.error && <p className="drive-error" role="alert">{mechanics.error}</p>}
          </>
        ) : shown ? <span data-speech-id={shown.id}>{shown.text}</span> : <p className="drive-waiting">Waiting for a reply…</p>}
      </div>

      <div className="drive-row" role="group" aria-label={row === 'saved' ? `Saved dictation for ${clipName}` : 'Actions'}>
        {row === 'resend' && <>{button('Send again', mechanics.act.sendNow)}{button('Cancel', mechanics.act.cancel)}</>}
        {row === 'countdown' && <>{button('Send now', mechanics.act.sendNow, { disabled: sending })}{button('Cancel', mechanics.act.cancel, { disabled: sending })}</>}
        {row === 'saved' && clip && <>
          {button('Retry', () => void dictation.retryPending(clip.id), { title: `Retry the saved dictation for ${clipName}` })}
          {button('Discard', () => void dictation.discardPending(clip.id), { title: `Discard the saved dictation for ${clipName}` })}
        </>}
        {row === 'narration-error' && <>
          {button(soundOff ? 'Tap to turn sound on' : 'Replay', () => { if (shown) narration.play(shown) }, { disabled: !shown })}
          {button('Dismiss', narration.stop)}
        </>}
        {row === 'speaking' && <>{button('Pause', narration.pause)}{button('Stop', narration.stop)}</>}
        {row === 'paused' && <>{button('Resume', narration.resume)}{button('Stop', narration.stop)}</>}
        {/* Without a Gemini key `narration.play` returns at once, so the button would do nothing
            at all — the owner gets no signal that replies will not be spoken. */}
        {row === 'idle' && button('Replay', () => { if (shown) narration.play(shown) }, { disabled: !narrationEnabled || !shown })}
      </div>

      {converse.on ? (
        // Hands-free owns the microphone: the big button only ends the open turn early.
        <button
          type="button"
          className="drive-talk"
          aria-label={talkLabel}
          aria-pressed={converse.listening}
          disabled={!converse.listening}
          onClick={converse.endTurn}
        >
          <Icon name="mic" size={44} />
          <span className="drive-talk-label">{talkLabel}</span>
        </button>
      ) : (
        <button
          type="button"
          className="drive-talk"
          aria-label={talkLabel}
          aria-pressed={mechanics.recording}
          aria-disabled={!mechanics.supported || undefined}
          data-unavailable={!mechanics.supported || undefined}
          disabled={!mechanics.canTalk || mechanics.busy}
          onPointerDown={mechanics.press.down}
          onPointerMove={mechanics.press.move}
          onPointerUp={mechanics.press.up}
          onPointerCancel={mechanics.press.cancel}
          onClick={mechanics.press.click}
          onContextMenu={(e) => e.preventDefault()}
        >
          <Icon name="mic" size={44} />
          <span className="drive-talk-label">{talkLabel}</span>
        </button>
      )}
    </DriveDialog>
  )
}
