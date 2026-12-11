import { useEffect, useRef } from 'react'
import type { Run } from '../api/runs'
import type { useNarration } from '../hooks/useNarration'
import { useWakeLock } from '../hooks/useWakeLock'
import type { AssistantItem } from './chatModel'
import { DRIVING_VOICE_MODE, driveStatus } from './driving'
import { useVoiceTalk } from './useVoiceTalk'

interface DrivingViewProps {
  run: Run
  narration: ReturnType<typeof useNarration>
  narrationEnabled: boolean
  /** ChatTab's gate: the super, non-peer run with a live terminal. */
  voiceOn: boolean
  latest: AssistantItem | null
  questionMode: boolean
  onSend: (text: string) => Promise<string | null>
  onHold: (hold: boolean) => void
  onExit: () => void
}

/** Full-screen, eyes-off Chat view for one run: the last reply large, a status
 *  line, 64 px controls and one big hold-to-talk button. It renders the same
 *  `useVoiceTalk` machine the composer uses, over its own controls. */
export function DrivingView({ run, narration, narrationEnabled, voiceOn, latest, questionMode, onSend, onHold, onExit }: DrivingViewProps) {
  // The phone is propped up in a car: it must not sleep while the mode is on.
  useWakeLock(voiceOn)
  const talk = useVoiceTalk({ run, narration, narrationEnabled, questionMode, enabled: voiceOn, onSend, onHold, mode: DRIVING_VOICE_MODE })

  // The header holding the Driving toggle unmounts in the same commit that mounts this
  // dialog, and removing the focused toggle would take the focus to <body> — so focus
  // Exit after mount instead of relying on autoFocus during mount.
  const exitRef = useRef<HTMLButtonElement>(null)
  useEffect(() => { exitRef.current?.focus() }, [])

  // `useVoiceTalk` returns null when it is disabled; TS cannot narrow on `voiceOn`.
  if (!talk) {
    return (
      <div className="drive" role="dialog" aria-modal="true" aria-label="Driving mode">
        <div className="drive-header">
          <h1 className="drive-title">Driving</h1>
          <button type="button" className="drive-exit" ref={exitRef} onClick={onExit}>Exit</button>
        </div>
        <p className="drive-note" role="status">Voice controls are not available for this run — exit to review it.</p>
      </div>
    )
  }

  const mechanics = talk.mechanics
  const status = driveStatus({ stage: mechanics.stage, count: mechanics.count, speaking: narration.state.phase === 'playing' })
  const sending = mechanics.stage === 'sending'
  const panel = mechanics.stage === 'grace' || mechanics.stage === 'held' || sending || mechanics.stage === 'failed'
  const talkLabel = mechanics.recording ? 'Listening — release to send' : mechanics.busy ? 'Transcribing…' : 'Hold to talk'

  return (
    // A modal: the chat behind it is out of the tab order, and Exit takes focus so
    // the mode is dismissable from the keyboard alone.
    <div className="drive" role="dialog" aria-modal="true" aria-label="Driving mode">
      <div className="drive-header">
        <h1 className="drive-title">Driving</h1>
        <button type="button" className="drive-exit" ref={exitRef} onClick={onExit}>Exit</button>
      </div>

      <div className="drive-reply" dir="auto" aria-live="off">
        {latest ? latest.text : <p className="drive-waiting">Waiting for a reply…</p>}
      </div>

      <p className="drive-status" role="status" aria-live="polite" data-state={status.state}>{status.label}</p>

      <div className="drive-actions">
        {/* Without a Gemini key `narration.play` returns at once and `stop` has nothing
            to stop, so both buttons would do nothing at all — the owner gets no signal
            that replies will not be spoken. */}
        <button type="button" className="drive-btn" onClick={narration.stop} disabled={!narrationEnabled || narration.state.phase !== 'playing'}>Stop speaking</button>
        <button type="button" className="drive-btn" onClick={() => { if (latest) narration.play(latest) }} disabled={!narrationEnabled || !latest}>Replay last reply</button>
      </div>

      {!narrationEnabled && <p className="drive-note" role="status">Narration is unavailable on this server — replies are not spoken</p>}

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
      {questionMode && <p className="drive-note" role="status">A question is waiting — exit driving to answer</p>}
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
    </div>
  )
}
