import { useEffect, useState, type RefObject } from 'react'
import { skippedMessage } from './useStagedImage'

/** Attribute marking the tab body that accepts a drop for the composer inside it. */
export const DROP_ZONE_ATTR = 'data-drop-zone'

const hasFiles = (e: DragEvent) => !!e.dataTransfer && Array.from(e.dataTransfer.types).includes('Files')

/** Stages only images from a drop or paste; returns the error line for anything refused, else null.
 *  `stage` returns how many images the size cap refused. */
export async function stageDropped(
  files: File[],
  stage: (images: File[]) => number | Promise<number>,
): Promise<string | null> {
  const images = files.filter((f) => f.type.startsWith('image/'))
  const notImages = files.length - images.length
  const overCap = images.length > 0 ? await stage(images) : 0
  const parts = [
    overCap > 0 ? skippedMessage(overCap) : '',
    notImages > 0 ? `${notImages} file${notImages === 1 ? '' : 's'} skipped — only images can be attached` : '',
  ].filter(Boolean)
  return parts.length > 0 ? parts.join('; ') : null
}

/** Images on the clipboard (a pasted screenshot). Empty for a plain-text paste, and when text rides
 *  along (a Word or Excel copy carries a picture of itself) so the text still pastes. */
export function pastedFiles(e: { clipboardData: DataTransfer | null }): File[] {
  const data = e.clipboardData
  if (!data || Array.from(data.types ?? []).includes('text/plain')) return []
  return Array.from(data.items ?? [])
    .filter((i) => i.kind === 'file' && i.type.startsWith('image/'))
    .flatMap((i) => i.getAsFile() ?? [])
}

/** Accepts file drags on the tab body around `anchor` (or the anchor itself when no `data-drop-zone`
 *  ancestor exists). Drags without files are left alone. */
export function useFileDrop(anchor: RefObject<HTMLElement | null>, enabled: boolean, onFiles: (files: File[]) => void) {
  const [dragging, setDragging] = useState(false)

  useEffect(() => {
    const zone = anchor.current?.closest<HTMLElement>(`[${DROP_ZONE_ATTR}]`) ?? anchor.current
    if (!zone) return
    // dragover repeats while a drag is over the zone; the timer ends the overlay once it stops,
    // which also covers a drag cancelled or leaving the window, where no leave event is reliable.
    let timer: ReturnType<typeof setTimeout> | undefined
    const end = () => {
      clearTimeout(timer)
      setDragging(false)
    }
    const over = (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      if (!enabled) {
        if (e.dataTransfer) e.dataTransfer.dropEffect = 'none'
        return
      }
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy'
      setDragging(true)
      clearTimeout(timer)
      timer = setTimeout(end, 600)
    }
    const drop = (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      end()
      const files = Array.from(e.dataTransfer?.files ?? [])
      if (enabled && files.length > 0) onFiles(files)
    }
    const esc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') end()
    }
    zone.addEventListener('dragover', over)
    zone.addEventListener('drop', drop)
    window.addEventListener('keydown', esc)
    window.addEventListener('drop', end)
    window.addEventListener('dragend', end)
    return () => {
      zone.removeEventListener('dragover', over)
      zone.removeEventListener('drop', drop)
      window.removeEventListener('keydown', esc)
      window.removeEventListener('drop', end)
      window.removeEventListener('dragend', end)
      end()
    }
  }, [anchor, enabled, onFiles])

  return enabled && dragging
}
