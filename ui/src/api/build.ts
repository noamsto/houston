export interface Build {
  revision: string
  subject?: string
  built?: string
}

/** An unstamped build; the UI never announces it. */
export const DEV_REVISION = 'dev'

export async function fetchBuild(): Promise<Build> {
  const res = await fetch('/api/build', { cache: 'no-store' })
  if (!res.ok) throw new Error(`build: ${res.status}`)
  const body = (await res.json()) as { revision?: unknown; subject?: unknown; built?: unknown }
  if (typeof body.revision !== 'string' || body.revision === '') throw new Error('build: no revision')
  return {
    revision: body.revision,
    subject: typeof body.subject === 'string' && body.subject !== '' ? body.subject : undefined,
    built: typeof body.built === 'string' ? body.built : undefined,
  }
}
