import { useCallback, useMemo, useState, useSyncExternalStore } from 'react'
import type { Run } from '../api/runs'
import { isCrewHistory } from './crewsModel'
import { isHistory, needsYou } from './staleness'
import { filterRuns, groupByHost, crewShortId, stuckCount, type Filter } from './fleetList'
import { entryRuns } from './entryRuns'
import { fleetEntries, groupEntriesByHost, narrowToCrew, splitPinned } from './fleetEntries'
import { RunList } from './RunList'
import { CrewViewNotice } from './CrewViewNotice'
import { crewViewNotices } from './crewViewNotices'
import { CrewView } from './CrewView'
import { UsageView } from './UsageView'
import { RunDetail } from './RunDetail'
import { tabHash, useDetailRoute, useShellTab } from './routes'
import { back, backLabel, selectRun, useNavEntry } from './nav'
import type { ShellData } from './MobileShell'
import { useGroupByProject } from '../hooks/useLayout'
import { RecordingElsewhere, SavedClipNote, PendingNotice } from '../components/ComposerControls'
import { dictation } from '../components/dictation'
import '../theme/mocha.css'
import './fleet.css'

const FILTER_LABEL: Record<Filter, string> = {
  active: 'Active',
  'needs-you': 'Needs you',
  stuck: 'Stuck',
  done: 'Done',
  all: 'All',
}

export function ConsoleShell({ runs, connected, hasSnapshot, now, mode }: ShellData) {
  const [section, goTab] = useShellTab(mode)
  const dispatcherMode = mode === 'dispatcher'
  const [filter, setFilter] = useState<Filter>('active')
  const [crew, setCrew] = useState<string | null>(null)
  const [grouped, setGrouped] = useGroupByProject()
  const route = useDetailRoute()
  const entry = useNavEntry()
  const dictated = useSyncExternalStore(dictation.subscribeStore, dictation.getSnapshot)
  // A composer on screen names the capture itself; the rail speaks only for the views with none.
  const liveRecording = dictated.claimed ? null : dictated.recording

  const attentionCount = useMemo(
    () => runs.filter((r) => needsYou(r, now)).length,
    [runs, now],
  )

  const stuck = useMemo(() => stuckCount(runs, now), [runs, now])

  const notices = useMemo(() => crewViewNotices(runs), [runs])

  const counts = useMemo<Record<Filter, number>>(
    () => ({
      active: filterRuns(runs, 'active', now).length,
      'needs-you': filterRuns(runs, 'needs-you', now).length,
      stuck: filterRuns(runs, 'stuck', now).length,
      done: filterRuns(runs, 'done', now).length,
      all: filterRuns(runs, 'all', now).length,
    }),
    [runs, now],
  )

  const hosts = useMemo<[string, number][]>(
    () => groupByHost(runs).map(([host, list]) => [host, list.length]),
    [runs],
  )

  const crews = useMemo(() => {
    const byCrew = new Map<string, Run[]>()
    for (const r of runs) {
      const name = r.crew?.name
      if (r.role !== 'worker' || !name) continue
      // The rail is a navigation of work in flight; a crew whose only runs are
      // history (a merged PR with no session left) is not offered here. A
      // history run that needs you still counts as blocked.
      if (isCrewHistory(r) ? !needsYou(r, now) : isHistory(r, now)) continue
      const list = byCrew.get(name)
      if (list) list.push(r)
      else byCrew.set(name, [r])
    }
    const entries = Array.from(byCrew.entries()).map(([name, members]) => ({
      name,
      members: members.filter((m) => !isCrewHistory(m)).length,
      blocked: members.filter((m) => needsYou(m, now)).length,
    }))
    entries.sort((a, b) => {
      const ab = a.blocked > 0 ? 1 : 0
      const bb = b.blocked > 0 ? 1 : 0
      if (ab !== bb) return bb - ab
      return a.name.localeCompare(b.name)
    })
    return entries
  }, [runs, now])

  const base = useMemo(() => fleetEntries(runs, filter, now, mode), [runs, filter, now, mode])
  const { pinned, rest } = useMemo(() => splitPinned(base), [base])
  const visible = useMemo(() => (crew ? narrowToCrew(rest, crew) : rest), [rest, crew])
  const groups = useMemo(() => groupEntriesByHost(visible), [visible])

  function chooseFilter(f: Filter): void {
    goTab('fleet')
    setFilter(f)
    // These must show every matching run, fresh or stale — a lingering
    // crew filter would silently hide the ones that live in another crew.
    if (f === 'needs-you' || f === 'stuck' || f === 'done') setCrew(null)
  }

  function toggleCrew(name: string): void {
    goTab('fleet')
    setCrew((c) => (c === name ? null : name))
  }

  const open = useCallback((r: Run) => selectRun(r.id), [])

  return (
    <div className="console mocha" aria-label="console">
      <nav className="console-rail" aria-label="rail">
        <div className="console-rail-head">
          <span className="console-rail-title">houston</span>
          {(attentionCount > 0 || !connected || stuck === 0) && (
            <button
              type="button"
              className={`fleet-badge${attentionCount === 0 ? ' quiet' : ''}`}
              onClick={() => chooseFilter('needs-you')}
            >
              {attentionCount > 0 ? `${attentionCount} needs you` : connected ? 'all quiet' : 'offline'}
            </button>
          )}
          {stuck > 0 && (
            <button type="button" className="fleet-badge stuck" onClick={() => chooseFilter('stuck')}>
              {stuck} stuck
            </button>
          )}
        </div>

        <div>
          <h2>Fleet</h2>
          <button
            type="button"
            className="console-rail-item"
            aria-pressed={section === 'fleet' && filter === 'active'}
            onClick={() => chooseFilter('active')}
          >
            Active<span className="console-count">{counts.active}</span>
          </button>
          <button
            type="button"
            className="console-rail-item"
            aria-pressed={section === 'fleet' && filter === 'needs-you'}
            onClick={() => chooseFilter('needs-you')}
          >
            Needs you<span className="console-count">{counts['needs-you']}</span>
          </button>
          <button
            type="button"
            className="console-rail-item"
            aria-pressed={section === 'fleet' && filter === 'stuck'}
            onClick={() => chooseFilter('stuck')}
          >
            Stuck<span className="console-count">{counts.stuck}</span>
          </button>
          <button
            type="button"
            className="console-rail-item"
            aria-pressed={section === 'fleet' && filter === 'done'}
            onClick={() => chooseFilter('done')}
          >
            Done<span className="console-count">{counts.done}</span>
          </button>
          <button
            type="button"
            className="console-rail-item"
            aria-pressed={section === 'fleet' && filter === 'all'}
            onClick={() => chooseFilter('all')}
          >
            All<span className="console-count">{counts.all}</span>
          </button>
        </div>

        <div>
          <h2>Hosts</h2>
          {hosts.map(([host, count]) => (
            <div key={host} className="console-rail-item static">
              <span className={host === 'local' ? 'host-local' : 'host-remote'}>{host}</span>
              <span className="console-count">{count}</span>
            </div>
          ))}
        </div>

        {crews.length > 0 && (
          <div>
            <h2>Crews</h2>
            {crews.map((c) => (
              <button
                key={c.name}
                type="button"
                className="console-rail-item"
                title={c.name}
                aria-pressed={crew === c.name}
                onClick={() => toggleCrew(c.name)}
              >
                {crewShortId(c.name)}
                <span className="console-count">
                  {c.members}{c.blocked > 0 ? ` · ${c.blocked} blocked` : ''}
                </span>
              </button>
            ))}
          </div>
        )}

        {dispatcherMode && (
          <div>
            <h2>Views</h2>
            <button type="button" className="console-rail-item" aria-pressed={section === 'crew'} onClick={() => goTab('crew')}>Crew</button>
            <button type="button" className="console-rail-item" aria-pressed={section === 'usage'} onClick={() => goTab('usage')}>Usage</button>
          </div>
        )}

        {(liveRecording || dictated.pending.length > 0 || dictated.pendingNotice) && (
          <div className="console-dictation">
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

      </nav>

      <section className="console-list" aria-label="list">
        {/* Kept mounted like mobile's Fleet tab: switching sections
            must not lose the chosen filter, crew narrowing or a half-typed
            reply. `hidden` is display:none, so scroll position is not kept. */}
        <div hidden={section !== 'fleet'} className="console-pane" aria-label="fleet list">
          <div className="fleet mocha">
            <header className="fleet-nav">
              <h1>{FILTER_LABEL[filter]}</h1>
              <div className="fleet-nav-actions">
                {crew && (
                  <>
                    <span className="run-chip codename">{crewShortId(crew)}</span>
                    <span className="console-narrow">{[...pinned, ...visible].flatMap(entryRuns).length} of {base.flatMap(entryRuns).length}</span>
                    <button type="button" className="fleet-classic" aria-label="Clear crew filter" onClick={() => setCrew(null)}>Clear</button>
                  </>
                )}
                <button
                  type="button"
                  className={`fleet-group-toggle${grouped ? ' on' : ''}`}
                  aria-pressed={grouped}
                  onClick={() => setGrouped(!grouped)}
                >
                  Group by project
                </button>
              </div>
            </header>

            <CrewViewNotice notices={notices} />

            {visible.length === 0 && pinned.length === 0 && (
              <div className="fleet-empty">
                {connected ? 'No runs match this filter.' : 'Connecting to the run stream…'}
              </div>
            )}

            <RunList pinned={pinned} groups={groups} now={now} onOpen={open} selectedId={route?.id} groupByProject={grouped} />
          </div>
        </div>

        {/* Kept mounted, so a half-typed hand dispatch survives a section switch. */}
        {dispatcherMode && (
          <div hidden={section !== 'crew'} className="console-pane">
            <CrewView runs={runs} active={section === 'crew'} onOpen={selectRun} />
          </div>
        )}

        {dispatcherMode && section === 'usage' && (
          <div className="console-pane">
            <UsageView active />
          </div>
        )}
      </section>

      <section className="console-detail" aria-label="detail">
        {route ? (
          <RunDetail
            runs={runs}
            hasSnapshot={hasSnapshot}
            streamConnected={connected}
            now={now}
            id={route.id}
            tab={route.tab}
            mode={mode}
            onBack={() => back(tabHash(section))}
            backLabel={backLabel(entry, runs, section)}
          />
        ) : (
          <div className="console-detail-empty">Select a run</div>
        )}
      </section>
    </div>
  )
}
