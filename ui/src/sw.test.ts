// @vitest-environment node
import { readFileSync } from 'node:fs'
import { describe, expect, it, vi } from 'vitest'

const source = readFileSync(new URL('../public/sw.js', import.meta.url), 'utf8')

type Handler = (event: unknown) => void

function load(windows: { url: string; focus: () => Promise<unknown>; postMessage: (m: unknown) => void }[]) {
  const handlers: Record<string, Handler> = {}
  const openWindow = vi.fn(() => Promise.resolve(null))
  const self = {
    addEventListener: (name: string, h: Handler) => {
      handlers[name] = h
    },
    clients: { matchAll: () => Promise.resolve(windows), openWindow, claim: () => Promise.resolve() },
    registration: { showNotification: vi.fn() },
    skipWaiting: vi.fn(),
  }
  new Function('self', source)(self)
  return { handlers, openWindow }
}

async function tap(handlers: Record<string, Handler>, url: string) {
  let work: Promise<unknown> = Promise.resolve()
  handlers.notificationclick({
    notification: { close: () => {}, data: { url } },
    waitUntil: (p: Promise<unknown>) => {
      work = p
    },
  })
  await work
}

describe('sw notificationclick', () => {
  it('focuses an open window on another url and posts a navigate message', async () => {
    const win = { url: 'https://h/#/fleet/run-a/chat', focus: vi.fn(() => Promise.resolve(null)), postMessage: vi.fn() }
    const { handlers, openWindow } = load([win])
    await tap(handlers, '/#/fleet/run-b/chat')
    expect(win.focus).toHaveBeenCalled()
    expect(win.postMessage).toHaveBeenCalledWith({ type: 'houston-navigate', url: '/#/fleet/run-b/chat' })
    expect(openWindow).not.toHaveBeenCalled()
  })

  it('opens a window only when none exists', async () => {
    const { handlers, openWindow } = load([])
    await tap(handlers, '/#/fleet/run-b/chat')
    expect(openWindow).toHaveBeenCalledWith('/#/fleet/run-b/chat')
  })
})
