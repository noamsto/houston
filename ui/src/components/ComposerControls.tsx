import './composer.css'
import { COMPOSER_TAP_PX } from './composerHooks'

const tapSize = { minWidth: COMPOSER_TAP_PX, minHeight: COMPOSER_TAP_PX }

export function AttachButton({ onClick, disabled }: { onClick: () => void; disabled?: boolean }) {
  return (
    <button type="button" className="composer-btn" style={tapSize} title="Attach image" aria-label="Attach image" disabled={disabled} onClick={onClick}>
      <span aria-hidden="true">📎</span>
    </button>
  )
}

export function VoiceButton({ listening, busy, onClick, disabled }: { listening: boolean; busy?: boolean; onClick: () => void; disabled?: boolean }) {
  const label = busy ? 'Transcribing…' : listening ? 'Stop recording' : 'Voice input'
  // The name is the mic's role, not its state; the state lives in title/aria-pressed.
  return (
    <button
      type="button"
      className={`composer-btn${listening ? ' composer-btn--recording composer-btn--on' : ''}`}
      style={tapSize}
      title={label}
      aria-label="Voice input"
      aria-pressed={listening}
      disabled={disabled || busy}
      onClick={onClick}
    >
      <span aria-hidden="true">🎤</span>
    </button>
  )
}

/** The clip is with the transcription backend and no transcript exists yet. The
 *  mic button's own label is not enough: every composer path shows this. */
export function TranscribingPanel() {
  return (
    <p className="composer-transcribing" role="status" aria-live="polite">
      <span className="composer-spinner" aria-hidden="true" />
      Transcribing…
    </p>
  )
}

/** A capture is live that no composer on screen holds (a run switch, or the
 *  terminal bar while the chat composer records): the shell's note, with the
 *  only Stop that is left. */
export function RecordingElsewhere({ label, onStop, style }: { label: string; onStop: () => void; style?: React.CSSProperties }) {
  const name = label || 'another run'
  return (
    <p className="chat-voice-note" role="status" style={style}>
      Recording for {name}…
      <button type="button" style={stopStyle} title={`Stop the recording for ${name}`} aria-label={`Stop the recording for ${name}`} onClick={onStop}>
        Stop
      </button>
    </p>
  )
}

const stopStyle: React.CSSProperties = {
  marginInlineStart: 8,
  padding: '2px 10px',
  minHeight: COMPOSER_TAP_PX,
  borderRadius: 8,
  border: '1px solid var(--border)',
  background: 'var(--bg-surface)',
  color: 'var(--text-secondary)',
  font: 'inherit',
  cursor: 'pointer',
}

// On its own line: a run label is long, and inline it reads as the end of the sentence.
const labelStyle: React.CSSProperties = { display: 'block', fontStyle: 'italic' }

/** A dictation whose transcription failed while the clip stayed readable: it is
 *  kept and delivered to its run's draft by a retry. */
export function SavedClipNote({ label, onRetry, onDiscard, large }: { label: string; onRetry: () => void; onDiscard: () => void; large?: boolean }) {
  const name = label || 'another run'
  if (large) {
    return (
      <div className="drive-panel" role="status" aria-label={`Saved dictation for ${name}`}>
        <p className="drive-transcript">
          Saved offline — will send when back online
          {label && <span style={labelStyle}>for {label}</span>}
        </p>
        <div className="drive-actions">
          <button type="button" className="drive-btn" title={`Retry the saved dictation for ${name}`} onClick={onRetry}>Retry</button>
          <button type="button" className="drive-btn" title={`Discard the saved dictation for ${name}`} onClick={onDiscard}>Discard</button>
        </div>
      </div>
    )
  }
  return (
    <p className="chat-voice-note" role="status" aria-label={`Saved dictation for ${name}`}>
      Saved offline — will send when back online
      {label && <span style={labelStyle}>for {label}</span>}
      <button type="button" style={stopStyle} title={`Retry the saved dictation for ${name}`} onClick={onRetry}>
        Retry
      </button>
      <button type="button" style={stopStyle} title={`Discard the saved dictation for ${name}`} onClick={onDiscard}>
        Discard
      </button>
    </p>
  )
}

/** The caps or a day dropped saved clips: said once, and the owner dismisses it. */
export function PendingNotice({ message, onDismiss }: { message: string; onDismiss: () => void }) {
  return (
    <p className="chat-voice-note" role="status">
      {message}
      <button type="button" style={stopStyle} title="Dismiss the saved-clip notice" onClick={onDismiss}>
        Dismiss
      </button>
    </p>
  )
}

export function SendButton({ onClick, disabled }: { onClick: () => void; disabled?: boolean }) {
  return (
    <button type="button" className="composer-btn composer-btn--send" style={tapSize} title="Send" aria-label="Send" disabled={disabled} onClick={onClick}>
      Send
    </button>
  )
}

export function DropOverlay() {
  return (
    <div className="composer-drop" role="status" aria-live="polite">
      Drop to attach
    </div>
  )
}
