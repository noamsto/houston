import { Icon } from '../components/icons'
import { mediaURL, type MediaItem } from '../api/media'
import { pickVariant, useOpenMedia, useThemeLight } from './mediaModel'
import { MediaLightbox } from './MediaLightbox'
import './fleet.css'

/** One thumbnail: the theme's raster variant, capped in the stylesheet. */
function MediaThumb({ item, runId, onOpen }: { item: MediaItem; runId: string; onOpen: () => void }) {
  const light = useThemeLight()
  return (
    <button type="button" className="media-thumb" aria-label={`Open ${item.name}`} onClick={onOpen}>
      <img src={mediaURL(runId, item, pickVariant(item, light))} alt={item.name} loading="lazy" decoding="async" draggable={false} />
      {item.kind === 'diagram' && (
        <span className="media-badge" aria-hidden="true"><Icon name="sparkle" size={12} /></span>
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
  const { index: openIndex, stageKey, open, close, openAt } = useOpenMedia(items)
  if (items.length === 0) return null
  return (
    <>
      <div className="media-strip">
        {items.map((item) => (
          <MediaThumb key={item.id} item={item} runId={runId} onOpen={() => open(item.id)} />
        ))}
      </div>
      {openIndex >= 0 && (
        <MediaLightbox
          items={items}
          index={openIndex}
          stageKey={stageKey}
          runId={runId}
          onClose={close}
          onIndex={openAt}
        />
      )}
    </>
  )
}
