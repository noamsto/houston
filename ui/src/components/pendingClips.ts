import { transcribeClip } from '../api/transcribe'
import { appendDraft } from './useComposerDraft'

/** A dictation whose transcription failed retryably: it is delivered to `key`'s draft once a retry lands. */
export type PendingClip = {
  id: string
  /** The opaque composer key the transcript would have gone to; a retried delivery is indistinguishable from a live one. */
  key: string
  label: string
  blob: Blob
  size: number
  createdAt: number
  attempts: number
  claimedAt: number | null
}

export type PendingClipsBackend = {
  all(): Promise<PendingClip[]>
  put(record: PendingClip): Promise<void>
  remove(id: string): Promise<void>
  /** Read-then-write of `claimedAt` in one transaction, so two tabs cannot both win; null when the claim is held. */
  claim(id: string, now: number, ttl: number): Promise<PendingClip | null>
  /** Hands the claim back and counts the attempt that failed. */
  release(id: string): Promise<void>
}

export interface PendingClips {
  /** Keeps a clip for later delivery, pruning the store first. */
  save(clip: { key: string; label: string; blob: Blob }): Promise<void>
  /** Loads the store, installs the triggers and retries what it found; `report` carries a bad clip's error to `key`'s composer. */
  activate(opts: { report: (key: string, message: string) => void }): Promise<void>
  /** A connection, a visible page or the owner's Retry: a fresh attempt budget for every clip. */
  retryAll(): Promise<void>
  retry(id: string): Promise<void>
  discard(id: string): Promise<void>
  onChange(listener: () => void): () => void
  clips(): readonly PendingClip[]
  notice(): string | null
  dismissNotice(): void
}

const DB_NAME = 'houston-dictation'
const DB_VERSION = 1
const STORE = 'clips'

const MAX_CLIPS = 10
const MAX_BYTES = 20 * 1024 * 1024
const MAX_AGE_MS = 24 * 60 * 60_000
// The automatic retry: 5 s doubling to a 60 s cap, at most five times; a trigger or a manual Retry
// resets the budget, so only a connection that never comes back runs out.
const BACKOFF_MS = 5_000
const BACKOFF_CAP_MS = 60_000
const MAX_AUTOMATIC_ATTEMPTS = 5
// Long enough for a transcription to outlive it; a crash between the append and the removal re-delivers after this.
const CLAIM_TTL_MS = 120_000

const PRUNE_NOTICE = 'Saved clips were cleared — a day old or storage full'
const EMPTY_NOTICE = 'Saved dictation had no speech in it'

/**
 * What must not be kept: anything a day old, then the oldest clips until ten and 20 MB fit. Pure,
 * so the caps are pinned without storage.
 */
export function prune(
  records: readonly PendingClip[],
  now: number,
): { kept: PendingClip[]; dropped: PendingClip[] } {
  const dropped = records.filter((record) => now - record.createdAt > MAX_AGE_MS)
  const kept = records.filter((record) => now - record.createdAt <= MAX_AGE_MS).sort((a, b) => a.createdAt - b.createdAt)
  let bytes = kept.reduce((total, record) => total + record.size, 0)
  while (kept.length > MAX_CLIPS || bytes > MAX_BYTES) {
    const gone = kept[0]
    kept.splice(0, 1)
    bytes -= gone.size
    dropped.push(gone)
  }
  return { kept, dropped }
}

function request<T>(asked: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    asked.onsuccess = () => resolve(asked.result)
    asked.onerror = () => reject(asked.error)
  })
}

// One connection per page; a failed open is asked again next time rather than kept.
let database: Promise<IDBDatabase> | null = null

function openDatabase(): Promise<IDBDatabase> {
  if (!database) {
    const asked = new Promise<IDBDatabase>((resolve, reject) => {
      const open = indexedDB.open(DB_NAME, DB_VERSION)
      open.onupgradeneeded = () => {
        if (!open.result.objectStoreNames.contains(STORE)) open.result.createObjectStore(STORE, { keyPath: 'id' })
      }
      open.onsuccess = () => resolve(open.result)
      open.onerror = () => reject(open.error)
    })
    database = asked
    void asked.catch(() => {
      if (database === asked) database = null
    })
  }
  return database
}

async function inStore<T>(mode: IDBTransactionMode, run: (clips: IDBObjectStore) => Promise<T>): Promise<T> {
  const opened = await openDatabase()
  return run(opened.transaction(STORE, mode).objectStore(STORE))
}

// The read and the write share one readwrite transaction: IndexedDB serialises those across tabs,
// so two tabs racing for the same clip cannot both see it unclaimed.
function claimInStore(clips: IDBObjectStore, id: string, now: number, ttl: number): Promise<PendingClip | null> {
  return new Promise((resolve, reject) => {
    const read = clips.get(id) as IDBRequest<PendingClip | undefined>
    read.onsuccess = () => {
      const record = read.result
      if (!record || (record.claimedAt !== null && now - record.claimedAt < ttl)) {
        resolve(null)
        return
      }
      const claimed: PendingClip = { ...record, claimedAt: now }
      const write = clips.put(claimed)
      write.onsuccess = () => resolve(claimed)
      write.onerror = () => reject(write.error)
    }
    read.onerror = () => reject(read.error)
  })
}

function releaseInStore(clips: IDBObjectStore, id: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const read = clips.get(id) as IDBRequest<PendingClip | undefined>
    read.onsuccess = () => {
      const record = read.result
      if (!record) {
        resolve()
        return
      }
      const write = clips.put({ ...record, claimedAt: null, attempts: record.attempts + 1 })
      write.onsuccess = () => resolve()
      write.onerror = () => reject(write.error)
    }
    read.onerror = () => reject(read.error)
  })
}

function indexedDbBackend(): PendingClipsBackend {
  return {
    all: () => inStore('readonly', (clips) => request(clips.getAll() as IDBRequest<PendingClip[]>)),
    put: (record) =>
      inStore('readwrite', async (clips) => {
        await request(clips.put(record))
      }),
    remove: (id) => inStore('readwrite', (clips) => request(clips.delete(id))),
    claim: (id, now, ttl) => inStore('readwrite', (clips) => claimInStore(clips, id, now, ttl)),
    release: (id) => inStore('readwrite', (clips) => releaseInStore(clips, id)),
  }
}

/** The fallback for a browser without IndexedDB: the same rules, kept for this page only. */
export function memoryBackend(): PendingClipsBackend {
  const clips = new Map<string, PendingClip>()
  return {
    async all() {
      return [...clips.values()].map((record) => ({ ...record }))
    },
    async put(record) {
      clips.set(record.id, { ...record })
    },
    async remove(id) {
      clips.delete(id)
    },
    async claim(id, now, ttl) {
      const record = clips.get(id)
      if (!record || (record.claimedAt !== null && now - record.claimedAt < ttl)) return null
      const claimed: PendingClip = { ...record, claimedAt: now }
      clips.set(id, claimed)
      return claimed
    },
    async release(id) {
      const record = clips.get(id)
      if (!record) return
      clips.set(id, { ...record, claimedAt: null, attempts: record.attempts + 1 })
    },
  }
}

let backend: PendingClipsBackend | null = null

function store(): PendingClipsBackend {
  if (!backend) backend = typeof indexedDB === 'undefined' ? memoryBackend() : indexedDbBackend()
  return backend
}

let records: PendingClip[] = []
let pendingNotice: string | null = null
let report: (key: string, message: string) => void = () => {
  // Nothing is mounted until the store activates with its reporter.
}
const storeListeners = new Set<() => void>()
// The earliest automatic attempt per record; a record with no entry waits for a trigger or a Retry.
// It is consumed by the attempt, so a claim another tab holds cannot spin the timer.
const dues = new Map<string, number>()
let timer: ReturnType<typeof setTimeout> | null = null
// The claim is the cross-tab guard; this is the same-tab one.
const inFlight = new Set<string>()
let activated = false
let watching = false

function publish() {
  storeListeners.forEach((listener) => listener())
}

/** 5 s, doubling, capped at 60 s: the wait before the attempt that follows `attempts` failures. */
function backoffDelay(attempts: number): number {
  return Math.min(BACKOFF_MS * 2 ** attempts, BACKOFF_CAP_MS)
}

/**
 * Arms the next attempt and accounts for the one that just failed. Past the cap the record is
 * parked: no timer, no entry, until a trigger or the owner's Retry re-arms the budget.
 */
function backOff(id: string, attempts: number) {
  records = records.map((record) => (record.id === id ? { ...record, attempts, claimedAt: null } : record))
  if (attempts >= MAX_AUTOMATIC_ATTEMPTS) {
    dues.delete(id)
    return
  }
  dues.set(id, Date.now() + backoffDelay(attempts))
}

/** One timer for the earliest due attempt; no polling loop. */
function schedule() {
  if (timer !== null) {
    clearTimeout(timer)
    timer = null
  }
  let earliest: number | null = null
  for (const at of dues.values()) {
    if (earliest === null || at < earliest) earliest = at
  }
  if (earliest === null) return
  timer = setTimeout(() => {
    timer = null
    void runDue()
  }, Math.max(0, earliest - Date.now()))
}

async function runDue() {
  const now = Date.now()
  const due = records.filter((record) => (dues.get(record.id) ?? Number.POSITIVE_INFINITY) <= now)
  await Promise.all(due.map((record) => attempt(record.id)))
  schedule()
}

async function remove(id: string): Promise<void> {
  dues.delete(id)
  records = records.filter((record) => record.id !== id)
  pendingNotice = null
  await store().remove(id)
}

/** Resets the automatic budget, in memory and in the store, so a release counts from zero again. */
async function resetAttempts(id: string): Promise<void> {
  const saved = records.find((record) => record.id === id)
  if (!saved || saved.attempts === 0) return
  const fresh: PendingClip = { ...saved, attempts: 0 }
  records = records.map((record) => (record.id === id ? fresh : record))
  await store().put(fresh)
}

async function attempt(id: string): Promise<void> {
  const saved = records.find((record) => record.id === id)
  // Already delivering here or in another tab: at most once.
  if (!saved || inFlight.has(id)) return
  dues.delete(id)
  inFlight.add(id)
  try {
    const claimed = await store().claim(id, Date.now(), CLAIM_TTL_MS)
    if (!claimed) return
    const result = await transcribeClip(claimed.blob)
    if (result.ok) {
      const text = result.text.trim()
      if (text === '') {
        await remove(id)
        pendingNotice = EMPTY_NOTICE
        return
      }
      // Appended before the record goes: a crash between the two re-delivers after the claim TTL,
      // which is the ordering that never loses a clip.
      appendDraft(claimed.key, text)
      await remove(id)
      return
    }
    if (result.retryable) {
      // Kept, not reported: the saved note is the state, and the next attempt may still land.
      await store().release(id)
      backOff(id, claimed.attempts + 1)
      return
    }
    // A clip the server cannot read is gone for good, so it is dropped and its error shown once.
    await remove(id)
    report(claimed.key, result.error)
  } finally {
    inFlight.delete(id)
    publish()
  }
}

function installTriggers() {
  if (watching) return
  watching = true
  window.addEventListener('online', onOnline)
  document.addEventListener('visibilitychange', onVisibilityChange)
}

function removeTriggers() {
  if (!watching) return
  watching = false
  window.removeEventListener('online', onOnline)
  document.removeEventListener('visibilitychange', onVisibilityChange)
}

function onOnline() {
  void retryAll()
}

function onVisibilityChange() {
  if (document.visibilityState === 'visible') void retryAll()
}

let savedCount = 0

function newId(): string {
  savedCount += 1
  // No crypto.randomUUID: it needs a secure context, and houston is also served over plain http.
  return `${Date.now().toString(36)}-${savedCount}-${Math.random().toString(36).slice(2, 8)}`
}

async function save(clip: { key: string; label: string; blob: Blob }): Promise<void> {
  const now = Date.now()
  const stored = await store().all()
  const { kept, dropped } = prune(stored, now)
  for (const gone of dropped) {
    dues.delete(gone.id)
    await store().remove(gone.id)
  }
  const record: PendingClip = {
    id: newId(),
    key: clip.key,
    label: clip.label,
    blob: clip.blob,
    size: clip.blob.size,
    createdAt: now,
    attempts: 0,
    claimedAt: null,
  }
  await store().put(record)
  records = [...kept, record]
  pendingNotice = dropped.length > 0 ? PRUNE_NOTICE : null
  dues.set(record.id, now + backoffDelay(0))
  publish()
  schedule()
}

async function activate(opts: { report: (key: string, message: string) => void }): Promise<void> {
  report = opts.report
  installTriggers()
  if (activated) return
  activated = true
  const loaded = await store().all()
  const { kept, dropped } = prune(loaded, Date.now())
  for (const gone of dropped) {
    dues.delete(gone.id)
    await store().remove(gone.id)
  }
  // A clip saved while this load was in flight is newer than the read, so it is kept too.
  records = [...kept, ...records.filter((saved) => !kept.some((record) => record.id === saved.id))]
  pendingNotice = dropped.length > 0 ? PRUNE_NOTICE : null
  publish()
  // A relaunched PWA on a live network needs no `online` event; offline, the triggers wait for one.
  if (navigator.onLine !== false) await Promise.all(kept.map((record) => attempt(record.id)))
  schedule()
}

async function retryAll(): Promise<void> {
  const all = records.map((record) => record.id)
  await Promise.all(all.map((id) => resetAttempts(id)))
  await Promise.all(all.map((id) => attempt(id)))
  schedule()
}

async function retry(id: string): Promise<void> {
  await resetAttempts(id)
  await attempt(id)
  schedule()
}

async function discard(id: string): Promise<void> {
  await remove(id)
  publish()
  schedule()
}

function onChange(listener: () => void): () => void {
  storeListeners.add(listener)
  return () => {
    storeListeners.delete(listener)
  }
}

function clips(): readonly PendingClip[] {
  return records
}

function notice(): string | null {
  return pendingNotice
}

function dismissNotice() {
  if (pendingNotice === null) return
  pendingNotice = null
  publish()
}

export const pendingClips: PendingClips = {
  save,
  activate,
  retryAll,
  retry,
  discard,
  onChange,
  clips,
  notice,
  dismissNotice,
}

/** Test isolation: the backend, the page listeners, the timer and the snapshot all go. */
export function setPendingClipsBackendForTest(next: PendingClipsBackend | null): void {
  backend = next
}

/**
 * Test isolation, matching `resetDictationForTest`: no trigger, timer or record outlives it. The
 * `onChange` listeners stay, because a store subscribes once and must still be told about the next
 * test's load.
 */
export function resetPendingClipsForTest(): void {
  if (timer !== null) clearTimeout(timer)
  timer = null
  dues.clear()
  inFlight.clear()
  records = []
  pendingNotice = null
  activated = false
  backend = null
  removeTriggers()
}
