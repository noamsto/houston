import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook } from '@testing-library/react'
import { MAX_IMAGE_EDGE, normalizeImage, normalizeImages } from './normalizeImage'
import { useStagedImage } from './useStagedImage'

// happy-dom has no image decode and only a stub canvas, so the browser primitives the
// normalizer leans on are defined here and put back afterwards.
const saved = new Map<object, Map<string, PropertyDescriptor | undefined>>()

const stub = (target: object, key: string, value: unknown) => {
  let keys = saved.get(target)
  if (!keys) {
    keys = new Map()
    saved.set(target, keys)
  }
  if (!keys.has(key)) keys.set(key, Object.getOwnPropertyDescriptor(target, key))
  Object.defineProperty(target, key, { value, configurable: true, writable: true })
}

const CANVAS_BYTES = 'encoded-by-the-canvas'

let drawImage: (...args: unknown[]) => void
let createImageBitmap: ReturnType<typeof vi.fn>
// The canvases that reached `toBlob`, so a test can assert the dimensions actually produced.
let encodedCanvases: HTMLCanvasElement[]

const bitmapOf = (width: number, height: number) =>
  ({ width, height, close: vi.fn() }) as unknown as ImageBitmap

const stubBrowser = () => {
  drawImage = vi.fn() as (...args: unknown[]) => void
  encodedCanvases = []
  const ctx = {
    fillStyle: '',
    fillRect: vi.fn(),
    drawImage: (...args: unknown[]) => drawImage(...args),
  }
  stub(HTMLCanvasElement.prototype, 'getContext', () => ctx as unknown as CanvasRenderingContext2D)
  stub(HTMLCanvasElement.prototype, 'toBlob', function (this: HTMLCanvasElement, cb: (blob: Blob | null) => void, type?: string) {
    encodedCanvases.push(this)
    cb(new Blob([CANVAS_BYTES], { type: type ?? 'image/png' }))
  })
  createImageBitmap = vi.fn()
  stub(globalThis, 'createImageBitmap', createImageBitmap)
}

const bytesOf = async (file: File) =>
  Array.from(new Uint8Array(await file.arrayBuffer())).join(',')

const png = (name: string) => new File(['x'], name, { type: 'image/png' })

beforeEach(() => {
  stubBrowser()
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  for (const [target, keys] of saved) {
    for (const [key, descriptor] of keys) {
      if (descriptor) Object.defineProperty(target, key, descriptor)
      else delete (target as Record<string, unknown>)[key]
    }
  }
  saved.clear()
})

describe('normalizeImage', () => {
  it('turns a full-resolution HEIC into a downscaled JPEG', async () => {
    const heic = new File(['heic-original-bytes'], 'IMG_1234.HEIC', { type: 'image/heic' })
    const bitmap = bitmapOf(4000, 3000)
    createImageBitmap.mockResolvedValue(bitmap)

    const out = await normalizeImage(heic)

    expect(out.type).toBe('image/jpeg')
    expect(out.name).toBe('IMG_1234.jpg')
    expect(out).not.toBe(heic)
    expect(await bytesOf(out)).not.toBe(await bytesOf(heic))
    expect(drawImage).toHaveBeenCalledWith(bitmap, 0, 0, MAX_IMAGE_EDGE, 1176)
    expect(bitmap.close).toHaveBeenCalled()
  })

  it('downscales a large JPEG to the long-edge cap', async () => {
    const jpeg = new File(['jpeg-bytes'], 'photo.JPG', { type: 'image/jpeg' })
    const bitmap = bitmapOf(4000, 3000)
    createImageBitmap.mockResolvedValue(bitmap)

    const out = await normalizeImage(jpeg)

    expect(out.name).toBe('photo.jpg')
    expect(drawImage).toHaveBeenCalledWith(bitmap, 0, 0, 1568, 1176)
  })

  it('encodes a canvas of the capped dimensions, not just drawImage arguments', async () => {
    const jpeg = new File(['jpeg-bytes'], 'photo.JPG', { type: 'image/jpeg' })
    createImageBitmap.mockResolvedValue(bitmapOf(4000, 3000))

    await normalizeImage(jpeg)

    expect(encodedCanvases).toHaveLength(1)
    expect(encodedCanvases[0].width).toBe(1568)
    expect(encodedCanvases[0].height).toBe(1176)
  })

  it('never encodes a zero-height canvas for a long strip', async () => {
    const strip = new File(['strip-bytes'], 'strip.png', { type: 'image/png' })
    createImageBitmap.mockResolvedValue(bitmapOf(10000, 1))

    const out = await normalizeImage(strip)

    expect(out).not.toBe(strip)
    expect(encodedCanvases).toHaveLength(1)
    expect(encodedCanvases[0].width).toBe(1568)
    expect(encodedCanvases[0].height).toBeGreaterThanOrEqual(1)
  })

  it('returns the original instead of rejecting when the canvas throws', async () => {
    stub(HTMLCanvasElement.prototype, 'toBlob', () => {
      throw new Error('memory abort')
    })
    const heic = new File(['heic'], 'IMG_1234.HEIC', { type: 'image/heic' })
    const bitmap = bitmapOf(4000, 3000)
    createImageBitmap.mockResolvedValue(bitmap)

    expect(await normalizeImage(heic)).toBe(heic)
    expect(bitmap.close).toHaveBeenCalled()
  })

  it('leaves a small PNG already within the cap alone', async () => {
    const small = png('shot.png')
    createImageBitmap.mockResolvedValue(bitmapOf(100, 100))

    expect(await normalizeImage(small)).toBe(small)
  })

  it('leaves GIF and WebP alone without decoding them', async () => {
    const gif = new File(['gif'], 'loop.gif', { type: 'image/gif' })
    const webp = new File(['webp'], 'loop.webp', { type: 'image/webp' })

    expect(await normalizeImage(gif)).toBe(gif)
    expect(await normalizeImage(webp)).toBe(webp)
    expect(createImageBitmap).not.toHaveBeenCalled()
  })

  it('leaves an undecodable file unchanged', async () => {
    const heic = new File(['heic'], 'IMG_1234.HEIC', { type: 'image/heic' })
    createImageBitmap.mockRejectedValue(new Error('no decoder'))

    expect(await normalizeImage(heic)).toBe(heic)
    expect(drawImage).not.toHaveBeenCalled()
  })
})

describe('normalizeImages', () => {
  it('leaves a non-image untouched', async () => {
    const pdf = new File(['%PDF'], 'doc.pdf', { type: 'application/pdf' })
    const out = await normalizeImages([pdf])

    expect(out).toEqual([pdf])
    expect(out[0]).toBe(pdf)
    expect(createImageBitmap).not.toHaveBeenCalled()
  })
})

describe('useStagedImage stageFiles', () => {
  let added: string[]

  beforeEach(() => {
    let n = 0
    added = (['createObjectURL', 'revokeObjectURL'] as const).filter((name) => typeof URL[name] !== 'function')
    for (const name of added) stub(URL, name, () => '')
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => `blob:preview-${++n}`)
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  })

  afterEach(() => {
    for (const name of added) delete (URL as unknown as Record<string, unknown>)[name]
  })

  it('stages the normalized image, not the HEIC it came from', async () => {
    const heic = new File(['heic-original-bytes'], 'IMG_1234.HEIC', { type: 'image/heic' })
    createImageBitmap.mockResolvedValue(bitmapOf(4000, 3000))
    const { result } = renderHook(() => useStagedImage())

    let skipped = -1
    await act(async () => {
      skipped = await result.current.stageFiles([heic])
    })

    expect(skipped).toBe(0)
    expect(result.current.staged).toHaveLength(1)
    expect(result.current.staged[0].file.type).toBe('image/jpeg')
    expect(result.current.staged[0].file.name).toBe('IMG_1234.jpg')
  })

  it('counts the converted bytes: a 40 MiB HEIC that becomes a small JPEG is staged', async () => {
    const heic = new File(['heic-original-bytes'], 'IMG_1234.HEIC', { type: 'image/heic' })
    // The pick's own size is over the composer cap; only the converted bytes matter.
    Object.defineProperty(heic, 'size', { value: 40 * 1024 * 1024 })
    createImageBitmap.mockResolvedValue(bitmapOf(4000, 3000))
    const { result } = renderHook(() => useStagedImage())

    let skipped = -1
    await act(async () => {
      skipped = await result.current.stageFiles([heic])
    })

    expect(skipped).toBe(0)
    expect(result.current.staged).toHaveLength(1)
    expect(result.current.staged[0].file.type).toBe('image/jpeg')
    expect(result.current.staged[0].file.size).toBeLessThan(36 * 1024 * 1024)
  })
})
