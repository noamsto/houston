import type { Build } from '../api/build'

export function UpdateNotice({ build, onDismiss }: { build: Build | null; onDismiss: () => void }) {
  if (!build) return null
  return (
    <div className="update-notice" role="status" dir="auto">
      <div className="update-notice-text">
        <strong>Houston updated</strong>
        <span className="update-notice-rev">{build.revision}{build.subject ? ` · ${build.subject}` : ''}</span>
      </div>
      <button type="button" className="update-notice-btn" onClick={() => window.location.reload()}>Reload</button>
      <button type="button" className="update-notice-btn" aria-label="Dismiss" onClick={onDismiss}>×</button>
    </div>
  )
}
