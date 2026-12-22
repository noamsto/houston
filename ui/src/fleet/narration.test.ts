import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchSpeechPart } from '../api/speech'
import type { SpeechPart } from '../api/speech'
import { listenCandidates, NarrationPlayer, WORKING_STATES } from './narration'
import type { AssistantItem, ChatItem } from './chatModel'

vi.mock('../api/speech', () => ({ fetchSpeechPart: vi.fn() }))

class FakeAudio {
  static instances: FakeAudio[] = []
  srcs: string[] = []
  playCalls = 0
  pauseCalls = 0
  static defaultPlay: () => Promise<void> = () => Promise.resolve()
  playImpl = FakeAudio.defaultPlay
  private listeners = new Map<string, Set<() => void>>()
  constructor() {
    FakeAudio.instances.push(this)
  }
  set src(v: string) {
    this.srcs.push(v)
  }
  get src(): string {
    return this.srcs[this.srcs.length - 1] ?? ''
  }
  removeAttribute(name: string) {
    if (name === 'src') this.srcs.push('')
  }
  play() {
    this.playCalls++
    return this.playImpl()
  }
  pause() {
    this.pauseCalls++
  }
  addEventListener(type: string, fn: () => void) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set())
    this.listeners.get(type)?.add(fn)
  }
  removeEventListener(type: string, fn: () => void) {
    this.listeners.get(type)?.delete(fn)
  }
  fire(type: string) {
    for (const fn of [...(this.listeners.get(type) ?? [])]) fn()
  }
}

const fetchPart = vi.mocked(fetchSpeechPart)
const realCreate = URL.createObjectURL
const realRevoke = URL.revokeObjectURL
let created: string[]
let revoked: string[]

const tick = () => new Promise<void>((r) => setTimeout(r, 0))

function ok(parts = 1, truncated = false): SpeechPart {
  return { ok: true, blob: new Blob(['wav']), parts, truncated }
}

function deferred<T>() {
  let resolve!: (v: T) => void
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

const ref = (id: string, seq = 1) => ({ id, epoch: 'e1', seq })
const audio = () => FakeAudio.instances[FakeAudio.instances.length - 1]

beforeEach(() => {
  FakeAudio.instances = []
  FakeAudio.defaultPlay = () => Promise.resolve()
  created = []
  revoked = []
  vi.stubGlobal('Audio', FakeAudio)
  URL.createObjectURL = () => {
    const url = `blob:${created.length + 1}`
    created.push(url)
    return url
  }
  URL.revokeObjectURL = (url: string) => {
    revoked.push(url)
  }
  fetchPart.mockReset()
})

afterEach(() => {
  vi.unstubAllGlobals()
  URL.createObjectURL = realCreate
  URL.revokeObjectURL = realRevoke
})

describe('NarrationPlayer.prime', () => {
  it('plays the silent clip synchronously on one shared element', () => {
    const p = new NarrationPlayer('r1')
    p.prime()
    expect(FakeAudio.instances).toHaveLength(1)
    expect(audio().playCalls).toBe(1)
    expect(audio().src).toMatch(/^data:audio\/wav;base64,/)
    p.prime()
    p.prime()
    expect(FakeAudio.instances).toHaveLength(1)
  })

  it('swallows a rejected play()', async () => {
    const p = new NarrationPlayer('r1')
    FakeAudio.defaultPlay = () => Promise.reject(new Error('NotAllowedError'))
    p.prime()
    await tick()
    expect(p.getState().phase).toBe('idle')
  })

  it('unlocks audio again after a play that ended in error', async () => {
    fetchPart.mockResolvedValueOnce({ ok: false, error: 'upstream down' })
    const p = new NarrationPlayer('r1')
    p.prime()
    await p.play(ref('m1'))
    expect(p.getState().phase).toBe('error')
    const before = audio().playCalls
    p.prime()
    expect(audio().playCalls).toBe(before + 1)
  })
})

describe('NarrationPlayer.play', () => {
  it('goes loading, playing, idle and resolves when the clip ends', async () => {
    const part = deferred<SpeechPart>()
    fetchPart.mockReturnValueOnce(part.promise)
    const p = new NarrationPlayer('r1')
    const phases: string[] = []
    p.subscribe(() => phases.push(p.getState().phase))

    let done = false
    const run = p.play(ref('m1', 4)).then(() => {
      done = true
    })
    expect(p.getState()).toEqual({ id: 'm1', phase: 'loading' })
    expect(fetchPart.mock.calls[0].slice(0, 4)).toEqual(['r1', 'e1', 4, 0])

    part.resolve(ok())
    await tick()
    expect(p.getState()).toMatchObject({ id: 'm1', phase: 'playing' })
    expect(audio().src).toBe('blob:1')
    expect(audio().src).not.toContain('/api/')

    audio().fire('ended')
    await run
    expect(done).toBe(true)
    expect(p.getState()).toEqual({ id: null, phase: 'idle' })
    expect(phases).toEqual(['loading', 'playing', 'idle'])
    expect(revoked).toContain('blob:1')
  })

  it('requests the next part while one plays, plays them in order and trusts the latest part count', async () => {
    fetchPart
      .mockResolvedValueOnce(ok(2))
      .mockResolvedValueOnce(ok(3, true))
      .mockResolvedValueOnce(ok(3, true))
    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    await tick()

    expect(audio().srcs).toEqual(['blob:1'])
    expect(fetchPart.mock.calls.map((c) => c[3])).toEqual([0, 1])
    expect(p.getState().truncated).toBeUndefined()

    audio().fire('ended')
    await tick()
    expect(audio().srcs).toEqual(['blob:1', 'blob:2'])
    expect(fetchPart.mock.calls.map((c) => c[3])).toEqual([0, 1, 2])
    expect(p.getState().truncated).toBe(true)
    expect(revoked).toEqual(['blob:1'])

    audio().fire('ended')
    await tick()
    expect(audio().srcs).toEqual(['blob:1', 'blob:2', 'blob:3'])

    audio().fire('ended')
    await run
    expect(fetchPart).toHaveBeenCalledTimes(3)
    expect(p.getState().phase).toBe('idle')
    expect(revoked).toEqual(['blob:1', 'blob:2', 'blob:3'])
  })

  it('stop() pauses, aborts the fetch, revokes and resolves the pending promise', async () => {
    const part = deferred<SpeechPart>()
    fetchPart.mockReturnValueOnce(part.promise)
    const p = new NarrationPlayer('r1')
    p.prime()
    const pauses = audio().pauseCalls
    const run = p.play(ref('m1'))
    const signal = fetchPart.mock.calls[0][4]
    expect(signal?.aborted).toBe(false)

    p.stop()
    await run
    expect(signal?.aborted).toBe(true)
    expect(audio().pauseCalls).toBeGreaterThan(pauses)
    expect(p.getState()).toEqual({ id: null, phase: 'idle' })

    part.resolve(ok())
    await tick()
    expect(created).toEqual([])
    expect(audio().srcs.filter((s) => s.startsWith('blob:'))).toEqual([])
  })

  it('stop() during playback revokes the object URL and resolves', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    await tick()
    expect(p.getState().phase).toBe('playing')

    p.stop()
    await run
    expect(revoked).toEqual(['blob:1'])
    expect(p.getState().phase).toBe('idle')
  })

  it('a second play() stops the first', async () => {
    fetchPart.mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    const first = p.play(ref('m1', 1))
    await tick()
    const second = p.play(ref('m2', 2))
    await first
    await tick()

    expect(audio().srcs).toEqual(['blob:1', 'blob:2'])
    expect(p.getState()).toMatchObject({ id: 'm2', phase: 'playing' })
    expect(revoked).toEqual(['blob:1'])

    audio().fire('ended')
    await second
    expect(p.getState().phase).toBe('idle')
  })

  it('reports a failed fetch as an error and resolves', async () => {
    fetchPart.mockResolvedValueOnce({ ok: false, error: 'upstream down' })
    const p = new NarrationPlayer('r1')
    await p.play(ref('m1'))
    expect(p.getState()).toEqual({ id: 'm1', phase: 'error', error: 'upstream down' })
  })

  it('asks for a tap when the browser refuses play()', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    p.prime()
    audio().playImpl = () => Promise.reject(new Error('NotAllowedError'))
    await p.play(ref('m1'))
    expect(p.getState()).toEqual({ id: 'm1', phase: 'error', error: 'tap play to allow audio' })
    expect(revoked).toEqual(['blob:1'])
  })

  it('reports an element error as an error', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    await tick()
    audio().fire('error')
    await run
    expect(p.getState()).toMatchObject({ id: 'm1', phase: 'error' })
  })

  it('stop() clears an error', async () => {
    fetchPart.mockResolvedValueOnce({ ok: false, error: 'x' })
    const p = new NarrationPlayer('r1')
    await p.play(ref('m1'))
    p.stop()
    expect(p.getState()).toEqual({ id: null, phase: 'idle' })
  })

  it('prefetches part 1 when part 0 onMeta fires and does not fetch part 1 again when part 0 resolves', async () => {
    const part0 = deferred<SpeechPart>()
    const part1 = deferred<SpeechPart>()
    fetchPart.mockReturnValueOnce(part0.promise).mockReturnValueOnce(part1.promise)

    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    expect(fetchPart).toHaveBeenCalledTimes(1)
    expect(fetchPart.mock.calls[0].slice(0, 4)).toEqual(['r1', 'e1', 1, 0])

    const onMeta0 = fetchPart.mock.calls[0][5] as ((meta: { parts: number; truncated: boolean }) => void) | undefined
    expect(onMeta0).toEqual(expect.any(Function))
    onMeta0?.({ parts: 2, truncated: false })
    expect(fetchPart).toHaveBeenCalledTimes(2)
    expect(fetchPart.mock.calls[1].slice(0, 4)).toEqual(['r1', 'e1', 1, 1])

    part0.resolve(ok(2))
    await tick()
    expect(fetchPart).toHaveBeenCalledTimes(2)

    audio().fire('ended')
    part1.resolve(ok(2))
    await tick()
    expect(audio().srcs).toEqual(['blob:1', 'blob:2'])

    audio().fire('ended')
    await run
    expect(fetchPart).toHaveBeenCalledTimes(2)
    expect(p.getState().phase).toBe('idle')
  })

  it('does not cascade to part 2 when part 1 onMeta fires while part 0 is still active', async () => {
    const part0 = deferred<SpeechPart>()
    const part1 = deferred<SpeechPart>()
    const part2 = deferred<SpeechPart>()
    fetchPart
      .mockReturnValueOnce(part0.promise)
      .mockReturnValueOnce(part1.promise)
      .mockReturnValueOnce(part2.promise)

    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))

    const onMeta0 = fetchPart.mock.calls[0][5] as ((meta: { parts: number; truncated: boolean }) => void) | undefined
    expect(onMeta0).toEqual(expect.any(Function))
    onMeta0?.({ parts: 3, truncated: false })
    expect(fetchPart).toHaveBeenCalledTimes(2)

    const onMeta1 = fetchPart.mock.calls[1][5] as ((meta: { parts: number; truncated: boolean }) => void) | undefined
    expect(onMeta1).toEqual(expect.any(Function))
    onMeta1?.({ parts: 3, truncated: false })
    expect(fetchPart).toHaveBeenCalledTimes(2)

    part0.resolve(ok(3))
    await tick()
    expect(fetchPart).toHaveBeenCalledTimes(2)

    part1.resolve(ok(3))
    await tick()
    expect(fetchPart).toHaveBeenCalledTimes(2)

    audio().fire('ended')
    await tick()
    expect(fetchPart).toHaveBeenCalledTimes(3)
    expect(fetchPart.mock.calls[2].slice(0, 4)).toEqual(['r1', 'e1', 1, 2])

    audio().fire('ended')
    part2.resolve(ok(3))
    await tick()
    audio().fire('ended')
    await run
    expect(p.getState().phase).toBe('idle')
  })

  it('does not start part 1 if stop() is called before part 0 onMeta fires', async () => {
    const part0 = deferred<SpeechPart>()
    fetchPart.mockReturnValueOnce(part0.promise)

    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    const onMeta0 = fetchPart.mock.calls[0][5] as ((meta: { parts: number; truncated: boolean }) => void) | undefined
    expect(onMeta0).toEqual(expect.any(Function))

    p.stop()
    await run
    onMeta0?.({ parts: 2, truncated: false })
    expect(fetchPart).toHaveBeenCalledTimes(1)
  })

  it('aborts part 1 AbortSignal when stop() is called after part 0 onMeta started part 1', async () => {
    const part0 = deferred<SpeechPart>()
    const part1 = deferred<SpeechPart>()
    fetchPart.mockReturnValueOnce(part0.promise).mockReturnValueOnce(part1.promise)

    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    const onMeta0 = fetchPart.mock.calls[0][5] as ((meta: { parts: number; truncated: boolean }) => void) | undefined
    expect(onMeta0).toEqual(expect.any(Function))
    onMeta0?.({ parts: 2, truncated: false })
    expect(fetchPart).toHaveBeenCalledTimes(2)

    const signal0 = fetchPart.mock.calls[0][4]
    const signal1 = fetchPart.mock.calls[1][4]
    expect(signal0?.aborted).toBe(false)
    expect(signal1?.aborted).toBe(false)

    p.stop()
    await run
    expect(signal0?.aborted).toBe(true)
    expect(signal1?.aborted).toBe(true)
  })
})

describe('NarrationPlayer pause and resume', () => {
  it('holds a playing clip where it is, and Resume continues the same clip', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    let done = false
    const run = p.play(ref('m1')).then(() => { done = true })
    await tick()
    expect(p.getState()).toEqual({ id: 'm1', phase: 'playing' })
    const pauses = audio().pauseCalls

    p.pause()
    expect(p.getState()).toEqual({ id: 'm1', phase: 'paused' })
    expect(audio().pauseCalls).toBe(pauses + 1)
    // Nothing is released: the play promise stays open and the clip is kept.
    await tick()
    expect(done).toBe(false)
    expect(revoked).toEqual([])
    expect(audio().src).toBe('blob:1')

    p.resume()
    expect(p.getState()).toEqual({ id: 'm1', phase: 'playing' })
    expect(audio().playCalls).toBe(2)
    expect(audio().src).toBe('blob:1')
    expect(created).toEqual(['blob:1'])

    audio().fire('ended')
    await run
    expect(done).toBe(true)
    expect(p.getState().phase).toBe('idle')
  })

  it('arms a pause that lands while the clip loads: it loads, waits at its start, and plays on Resume', async () => {
    const part = deferred<SpeechPart>()
    fetchPart.mockReturnValueOnce(part.promise)
    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    p.pause()
    expect(p.getState()).toEqual({ id: 'm1', phase: 'paused' })

    part.resolve(ok())
    await tick()
    expect(audio().src).toBe('blob:1')
    expect(audio().playCalls).toBe(0)
    expect(p.getState()).toEqual({ id: 'm1', phase: 'paused' })

    p.resume()
    await tick()
    expect(audio().playCalls).toBe(1)
    expect(p.getState()).toEqual({ id: 'm1', phase: 'playing' })
    audio().fire('ended')
    await run
    expect(p.getState().phase).toBe('idle')
  })

  it('Resume before the armed clip has loaded goes back to loading and then plays', async () => {
    const part = deferred<SpeechPart>()
    fetchPart.mockReturnValueOnce(part.promise)
    const p = new NarrationPlayer('r1')
    void p.play(ref('m1'))
    p.pause()
    p.resume()
    expect(p.getState()).toEqual({ id: 'm1', phase: 'loading' })
    part.resolve(ok())
    await tick()
    expect(audio().playCalls).toBe(1)
    expect(p.getState()).toEqual({ id: 'm1', phase: 'playing' })
  })

  it('keeps a pause that lands between two parts of a long reply, and holds the next part', async () => {
    fetchPart.mockResolvedValueOnce(ok(2)).mockResolvedValueOnce(ok(2))
    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    await tick()
    expect(audio().playCalls).toBe(1)

    audio().fire('ended')
    p.pause()
    await tick()
    expect(audio().srcs).toEqual(['blob:1', 'blob:2'])
    expect(audio().playCalls).toBe(1)
    expect(p.getState()).toEqual({ id: 'm1', phase: 'paused' })

    p.resume()
    await tick()
    expect(audio().playCalls).toBe(2)
    expect(p.getState()).toEqual({ id: 'm1', phase: 'playing' })
    audio().fire('ended')
    await run
    expect(p.getState().phase).toBe('idle')
  })

  it('does not turn the AbortError of a pause during the start into an error', async () => {
    const start = deferred<void>()
    FakeAudio.defaultPlay = () => start.promise
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    void p.play(ref('m1'))
    await tick()
    p.pause()
    start.resolve()
    FakeAudio.defaultPlay = () => Promise.resolve()
    await tick()
    expect(p.getState().phase).toBe('paused')
    p.resume()
    expect(p.getState().phase).toBe('playing')
  })

  it('stops a paused clip: idle, revoked, and the pending promise resolves', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    await tick()
    p.pause()
    p.stop()
    await run
    expect(p.getState()).toEqual({ id: null, phase: 'idle' })
    expect(revoked).toContain('blob:1')
  })

  it('keeps the paused clip when a later prime() runs, so a Listen toggle cannot swap in the silent one', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    void p.play(ref('m1'))
    await tick()
    p.pause()
    const plays = audio().playCalls
    p.prime()
    expect(audio().src).toBe('blob:1')
    expect(audio().playCalls).toBe(plays)
  })

  it('starts a replay from the beginning and clears the pause', async () => {
    fetchPart.mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    const first = p.play(ref('m1'))
    await tick()
    p.pause()

    void p.play(ref('m1'))
    await first
    await tick()
    expect(audio().srcs).toEqual(['blob:1', 'blob:2'])
    expect(p.getState()).toEqual({ id: 'm1', phase: 'playing' })
  })

  it('keeps the shortened-narration flag through a pause', async () => {
    fetchPart.mockResolvedValueOnce(ok(1, true))
    const p = new NarrationPlayer('r1')
    void p.play(ref('m1'))
    await tick()
    p.pause()
    expect(p.getState()).toEqual({ id: 'm1', phase: 'paused', truncated: true })
    p.resume()
    expect(p.getState()).toEqual({ id: 'm1', phase: 'playing', truncated: true })
  })

  it('reports a Resume the browser refuses as a sound-off error', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    await tick()
    p.pause()
    audio().playImpl = () => Promise.reject(new Error('NotAllowedError'))
    p.resume()
    await run
    expect(p.getState()).toEqual({ id: 'm1', phase: 'error', error: 'tap play to allow audio' })
  })

  it('ignores Pause with nothing to pause, and Resume when not paused', async () => {
    const p = new NarrationPlayer('r1')
    p.pause()
    p.resume()
    expect(p.getState()).toEqual({ id: null, phase: 'idle' })

    fetchPart.mockResolvedValueOnce(ok())
    void p.play(ref('m1'))
    await tick()
    p.resume()
    expect(audio().playCalls).toBe(1)
    p.pause()
    p.pause()
    expect(audio().pauseCalls).toBe(1)
  })
})

describe('NarrationPlayer state and lifecycle', () => {
  it('returns the same state object until it changes', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    const idle = p.getState()
    expect(p.getState()).toBe(idle)
    p.stop()
    expect(p.getState()).toBe(idle)

    const run = p.play(ref('m1'))
    const loading = p.getState()
    expect(loading).not.toBe(idle)
    expect(p.getState()).toBe(loading)
    p.stop()
    await run
  })

  it('subscribe returns an unsubscribe', () => {
    fetchPart.mockReturnValueOnce(new Promise(() => {}))
    const p = new NarrationPlayer('r1')
    const fn = vi.fn()
    const off = p.subscribe(fn)
    void p.play(ref('m1'))
    expect(fn).toHaveBeenCalledTimes(1)
    off()
    p.stop()
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('dispose() stops, releases the element, is idempotent and leaves the player usable', async () => {
    fetchPart.mockResolvedValueOnce(ok())
    const p = new NarrationPlayer('r1')
    const run = p.play(ref('m1'))
    await tick()
    const first = audio()

    p.dispose()
    p.dispose()
    await run
    expect(p.getState().phase).toBe('idle')
    expect(first.src).toBe('')
    expect(revoked).toEqual(['blob:1'])

    p.prime()
    expect(FakeAudio.instances).toHaveLength(2)
    expect(audio()).not.toBe(first)
    expect(audio().playCalls).toBe(1)
  })
})

describe('WORKING_STATES', () => {
  it('names the states in which a turn is still running', () => {
    expect([...WORKING_STATES].sort()).toEqual(['compacting', 'running', 'thinking'])
  })
})

describe('listenCandidates', () => {
  const asst = (id: string, seq: number, commentary = false, narrate?: boolean): AssistantItem =>
    narrate === undefined
      ? { kind: 'assistant', id, text: id, commentary, seq }
      : { kind: 'assistant', id, text: id, commentary, narrate, seq }
  const user: ChatItem = { kind: 'user', id: 'u', text: 'hi', seq: 5 }

  it('keeps live, new, non-commentary, un-narrated assistant items in seq order', () => {
    const items: ChatItem[] = [
      asst('late', 9),
      user,
      asst('old', 2),
      asst('replayed', 6),
      asst('note', 7, true),
      asst('narrated', 8),
      asst('first', 4),
    ]
    const live = new Set(['late', 'note', 'narrated', 'first', 'u', 'old'])
    const out = listenCandidates(items, live, new Set(['narrated']), 3)
    expect(out.map((i) => i.id)).toEqual(['first', 'late'])
  })

  it('drops items at or below sinceSeq', () => {
    const out = listenCandidates([asst('a', 3), asst('b', 4)], new Set(['a', 'b']), new Set(), 3)
    expect(out.map((i) => i.id)).toEqual(['b'])
  })

  it('drops a harness-turn reply (narrate: false) and keeps one where narrate is absent', () => {
    const items: ChatItem[] = [asst('wake', 4, false, false), asst('owner', 5)]
    const out = listenCandidates(items, new Set(['wake', 'owner']), new Set(), 3)
    expect(out.map((i) => i.id)).toEqual(['owner'])
  })
})


describe('NarrationPlayer.position', () => {
  const spoken = (text: string, parts = 1): SpeechPart => ({ ok: true, blob: new Blob(['wav']), parts, truncated: false, text })

  it('reports the part, the texts so far and the audio time while a clip plays', async () => {
    fetchPart.mockResolvedValueOnce(spoken('one two', 2)).mockResolvedValueOnce(spoken('three', 2))
    const p = new NarrationPlayer('r1')
    expect(p.position()).toBeNull()
    void p.play(ref('m1'))
    await vi.waitFor(() => expect(audio().playCalls).toBe(1))
    Object.assign(audio(), { duration: 3, currentTime: 1 })
    expect(p.position()).toEqual({ id: 'm1', play: 1, part: 0, texts: ['one two'], time: 1, duration: 3, silences: [] })
    audio().fire('ended')
    await vi.waitFor(() => expect(p.position()?.part).toBe(1))
    expect(p.position()?.texts).toEqual(['one two', 'three'])
    p.stop()
    expect(p.position()).toBeNull()
  })

  it('is null until the duration is known, and counts a replay', async () => {
    fetchPart.mockResolvedValue(spoken('one'))
    const p = new NarrationPlayer('r1')
    void p.play(ref('m1'))
    await vi.waitFor(() => expect(audio().playCalls).toBe(1))
    Object.assign(audio(), { duration: NaN, currentTime: 0 })
    expect(p.position()).toBeNull()
    void p.play(ref('m1'))
    await vi.waitFor(() => expect(audio().playCalls).toBe(2))
    Object.assign(audio(), { duration: 1 })
    expect(p.position()?.play).toBe(2)
  })
})
