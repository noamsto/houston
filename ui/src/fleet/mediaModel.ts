import { useCallback, useEffect, useState } from 'react'
import type { ChatUpdate } from '../api/chat'
import type { MediaItem } from '../api/media'
import type { ChatItem } from './chatModel'

type Raster = 'dark' | 'light'

/**
 * The raster variant to ask for. Dark is the default; an entry that lost the
 * theme's pick (a diagram whose light pair is missing) still renders from the
 * other one.
 */
export function pickVariant(item: MediaItem, light: boolean): Raster {
  const want: Raster = light ? 'light' : 'dark'
  const other: Raster = light ? 'dark' : 'light'
  if (item.variants.includes(want)) return want
  return item.variants.includes(other) ? other : want
}

/**
 * The vector variant of a diagram, or `''`. Only an SVG the entry lists is
 * returned — never the raster as a stand-in — so a caller decides whether the
 * zoomed view has a sharp file to use.
 */
export function svgVariant(item: MediaItem, light: boolean): 'dark.svg' | 'light.svg' | '' {
  const svg = pickVariant(item, light) === 'dark' ? 'dark.svg' : 'light.svg'
  return item.variants.includes(svg) ? svg : ''
}

function isLight(): boolean {
  return document.documentElement.classList.contains('light')
}

/**
 * Whether `<html>` carries the light theme. Observed on the `class` attribute
 * (the `TerminalPane` convention, and where the app toggles it), so a runtime
 * toggle re-renders rather than needing a reload.
 */
export function useThemeLight(): boolean {
  const [light, setLight] = useState(isLight)
  useEffect(() => {
    const observer = new MutationObserver(() => setLight(isLight()))
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })
    return () => observer.disconnect()
  }, [])
  return light
}

function byTs(media: MediaItem[]): MediaItem[] {
  return [...media].sort((a, b) => a.ts - b.ts)
}

/** Newest first — the gallery's order; the listing itself arrives oldest first. */
export function newestFirst(media: MediaItem[]): MediaItem[] {
  return [...media].sort((a, b) => b.ts - a.ts)
}

/**
 * The chat's render order and the timestamps it carries. A `ChatItem` keeps
 * only `seq` (the minimum of its members'), so an item's ts is read off the
 * update with that seq; updates are the only source of ts.
 */
interface Placement {
  items: ChatItem[]
  /** update id → seq; an anchor names an update, not usually an item. */
  seqByUpdate: Map<string, number>
  /** item index → ts of the update with that item's seq. */
  ts: number[]
  dated: boolean
}

function placementOf(items: ChatItem[], updates: ChatUpdate[]): Placement {
  const seqByUpdate = new Map<string, number>()
  const tsBySeq = new Map<number, number>()
  for (const u of updates) {
    seqByUpdate.set(u.id, u.seq)
    tsBySeq.set(u.seq, u.ts)
  }
  // buildItems already yields stream order; sort anyway, so "greatest seq ≤
  // the anchor's" is the item that contains that update.
  const ordered = [...items].sort((a, b) => a.seq - b.seq)
  return { items: ordered, seqByUpdate, ts: ordered.map((it) => tsBySeq.get(it.seq) ?? 0), dated: updates.length > 0 }
}

/** Index of the item containing `anchor`, or -1 when no item reaches it. */
function anchoredIndex(p: Placement, anchor: string): number {
  const seq = p.seqByUpdate.get(anchor)
  if (seq === undefined) return -1
  let found = -1
  for (let i = 0; i < p.items.length; i++) if (p.items[i].seq <= seq) found = i
  return found
}

/**
 * Index of the item `ts` renders after. The last item whose update precedes
 * `ts`; an entry older than the first item — or level with it — anchors on
 * that first item, since the loaded window can start mid-history and a
 * manifest ts can precede the run's transcript clock. -1 only when the items
 * cannot be dated or there are none.
 */
function tsIndex(p: Placement, ts: number): number {
  if (!p.dated || p.items.length === 0) return -1
  let found = -1
  for (let i = 0; i < p.items.length; i++) if (p.ts[i] < ts) found = i
  return found < 0 ? 0 : found
}

/** Index of the item `entry` renders after, or -1 for "after the last item". */
function placement(p: Placement, entry: MediaItem): number {
  if (entry.anchor !== undefined) {
    const i = anchoredIndex(p, entry.anchor)
    if (i >= 0) return i
  }
  return tsIndex(p, entry.ts)
}

/**
 * Media strips keyed by the `ChatItem.id` they render after.
 *
 * An entry's `anchor` is a `chat.Update.id`, which usually is not a
 * `ChatItem.id` (a collapsed tool row keeps only its first call's id), so the
 * anchor is resolved to a seq and then to the item with the greatest seq not
 * past it. An entry with no anchor — a manifest diagram — follows the last item
 * whose update ts precedes its own, and one older than (or level with) the
 * first item follows that first item rather than disappearing from the
 * thread. One newer than every item is placed on the last item here and then
 * dropped by `trailingMedia`'s caller, which renders it after the thread.
 */
export function mediaForItem(items: ChatItem[], updates: ChatUpdate[], media: MediaItem[]): Map<string, MediaItem[]> {
  const p = placementOf(items, updates)
  const strips = new Map<string, MediaItem[]>()
  for (const entry of byTs(media)) {
    const i = placement(p, entry)
    if (i < 0) continue
    const id = p.items[i].id
    const strip = strips.get(id)
    if (strip) strip.push(entry)
    else strips.set(id, [entry])
  }
  return strips
}

/**
 * The media that renders after the last chat item: entries newer than every
 * item, and all of them when there are no items — the ordinary manifest
 * diagram, which has no transcript anchor to sit in the thread.
 *
 * `updates` is optional because a `ChatItem` carries no ts of its own: given
 * them, "newer" is exact; without them nothing can be dated, so an unanchored
 * entry is the only one that cannot be placed inline and is taken as trailing.
 * An anchored entry is never trailing: its anchor is inside the thread, so
 * `mediaForItem` already holds it (a newer-than-everything unanchored entry
 * lands after the last item there too — the caller renders one of the two).
 */
export function trailingMedia(items: ChatItem[], media: MediaItem[], updates: ChatUpdate[] = []): MediaItem[] {
  const sorted = byTs(media)
  if (items.length === 0) return sorted
  const unanchored = sorted.filter((entry) => entry.anchor === undefined)
  if (updates.length === 0) return unanchored
  const newest = placementOf(items, updates).ts.reduce((max, ts) => Math.max(max, ts), 0)
  return unanchored.filter((entry) => entry.ts > newest)
}

/**
 * What makes two entries the same thing to look at. A diagram a tool redraws
 * is rewritten under a content-hashed file — a new `id` each time — but keeps
 * its `name`, so the name is its identity; any other entry is its own id.
 */
export function logicalKey(item: MediaItem): string {
  return item.kind === 'diagram' ? `diagram:${item.name}` : `id:${item.id}`
}

function newestWithKey(items: MediaItem[], key: string): MediaItem | undefined {
  let best: MediaItem | undefined
  for (const item of items) {
    if (logicalKey(item) !== key) continue
    // The id breaks a ts tie, so every list order agrees on the newest.
    if (!best || item.ts > best.ts || (item.ts === best.ts && item.id > best.id)) best = item
  }
  return best
}

interface Open {
  id: string
  key: string
  /** Opened on the newest version of its diagram, so a redraw replaces it. */
  follow: boolean
  /** The id the viewer opened on; a followed redraw keeps it, so the stage stays. */
  stageKey: string
}

export interface OpenMedia {
  /** Index of the open entry in `items`, or -1 when closed. */
  index: number
  /** Changes whenever the viewer lands on another item, not on a followed redraw. */
  stageKey: string
  open: (id: string) => void
  close: () => void
  /** Open the entry at `index` of `items` (a swipe). */
  openAt: (index: number) => void
}

/**
 * The viewer's open entry, held by id so a live listing's reordering never
 * moves it onto another file. When the open entry is the newest version of a
 * redrawn diagram, the viewer follows the redraw to the new id (the lightbox
 * keeps its stage, so zoom and pan survive); an entry the listing dropped
 * closes the viewer.
 */
export function useOpenMedia(items: MediaItem[]): OpenMedia {
  const [current, setCurrent] = useState<Open | null>(null)
  let index = -1
  if (current) {
    index = items.findIndex((item) => item.id === current.id)
    const newest = current.follow ? newestWithKey(items, current.key) : undefined
    if (newest && newest.id !== current.id) {
      // Render-phase adjustment, so the swap lands in one pass.
      setCurrent({ ...current, id: newest.id })
      index = items.findIndex((item) => item.id === newest.id)
    } else if (index < 0) {
      setCurrent(null)
    }
  }
  const openItem = useCallback(
    (item: MediaItem | undefined) => {
      if (!item) return setCurrent(null)
      const key = logicalKey(item)
      setCurrent({ id: item.id, key, follow: newestWithKey(items, key)?.id === item.id, stageKey: item.id })
    },
    [items],
  )
  const open = useCallback((id: string) => openItem(items.find((item) => item.id === id)), [items, openItem])
  const close = useCallback(() => setCurrent(null), [])
  const openAt = useCallback((i: number) => openItem(items[i]), [items, openItem])
  return { index, stageKey: current?.stageKey ?? '', open, close, openAt }
}
