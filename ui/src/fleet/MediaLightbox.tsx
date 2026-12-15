import { useCallback, useEffect, useRef, useState } from 'react'
import { mediaURL, type MediaItem } from '../api/media'
import { pickVariant, svgVariant, useThemeLight } from './mediaModel'
import './fleet.css'

// Fit is 1×; past 6× a raster variant is only pixels.
const MIN_SCALE = 1
const MAX_SCALE = 6
const ZOOM_SCALE = 2.5
const TAP_SLOP = 12
const TAP_MS = 300
const SWIPE_PX = 50
const SWIPE_DOWN_PX = 70

interface Gesture {
  // Live pointer positions: a pinch measures both, a pan follows one.
  points: Map<number, { x: number; y: number }>
  startDist: number
  startScale: number
  start: { x: number; y: number } | null
  startOffset: { x: number; y: number }
  swipeFrom: { x: number; y: number } | null
  lastTap: { at: number; x: number; y: number } | null
  // When a pointer pair already zoomed, so the mouse's own dblclick event
  // must not undo the toggle it produced.
  zoomedAt: number
}

function noGesture(): Gesture {
  return {
    points: new Map(),
    startDist: 0,
    startScale: MIN_SCALE,
    start: null,
    startOffset: { x: 0, y: 0 },
    swipeFrom: null,
    lastTap: null,
    zoomedAt: 0,
  }
}

function clampScale(n: number): number {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, n))
}

/**
 * Whether this browser can hand a file to its own sheet. `share` alone is not
 * the answer: some browsers expose it and refuse files, and only `canShare`
 * can say so without the real bytes.
 */
function shareSheetAvailable(): boolean {
  if (typeof navigator.share !== 'function') return false
  if (typeof navigator.canShare !== 'function') return true
  try {
    return navigator.canShare({ files: [new File([], 'probe.png', { type: 'image/png' })] })
  } catch {
    return false
  }
}

/**
 * The file to show. A diagram zooms into its vector when the entry lists one —
 * that is the whole point of the zoom — and everything else, including a
 * diagram without a vector, uses the raster variant the thumbs use.
 */
function variantFor(item: MediaItem, light: boolean): string {
  if (item.kind === 'diagram') {
    const svg = svgVariant(item, light)
    if (svg !== '') return svg
  }
  return pickVariant(item, light)
}

interface StageProps {
  src: string
  alt: string
  /** A swipe left/right, as a step: -1 is previous, +1 is next. */
  onSwipe: (step: number) => void
  onClose: () => void
}

/**
 * One frame's zoom and gestures. It is mounted with a `key` per frame (a
 * followed redraw keeps its key), so a new frame starts at fit rather than at
 * the previous image's zoom — resetting inside the stage instead of an effect
 * that would cascade another render.
 */
function Stage({ src, alt, onSwipe, onClose }: StageProps) {
  const [scale, setScale] = useState(MIN_SCALE)
  const [offset, setOffset] = useState({ x: 0, y: 0 })
  const gesture = useRef<Gesture>(noGesture())

  function zoomTo(next: number): void {
    const clamped = clampScale(next)
    setScale(clamped)
    // Fit is centred, so a pinch that lands back on 1× recentres as well.
    if (clamped === MIN_SCALE) setOffset({ x: 0, y: 0 })
  }

  function toggleZoom(): void {
    if (scale > MIN_SCALE) zoomTo(MIN_SCALE)
    else setScale(ZOOM_SCALE)
  }

  /** Release a capture the stage may hold. A browser ends it on pointerup
   *  itself, and asking again for a pointer it no longer holds throws. */
  function releasePointer(e: React.PointerEvent<HTMLDivElement>): void {
    const el = e.currentTarget
    if (typeof el.hasPointerCapture !== 'function' || !el.hasPointerCapture(e.pointerId)) return
    el.releasePointerCapture(e.pointerId)
  }

  function onPointerDown(e: React.PointerEvent<HTMLDivElement>): void {
    const g = gesture.current
    g.points.set(e.pointerId, { x: e.clientX, y: e.clientY })
    // Capture is an optimisation — it keeps a drag whose finger leaves the stage
    // delivering its moves and its pointerup here — so a browser that refuses it
    // must not cost the pointer its pinch, pan and swipe: the point is recorded
    // first, and only the capture is guarded.
    try {
      e.currentTarget.setPointerCapture?.(e.pointerId)
    } catch {
      // No capture: the gesture still runs from the pointers it sees.
    }
    const points = [...g.points.values()]
    if (points.length === 2) {
      g.startDist = Math.hypot(points[0].x - points[1].x, points[0].y - points[1].y)
      g.startScale = scale
      // A pinch is never a swipe, and never half of a double tap.
      g.swipeFrom = null
      g.lastTap = null
    } else if (points.length === 1) {
      g.start = { x: e.clientX, y: e.clientY }
      g.startOffset = offset
      g.swipeFrom = { x: e.clientX, y: e.clientY }
    }
  }

  function onPointerMove(e: React.PointerEvent<HTMLDivElement>): void {
    const g = gesture.current
    const p = g.points.get(e.pointerId)
    if (!p) return
    p.x = e.clientX
    p.y = e.clientY
    const points = [...g.points.values()]
    if (points.length >= 2) {
      const dist = Math.hypot(points[0].x - points[1].x, points[0].y - points[1].y)
      if (g.startDist > 0) zoomTo(g.startScale * (dist / g.startDist))
      return
    }
    // One pointer pans, and only while zoomed — at fit it is a swipe.
    if (scale <= MIN_SCALE || !g.start) return
    setOffset({
      x: g.startOffset.x + (e.clientX - g.start.x),
      y: g.startOffset.y + (e.clientY - g.start.y),
    })
  }

  function onPointerUp(e: React.PointerEvent<HTMLDivElement>): void {
    releasePointer(e)
    const g = gesture.current
    const wasPinch = g.points.size >= 2
    g.points.delete(e.pointerId)
    const from = g.swipeFrom
    g.swipeFrom = null
    if (wasPinch) {
      // A pinch just ended: the remaining finger pans from where it is now,
      // not from where the pinch started.
      const rest = [...g.points.values()][0]
      g.start = rest ? { ...rest } : null
      g.startOffset = offset
      return
    }
    if (!from) return
    const dx = e.clientX - from.x
    const dy = e.clientY - from.y
    const moved = Math.hypot(dx, dy)
    const now = Date.now()
    const last = g.lastTap
    if (moved < TAP_SLOP && last && now - last.at < TAP_MS && Math.hypot(e.clientX - last.x, e.clientY - last.y) < TAP_SLOP * 2.5) {
      g.lastTap = null
      g.zoomedAt = now
      toggleZoom()
      return
    }
    if (moved < TAP_SLOP) g.lastTap = { at: now, x: e.clientX, y: e.clientY }
    // Zoomed in, a drag looks around the image rather than changing it.
    if (scale > MIN_SCALE) return
    if (Math.abs(dx) > SWIPE_PX && Math.abs(dx) > Math.abs(dy)) {
      onSwipe(dx < 0 ? 1 : -1)
      return
    }
    if (dy > SWIPE_DOWN_PX && dy > Math.abs(dx)) onClose()
  }

  /**
   * The browser took the pointer — a long-press callout, a system gesture, a
   * scroll. Drop that one id and end the gesture where the remaining fingers
   * are; a cancelled pointer is never a tap, a swipe or a close.
   */
  function onPointerCancel(e: React.PointerEvent<HTMLDivElement>): void {
    const g = gesture.current
    g.points.delete(e.pointerId)
    g.swipeFrom = null
    g.startDist = 0
    g.lastTap = null
    const rest = [...g.points.values()][0]
    g.start = rest ? { ...rest } : null
    g.startOffset = offset
  }

  function onDoubleClick(): void {
    // A real mouse double-click already toggled through its pointer pair.
    if (Date.now() - gesture.current.zoomedAt < TAP_MS * 2) return
    toggleZoom()
  }

  return (
    <div
      className="media-stage"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerCancel}
      onDoubleClick={onDoubleClick}
    >
      <img
        className="media-lightbox-image"
        src={src}
        alt={alt}
        draggable={false}
        style={{ transform: `translate(${offset.x}px, ${offset.y}px) scale(${scale})` }}
      />
    </div>
  )
}

interface Props {
  items: MediaItem[]
  index: number
  runId: string
  /** Identifies the stage; a change starts the new frame at fit. Defaults to the item id. */
  stageKey?: string
  onClose: () => void
  onIndex: (index: number) => void
}

/**
 * Full-screen viewer: pinch to zoom, pan while zoomed, swipe to move between a
 * run's media, swipe down or `Esc` to leave. Mounted by the gallery and by the
 * chat strip; both own `items`/`index` so the caller decides what "the rest" is.
 */
export function MediaLightbox({ items, index, runId, stageKey, onClose, onIndex }: Props) {
  const light = useThemeLight()
  const closeRef = useRef<HTMLButtonElement>(null)
  const openerRef = useRef<Element | null>(null)
  // Once a share fails or offers nothing, the download link takes its place:
  // the requirement is share *or* download, and a swallowed error is neither.
  // The latch is the item's id, not a boolean: one reaped upload must not take
  // the share button off every later image in the same viewer.
  const [failedId, setFailedId] = useState<string | null>(null)
  const [bottomInset, setBottomInset] = useState(0)
  const item = items[index]

  const navigate = useCallback(
    (step: number) => {
      const next = index + step
      // Swipes and arrows stop at the ends: the gallery does not wrap.
      if (next < 0 || next >= items.length) return
      onIndex(next)
    },
    [index, items.length, onIndex],
  )

  // Nothing scrolls behind a full-screen viewer, and closing hands focus back
  // to whatever opened it (a thumb), so the keyboard keeps working.
  useEffect(() => {
    openerRef.current = document.activeElement
    const restore = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    closeRef.current?.focus()
    return () => {
      document.body.style.overflow = restore
      if (openerRef.current instanceof HTMLElement) openerRef.current.focus()
    }
  }, [])

  // The phone shell's tab bar stays reachable under the viewer: the viewer
  // stops where the bar starts, and a tap on a tab also closes the viewer (the
  // tab may be the one already shown, which would not unmount it).
  useEffect(() => {
    function measure(): void {
      const bar = document.querySelector('.shell-tabs')
      const top = bar?.getBoundingClientRect().top ?? 0
      setBottomInset(bar && top > 0 ? Math.max(0, window.innerHeight - top) : 0)
    }
    function onTabTap(e: Event): void {
      if (e.target instanceof Element && e.target.closest('.shell-tabs')) onClose()
    }
    measure()
    // The bar can reappear without a window resize (the keyboard closing hides
    // it through a class on the shell), so watch that class and the visual
    // viewport as well.
    const shell = document.querySelector('.shell')
    const watcher = new MutationObserver(measure)
    if (shell) watcher.observe(shell, { attributes: true, attributeFilter: ['class'] })
    window.addEventListener('resize', measure)
    window.visualViewport?.addEventListener('resize', measure)
    document.addEventListener('click', onTabTap, true)
    return () => {
      watcher.disconnect()
      window.removeEventListener('resize', measure)
      window.visualViewport?.removeEventListener('resize', measure)
      document.removeEventListener('click', onTabTap, true)
    }
  }, [onClose])

  // On the window rather than the dialog: the stage is not focusable, and the
  // keys must work wherever focus happens to be inside the viewer.
  useEffect(() => {
    function onKey(e: KeyboardEvent): void {
      if (e.key === 'Escape') {
        e.preventDefault()
        onClose()
      } else if (e.key === 'ArrowLeft') {
        navigate(-1)
      } else if (e.key === 'ArrowRight') {
        navigate(1)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [navigate, onClose])

  if (!item) return null

  const url = mediaURL(runId, item, variantFor(item, light))
  // The share sheet is the phone's own; without one, saving the file is the
  // same gesture done by the browser.
  const canShare = failedId !== item.id && shareSheetAvailable()

  async function share(): Promise<void> {
    try {
      // The sheet takes the bytes, not the URL: a peer's media URL means
      // nothing to whatever device receives the file.
      const res = await fetch(url)
      // A 404 here is a reaped upload or an unreachable peer, and sharing the
      // error text under the image's name would be worse than nothing.
      if (!res.ok) {
        setFailedId(item.id)
        return
      }
      const blob = await res.blob()
      await navigator.share({ files: [new File([blob], item.name, { type: blob.type || 'image/png' })] })
    } catch (err) {
      // Backing out of the sheet is the user's choice, not a failure.
      if (err instanceof DOMException && err.name === 'AbortError') return
      // Anything else (no bytes, a type the sheet refuses) leaves the download.
      setFailedId(item.id)
    }
  }

  return (
    <div
      className="media-lightbox"
      role="dialog"
      aria-modal="true"
      aria-label={item.name}
      style={bottomInset > 0 ? { bottom: bottomInset, height: 'auto', maxHeight: 'none', paddingBottom: 0 } : undefined}
    >
      <div className="media-lightbox-bar">
        <button
          ref={closeRef}
          type="button"
          className="media-lightbox-close"
          aria-label="Close"
          onClick={onClose}
        >
          ×
        </button>
        <span className="media-lightbox-name" dir="auto">
          {item.name}
        </span>
        <span className="media-lightbox-count">
          {index + 1} / {items.length}
        </span>
        {canShare ? (
          <button type="button" className="media-lightbox-share" aria-label="Share" onClick={share}>
            Share
          </button>
        ) : (
          <a className="media-lightbox-share" href={url} download={item.name} aria-label="Download">
            Download
          </a>
        )}
      </div>
      <Stage key={stageKey ?? item.id} src={url} alt={item.name} onSwipe={navigate} onClose={onClose} />
      {items.length > 1 && (
        <>
          <button
            type="button"
            className="media-lightbox-prev"
            aria-label="Previous"
            disabled={index === 0}
            onClick={() => navigate(-1)}
          >
            ‹
          </button>
          <button
            type="button"
            className="media-lightbox-next"
            aria-label="Next"
            disabled={index === items.length - 1}
            onClick={() => navigate(1)}
          >
            ›
          </button>
        </>
      )}
    </div>
  )
}
