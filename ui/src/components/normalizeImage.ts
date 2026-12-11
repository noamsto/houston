// A phone photo arrives as HEIC at full camera resolution: an agent's vision
// reader rejects HEIC and gains nothing past this many pixels on the long edge.
export const MAX_IMAGE_EDGE = 1568

// Under this size a PNG/JPEG already within MAX_IMAGE_EDGE is left as it is:
// re-encoding would only churn bytes without saving anything worth the decode.
const KEEP_BYTES = 1024 * 1024

// GIF and WebP may animate; drawing them on a canvas would flatten the animation.
const PASSTHROUGH = new Set(['image/gif', 'image/webp'])

const EXTENSION: Record<string, string> = { 'image/png': 'png', 'image/jpeg': 'jpg' }

/** Screenshots keep crisp text as PNG; everything else readable becomes JPEG. */
const outputType = (type: string) => (type === 'image/png' ? 'image/png' : 'image/jpeg')

const rename = (name: string, type: string) => {
  const dot = name.lastIndexOf('.')
  const stem = dot > 0 ? name.slice(0, dot) : name
  return `${stem}.${EXTENSION[type] ?? 'jpg'}`
}

// Safari decodes HEIC natively; elsewhere the decode fails and the file goes unchanged.
const decode = (file: File) =>
  typeof createImageBitmap === 'function'
    ? createImageBitmap(file, { imageOrientation: 'from-image' }).catch(() => null)
    : Promise.resolve(null)

// Never rejects: a huge canvas allocation or a memory abort throws, and the callers
// are fire-and-forget, so a throw would become an unhandled rejection that silently
// drops the pick.
const encode = (bitmap: ImageBitmap, width: number, height: number, type: string) =>
  new Promise<Blob | null>((resolve) => {
    try {
      const canvas = document.createElement('canvas')
      canvas.width = width
      canvas.height = height
      const ctx = canvas.getContext('2d')
      if (!ctx) {
        resolve(null)
        return
      }
      // JPEG has no alpha; a transparent source would otherwise come out black.
      if (type === 'image/jpeg') {
        ctx.fillStyle = '#ffffff'
        ctx.fillRect(0, 0, width, height)
      }
      ctx.drawImage(bitmap, 0, 0, width, height)
      canvas.toBlob((blob) => resolve(blob), type, type === 'image/jpeg' ? 0.85 : undefined)
    } catch {
      resolve(null)
    }
  })

/** The image as the agent should get it: readable type, long edge at most MAX_IMAGE_EDGE,
 *  name matching the new type. A file that cannot be decoded comes back unchanged. */
export async function normalizeImage(file: File): Promise<File> {
  if (PASSTHROUGH.has(file.type)) return file
  const bitmap = await decode(file)
  if (!bitmap) return file
  try {
    const longEdge = Math.max(bitmap.width, bitmap.height)
    const scale = longEdge > MAX_IMAGE_EDGE ? MAX_IMAGE_EDGE / longEdge : 1
    const type = outputType(file.type)
    if (scale === 1 && type === file.type && file.size <= KEEP_BYTES) return file
    // A sliver of an image can round its short edge to 0; a 0-height canvas yields
    // no blob and the uncapped original would come back.
    const width = Math.max(1, Math.round(bitmap.width * scale))
    const height = Math.max(1, Math.round(bitmap.height * scale))
    const blob = await encode(bitmap, width, height, type)
    if (!blob) return file
    return new File([blob], rename(file.name, type), { type })
  } finally {
    bitmap.close()
  }
}

/** Normalizes every image among `files`; anything else passes through untouched.
 *  One at a time: decoding a whole phone selection in parallel keeps a full-resolution
 *  bitmap plus a cap-sized canvas alive per file, and iOS Safari kills the tab. */
export async function normalizeImages(files: File[]): Promise<File[]> {
  const out: File[] = []
  for (const file of files) out.push(file.type.startsWith('image/') ? await normalizeImage(file) : file)
  return out
}
