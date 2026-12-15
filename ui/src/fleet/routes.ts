import { useCallback, useEffect, useState } from 'react'
import type { Mode } from '../api/mode'

export type DetailTab = 'chat' | 'terminal' | 'crew' | 'media'

export interface DetailRoute {
  id: string
  tab?: DetailTab
}

export function parseDetailRoute(hash: string): DetailRoute | null {
  const m = hash.match(/^#\/fleet\/([^/]+)(?:\/([^/]*))?$/)
  if (!m) return null
  if (m[2] === 'chat' || m[2] === 'terminal' || m[2] === 'crew' || m[2] === 'media') return { id: m[1], tab: m[2] }
  // The activity tab was folded into chat; old bookmarks and history still name it.
  if (m[2] === 'activity') return { id: m[1], tab: 'chat' }
  return { id: m[1] }
}

export function runHash(id: string, tab?: DetailTab): string {
  return tab ? `#/fleet/${id}/${tab}` : `#/fleet/${id}`
}

/** pushState/replaceState fire no hashchange, and every route hook listens for one. */
export function navigateHash(method: 'pushState' | 'replaceState', state: unknown, hash: string): void {
  const oldURL = window.location.href
  window.history[method](state, '', hash)
  if (window.location.href !== oldURL) {
    window.dispatchEvent(new HashChangeEvent('hashchange', { oldURL, newURL: window.location.href }))
  }
}

export function useDetailRoute(): DetailRoute | null {
  const [detail, setDetail] = useState<DetailRoute | null>(() => parseDetailRoute(window.location.hash))
  useEffect(() => {
    const onHash = () => setDetail(parseDetailRoute(window.location.hash))
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [])
  return detail
}

interface DispatchLink {
  host?: string
  repo?: string
  crew?: string
}

export interface DispatchRoute extends DispatchLink {
  seq: number
}

export function parseDispatchRoute(hash: string): DispatchLink | null {
  const m = hash.match(/^#\/dispatch(?:\?(.*))?$/)
  if (!m) return null
  const params = new URLSearchParams(m[1] ?? '')
  return {
    host: params.get('host') || undefined,
    repo: params.get('repo') || undefined,
    crew: params.get('crew') || undefined,
  }
}

export function dispatchHash(params: DispatchLink): string {
  const search = new URLSearchParams()
  if (params.host && params.host !== 'local') search.set('host', params.host)
  if (params.repo) search.set('repo', params.repo)
  if (params.crew) search.set('crew', params.crew)
  const qs = search.toString()
  return qs ? `#/dispatch?${qs}` : '#/dispatch'
}

/** `seq` is a per-hashchange token, not a route field: it increments on
 *  every hashchange (even a link followed twice, producing the same
 *  repo/crew) so a consumer effect keyed on it re-applies rather than
 *  bailing out on an unchanged value. */
export function useDispatchRoute(): DispatchRoute | null {
  const [route, setRoute] = useState<DispatchRoute | null>(() => {
    const link = parseDispatchRoute(window.location.hash)
    return link && { ...link, seq: 0 }
  })
  useEffect(() => {
    let seq = 0
    const onHash = () => {
      seq += 1
      const link = parseDispatchRoute(window.location.hash)
      setRoute(link && { ...link, seq })
    }
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [])
  return route
}

export type ShellTab = 'fleet' | 'crew' | 'usage'

export const TAB_LABEL: Record<ShellTab, string> = {
  fleet: 'Fleet',
  crew: 'Crew',
  usage: 'Usage',
}

// Retired hashes, rewritten to `#/fleet` in every mode: `#/crews` (any query)
// and the removed Workspace tab's `#/workspace`.
const RETIRED_HASH = /^#\/(?:crews(?:\?.*)?|workspace)$/

export function parseTabRoute(hash: string): ShellTab | null {
  if (hash === '' || hash === '#' || hash === '#/' || hash === '#/fleet') return 'fleet'
  if (RETIRED_HASH.test(hash)) return 'fleet'
  if (hash === '#/crew') return 'crew'
  if (hash === '#/usage') return 'usage'
  // Hand dispatch is a page of the Crew tab, not a tab of its own.
  if (parseDispatchRoute(hash)) return 'crew'
  return null
}

export function tabHash(tab: ShellTab): string {
  return `#/${tab}`
}

export function tabsFor(mode: Mode | null): ShellTab[] {
  return mode === 'dispatcher' ? ['fleet', 'crew', 'usage'] : ['fleet']
}

/** A detail or other non-tab hash leaves the tab as it was, so the tab under
 *  a run-detail overlay is the one Back returns to. `closeDetail` is for the
 *  mobile overlay, which a tab tap must dismiss; the desktop detail is a
 *  persistent pane, so with a run selected a tab switch is state-only.
 *  A tab the mode lacks reads as Fleet and its hash is rewritten in place,
 *  once the mode is known. A retired hash is rewritten at once in every mode,
 *  known or not. Selecting Crew from its hand-dispatch page leaves the page. */
export function useShellTab(mode: Mode | null): [ShellTab, (tab: ShellTab, closeDetail?: boolean) => void] {
  const [tab, setTab] = useState<ShellTab>(() => parseTabRoute(window.location.hash) ?? 'fleet')
  useEffect(() => {
    const redirectToFleet = () => window.history.replaceState(window.history.state, '', tabHash('fleet'))
    const onHash = () => {
      const hash = window.location.hash
      const next = parseTabRoute(hash)
      if (RETIRED_HASH.test(hash) || (next && mode !== null && !tabsFor(mode).includes(next))) {
        redirectToFleet()
        setTab('fleet')
      } else if (next) {
        setTab(next)
      }
    }
    const current = window.location.hash
    if (RETIRED_HASH.test(current)) {
      redirectToFleet()
    } else if (mode !== null) {
      const tabNow = parseTabRoute(current)
      if (tabNow && !tabsFor(mode).includes(tabNow)) redirectToFleet()
    }
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [mode])
  const goTab = useCallback((next: ShellTab, closeDetail = false) => {
    setTab(next)
    const hash = window.location.hash
    // Re-selecting the tab already shown adds no entry.
    const write = parseDetailRoute(hash) === null ? parseTabRoute(hash) !== next || parseDispatchRoute(hash) !== null : closeDetail
    if (write) navigateHash('pushState', null, tabHash(next))
  }, [])
  const shown = mode !== null && !tabsFor(mode).includes(tab) ? 'fleet' : tab
  return [shown, goTab]
}
