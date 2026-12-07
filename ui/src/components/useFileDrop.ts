import { useEffect, useState, type RefObject } from 'react'
import { skippedMessage } from './useStagedImage'

/** Attribute marking the tab body that accepts a drop for the composer inside it. */
export const DROP_ZONE_ATTR = 'data-drop-zone'

const hasFiles = (e: DragEvent) => !!e.dataTransfer && Array.from(e.dataTransfer.types).includes('Files')

/** Stages only images from a drop or paste; returns the error line for anything refused, else null.
 *  `stage` returns how many images the size cap refused. */
export function stageDropped(files: File[], stage: (images: File[]) => number): string | null {
  const images = files.filter((f) => f.type.startsWith('image/'))
  const notImages = files.length - images.length
  const overCap = images.length > 0 ? stage(images) : 0
  if (overCap > 0) return skippedMessage(overCap)
  if (notImages > 0) return `${notImages} file${notImages === 1 ? '' : 's'} skipped — only images can be attached`
  return null
}

/** Files on the clipboard (a pasted screenshot), empty for a plain-text paste. */
export function pastedFiles(e: { clipboardData: DataTransfer | null }): File[] {
  return Array.from(e.clipboardData?.items ?? [])
    .filter((i) => i.kind === 'file')
    .flatMap((i) => i.getAsFile() ?? [])
}

/** Accepts file drags on the tab body around `anchor` (or the anchor itself when no `data-drop-zone`
 *  ancestor exists). Drags without files are left alone. Returns whether a file drag is over the zone. */
export function useFileDrop(anchor: RefObject<HTMLElement | null>, enabled: boolean, onFiles: (files: File[]) => void) {
  const [dragging, setDragging] = useState(false)

  useEffect(() => {
    const zone = anchor.current?.closest<HTMLElement>(`[${DROP_ZONE_ATTR}]`) ?? anchor.current
    if (!zone || !enabled) return
    let depth = 0
    const end = () => {
      depth = 0
      setDragging(false)
    }
    const enter = (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      depth++
      setDragging(true)
    }
    const over = (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy'
    }
    const leave = (e: DragEvent) => {
      if (!hasFiles(e)) return
      depth = Math.max(0, depth - 1)
      if (depth === 0) setDragging(false)
    }
    const drop = (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      end()
      const files = Array.from(e.dataTransfer?.files ?? [])
      if (files.length > 0) onFiles(files)
    }
    const esc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') end()
    }
    zone.addEventListener('dragenter', enter)
    zone.addEventListener('dragover', over)
    zone.addEventListener('dragleave', leave)
    zone.addEventListener('drop', drop)
    window.addEventListener('keydown', esc)
    return () => {
      zone.removeEventListener('dragenter', enter)
      zone.removeEventListener('dragover', over)
      zone.removeEventListener('dragleave', leave)
      zone.removeEventListener('drop', drop)
      window.removeEventListener('keydown', esc)
      end()
    }
  }, [anchor, enabled, onFiles])

  return enabled && dragging
}
