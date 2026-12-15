import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App'
import { initAppearance } from './theme/appearance'
import { startPresence } from './fleet/presence'
import { listenForNotificationTaps } from './fleet/swNavigate'

// Notifications only work from an installed page served over https (or
// loopback), and a registration failure is never fatal: the app runs without a
// service worker, it just cannot receive push. Nothing here throws.
export function registerServiceWorker(): void {
  if (!('serviceWorker' in navigator) || !navigator.serviceWorker) return
  try {
    const registering = navigator.serviceWorker.register('/sw.js', { scope: '/' })
    // A rejected registration (unsecure context, unsupported browser) is a
    // missing capability, not an error to surface.
    void registering.catch(() => {})
  } catch {
    // A synchronous failure must not break the bootstrap.
  }
}

export { startPresence }

initAppearance()

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)

registerServiceWorker()
listenForNotificationTaps()
startPresence()
