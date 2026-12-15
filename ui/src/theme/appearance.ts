import { useSyncExternalStore } from 'react'

export type Appearance = 'system' | 'light' | 'dark'

export const APPEARANCE_KEY = 'houston.appearance'
const DARK_META = '#0d0d0d'
const LIGHT_META = '#eff1f5'
const SCHEME_QUERY = '(prefers-color-scheme: light)'

function isAppearance(v: unknown): v is Appearance {
  return v === 'system' || v === 'light' || v === 'dark'
}

export function loadAppearance(): Appearance {
  try {
    const v = localStorage.getItem(APPEARANCE_KEY)
    return isAppearance(v) ? v : 'system'
  } catch {
    return 'system'
  }
}

function systemIsLight(): boolean {
  return typeof window.matchMedia === 'function' && window.matchMedia(SCHEME_QUERY).matches
}

export function resolveLight(choice: Appearance): boolean {
  return choice === 'system' ? systemIsLight() : choice === 'light'
}

// Toggles the class every light-aware view already observes, and keeps the
// theme-color meta (the iOS status bar) in step with it.
export function applyAppearance(choice: Appearance): void {
  const light = resolveLight(choice)
  document.documentElement.classList.toggle('light', light)
  document.documentElement.style.colorScheme = light ? 'light' : 'dark'
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', light ? LIGHT_META : DARK_META)
}

let current: Appearance = loadAppearance()
const listeners = new Set<() => void>()

export function getAppearance(): Appearance {
  return current
}

export function setAppearance(choice: Appearance): void {
  current = choice
  try {
    localStorage.setItem(APPEARANCE_KEY, choice)
  } catch {
    // Storage can be unavailable (private mode); the choice still applies for this page.
  }
  applyAppearance(choice)
  listeners.forEach((l) => l())
}

// Applies the stored choice and follows the device while the choice is System.
// Returns a stop function.
export function initAppearance(): () => void {
  current = loadAppearance()
  applyAppearance(current)
  if (typeof window.matchMedia !== 'function') return () => {}
  const mql = window.matchMedia(SCHEME_QUERY)
  const onChange = () => {
    if (current === 'system') applyAppearance('system')
  }
  mql.addEventListener('change', onChange)
  return () => mql.removeEventListener('change', onChange)
}

function subscribe(l: () => void): () => void {
  listeners.add(l)
  return () => listeners.delete(l)
}

export function useAppearance(): [Appearance, (a: Appearance) => void] {
  return [useSyncExternalStore(subscribe, getAppearance), setAppearance]
}
