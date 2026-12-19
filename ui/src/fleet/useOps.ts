import { useEffect, useState } from 'react'
import { fetchOps, type Ops, type OpsSection } from '../api/ops'

// The server caches crew's reads for 30 s; quota and the queue move in minutes.
export const OPS_POLL_MS = 60_000

export const OPS_SECTIONS: readonly OpsSection[] = ['usage', 'capacity', 'settings', 'crews', 'policies']

export interface OpsState {
  /** Null until the first section arrives; sections still loading hold their empty value. */
  ops: Ops | null
  /** Sections read at least once, so a view can tell "loading" from "empty". */
  loaded: ReadonlySet<OpsSection>
  /** The first failing section's message, any section. */
  error: string | null
  /** Each section's last failed read; cleared by its next success. */
  errors: Partial<Record<OpsSection, string>>
}

export const EMPTY_OPS: Ops = { generated_at: 0, hosts: [], crews: [], policies: [] }

function merge(base: Ops, section: OpsSection, got: Ops): Ops {
  const next = { ...base, generated_at: Math.max(base.generated_at, got.generated_at) }
  switch (section) {
    case 'usage':
      next.usage = got.usage
      next.usage_error = got.usage_error
      break
    case 'capacity':
      next.capacity = got.capacity
      next.hosts = got.hosts
      next.capacity_error = got.capacity_error
      break
    case 'settings':
      next.settings = got.settings
      next.settings_error = got.settings_error
      break
    case 'crews':
      next.crews = got.crews
      break
    case 'policies':
      next.policies = got.policies
      break
  }
  return next
}

/** Reads each /api/ops section while `active` (its tab is on screen), then
 *  every OPS_POLL_MS, each on its own so a slow one never holds back a fast
 *  one. A failed refresh keeps that section's last data beside the error. */
export function useOps(active: boolean): OpsState {
  const [ops, setOps] = useState<Ops | null>(null)
  const [loaded, setLoaded] = useState<ReadonlySet<OpsSection>>(new Set())
  const [errors, setErrors] = useState<Partial<Record<OpsSection, string>>>({})
  useEffect(() => {
    if (!active) return
    const ctrl = new AbortController()
    const timers = new Map<OpsSection, number>()
    const load = async (section: OpsSection) => {
      try {
        const got = await fetchOps(section, ctrl.signal)
        if (ctrl.signal.aborted) return
        setOps((cur) => merge(cur ?? EMPTY_OPS, section, got))
        setLoaded((cur) => (cur.has(section) ? cur : new Set(cur).add(section)))
        setErrors((cur) => (cur[section] === undefined ? cur : { ...cur, [section]: undefined }))
      } catch (err) {
        if (ctrl.signal.aborted) return
        setErrors((cur) => ({ ...cur, [section]: err instanceof Error ? err.message : String(err) }))
      }
      if (!ctrl.signal.aborted) timers.set(section, window.setTimeout(() => void load(section), OPS_POLL_MS))
    }
    for (const section of OPS_SECTIONS) void load(section)
    return () => {
      ctrl.abort()
      timers.forEach((t) => window.clearTimeout(t))
    }
  }, [active])
  return { ops, loaded, errors, error: Object.values(errors).find((e) => e !== undefined) ?? null }
}
