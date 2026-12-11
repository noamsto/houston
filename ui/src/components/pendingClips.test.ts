import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { transcribeClip } from '../api/transcribe'
import { memoryBackend, pendingClips, prune, resetPendingClipsForTest, setPendingClipsBackendForTest } from './pendingClips'
import type { PendingClip } from './pendingClips'

vi.mock('../api/transcribe', () => ({ transcribeClip: vi.fn() }))

const transcribe = vi.mocked(transcribeClip)
const NOW = Date.parse('2026-01-01T00:00:00Z')
const DAY = 24 * 60 * 60_000
const MB = 1024 * 1024
const PRUNE_NOTICE = 'Saved clips were cleared — a day old or storage full'
const EMPTY_NOTICE = 'Saved dictation had no speech in it'

const clip = (over: Partial<PendingClip> = {}): PendingClip => ({
  id: 'c1',
  key: 'run:1',
  label: 'pane 1',
  blob: new Blob(['audio'], { type: 'audio/webm' }),
  size: 5,
  createdAt: NOW,
  attempts: 0,
  claimedAt: null,
  ...over,
})

const draftText = (key: string): string => {
  const raw = localStorage.getItem(`houston-draft:${key}`)
  return raw === null ? '' : (JSON.parse(raw) as { t: string }).t
}

/** Installs a fresh in-memory backend holding `records`, like a reload would find. */
async function seed(...records: PendingClip[]) {
  const backend = memoryBackend()
  for (const record of records) await backend.put(record)
  setPendingClipsBackendForTest(backend)
  return backend
}

const reporter = () => vi.fn()

/** A triggered retry is a microtask chain, not a timer: drain it before asserting. */
async function settle() {
  for (let i = 0; i < 20; i += 1) await Promise.resolve()
}

const setOnline = (on: boolean) => Object.defineProperty(navigator, 'onLine', { get: () => on, configurable: true })
const setVisibility = (state: 'visible' | 'hidden') =>
  Object.defineProperty(document, 'visibilityState', { value: state, configurable: true })

beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
  transcribe.mockReset()
  setPendingClipsBackendForTest(memoryBackend())
})

afterEach(() => {
  resetPendingClipsForTest()
  Reflect.deleteProperty(navigator, 'onLine')
  Reflect.deleteProperty(document, 'visibilityState')
  vi.useRealTimers()
})

describe('prune', () => {
  it('drops clips older than a day and reports them', () => {
    const fresh = clip({ id: 'fresh', createdAt: NOW - DAY + 1000 })
    const old = clip({ id: 'old', createdAt: NOW - DAY - 1000 })
    const { kept, dropped } = prune([fresh, old], NOW)
    expect(kept.map((record) => record.id)).toEqual(['fresh'])
    expect(dropped.map((record) => record.id)).toEqual(['old'])
  })

  it('drops oldest first down to ten clips', () => {
    const records = Array.from({ length: 12 }, (_, i) => clip({ id: `c${i}`, createdAt: NOW - (12 - i) * 1000 }))
    const { kept, dropped } = prune(records, NOW)
    expect(kept).toHaveLength(10)
    expect(dropped.map((record) => record.id)).toEqual(['c0', 'c1'])
  })

  it('drops oldest first down to 20 MB', () => {
    const records = Array.from({ length: 5 }, (_, i) => clip({ id: `c${i}`, size: 6 * MB, createdAt: NOW - (5 - i) * 1000 }))
    const { kept, dropped } = prune(records, NOW)
    expect(kept.map((record) => record.id)).toEqual(['c2', 'c3', 'c4'])
    expect(dropped.map((record) => record.id)).toEqual(['c0', 'c1'])
  })

  it('keeps exactly ten clips of exactly 20 MB', () => {
    const records = Array.from({ length: 10 }, (_, i) => clip({ id: `c${i}`, size: 2 * MB, createdAt: NOW - (10 - i) * 1000 }))
    const { kept, dropped } = prune(records, NOW)
    expect(kept).toHaveLength(10)
    expect(dropped).toEqual([])
  })
})

describe('claim', () => {
  it('lets one claim win, refuses a second while held, and allows one after the TTL', async () => {
    const backend = await seed(clip())
    expect(await backend.claim('c1', NOW, 120_000)).not.toBeNull()
    expect(await backend.claim('c1', NOW + 1000, 120_000)).toBeNull()
    expect(await backend.claim('c1', NOW + 120_000, 120_000)).not.toBeNull()
  })

  it('refuses a claim on a record that is gone', async () => {
    const backend = await seed(clip())
    await backend.remove('c1')
    expect(await backend.claim('c1', NOW, 120_000)).toBeNull()
  })

  it('allows a new claim after a release, which counts the attempt', async () => {
    const backend = await seed(clip())
    await backend.claim('c1', NOW, 120_000)
    await backend.release('c1')
    expect((await backend.all())[0]).toMatchObject({ claimedAt: null, attempts: 1 })
    expect(await backend.claim('c1', NOW + 1000, 120_000)).not.toBeNull()
  })
})

describe('a retry', () => {
  it('appends the text to the draft of its key once and removes the record', async () => {
    const backend = memoryBackend()
    setPendingClipsBackendForTest(backend)
    transcribe.mockResolvedValue({ ok: true, text: ' hello there ' })
    await pendingClips.save({ key: 'run:1', label: 'pane 1', blob: clip().blob })

    await vi.advanceTimersByTimeAsync(5000)
    expect(draftText('run:1')).toBe('hello there')
    expect(await backend.all()).toEqual([])
    expect(pendingClips.clips()).toEqual([])
    expect(vi.getTimerCount()).toBe(0)

    await vi.advanceTimersByTimeAsync(5 * 60_000)
    expect(transcribe).toHaveBeenCalledTimes(1)
    expect(draftText('run:1')).toBe('hello there')
  })

  it('keeps a retryable failure, reports nothing and tries again later', async () => {
    const backend = await seed(clip())
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    const report = reporter()

    await pendingClips.activate({ report })
    expect(report).not.toHaveBeenCalled()
    expect(pendingClips.clips()).toHaveLength(1)
    expect((await backend.all())[0]).toMatchObject({ attempts: 1, claimedAt: null })

    await vi.advanceTimersByTimeAsync(10_000)
    expect(transcribe).toHaveBeenCalledTimes(2)
    expect(pendingClips.clips()).toHaveLength(1)
  })

  it('drops a bad clip, reports it once and appends nothing', async () => {
    const backend = await seed(clip({ key: 'chat:A' }))
    transcribe.mockResolvedValue({ ok: false, error: 'clip too large', retryable: false })
    const report = reporter()

    await pendingClips.activate({ report })
    expect(report).toHaveBeenCalledTimes(1)
    expect(report).toHaveBeenCalledWith('chat:A', 'clip too large')
    expect(await backend.all()).toEqual([])
    expect(pendingClips.clips()).toEqual([])
    expect(draftText('chat:A')).toBe('')

    await vi.advanceTimersByTimeAsync(5 * 60_000)
    expect(transcribe).toHaveBeenCalledTimes(1)
  })

  it('drops a clip that transcribed to nothing and says so', async () => {
    const backend = await seed(clip())
    transcribe.mockResolvedValue({ ok: true, text: '   ' })

    await pendingClips.activate({ report: reporter() })
    expect(await backend.all()).toEqual([])
    expect(pendingClips.notice()).toBe(EMPTY_NOTICE)
    expect(draftText('run:1')).toBe('')
  })

  it('delivers exactly once under two concurrent retryAll calls', async () => {
    setOnline(false)
    const backend = await seed(clip())
    transcribe.mockResolvedValue({ ok: true, text: 'once' })
    await pendingClips.activate({ report: reporter() })

    await Promise.all([pendingClips.retryAll(), pendingClips.retryAll()])
    expect(transcribe).toHaveBeenCalledTimes(1)
    expect(draftText('run:1')).toBe('once')
    expect(await backend.all()).toEqual([])
  })
})

describe('activate', () => {
  it('retries a restored record with no event dispatched', async () => {
    const backend = await seed(clip({ attempts: 3 }))
    transcribe.mockResolvedValue({ ok: true, text: 'restored' })
    expect(transcribe).not.toHaveBeenCalled()

    await pendingClips.activate({ report: reporter() })
    expect(transcribe).toHaveBeenCalledTimes(1)
    expect(draftText('run:1')).toBe('restored')
    expect(await backend.all()).toEqual([])
  })

  it('is idempotent: a second call delivers nothing more', async () => {
    await seed(clip())
    transcribe.mockResolvedValue({ ok: true, text: 'restored' })

    await pendingClips.activate({ report: reporter() })
    await pendingClips.activate({ report: reporter() })
    expect(transcribe).toHaveBeenCalledTimes(1)
    expect(draftText('run:1')).toBe('restored')
  })

  it('waits for a trigger when the page comes up offline', async () => {
    setOnline(false)
    await seed(clip({ attempts: 2 }))
    transcribe.mockResolvedValue({ ok: true, text: 'later' })

    await pendingClips.activate({ report: reporter() })
    expect(transcribe).not.toHaveBeenCalled()
    expect(pendingClips.clips()).toHaveLength(1)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('reports the clips a prune cleared', async () => {
    const old = clip({ id: 'old', createdAt: NOW - DAY - 1000 })
    const backend = await seed(clip({ id: 'fresh' }), old)
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })

    await pendingClips.activate({ report: reporter() })
    expect(pendingClips.notice()).toBe(PRUNE_NOTICE)
    expect((await backend.all()).map((record) => record.id)).toEqual(['fresh'])
  })

  it('clears the prune notice on the next mutation', async () => {
    await seed(clip({ id: 'fresh', createdAt: NOW - 1000 }), clip({ id: 'old', createdAt: NOW - DAY - 1000 }))
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    await pendingClips.activate({ report: reporter() })
    expect(pendingClips.notice()).toBe(PRUNE_NOTICE)

    await pendingClips.discard('fresh')
    expect(pendingClips.notice()).toBeNull()
  })
})

describe('the trigger set', () => {
  it('delivers a saved clip when the window comes back online', async () => {
    setOnline(false)
    await seed(clip())
    transcribe.mockResolvedValue({ ok: true, text: 'back online' })
    await pendingClips.activate({ report: reporter() })
    expect(transcribe).not.toHaveBeenCalled()

    setOnline(true)
    window.dispatchEvent(new Event('online'))
    await settle()
    expect(transcribe).toHaveBeenCalledTimes(1)
    expect(draftText('run:1')).toBe('back online')
  })

  it('retries when the page becomes visible and does nothing while it is hidden', async () => {
    setOnline(false)
    await seed(clip())
    transcribe.mockResolvedValue({ ok: true, text: 'visible' })
    await pendingClips.activate({ report: reporter() })

    setVisibility('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
    await settle()
    expect(transcribe).not.toHaveBeenCalled()

    setVisibility('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    await settle()
    expect(transcribe).toHaveBeenCalledTimes(1)
    expect(draftText('run:1')).toBe('visible')
  })
})

describe('the backoff', () => {
  it('retries at 5 s then 10 s, and stops after five automatic attempts', async () => {
    const backend = memoryBackend()
    setPendingClipsBackendForTest(backend)
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    await pendingClips.save({ key: 'run:1', label: 'pane 1', blob: clip().blob })

    await vi.advanceTimersByTimeAsync(4999)
    expect(transcribe).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(transcribe).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(9999)
    expect(transcribe).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(transcribe).toHaveBeenCalledTimes(2)

    // 20 s, 40 s, then the 60 s cap.
    await vi.advanceTimersByTimeAsync(20_000)
    await vi.advanceTimersByTimeAsync(40_000)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(transcribe).toHaveBeenCalledTimes(5)
    expect(vi.getTimerCount()).toBe(0)

    await vi.advanceTimersByTimeAsync(5 * 60_000)
    expect(transcribe).toHaveBeenCalledTimes(5)
    expect(pendingClips.clips()).toHaveLength(1)
    expect((await backend.all())[0].attempts).toBe(5)
  })

  it('restarts the budget on a manual retry', async () => {
    const backend = memoryBackend()
    setPendingClipsBackendForTest(backend)
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    await pendingClips.save({ key: 'run:1', label: 'pane 1', blob: clip().blob })
    await vi.advanceTimersByTimeAsync(5_000 + 10_000 + 20_000 + 40_000 + 60_000)
    expect(transcribe).toHaveBeenCalledTimes(5)

    const [saved] = pendingClips.clips()
    await pendingClips.retry(saved.id)
    expect(transcribe).toHaveBeenCalledTimes(6)

    // A fresh budget: the backoff runs again instead of the record sitting parked.
    await vi.advanceTimersByTimeAsync(10_000)
    expect(transcribe).toHaveBeenCalledTimes(7)
    expect(pendingClips.clips()).toHaveLength(1)
  })

  it('re-arms the budget when the connection returns and delivers exactly once', async () => {
    const backend = await seed(clip())
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    await pendingClips.activate({ report: reporter() })
    await vi.advanceTimersByTimeAsync(10_000 + 20_000 + 40_000 + 60_000)
    expect(transcribe).toHaveBeenCalledTimes(5)
    expect((await backend.all())[0].attempts).toBe(5)

    // The online retry is unconditional, fails once more, and restarts the backoff timer.
    window.dispatchEvent(new Event('online'))
    await settle()
    expect(transcribe).toHaveBeenCalledTimes(6)
    await vi.advanceTimersByTimeAsync(10_000)
    expect(transcribe).toHaveBeenCalledTimes(7)

    transcribe.mockResolvedValue({ ok: true, text: 'recovered' })
    window.dispatchEvent(new Event('online'))
    await settle()
    expect(draftText('run:1')).toBe('recovered')
    expect(await backend.all()).toEqual([])
    await vi.advanceTimersByTimeAsync(5 * 60_000)
    expect(transcribe).toHaveBeenCalledTimes(8)
  })
})

describe('discard', () => {
  it('removes the record without appending and without a timer', async () => {
    const backend = await seed(clip())
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    await pendingClips.activate({ report: reporter() })
    expect(vi.getTimerCount()).toBe(1)

    await pendingClips.discard('c1')
    expect(await backend.all()).toEqual([])
    expect(pendingClips.clips()).toEqual([])
    expect(draftText('run:1')).toBe('')
    expect(vi.getTimerCount()).toBe(0)
    await vi.advanceTimersByTimeAsync(5 * 60_000)
    expect(transcribe).toHaveBeenCalledTimes(1)
  })
})

describe('the pending notice', () => {
  it('dismissNotice clears it without touching the clips', async () => {
    const backend = memoryBackend()
    setPendingClipsBackendForTest(backend)
    await backend.put(clip({ id: 'old', createdAt: NOW - DAY - 1000 }))
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })

    await pendingClips.activate({ report: reporter() })
    expect(pendingClips.notice()).toBe(PRUNE_NOTICE)
    pendingClips.dismissNotice()
    expect(pendingClips.notice()).toBeNull()
  })
})

describe('resetPendingClipsForTest', () => {
  it('leaves no listener, timer or record behind', async () => {
    const backend = await seed(clip())
    transcribe.mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    await pendingClips.activate({ report: reporter() })
    expect(vi.getTimerCount()).toBe(1)

    resetPendingClipsForTest()
    expect(vi.getTimerCount()).toBe(0)
    expect(pendingClips.clips()).toEqual([])
    expect(pendingClips.notice()).toBeNull()

    window.dispatchEvent(new Event('online'))
    document.dispatchEvent(new Event('visibilitychange'))
    await settle()
    expect(transcribe).toHaveBeenCalledTimes(1)
    expect((await backend.all()).map((record) => record.id)).toEqual(['c1'])
  })
})
