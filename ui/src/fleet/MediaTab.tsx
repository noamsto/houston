import { useMemo, useState } from 'react'
import type { Run } from '../api/runs'
import { mediaURL } from '../api/media'
import { newestFirst, pickVariant, useThemeLight } from './mediaModel'
import { useRunMedia } from './useRunMedia'
import { MediaLightbox } from './MediaLightbox'
import './fleet.css'

interface MediaTabProps {
  run: Run
}

/**
 * The per-run gallery: every image and diagram the run produced, newest first,
 * with the file's name and the label of what produced it. The viewer is owned
 * here — `RunDetail` only mounts the tab — so the open entry survives a
 * live-listing refetch and the lightbox always pages over the same order the
 * grid shows.
 */
export function MediaTab({ run }: MediaTabProps) {
  const { media, status } = useRunMedia(run)
  const light = useThemeLight()
  const items = useMemo(() => newestFirst(media), [media])
  // The open tile's id, not its index: the listing is live, so a newer entry
  // prepends and every index below it shifts — a stored index would silently
  // swap the viewer onto a different file mid-pinch.
  const [openId, setOpenId] = useState<string | null>(null)
  // Derived from the id, so the viewer follows the same entry through a
  // refetch; -1 means it is not in the current listing (closed, replaced, or
  // a switch to another run).
  const openIndex = openId === null ? -1 : items.findIndex((item) => item.id === openId)
  // An entry the listing dropped takes the viewer with it: a lightbox left
  // mounted over a missing entry would render nothing and still lock the body
  // scroll. Clearing the id here — the render-phase "adjust state when the
  // inputs change" pattern, which re-renders before the DOM is touched — means
  // a later entry reusing the id does not reopen a viewer nobody asked for.
  if (openId !== null && openIndex < 0) setOpenId(null)

  // The error state is for "nothing to show": a failed background refetch of a
  // run whose gallery is already up keeps the tiles (and an open viewer) rather
  // than blanking the tab.
  if (status === 'error' && media.length === 0) {
    return (
      <div className="media-error" role="alert">
        Could not load this run's media.
      </div>
    )
  }
  // A refetch keeps the tiles on screen; only the first listing shows a note,
  // so a turn does not blank the gallery.
  if (items.length === 0) {
    return <div className="media-empty">{status === 'loading' ? 'Loading media…' : 'No media yet.'}</div>
  }

  return (
    <>
      <div className="media-grid">
        {items.map((item) => (
          // Keyed by id, not index: a new listing prepends, and an index key
          // would repaint every tile below it.
          <button
            key={item.id}
            type="button"
            className="media-tile"
            aria-label={item.name}
            onClick={() => setOpenId(item.id)}
          >
            <span className="media-thumb">
              <img
                src={mediaURL(run.id, item, pickVariant(item, light))}
                alt=""
                loading="lazy"
                decoding="async"
              />
              {item.kind === 'diagram' && (
                <span className="media-badge" aria-hidden="true">
                  ✦
                </span>
              )}
            </span>
            <span className="media-tile-name" dir="auto">
              {item.name}
            </span>
            <span className="media-tile-source">{item.source}</span>
          </button>
        ))}
      </div>
      {/* Only while the open entry is in the listing: a viewer mounted over a
          missing entry would render nothing and still lock the body scroll. */}
      {openIndex >= 0 && (
        <MediaLightbox
          items={items}
          index={openIndex}
          runId={run.id}
          onClose={() => setOpenId(null)}
          onIndex={(index) => setOpenId(items[index]?.id ?? null)}
        />
      )}
    </>
  )
}
