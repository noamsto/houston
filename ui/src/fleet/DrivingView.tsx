import { useEffect, useRef, useSyncExternalStore } from 'react'
import { SavedClipNote } from '../components/ComposerControls'
import { dictation } from '../components/dictation'
import type { Run } from '../api/runs'
import type { useNarration } from '../hooks/useNarration'
import { useWakeLock } from '../hooks/useWakeLock'
import type { AssistantItem } from './chatModel'
import { DRIVING_VOICE_MODE, driveStatus } from './driving'
import { WORKING_STATES } from './narration'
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
  /** A live dialog a transcript must not be typed into (see `answerBlocksTalk`). */
  talkBlocked: boolean
  onSend: (text: string) => Promise<string | null>
  onHold: (hold: boolean) => void
  onExit: () => void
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

/** Full-screen, eyes-off Chat view for one run: the last reply large, a status
 *  line, 64 px controls and one big hold-to-talk button. It renders the same
 *  `useVoiceTalk` machine the composer uses, over its own controls. */
export function DrivingView({ run, narration, narrationEnabled, narrationKnown, voiceOn, latest, talkBlocked, onSend, onHold, onExit }: DrivingViewProps) {
  // The phone is propped up in a car: it must not sleep while the mode is on.
  useWakeLock(voiceOn)
  const talk = useVoiceTalk({ run, narration, narrationEnabled, questionMode: talkBlocked, enabled: voiceOn, onSend, onHold, mode: DRIVING_VOICE_MODE })

  // The header holding the Driving toggle unmounts in the same commit that mounts this
  // dialog, and removing the focused toggle would take the focus to <body> — so focus
  // Exit after mount instead of relying on autoFocus during mount.
  const exitRef = useRef<HTMLButtonElement>(null)
  useEffect(() => { exitRef.current?.focus() }, [])
  const saved = useSyncExternalStore(dictation.subscribeStore, dictation.getSnapshot).pending

  // `useVoiceTalk` returns null when it is disabled; TS cannot narrow on `voiceOn`.
  if (!talk) {
    return (
      <DriveDialog onExit={onExit}>
        <div className="drive-header">
          <h1 className="drive-title">Driving</h1>
          <button type="button" className="drive-exit" ref={exitRef} onClick={onExit}>Exit</button>
        </div>
        <p className="drive-note" role="status">Voice controls are not available for this run — exit to review it.</p>
      </DriveDialog>
    )
  }

  const mechanics = talk.mechanics
  const status = driveStatus({ stage: mechanics.stage, count: mechanics.count, speaking: narration.state.phase === 'playing', loading: narration.state.phase === 'loading', working: WORKING_STATES.has(run.state) })
  const sending = mechanics.stage === 'sending'
  const panel = mechanics.stage === 'grace' || mechanics.stage === 'held' || sending || mechanics.stage === 'failed'
  const talkLabel = mechanics.recording ? 'Listening — release to send' : mechanics.busy ? 'Transcribing…' : 'Hold to talk'

  // Leaving unmounts the voice machine, whose cleanup drops the transcript and its
  // timer: a transcript still waiting to go out is handed to the draft instead, so
  // exiting the mode costs the owner nothing. `sending` has already left.
  const exit = () => {
    if (mechanics.stage === 'grace' || mechanics.stage === 'held' || mechanics.stage === 'failed') mechanics.act.editInDraft()
    onExit()
  }

  return (
    <DriveDialog onExit={exit}>
      <div className="drive-header">
        <h1 className="drive-title">Driving</h1>
        <button type="button" className="drive-exit" ref={exitRef} onClick={exit}>Exit</button>
      </div>

      <div className="drive-reply" dir="auto" aria-live="off">
        {latest ? latest.text : <p className="drive-waiting">Waiting for a reply…</p>}
      </div>

      <p className="drive-status" role="status" aria-live="polite" data-state={status.state}>{status.label}</p>

      <div className="drive-actions">
        {/* Without a Gemini key `narration.play` returns at once and `stop` has nothing
            to stop, so both buttons would do nothing at all — the owner gets no signal
            that replies will not be spoken. */}
        <button type="button" className="drive-btn" onClick={narration.stop} disabled={!narrationEnabled || (narration.state.phase !== 'playing' && narration.state.phase !== 'loading')}>Stop speaking</button>
        <button type="button" className="drive-btn" onClick={() => { if (latest) narration.play(latest) }} disabled={!narrationEnabled || !latest}>Replay last reply</button>
      </div>

      {/* Only once the capability is known: a narration-capable server would otherwise
          wear the "unavailable" note for the one round trip it takes to answer. */}
      {narrationKnown && !narrationEnabled && <p className="drive-note" role="status">Narration is unavailable on this server — replies are not spoken</p>}

      {saved.map((clip) => (
        <SavedClipNote
          key={clip.id}
          large
          label={clip.label}
          onRetry={() => void dictation.retryPending(clip.id)}
          onDiscard={() => void dictation.discardPending(clip.id)}
        />
      ))}

      {panel && (
        <div className="drive-panel">
          <p className="drive-transcript" dir="auto">{mechanics.text}</p>
          {mechanics.error && <p className="drive-error" role="alert">{mechanics.error}</p>}
          <div className="drive-actions">
            <button type="button" className="drive-btn" onClick={mechanics.act.sendNow} disabled={sending}>Send now</button>
            {mechanics.stage === 'grace' && <button type="button" className="drive-btn" onClick={mechanics.act.holdNow}>Hold</button>}
            <button type="button" className="drive-btn" onClick={mechanics.act.cancel} disabled={sending}>Cancel</button>
          </div>
        </div>
      )}

      {mechanics.handedOff && <p className="drive-note" role="status">The terminal already has typed text — exit to review</p>}
      {talkBlocked && <p className="drive-note" role="status">A question is waiting — exit driving to answer</p>}
      {!mechanics.supported && <p className="drive-note" role="status">{mechanics.unavailable}</p>}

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
        <span className="drive-glyph" aria-hidden="true">🎤</span>
        <span className="drive-talk-label">{talkLabel}</span>
      </button>
    </DriveDialog>
  )
}
