import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { AppearanceControl } from '../fleet/AppearanceControl'
import { APPEARANCE_KEY, getAppearance, initAppearance, loadAppearance, setAppearance } from './appearance'

let systemLight = false
let listeners: Array<() => void> = []

function stubMatchMedia() {
  window.matchMedia = ((query: string) => ({
    matches: systemLight,
    media: query,
    addEventListener: (_: string, l: () => void) => listeners.push(l),
    removeEventListener: (_: string, l: () => void) => {
      listeners = listeners.filter((x) => x !== l)
    },
  })) as unknown as typeof window.matchMedia
}

const isLight = () => document.documentElement.classList.contains('light')
const themeColor = () => document.querySelector('meta[name="theme-color"]')?.getAttribute('content')

let stop = () => {}
beforeEach(() => {
  localStorage.clear()
  document.head.innerHTML = '<meta name="theme-color" content="#0d0d0d">'
  document.documentElement.className = ''
  systemLight = false
  listeners = []
  stubMatchMedia()
})
afterEach(() => {
  stop()
  cleanup()
})

describe('appearance', () => {
  it('defaults to System and follows a dark device', () => {
    stop = initAppearance()
    expect(getAppearance()).toBe('system')
    expect(isLight()).toBe(false)
    expect(themeColor()).toBe('#0d0d0d')
  })

  it('System on a light device is light, with a matching theme-color', () => {
    systemLight = true
    stop = initAppearance()
    expect(isLight()).toBe(true)
    expect(themeColor()).not.toBe('#0d0d0d')
  })

  it('applies a persisted choice over the device setting', () => {
    localStorage.setItem(APPEARANCE_KEY, 'dark')
    systemLight = true
    stop = initAppearance()
    expect(getAppearance()).toBe('dark')
    expect(isLight()).toBe(false)
  })

  it('ignores a corrupt stored value', () => {
    localStorage.setItem(APPEARANCE_KEY, 'purple')
    expect(loadAppearance()).toBe('system')
  })

  it('persists a choice and applies it', () => {
    stop = initAppearance()
    act(() => setAppearance('light'))
    expect(localStorage.getItem(APPEARANCE_KEY)).toBe('light')
    expect(isLight()).toBe(true)
  })

  it('applies a device change live while on System, and not otherwise', () => {
    stop = initAppearance()
    systemLight = true
    act(() => listeners.forEach((l) => l()))
    expect(isLight()).toBe(true)
    expect(themeColor()).not.toBe('#0d0d0d')

    act(() => setAppearance('dark'))
    systemLight = false
    act(() => setAppearance('system'))
    systemLight = true
    act(() => setAppearance('dark'))
    act(() => listeners.forEach((l) => l()))
    expect(isLight()).toBe(false)
  })
})

describe('AppearanceControl', () => {
  it('shows the current choice and switches it', () => {
    stop = initAppearance()
    render(<AppearanceControl />)
    expect(screen.getByRole('button', { name: 'System' }).getAttribute('aria-pressed')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: 'Light' }))
    expect(screen.getByRole('button', { name: 'Light' }).getAttribute('aria-pressed')).toBe('true')
    expect(isLight()).toBe(true)
    expect(localStorage.getItem(APPEARANCE_KEY)).toBe('light')
  })
})
