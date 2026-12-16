import { useState } from 'react'
import type { Run } from '../api/runs'
import { sendModelSetting } from '../api/terminal'
import { Icon } from '../components/icons'
import { isClaudeAgent } from '../components/quickCommands'

const MODEL_CHOICES = ['opus', 'sonnet', 'fable'] as const
const EFFORT_LEVELS = ['low', 'medium', 'high', 'xhigh'] as const

function modelFamily(id: string): string | undefined {
  const lower = id.toLowerCase()
  return [...MODEL_CHOICES, 'haiku'].find((m) => lower.includes(m))
}

const capitalize = (s: string) => s[0].toUpperCase() + s.slice(1)

/** "claude-opus-5-5" -> "Opus"; an id this does not recognise is shown as is. */
function modelShortName(id: string): string {
  const family = modelFamily(id)
  return family ? capitalize(family) : id
}

export function ModelChip({ run }: { run: Run }) {
  const [open, setOpen] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [pending, setPending] = useState(false)
  if (!run.model) return null

  const label = [modelShortName(run.model), run.effort].filter(Boolean).join(' · ')
  if (!isClaudeAgent(run.agent) || !run.caps.terminal) {
    return <div className="run-status-line"><span className="model-chip readonly">{label}</span></div>
  }

  const canSwitch = run.state === 'idle' && !pending
  const choose = async (setting: { model: string } | { effort: string }) => {
    setError(null)
    setPending(true)
    const err = await sendModelSetting({ kind: 'run', id: run.id }, setting).finally(() => setPending(false))
    if (err) {
      setError(err)
      return
    }
    setOpen(false)
  }

  const current = modelFamily(run.model)
  return (
    <div className="run-status-line">
      <button
        type="button"
        className="model-chip"
        aria-expanded={open}
        onClick={() => {
          setError(null)
          setOpen((o) => !o)
        }}
      >
        {label}
        <Icon name={open ? 'up' : 'down'} size={12} aria-hidden="true" />
      </button>
      {open && (
        <div className="model-sheet" role="group" aria-label="Model and effort">
          {run.state !== 'idle' && <p className="model-sheet-note">Switching needs an idle prompt.</p>}
          <div className="model-sheet-group" role="group" aria-label="Model">
            {MODEL_CHOICES.map((m) => (
              <button
                key={m}
                type="button"
                className="model-sheet-option"
                aria-pressed={current === m}
                disabled={!canSwitch}
                onClick={() => void choose({ model: m })}
              >
                {capitalize(m)}
                {current === m && <Icon name="check" size={14} aria-hidden="true" />}
              </button>
            ))}
          </div>
          <div className="model-sheet-group" role="group" aria-label="Effort">
            {EFFORT_LEVELS.map((e) => (
              <button
                key={e}
                type="button"
                className="model-sheet-option"
                aria-pressed={run.effort === e}
                disabled={!canSwitch}
                onClick={() => void choose({ effort: e })}
              >
                {e}
                {run.effort === e && <Icon name="check" size={14} aria-hidden="true" />}
              </button>
            ))}
          </div>
          {error && <p className="model-sheet-error" role="alert">{error}</p>}
        </div>
      )}
    </div>
  )
}
