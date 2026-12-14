import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { routeNotificationTap } from './swNavigate'

beforeEach(() => {
  window.history.replaceState(null, '', '/#/fleet/run-a/chat')
})

afterEach(() => {
  window.history.replaceState(null, '', '/')
})

describe('routeNotificationTap', () => {
  it('opens the tapped run in place', () => {
    routeNotificationTap({ type: 'houston-navigate', url: '/#/fleet/run-b/chat' })
    expect(window.location.hash).toBe('#/fleet/run-b/chat')
    expect(window.history.length).toBeGreaterThan(1)
  })

  it('ignores other messages, foreign origins and the current hash', () => {
    routeNotificationTap({ type: 'other', url: '/#/fleet/run-b/chat' })
    routeNotificationTap({ type: 'houston-navigate', url: 'https://evil.example/#/fleet/run-b/chat' })
    routeNotificationTap({ type: 'houston-navigate', url: '/#/fleet/run-a/chat' })
    routeNotificationTap(null)
    expect(window.location.hash).toBe('#/fleet/run-a/chat')
  })
})
