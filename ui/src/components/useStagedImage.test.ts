import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { MAX_STAGED_BYTES, readBase64, skippedMessage, useStagedImage, type StageLimits } from './useStagedImage'

const png = (name: string) => new File(['x'], name, { type: 'image/png' })
// A File whose reported size is what the cap check reads, without allocating it.
const sized = (name: string, size: number) => {
  const f = png(name)
  Object.defineProperty(f, 'size', { value: size })
  return f
}

type UrlFn = 'createObjectURL' | 'revokeObjectURL'
const urlFns: UrlFn[] = ['createObjectURL', 'revokeObjectURL']

let revoke: ReturnType<typeof vi.fn>
let added: UrlFn[]

beforeEach(() => {
  let n = 0
  // happy-dom may lack these; spyOn needs an existing property.
  added = urlFns.filter((name) => typeof URL[name] !== 'function')
  for (const name of added) Object.defineProperty(URL, name, { value: () => '', configurable: true, writable: true })
  vi.spyOn(URL, 'createObjectURL').mockImplementation(() => `blob:preview-${++n}`)
  revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  for (const name of added) delete (URL as Partial<typeof URL>)[name]
})

describe('useStagedImage', () => {
  it('starts with nothing staged', () => {
    const { result } = renderHook(() => useStagedImage())
    expect(result.current.staged).toEqual([])
  })

  it('stage exposes each file with a preview url and an id', () => {
    const { result } = renderHook(() => useStagedImage())
    const a = png('a.png')
    const b = png('b.png')
    act(() => {
      result.current.stage([a, b])
    })
    expect(result.current.staged).toEqual([
      { id: 0, file: a, previewUrl: 'blob:preview-1' },
      { id: 1, file: b, previewUrl: 'blob:preview-2' },
    ])
  })

  it('staging twice accumulates and keeps every url alive', () => {
    const { result } = renderHook(() => useStagedImage())
    act(() => {
      result.current.stage([png('a.png')])
    })
    act(() => {
      result.current.stage([png('b.png')])
    })
    expect(result.current.staged.map((s) => s.file.name)).toEqual(['a.png', 'b.png'])
    expect(revoke).not.toHaveBeenCalled()
  })

  it('remove drops one image and revokes only its url', () => {
    const { result } = renderHook(() => useStagedImage())
    act(() => {
      result.current.stage([png('a.png'), png('b.png')])
    })
    act(() => result.current.remove(result.current.staged[0].id))
    expect(result.current.staged.map((s) => s.file.name)).toEqual(['b.png'])
    expect(revoke).toHaveBeenCalledTimes(1)
    expect(revoke).toHaveBeenCalledWith('blob:preview-1')
  })

  it('clear drops everything and revokes every url', () => {
    const { result } = renderHook(() => useStagedImage())
    act(() => {
      result.current.stage([png('a.png'), png('b.png')])
    })
    act(() => result.current.clear())
    expect(result.current.staged).toEqual([])
    expect(revoke).toHaveBeenCalledWith('blob:preview-1')
    expect(revoke).toHaveBeenCalledWith('blob:preview-2')
  })

  it('revokes the remaining urls on unmount', () => {
    const { result, unmount } = renderHook(() => useStagedImage())
    act(() => {
      result.current.stage([png('a.png'), png('b.png')])
    })
    act(() => result.current.remove(result.current.staged[0].id))
    revoke.mockClear()
    unmount()
    expect(revoke).toHaveBeenCalledTimes(1)
    expect(revoke).toHaveBeenCalledWith('blob:preview-2')
  })

  it('refuses a file past the running total and keeps the earlier ones', () => {
    const { result } = renderHook(() => useStagedImage())
    const half = MAX_STAGED_BYTES / 2
    let skipped = -1
    act(() => {
      skipped = result.current.stage([sized('a.png', half), sized('b.png', half), sized('c.png', 1)])
    })
    expect(skipped).toBe(1)
    expect(result.current.staged.map((s) => s.file.name)).toEqual(['a.png', 'b.png'])
    act(() => {
      skipped = result.current.stage([sized('d.png', 1)])
    })
    expect(skipped).toBe(1)
    expect(result.current.staged).toHaveLength(2)
  })

  it('counts earlier picks toward the cap', () => {
    const { result } = renderHook(() => useStagedImage())
    act(() => {
      result.current.stage([sized('a.png', MAX_STAGED_BYTES)])
    })
    let skipped = -1
    act(() => {
      skipped = result.current.stage([png('b.png')])
    })
    expect(skipped).toBe(1)
  })

  it('uses a null preview when createObjectURL is unavailable', () => {
    Object.defineProperty(URL, 'createObjectURL', { value: undefined, configurable: true, writable: true })
    const { result, unmount } = renderHook(() => useStagedImage())
    const file = png('a.png')
    act(() => {
      result.current.stage([file])
    })
    expect(result.current.staged).toEqual([{ id: 0, file, previewUrl: null }])
    act(() => result.current.clear())
    unmount()
  })
})

const MiB = 1024 * 1024
const LIMITS: StageLimits = { maxTotal: 25 * MiB, maxEach: 10 * MiB, maxFiles: 10, types: ['image/png'] }

describe('useStagedImage limits', () => {
  it('skips a type outside types', () => {
    const { result } = renderHook(() => useStagedImage(LIMITS))
    let skipped = -1
    act(() => { skipped = result.current.stage([new File(['x'], 'a.pdf', { type: 'application/pdf' }), png('b.png')]) })
    expect(skipped).toBe(1)
    expect(result.current.staged.map((s) => s.file.name)).toEqual(['b.png'])
  })

  it('skips a file over maxEach', () => {
    const { result } = renderHook(() => useStagedImage(LIMITS))
    let skipped = -1
    act(() => { skipped = result.current.stage([sized('big.png', 11 * MiB), sized('ok.png', 10 * MiB)]) })
    expect(skipped).toBe(1)
    expect(result.current.staged).toHaveLength(1)
  })

  it('skips files past maxFiles', () => {
    const { result } = renderHook(() => useStagedImage(LIMITS))
    let skipped = -1
    act(() => { skipped = result.current.stage(Array.from({ length: 11 }, (_, i) => png(`${i}.png`))) })
    expect(skipped).toBe(1)
    expect(result.current.staged).toHaveLength(10)
  })

  it('skips files past maxTotal', () => {
    const { result } = renderHook(() => useStagedImage(LIMITS))
    let skipped = -1
    act(() => { skipped = result.current.stage([sized('a.png', 10 * MiB), sized('b.png', 10 * MiB), sized('c.png', 6 * MiB)]) })
    expect(skipped).toBe(1)
    expect(result.current.staged).toHaveLength(2)
  })

  it('default limits stay the composer cap with no type or count limit', () => {
    const { result } = renderHook(() => useStagedImage())
    let skipped = -1
    act(() => {
      skipped = result.current.stage([
        ...Array.from({ length: 12 }, (_, i) => new File(['x'], `${i}.txt`, { type: 'text/plain' })),
        sized('huge.png', MAX_STAGED_BYTES + 1),
      ])
    })
    expect(skipped).toBe(1)
    expect(result.current.staged).toHaveLength(12)
  })
})

describe('skippedMessage', () => {
  it('names the count and the limit', () => {
    expect(skippedMessage(1)).toBe('1 file skipped — attachments are limited to 36 MiB in total')
    expect(skippedMessage(3)).toBe('3 files skipped — attachments are limited to 36 MiB in total')
  })
})

describe('readBase64', () => {
  it('returns the file bytes as bare base64', async () => {
    expect(await readBase64(new File(['hello'], 'h.txt', { type: 'text/plain' }))).toBe('aGVsbG8=')
  })
})

describe('useStagedImage stageFiles one decode at a time', () => {
  // happy-dom has no image decode; the stub is put back afterwards, as normalizeImage.test.ts does.
  const saved = new Map<string, PropertyDescriptor | undefined>()
  const stubGlobal = (key: string, value: unknown) => {
    if (!saved.has(key)) saved.set(key, Object.getOwnPropertyDescriptor(globalThis, key))
    Object.defineProperty(globalThis, key, { value, configurable: true, writable: true })
  }

  afterEach(() => {
    for (const [key, descriptor] of saved) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor)
      else delete (globalThis as Record<string, unknown>)[key]
    }
    saved.clear()
  })

  it('queues a second attach behind the first and holds staging until the last settles', async () => {
    // Each decode resolves only when the test says so, so the overlap is explicit.
    const decodes: ((bitmap: ImageBitmap) => void)[] = []
    const decode = vi.fn(() => new Promise<ImageBitmap>((resolve) => decodes.push(resolve)))
    stubGlobal('createImageBitmap', decode)
    const bitmap = () => ({ width: 4000, height: 3000, close: vi.fn() }) as unknown as ImageBitmap
    const a = new File(['a'], 'a.HEIC', { type: 'image/heic' })
    const b = new File(['b'], 'b.HEIC', { type: 'image/heic' })
    const { result } = renderHook(() => useStagedImage())
    // The stem survives the rename a conversion may do.
    const stems = () => result.current.staged.map((s) => s.file.name.replace(/\.[^.]+$/, ''))

    let first!: Promise<number>
    let second!: Promise<number>
    act(() => {
      first = result.current.stageFiles([a])
      second = result.current.stageFiles([b])
    })

    // Only one decode is running: the second file waits for the first.
    await waitFor(() => expect(decode).toHaveBeenCalledTimes(1))
    expect(result.current.staging).toBe(true)
    expect(result.current.stagePending()).toBe(true)
    expect(result.current.staged).toEqual([])

    await act(async () => {
      decodes[0](bitmap())
      await first
    })

    // The first attach settled, but the second is still decoding: the gate stays shut.
    expect(result.current.staging).toBe(true)
    expect(result.current.stagePending()).toBe(true)
    await waitFor(() => expect(decode).toHaveBeenCalledTimes(2))
    expect(stems()).toEqual(['a'])

    await act(async () => {
      decodes[1](bitmap())
      await second
    })

    expect(stems()).toEqual(['a', 'b'])
    expect(result.current.staging).toBe(false)
    expect(result.current.stagePending()).toBe(false)
  })
})
