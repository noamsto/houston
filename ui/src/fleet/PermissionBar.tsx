import { useEffect, useRef, useState } from 'react'
import { answerChoice, fetchPrompt } from '../api/answer'
import type { Prompt } from '../api/answer'
import type { Run } from '../api/runs'
import { LinkifiedText } from './LinkifiedText'
import { isClaudeAgent } from '../components/quickCommands'

const POLL_MS = 2000
// A real answer closes the dialog well within this many polls, so a frame still
// on screen after them is the same dialog left open or shown again.
const ANSWERED_POLLS = 3

// The detail block clamps at a few lines; below this a toggle would do nothing.
const longDetail = (d: string) => d.split('\n').length > 3 || d.length > 120

function PromptDialog({ runId, prompt, onSending, onAnswered, onMoved }: {
  runId: string
  prompt: Prompt
  onSending: () => void
  onAnswered: () => void
  onMoved: () => void
}) {
  const [expanded, setExpanded] = useState(false)
  const [busy, setBusy] = useState(false)
  const [status, setStatus] = useState('')

  const answer = async (ordinal: number) => {
    setBusy(true)
    setStatus('')
    onSending()
    const res = await answerChoice(runId, ordinal, prompt.frame)
    if ('ok' in res) return onAnswered()
    setBusy(false)
    if ('error' in res) return setStatus(res.error)
    onMoved()
  }

  return (
    <div className="permission-bar" role="group" aria-label="Permission prompt">
      <span className="permission-bar-state">needs you</span>
      <div className="permission-bar-question" dir="auto"><LinkifiedText text={prompt.question} /></div>
      {prompt.detail && (
        <>
          <div className={`permission-bar-detail${expanded ? ' expanded' : ''}`} dir="auto">
            <LinkifiedText text={prompt.detail} />
          </div>
          {longDetail(prompt.detail) && (
            <button type="button" className="permission-bar-detail-toggle" aria-expanded={expanded} onClick={() => setExpanded((e) => !e)}>
              {expanded ? 'Show less' : 'Show more'}
            </button>
          )}
        </>
      )}
      <div className="permission-bar-choices">
        {prompt.choices.map((label, i) => (
          <button key={i} type="button" className="permission-bar-choice" disabled={busy} onClick={() => answer(i + 1)}>
            {i + 1}. {label}
          </button>
        ))}
      </div>
      <div className="permission-bar-status" role="status">{status}</div>
    </div>
  )
}

/** Pinned buttons for the pane's open permission dialog, polled while a Claude
 *  run could be showing one. `idle` counts: an `idle_prompt` demotes a still-open
 *  dialog to idle. The prompt route stays the authority on whether one exists. */
export function PermissionBar({ run, onPrompt }: { run: Run; onPrompt: (shown: boolean) => void }) {
  const active = isClaudeAgent(run.agent) && run.caps.terminal && (run.state === 'blocked' || run.state === 'idle')
  const [prompt, setPrompt] = useState<Prompt | null>(null)
  const [answered, setAnswered] = useState<{ frame: string; polls: number } | null>(null)
  // Lives here, not in the dialog: the re-fetch after a 409 finds the dialog
  // gone or replaced, which would unmount or reset the dialog's own status.
  const [moved, setMoved] = useState(false)
  const refetch = useRef<() => void>(() => {})
  // Bumped on every answer; a poll started before it saw the dialog before the
  // answer landed, so its result says nothing about whether the dialog closed.
  const answerGen = useRef(0)

  useEffect(() => {
    if (!active) return
    let cancelled = false
    let inFlight = false
    const load = async () => {
      if (inFlight) return
      inFlight = true
      try {
        const startedAt = answerGen.current
        const next = await fetchPrompt(run.id)
        if (cancelled) return
        setPrompt(next)
        setAnswered((a) => {
          if (startedAt !== answerGen.current) return a
          if (!a || next === null || next.frame !== a.frame || a.polls + 1 >= ANSWERED_POLLS) return null
          return { ...a, polls: a.polls + 1 }
        })
      } catch {
        // keep the last value
      } finally {
        inFlight = false
      }
    }
    refetch.current = load
    void load()
    const timer = setInterval(load, POLL_MS)
    return () => {
      cancelled = true
      clearInterval(timer)
      setPrompt(null)
      setMoved(false)
    }
  }, [run.id, active])

  const shown = active && prompt !== null && prompt.frame !== answered?.frame
  useEffect(() => { onPrompt(shown) }, [shown, onPrompt])

  return (
    <>
      {moved && (
        <div className="permission-bar-notice" role="status">
          <span>The session moved on — refresh</span>
          <button type="button" className="permission-bar-dismiss" aria-label="Dismiss" onClick={() => setMoved(false)}>
            <span aria-hidden="true">×</span>
          </button>
        </div>
      )}
      {shown && (
        <PromptDialog
          key={prompt.frame}
          runId={run.id}
          prompt={prompt}
          onSending={() => setMoved(false)}
          onAnswered={() => {
            answerGen.current++
            setAnswered({ frame: prompt.frame, polls: 0 })
          }}
          onMoved={() => {
            setMoved(true)
            refetch.current()
          }}
        />
      )}
    </>
  )
}
