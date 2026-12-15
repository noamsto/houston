import { useCallback, useEffect, useRef, useSyncExternalStore } from 'react'
import type { Run } from '../api/runs'
import type { Mode } from '../api/mode'
import { needsYou } from './staleness'
import { FleetView } from './FleetView'
import { CrewView } from './CrewView'
import { UsageView } from './UsageView'
import { RunDetail } from './RunDetail'
import { parseDetailRoute, parseDispatchRoute, tabHash, tabsFor, TAB_LABEL, useDetailRoute, useShellTab, type ShellTab } from './routes'
import { back, backLabel, openPage, openRun, openRunFromList, popToRoot, rootLabel, switchRunTab, useNavEntry } from './nav'
import { findSuperRun, useSuperLanding } from './superHome'
import { activeTab, DETAIL_TAB_LABEL, offeredTabs } from './runTabs'
import { useKeyboardInset } from '../hooks/useKeyboardInset'
import { useComposerFocus } from '../hooks/useComposerFocus'
import { useSuperName } from '../hooks/useSuperName'
import { RecordingElsewhere, SavedClipNote, PendingNotice } from '../components/ComposerControls'
import { dictation } from '../components/dictation'
import { BackIcon, ChatIcon, CrewIcon, FleetIcon, MediaIcon, TerminalIcon, UsageIcon } from './TabIcons'

export interface ShellData {
  runs: Run[]
  connected: boolean
  hasSnapshot: boolean
  now: number
  mode: Mode | null
}

const RUN_TAB_ICON = { crew: CrewIcon, chat: ChatIcon, media: MediaIcon, terminal: TerminalIcon } as const
const LONG_PRESS_MS = 500

/** The bottom bar's Back, in thumb reach; a long press pops to the root. */
function BarBack({ label, root, onBack, onRoot }: { label: string; root: string; onBack: () => void; onRoot: () => void }) {
  const timer = useRef<number | null>(null)
  const longPressed = useRef(false)
  const cancel = () => {
    if (timer.current !== null) window.clearTimeout(timer.current)
    timer.current = null
  }
  useEffect(() => cancel, [])
  return (
    <button
      type="button"
      className="run-tabs-back"
      aria-label={`Back to ${label}`}
      title={`Back to ${label} — hold for ${root}`}
      onPointerDown={() => {
        cancel()
        longPressed.current = false
        timer.current = window.setTimeout(() => {
          timer.current = null
          longPressed.current = true
          onRoot()
        }, LONG_PRESS_MS)
      }}
      onPointerUp={cancel}
      onPointerLeave={cancel}
      onPointerCancel={cancel}
      onContextMenu={(e) => e.preventDefault()}
      onClick={() => {
        if (longPressed.current) longPressed.current = false
        else onBack()
      }}
    >
      <BackIcon />
      <span className="run-tabs-back-label">{label}</span>
    </button>
  )
}

export function MobileShell({ runs, connected, hasSnapshot, now, mode }: ShellData) {
  const [tab, goTab] = useShellTab(mode)
  const dispatcherMode = mode === 'dispatcher'
  const showTabs = tabsFor(mode).length > 1
  const attention = runs.some((r) => needsYou(r, now))

  const open = useCallback((r: Run) => openRunFromList(r.id), [])
  const superRun = dispatcherMode ? findSuperRun(runs) : undefined
  const superName = useSuperName()

  const detail = useDetailRoute()
  const entry = useNavEntry()
  // After the route hooks: effects run in hook order, and their hashchange listeners must be up before this one navigates.
  useSuperLanding(mode, hasSnapshot, runs)
  // The super's chat with nothing of houston's underneath (the launch landing, a deep link):
  // its Back opens the Fleet list on top, so Back from there returns to the super.
  const superIsHome = Boolean(detail && superRun?.id === detail.id && !(entry && entry.depth >= 1))
  const goBack = useCallback(() => (superIsHome ? openPage(tabHash('fleet')) : back(tabHash(tab))), [tab, superIsHome])
  const goRoot = useCallback(() => (superIsHome ? openPage(tabHash('fleet')) : popToRoot(tabHash(tab))), [tab, superIsHome])
  const goSuper = useCallback(() => {
    if (!superRun) return
    const under = entry && entry.depth >= 1 ? parseDetailRoute(entry.from) : null
    if (under?.id === superRun.id && !detail) back(tabHash('fleet'))
    else openRun(superRun.id, 'chat')
  }, [superRun, entry, detail])
  const parentLabel = superIsHome ? TAB_LABEL.fleet : backLabel(entry, runs, tab)
  const root = superIsHome ? TAB_LABEL.fleet : rootLabel(entry, tab)
  const bodyRef = useRef<HTMLDivElement>(null)
  const selectTab = (next: ShellTab) => {
    // iOS convention: re-tapping the tab you are on scrolls its list to the top
    // (Crew's hand-dispatch page is left for the Crew view instead).
    if (next === tab && !detail && !parseDispatchRoute(window.location.hash)) {
      const list = bodyRef.current?.querySelector(`[data-shell-tab="${next}"] > *`)
      if (list) list.scrollTop = 0
      return
    }
    goTab(next, true)
  }
  const keyboardInset = useKeyboardInset()
  const composerFocused = useComposerFocus()
  const keyboardOpen = keyboardInset > 0 || composerFocused
  const detailRun = detail && hasSnapshot ? runs.find((r) => r.id === detail.id) : undefined
  const runTabs = detailRun ? offeredTabs(detailRun, mode) : []
  const activeRunTab = detailRun ? activeTab(detailRun, mode, detail?.tab) : 'chat'
  const dictated = useSyncExternalStore(dictation.subscribeStore, dictation.getSnapshot)
  // A composer on screen names the capture itself; the shell speaks only for the views with none.
  const liveRecording = dictated.claimed ? null : dictated.recording

  return (
    <div
      className={`shell mocha${keyboardOpen ? ' keyboard-open' : ''}`}
      style={keyboardInset > 0 ? { bottom: keyboardInset } : undefined}
    >
      <div className="shell-body" ref={bodyRef}>
        {/* Kept mounted across tabs: switching tabs must not lose the chosen
            filter or reopen the EventSource with a fresh snapshot. */}
        <div hidden={tab !== 'fleet'} data-shell-tab="fleet">
          <FleetView
            runs={runs}
            connected={connected}
            now={now}
            mode={mode}
            onOpen={open}
          />
        </div>
        {/* Kept mounted like FleetView, so a half-typed hand dispatch survives a tab switch. */}
        {dispatcherMode && (
          <div hidden={tab !== 'crew'} data-shell-tab="crew">
            <CrewView runs={runs} active={tab === 'crew' && !detail} onOpen={openRun} />
          </div>
        )}
        {dispatcherMode && tab === 'usage' && (
          <div data-shell-tab="usage">
            <UsageView active={!detail} />
          </div>
        )}
        {/* A stacked overlay, not a `hidden`-swapped replacement of `.fleet` —
            `hidden` maps to display:none, which would collapse `.fleet`'s own
            scroll container and lose its scrollTop on return. */}
        {detail && (
          <RunDetail
            runs={runs}
            hasSnapshot={hasSnapshot}
            streamConnected={connected}
            now={now}
            id={detail.id}
            tab={detail.tab}
            mode={mode}
            onBack={goBack}
            backLabel={parentLabel}
            onRoot={entry && entry.depth >= 2 ? goRoot : undefined}
            rootLabel={root}
            edgeSwipeBack
            tabsInBar
          />
        )}
      </div>

      {(liveRecording || dictated.pending.length > 0 || dictated.pendingNotice) && (
        <div className="shell-dictation">
          {liveRecording && <RecordingElsewhere label={liveRecording.label} onStop={() => dictation.stop(liveRecording.key)} />}
          {dictated.pending.map((clip) => (
            <SavedClipNote
              key={clip.id}
              label={clip.label}
              onRetry={() => void dictation.retryPending(clip.id)}
              onDiscard={() => void dictation.discardPending(clip.id)}
            />
          ))}
          {dictated.pendingNotice && (
            <PendingNotice message={dictated.pendingNotice} onDismiss={() => dictation.dismissPendingNotice()} />
          )}
        </div>
      )}

      {detail ? (
        <div className="shell-tabs run-tabs">
          <BarBack label={parentLabel} root={root} onBack={goBack} onRoot={goRoot} />
          <div className="run-tabs-list" role="tablist" aria-label="run tabs">
            {runTabs.map((t) => {
              const RunTabIcon = RUN_TAB_ICON[t]
              return (
              <button
                key={t}
                type="button"
                role="tab"
                className={activeRunTab === t ? 'on' : ''}
                aria-selected={activeRunTab === t}
                onClick={() => switchRunTab(detail.id, t)}
              >
                <RunTabIcon />{DETAIL_TAB_LABEL[t]}
              </button>
              )
            })}
          </div>
        </div>
      ) : showTabs && (
      <nav className="shell-tabs" aria-label="sections">
        {superRun && (
          <button onClick={goSuper} aria-label={`${superName} chat`}>
            <ChatIcon />
            <span className="run-tabs-back-label">{superName}</span>
          </button>
        )}
        <button className={tab === 'fleet' ? 'on' : ''} aria-current={tab === 'fleet' ? 'true' : undefined} onClick={() => selectTab('fleet')}>
          <FleetIcon />
          Fleet
          {attention && tab !== 'fleet' && <span className="dot" role="status" aria-label="runs need you" />}
        </button>
        <button className={tab === 'crew' ? 'on' : ''} aria-current={tab === 'crew' ? 'true' : undefined} onClick={() => selectTab('crew')}>
          <CrewIcon />Crew
        </button>
        <button className={tab === 'usage' ? 'on' : ''} aria-current={tab === 'usage' ? 'true' : undefined} onClick={() => selectTab('usage')}>
          <UsageIcon />Usage
        </button>
      </nav>
      )}
    </div>
  )
}
