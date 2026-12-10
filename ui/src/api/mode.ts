export type Mode = 'dispatcher' | 'tmux'

const FALLBACK_NAME = 'Super'

let superName: string | null = null
const listeners = new Set<() => void>()

export function superAgentName(): string {
  return superName ?? FALLBACK_NAME
}

export function subscribeSuperAgentName(fn: () => void): () => void {
  listeners.add(fn)
  return () => {
    listeners.delete(fn)
  }
}

export function setSuperAgentNameForTest(name: string | null): void {
  setSuperName(name)
}

function setSuperName(name: string | null) {
  if (name === superName) return
  superName = name
  for (const fn of listeners) fn()
}

export async function fetchMode(): Promise<Mode> {
  const res = await fetch('/api/mode')
  if (!res.ok) throw new Error(`mode: ${res.status}`)
  const body = (await res.json()) as { mode?: unknown; super_name?: unknown }
  if (body.mode !== 'dispatcher' && body.mode !== 'tmux') throw new Error('mode: unknown value')
  if (typeof body.super_name === 'string' && body.super_name !== '') setSuperName(body.super_name)
  return body.mode
}
