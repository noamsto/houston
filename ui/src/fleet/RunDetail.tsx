import { useMemo, useRef, useState } from 'react'
import type { Run } from '../api/runs'
import type { Mode } from '../api/mode'
import { agoLabel, nameLabel } from './format'
import { useHandoffPin } from './handoffPin'
import { projectOf } from './fleetList'
import { TerminalPane } from '../components/TerminalPane'
import { isClaudeAgent, suggestedCommand } from '../components/quickCommands'
import { useSuperName } from '../hooks/useSuperName'
import { useRunChat } from '../hooks/useRunChat'
import { useEdgeSwipeBack } from '../hooks/useEdgeSwipeBack'
import { useTerminalLifecycle } from './useTerminalLifecycle'
import { buildItems } from './chatModel'
import { ChatTab } from './ChatTab'
import { CrewTab } from './CrewTab'
import { MediaTab } from './MediaTab'
import { RunQuestion, RunStatusStrip } from './RunStatusStrip'
import { tabHash, type DetailTab } from './routes'
import { back, switchRunTab } from './nav'
import { DETAIL_TAB_LABEL, offeredTabs, superDefaultTab, terminalTarget } from './runTabs'
import { isPendingRun, relaunchAdvice, restartFailure } from './pendingRuns'
import './fleet.css'

interface RunDetailProps {
  runs: Run[]
  hasSnapshot: boolean
  streamConnected: boolean
  now: number
  id: string
  tab?: DetailTab
  mode: Mode | null
  onBack?: () => void
  backLabel?: string
  /** A one-tap way to the shell root from a nested run. */
  onRoot?: () => void
  rootLabel?: string
  /** Mobile overlay only: a left-edge rightward swipe calls `onBack`. */
  edgeSwipeBack?: boolean
  /** Mobile only: the shell's bottom bar shows the run's tabs, so the top row is omitted. */
  tabsInBar?: boolean
}

function goToFleet(): void {
  back(tabHash('fleet'))
}

/**
 * A deep-linkable run-detail overlay nested under `#/fleet`. Rendered as a
 * sibling layer over `.fleet` (see Shell.tsx) rather than in place of it, so
 * `.fleet`'s own scroll position survives a visit here and back.
 */
export function RunDetail({ runs, hasSnapshot, streamConnected, now, id, tab, mode, onBack = goToFleet, backLabel = 'Fleet', onRoot, rootLabel = 'Fleet', edgeSwipeBack = false, tabsInBar = false }: RunDetailProps) {
  const rootRef = useRef<HTMLDivElement>(null)
  useEdgeSwipeBack(rootRef, onBack, edgeSwipeBack)
  const superName = useSuperName()

  // `hasSnapshot` distinguishes "haven't heard from the stream yet" (loading)
  // from "heard from it, this id isn't in it" (really not found) — without
  // it, every cold deep link would flash "not found" for the one tick before
  // the initial SSE snapshot lands.
  const run = hasSnapshot ? runs.find((r) => r.id === id) : undefined
  const failedRestart = hasSnapshot && !run ? restartFailure(id, now) : null
  const isSuper = run?.role === 'dispatcher' && run.crew?.super === true

  return (
    <div className="run-detail" ref={rootRef}>
      <header className="run-detail-header">
        <button type="button" className="run-detail-back" onClick={onBack} aria-label={`Back to ${backLabel}`}>
          <span aria-hidden>‹</span> {backLabel}
        </button>
        {onRoot && (
          <button type="button" className="run-detail-root" onClick={onRoot} aria-label={`Back to ${rootLabel}`}>
            {rootLabel}
          </button>
        )}
        {run && (
          <div className="run-detail-heading">
            <span className="run-dot" style={{ background: `var(--state-${run.state}, var(--text-faint))` }} />
            <span className="run-detail-project">{isSuper ? superName : projectOf(run)}</span>
            <span className="run-detail-name">{run.branch || (isSuper ? 'super agent' : nameLabel(run))}</span>
            {run.host && <span className="run-chip host">{run.host}</span>}
            <span className="run-chip">{run.agent}</span>
            {run.stale && <span className="run-chip stale">stale</span>}
            <span className="run-age">{agoLabel(run.updated_at, now)}</span>
          </div>
        )}
      </header>

      {!hasSnapshot ? (
        <div className="run-detail-empty">Loading run…</div>
      ) : failedRestart ? (
        <div className="run-detail-empty">
          <div className="dispatch-result failure">
            <p>The restart did not come up</p>
            <pre>{failedRestart.error}</pre>
            {failedRestart.crew && (
              <p>
                Crew <code>{failedRestart.crew}</code> is intact — workers keep running. {relaunchAdvice(failedRestart, failedRestart.crew)}
              </p>
            )}
            {failedRestart.output && (
              <details>
                <summary>Output</summary>
                <pre>{failedRestart.output}</pre>
              </details>
            )}
          </div>
          <button type="button" className="run-detail-back-cta" onClick={onBack}>Back to {backLabel}</button>
        </div>
      ) : !run && isPendingRun(id, now) ? (
        <div className="run-detail-empty">Starting the restarted dispatcher…</div>
      ) : !run ? (
        <div className="run-detail-empty">
          <p>This run is no longer available.</p>
          <button type="button" className="run-detail-back-cta" onClick={onBack}>Back to {backLabel}</button>
        </div>
      ) : (
        <RunDetailBody run={run} runs={runs} tab={tab} mode={mode} streamConnected={streamConnected} now={now} onBack={onBack} tabsInBar={tabsInBar} />
      )}
    </div>
  )
}

function RunDetailBody({ run: current, runs, tab, mode, streamConnected, now, onBack, tabsInBar }: { run: Run; runs: Run[]; tab?: DetailTab; mode: Mode | null; streamConnected: boolean; now: number; onBack: () => void; tabsInBar: boolean }) {
  const run = useHandoffPin(current)
  const capable = run.caps.terminal && terminalTarget(run)
  const chatOffered = Boolean(run.caps.chat)
  const routeTab = tab ?? superDefaultTab(run)
  const lifecycle = useTerminalLifecycle(run.id, capable, routeTab === 'terminal', streamConnected)
  const crewOffered = offeredTabs(run, mode).includes('crew')

  // A deep link to `.../terminal` for a run that has never actually gone live
  // (never had, or already lost, terminal capability before the view ever
  // mounted it) isn't an error — it degrades to Chat (or the status card when
  // Chat isn't offered), the same as if the Terminal tab were never offered.
  // Once it *has* gone live, a later capability loss is shown explicitly
  // instead (see the terminal branch below) rather than silently falling back
  // here.
  // A dispatcher's own run opens on its Crew tab unless the route names Chat or
  // Terminal; a crew route on any other run degrades like an unknown tab.
  const effectiveTab: DetailTab =
    crewOffered && (routeTab === undefined || routeTab === 'crew')
      ? 'crew'
      : routeTab === 'terminal' && (run.caps.terminal || lifecycle.everLive)
        ? 'terminal'
        : routeTab === 'media' && chatOffered
          ? 'media'
          : 'chat'
  // useRunChat keeps its last updates once disabled, so gate the result too.
  const chatEnabled = effectiveTab === 'terminal' && chatOffered && isClaudeAgent(run.agent)
  const { updates } = useRunChat(run.id, chatEnabled)
  const suggestion = useMemo(() => (chatEnabled ? suggestedCommand(updates) : null), [chatEnabled, updates])

  const items = useMemo(() => (chatEnabled ? buildItems(updates) : []), [chatEnabled, updates])
  const question = useMemo(() => {
    if (!run.caps.terminal || run.state === 'done' || run.state === 'failed') return undefined
    const pending = items.filter((i) => i.kind === 'question' && i.call.status !== 'completed' && i.call.status !== 'failed')
    const newest = pending[pending.length - 1]
    return newest?.kind === 'question' ? { runId: run.id, call: newest.call } : undefined
  }, [items, run.id, run.caps.terminal, run.state])

  return (
    <>
      {!tabsInBar && (
        <nav className="run-detail-tabs">
          {offeredTabs(run, mode).map((t) => (
            <button
              key={t}
              type="button"
              className={effectiveTab === t ? 'on' : ''}
              aria-pressed={effectiveTab === t}
              onClick={() => switchRunTab(run.id, t)}
            >
              {DETAIL_TAB_LABEL[t]}
            </button>
          ))}
        </nav>
      )}
      <div className={`run-detail-body${effectiveTab === 'terminal' ? ' terminal' : ''}`}>
        {effectiveTab === 'crew' ? (
          <CrewTab key={run.id} run={run} runs={runs} now={now} />
        ) : effectiveTab === 'media' ? (
          <MediaTab run={run} />
        ) : effectiveTab === 'chat' ? (
          chatOffered ? <ChatTab key={run.id} run={run} now={now} streamConnected={streamConnected} /> : <RunStatusCard key={run.id} run={run} now={now} />
        ) : (
          <>
            {!chatOffered && <RunStatusCard run={run} now={now} onTerminal />}
            {!terminalTarget(run) ? (
              <div className="run-detail-empty">Terminal — coming soon.</div>
            ) : lifecycle.state === 'ended' ? (
              <div className="run-detail-empty">
                <p>Terminal session ended.</p>
                {lifecycle.endedReason && <p>{lifecycle.endedReason}</p>}
                <button type="button" className="run-detail-back-cta" onClick={lifecycle.reconnect}>Reconnect</button>
              </div>
            ) : (
              <>
                {lifecycle.reconnecting && <div className="run-detail-reconnecting" role="status">Reconnecting…</div>}
                <TerminalPane
                  key={`${run.id}-${lifecycle.attempt}`}
                  address={{ kind: 'run', id: run.id }}
                  isFocused
                  hideHeader
                  onFocus={() => {}}
                  onClose={onBack}
                  onConnectionChange={lifecycle.onConnectionChange}
                  onEnded={lifecycle.end}
                  runAgent={run.agent}
                  runState={run.state}
                  suggestion={suggestion}
                  draftKey={run.draft_key}
                  runLabel={nameLabel(run)}
                  question={question}
                />
              </>
            )}
          </>
        )}
      </div>
    </>
  )
}

function RunStatusCard({ run, now, onTerminal = false }: { run: Run; now: number; onTerminal?: boolean }) {
  const [messageOpen, setMessageOpen] = useState(false)
  const message = run.activity.message
  return (
    <div className="run-status-card">
      <RunStatusStrip run={run} now={now} />
      <RunQuestion run={run} onTerminal={onTerminal} />
      {message && message !== run.question?.text && (
        <button
          type="button"
          className={`run-status-message${messageOpen ? ' open' : ''}`}
          aria-expanded={messageOpen}
          onClick={() => setMessageOpen((o) => !o)}
        >
          <span className="run-status-message-text">{message}</span>
        </button>
      )}
    </div>
  )
}
