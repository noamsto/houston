import { useState } from 'react'
import { mediaURL, type MediaItem } from '../api/media'
import { pickVariant, useThemeLight } from './mediaModel'
import { MediaLightbox } from './MediaLightbox'
import './fleet.css'

/** One thumbnail: the theme's raster variant, capped in the stylesheet. */
function MediaThumb({ item, runId, onOpen }: { item: MediaItem; runId: string; onOpen: () => void }) {
  const light = useThemeLight()
  return (
    <button type="button" className="media-thumb" aria-label={`Open ${item.name}`} onClick={onOpen}>
      <img src={mediaURL(runId, item, pickVariant(item, light))} alt={item.name} loading="lazy" decoding="async" draggable={false} />
      {item.kind === 'diagram' && (
        <span className="media-badge" aria-hidden="true">✦</span>
      )}
    </button>
  )
}

/**
 * The thumbnails a run's media puts after a chat row. The strip owns the
 * viewer's open item, so a chat row (and `ChatTab`) needs no state of its own
 * to show a full-screen image.
 */
export function MediaStrip({ items, runId }: { items: MediaItem[]; runId: string }) {
  // The open item's id, not its index: a live refetch rebuilds (and reorders)
  // this list, and an index would silently swap the file under the viewer or
  // point past the end.
  const [openId, setOpenId] = useState<string | null>(null)
  // A reaped entry leaves nothing to show, so the viewer closes with it — and
  // the id is dropped before the empty check, or a strip that empties and later
  // refills with the same entry would remount the viewer with no tap.
  const openIndex = openId === null ? -1 : items.findIndex((item) => item.id === openId)
  if (openId !== null && openIndex < 0) setOpenId(null)
  if (items.length === 0) return null
  return (
    <>
      <div className="media-strip">
        {items.map((item) => (
          <MediaThumb key={item.id} item={item} runId={runId} onOpen={() => setOpenId(item.id)} />
        ))}
      </div>
      {openIndex >= 0 && (
        <MediaLightbox
          items={items}
          index={openIndex}
          runId={runId}
          onClose={() => setOpenId(null)}
          onIndex={(index) => setOpenId(items[index]?.id ?? null)}
        />
      )}
    </>
  )
}
