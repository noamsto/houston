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
  // The name stays "Voice input" (the mic's role never changes) while the state lives in
  // title/aria-pressed; the title keeps the exact label text so MobileInputBar tests can
  // look the mic up by title.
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
