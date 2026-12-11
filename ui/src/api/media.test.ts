import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchMedia, mediaURL, type MediaItem } from './media'

function response(status: number, body: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: new Headers(),
    json: () => Promise.resolve(body),
    text: () => Promise.resolve(typeof body === 'string' ? body : JSON.stringify(body)),
  } as Response
}

const media = (over: Partial<MediaItem> & { id: string }): MediaItem => ({
  name: 'diagram.png',
  kind: 'diagram',
  source: 'd2',
  ts: 1000,
  variants: ['dark'],
  ...over,
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('fetchMedia', () => {
  it('reads the listing off the media route', async () => {
    const entries = [media({ id: 'a' })]
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { media: entries })))
    vi.stubGlobal('fetch', fetchMock)

    await expect(fetchMedia('peer-halo.abc')).resolves.toEqual(entries)
    expect(fetchMock).toHaveBeenCalledWith('/api/runs/peer-halo.abc/media')
  })

  it('encodes the run id', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(response(200, { media: [] })))
    vi.stubGlobal('fetch', fetchMock)

    await fetchMedia('a/b c')

    expect(fetchMock).toHaveBeenCalledWith('/api/runs/a%2Fb%20c/media')
  })

  it('answers no media for a 404', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(404, 'no chat'))))

    await expect(fetchMedia('r')).resolves.toEqual([])
  })

  it.each([
    ['a body with no media key', {}],
    ['a null media', { media: null }],
    ['a non-array media', { media: { id: 'a' } }],
    ['a bare string', 'nope'],
  ])('answers no media for a 200 whose body is %s', async (_name, body) => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(200, body))))

    await expect(fetchMedia('r')).resolves.toEqual([])
  })

  it('answers no media when a 200 is not JSON at all', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({
      ok: true,
      status: 200,
      headers: new Headers(),
      json: () => Promise.reject(new SyntaxError('unexpected token')),
    } as unknown as Response)))

    await expect(fetchMedia('r')).resolves.toEqual([])
  })

  it('throws on a 500', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(response(500, 'boom'))))

    await expect(fetchMedia('r')).rejects.toThrow('fetchMedia: 500 boom')
  })
})

describe('mediaURL', () => {
  it('composes the run, the entry and the variant', () => {
    expect(mediaURL('r1', media({ id: 'abcdef0123456789' }), 'light.svg'))
      .toBe('/api/runs/r1/media/abcdef0123456789/light.svg')
  })

  it('encodes the run id it was handed', () => {
    expect(mediaURL('a/b c', media({ id: 'x' }), 'dark')).toBe('/api/runs/a%2Fb%20c/media/x/dark')
  })
})
