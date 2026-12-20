import { useRuns } from '../hooks/useRuns'
import { useIsDesktop } from '../hooks/useMediaQuery'
import { useMode } from '../hooks/useMode'
import { useNow } from './useNow'
import { useAppBadge } from './useAppBadge'
import { ConsoleShell } from './ConsoleShell'
import { MobileShell } from './MobileShell'
import { UpdateNotice } from './UpdateNotice'
import { useBuildNotice } from './useBuildNotice'
import { useSuperLanding } from './superHome'
import '../theme/mocha.css'
import './fleet.css'

// The store sits above the layout switch so a resize across the breakpoint
// swaps layouts without reopening the EventSource.
export function Shell() {
  const { runs, connected, hasSnapshot } = useRuns()
  const now = useNow()
  useAppBadge(runs, now)
  const isDesktop = useIsDesktop()
  const mode = useMode()
  useSuperLanding(mode, hasSnapshot, runs, !isDesktop)
  const update = useBuildNotice(connected)
  const Layout = isDesktop ? ConsoleShell : MobileShell
  return (
    <>
      <Layout runs={runs} connected={connected} hasSnapshot={hasSnapshot} now={now} mode={mode} />
      <UpdateNotice build={update.build} onDismiss={update.dismiss} />
    </>
  )
}
