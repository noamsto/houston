import { useMemo, useState } from 'react'
import type { Run } from '../api/runs'
import type { Mode } from '../api/mode'
import { needsYou } from './staleness'
import { fleetEntries, groupEntriesByHost, splitPinned } from './fleetEntries'
import { stuckCount, type Filter } from './fleetList'
import { CrewViewNotice } from './CrewViewNotice'
import { crewViewNotices } from './crewViewNotices'
import { RunList } from './RunList'
import { NotificationsControl } from './NotificationsControl'
import { AppearanceControl } from './AppearanceControl'
import { useGroupByProject } from '../hooks/useLayout'
import './fleet.css'

interface FleetViewProps {
  runs: Run[]
  connected: boolean
  now: number
  mode: Mode | null
  onOpen?: (r: Run) => void
}

export function FleetView({ runs, connected, now, mode, onOpen }: FleetViewProps) {
  const [filter, setFilter] = useState<Filter>('active')
  const [grouped, setGrouped] = useGroupByProject()

  const attentionCount = useMemo(
    () => runs.filter((r) => needsYou(r, now)).length,
    [runs, now],
  )

  const stuck = useMemo(() => stuckCount(runs, now), [runs, now])

  const entries = useMemo(() => fleetEntries(runs, filter, now, mode), [runs, filter, now, mode])

  const notices = useMemo(() => crewViewNotices(runs), [runs])

  const { pinned, rest } = useMemo(() => splitPinned(entries), [entries])

  const groups = useMemo(() => groupEntriesByHost(rest), [rest])

  return (
    <div className="fleet mocha">
      <header className="fleet-nav">
        <h1>Fleet</h1>
        <div className="fleet-nav-actions">
          {(attentionCount > 0 || !connected || stuck === 0) && (
            <button
              type="button"
              className={`fleet-badge${attentionCount === 0 ? ' quiet' : ''}`}
              onClick={() => setFilter('needs-you')}
            >
              {attentionCount > 0 ? `${attentionCount} needs you` : connected ? 'all quiet' : 'offline'}
            </button>
          )}
          {stuck > 0 && (
            <button type="button" className="fleet-badge stuck" onClick={() => setFilter('stuck')}>
              {stuck} stuck
            </button>
          )}
          <NotificationsControl />
        </div>
        <AppearanceControl />
      </header>

      <CrewViewNotice notices={notices} />

      <nav className="fleet-filters" aria-label="filter runs">
        <button aria-pressed={filter === 'active'} className={filter === 'active' ? 'on' : ''} onClick={() => setFilter('active')}>Active</button>
        <button aria-pressed={filter === 'needs-you'} className={filter === 'needs-you' ? 'on' : ''} onClick={() => setFilter('needs-you')}>Needs you</button>
        <button aria-pressed={filter === 'stuck'} className={filter === 'stuck' ? 'on' : ''} onClick={() => setFilter('stuck')}>Stuck</button>
        <button aria-pressed={filter === 'done'} className={filter === 'done' ? 'on' : ''} onClick={() => setFilter('done')}>Done</button>
        <button aria-pressed={filter === 'all'} className={filter === 'all' ? 'on' : ''} onClick={() => setFilter('all')}>All</button>
        <button
          type="button"
          className={`fleet-group-toggle${grouped ? ' on' : ''}`}
          aria-label="Group by project"
          aria-pressed={grouped}
          onClick={() => setGrouped(!grouped)}
        >
          Group
        </button>
      </nav>

      {rest.length === 0 && pinned.length === 0 && (
        <div className="fleet-empty">
          {connected ? 'No runs match this filter.' : 'Connecting to the run stream…'}
        </div>
      )}

      <RunList pinned={pinned} groups={groups} now={now} onOpen={onOpen} groupByProject={grouped} />
    </div>
  )
}
