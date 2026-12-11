// Mirror of media.Entry (Go, package media): one image or diagram a run has
// produced. The listing carries no URL, so the client composes one from the run
// id it already holds — the `peer-NAME.` id when the run came from a peer's
// Fleet, which is forwarded back to that peer.
export interface MediaItem {
  id: string
  name: string
  kind: 'diagram' | 'image'
  source: string
  ts: number
  anchor?: string
  variants: string[]
}

/**
 * One entry, or null for a row that is not one. A peer houston on another
 * version can answer with rows of another shape; dropping the bad one keeps the
 * rest of the gallery rendering, whereas trusting it would make `pickVariant`'s
 * `variants.includes` throw inside render.
 */
function toMediaItem(value: unknown): MediaItem | null {
  if (typeof value !== 'object' || value === null) return null
  const row = value as Record<string, unknown>
  if (typeof row.id !== 'string' || row.id === '') return null
  if (!Array.isArray(row.variants)) return null
  return {
    id: row.id,
    // A missing field is filled rather than rejected: the id and the variants
    // are what the client builds a URL from.
    name: typeof row.name === 'string' ? row.name : row.id,
    kind: row.kind === 'diagram' ? 'diagram' : 'image',
    source: typeof row.source === 'string' ? row.source : '',
    ts: typeof row.ts === 'number' && Number.isFinite(row.ts) ? row.ts : 0,
    anchor: typeof row.anchor === 'string' ? row.anchor : undefined,
    variants: row.variants.filter((v): v is string => typeof v === 'string'),
  }
}

/**
 * One run's media, oldest first. 404 means no media at all (no session, no
 * reader for its engine, no image) — not a failure. A body that is not
 * `{"media":[…]}` is no listing either: several test stubs answer every
 * non-chat URL with `{}`, and a caller must never be handed `undefined`.
 *
 * A non-empty array that drops every row is a failure, not an empty run: a peer
 * whose listing shape changed wholesale would otherwise be indistinguishable
 * from a run with no media, and the gallery would say "no media" instead of
 * showing its error state.
 */
export async function fetchMedia(runId: string): Promise<MediaItem[]> {
  const res = await fetch(`/api/runs/${encodeURIComponent(runId)}/media`)
  if (res.status === 404) return []
  if (!res.ok) throw new Error(`fetchMedia: ${res.status} ${await res.text()}`)
  let body: { media?: unknown }
  try {
    body = (await res.json()) as { media?: unknown }
  } catch {
    return []
  }
  if (!Array.isArray(body?.media)) return []
  const items = body.media.map(toMediaItem).filter((item): item is MediaItem => item !== null)
  if (items.length === 0 && body.media.length > 0) {
    throw new Error(`fetchMedia: ${body.media.length} rows, none usable`)
  }
  return items
}

/**
 * A variant's URL. `variant` is one the entry lists (`dark`/`light` or their
 * `dark.svg`/`light.svg`); the server maps the name to the file.
 */
export function mediaURL(runId: string, item: MediaItem, variant: string): string {
  return `/api/runs/${encodeURIComponent(runId)}/media/${item.id}/${variant}`
}
