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
 * here — `RunDetail` only mounts the tab — so the open index survives a
 * live-listing refetch and the lightbox always pages over the same order the
 * grid shows.
 */
export function MediaTab({ run }: MediaTabProps) {
  const { media, status } = useRunMedia(run)
  const light = useThemeLight()
  const items = useMemo(() => newestFirst(media), [media])
  // The open tile's index, or null while the viewer is closed.
  const [open, setOpen] = useState<number | null>(null)

  if (status === 'error') {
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
        {items.map((item, index) => (
          // Keyed by id, not index: a new listing prepends, and an index key
          // would repaint every tile below it.
          <button
            key={item.id}
            type="button"
            className="media-tile"
            aria-label={item.name}
            onClick={() => setOpen(index)}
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
      {open !== null && (
        <MediaLightbox
          items={items}
          index={open}
          runId={run.id}
          onClose={() => setOpen(null)}
          onIndex={setOpen}
        />
      )}
    </>
  )
}
