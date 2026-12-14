import { navigateHash, parseDetailRoute } from './routes'
import { openRun } from './nav'

/**
 * The service worker posts `{type: 'houston-navigate', url}` when a notification
 * is tapped while a window is open. Routing here, instead of opening a new
 * page, keeps the page load alive: iOS keeps the microphone grant per load.
 */
export function routeNotificationTap(data: unknown): void {
  if (!data || typeof data !== 'object') return
  const { type, url } = data as { type?: unknown; url?: unknown }
  if (type !== 'houston-navigate' || typeof url !== 'string') return
  let hash: string
  try {
    const target = new URL(url, window.location.origin)
    if (target.origin !== window.location.origin) return
    hash = target.hash
  } catch {
    return
  }
  if (!hash || hash === window.location.hash) return
  const detail = parseDetailRoute(hash)
  if (detail) {
    openRun(detail.id, detail.tab)
    return
  }
  navigateHash('pushState', null, hash)
}

export function listenForNotificationTaps(): void {
  const sw = typeof navigator === 'undefined' ? undefined : navigator.serviceWorker
  if (!sw || typeof sw.addEventListener !== 'function') return
  sw.addEventListener('message', (e: MessageEvent) => routeNotificationTap(e.data))
}
