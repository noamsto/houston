import type { Run } from '../api/runs'
import type { Mode } from '../api/mode'
import type { DetailTab } from './routes'

export const DETAIL_TAB_LABEL: Record<DetailTab, string> = { crew: 'Crew', chat: 'Chat', media: 'Media', terminal: 'Terminal' }

/** Whether a run's terminal can be attached here: a local pane, or a peer that forwards it. */
export function terminalTarget(run: Run): boolean {
  return Boolean(run.tmux) || Boolean(run.host)
}

/** The tabs a run detail offers, in display order. */
export function offeredTabs(run: Run, mode: Mode | null): DetailTab[] {
  const tabs: DetailTab[] = []
  if (mode === 'dispatcher' && run.role === 'dispatcher' && run.crew?.name) tabs.push('crew')
  // Media rides the chat cap: the listing needs the run's session and transcript,
  // the same precondition `caps.chat` already carries. Media sits after Chat.
  if (run.caps.chat) tabs.push('chat', 'media')
  if (run.caps.terminal) tabs.push('terminal')
  return tabs
}

/** The tab shown for a route, ignoring whether the terminal has ever been live. */
export function activeTab(run: Run, mode: Mode | null, tab: DetailTab | undefined): DetailTab {
  const t = tab ?? superDefaultTab(run)
  if (offeredTabs(run, mode).includes('crew') && (t === undefined || t === 'crew')) return 'crew'
  // A media deep link on a run without chat degrades to Chat (the status card),
  // the way a terminal link on a run without a terminal does — not to an empty gallery.
  if (t === 'media' && run.caps.chat) return 'media'
  return t === 'terminal' && run.caps.terminal ? 'terminal' : 'chat'
}

/** The super agent always opens on Chat (the status card when chat is not offered) unless the route names a tab. */
export function superDefaultTab(run: Run): DetailTab | undefined {
  return run.crew?.super ? 'chat' : undefined
}
