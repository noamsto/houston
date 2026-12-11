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
 * One run's media, oldest first. 404 means no media at all (no session, no
 * reader for its engine, no image) — not a failure. A body that is not
 * `{"media":[…]}` is no listing either: several test stubs answer every
 * non-chat URL with `{}`, and a caller must never be handed `undefined`.
 */
export async function fetchMedia(runId: string): Promise<MediaItem[]> {
  const res = await fetch(`/api/runs/${encodeURIComponent(runId)}/media`)
  if (res.status === 404) return []
  if (!res.ok) throw new Error(`fetchMedia: ${res.status} ${await res.text()}`)
  try {
    const body = (await res.json()) as { media?: unknown }
    return Array.isArray(body?.media) ? (body.media as MediaItem[]) : []
  } catch {
    return []
  }
}

/**
 * A variant's URL. `variant` is one the entry lists (`dark`/`light` or their
 * `dark.svg`/`light.svg`); the server maps the name to the file.
 */
export function mediaURL(runId: string, item: MediaItem, variant: string): string {
  return `/api/runs/${encodeURIComponent(runId)}/media/${item.id}/${variant}`
}
