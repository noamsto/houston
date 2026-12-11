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

/** What a claim found: this tab won it, another tab still holds it, or the store no longer has the record. */
export type ClaimResult = { state: 'claimed'; record: PendingClip } | { state: 'held' } | { state: 'gone' }

export type PendingClipsBackend = {
  all(): Promise<PendingClip[]>
  put(record: PendingClip): Promise<void>
  remove(id: string): Promise<void>
  /** Read-then-write of `claimedAt` in one transaction, so two tabs cannot both win. */
  claim(id: string, now: number, ttl: number): Promise<ClaimResult>
  /** Hands the claim back and counts the attempt that failed. */
  release(id: string): Promise<void>
  /**
   * Read-then-write of `attempts` in one transaction, like `claim`: only a record the store still holds
   * is reset, and a claim another tab holds is left alone.
   */
  resetAttempts(id: string): Promise<void>
  /** A lease on one composer key, so two tabs cannot append on top of each other; false while it is held. */
  claimKey(key: string, now: number, ttl: number): Promise<boolean>
  releaseKey(key: string): Promise<void>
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
const DB_VERSION = 2
const STORE = 'clips'
const LOCKS = 'locks'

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
// The append itself is a moment's work, so a key lease only has to outlive a crash between the two.
const KEY_LEASE_MS = 10_000
// How soon a clip comes due again when another tab holds its key: the append ahead of it is a moment away.
const KEY_BUSY_MS = 1_500

const PRUNE_NOTICE = 'Saved clips were cleared — a day old or storage full'
const EMPTY_NOTICE = 'Saved dictation had no speech in it'
const STORAGE_NOTICE = 'Saved dictation is kept in memory only — storage is unavailable'
const LOAD_NOTICE = 'Saved dictation could not be loaded — storage is unavailable'
const TOO_LARGE_NOTICE = 'Saved dictation is too large to keep'
const READ_FAILED_PREFIX = 'Saved dictation could not be read: '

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
      // Both stores are created on the upgrade, so a page that still holds a version 1 database gets
      // its key locks too.
      open.onupgradeneeded = () => {
        const db = open.result
        if (!db.objectStoreNames.contains(STORE)) db.createObjectStore(STORE, { keyPath: 'id' })
        if (!db.objectStoreNames.contains(LOCKS)) db.createObjectStore(LOCKS, { keyPath: 'key' })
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

async function inStore<T>(name: string, mode: IDBTransactionMode, run: (store: IDBObjectStore) => Promise<T>): Promise<T> {
  const opened = await openDatabase()
  return run(opened.transaction(name, mode).objectStore(name))
}

// The read and the write share one readwrite transaction: IndexedDB serialises those across tabs,
// so two tabs racing for the same clip cannot both see it unclaimed.
function claimInStore(clips: IDBObjectStore, id: string, now: number, ttl: number): Promise<ClaimResult> {
  return new Promise((resolve, reject) => {
    const read = clips.get(id) as IDBRequest<PendingClip | undefined>
    read.onsuccess = () => {
      const record = read.result
      if (!record) {
        resolve({ state: 'gone' })
        return
      }
      if (record.claimedAt !== null && now - record.claimedAt < ttl) {
        resolve({ state: 'held' })
        return
      }
      const claimed: PendingClip = { ...record, claimedAt: now }
      const write = clips.put(claimed)
      write.onsuccess = () => resolve({ state: 'claimed', record: claimed })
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

// Only `attempts` goes back, and only in a record that is still there: a whole-record write from this
// tab's copy would clear a claim another tab holds, or bring back a clip already delivered.
function resetAttemptsInStore(clips: IDBObjectStore, id: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const read = clips.get(id) as IDBRequest<PendingClip | undefined>
    read.onsuccess = () => {
      const record = read.result
      if (!record || record.attempts === 0) {
        resolve()
        return
      }
      const write = clips.put({ ...record, attempts: 0 })
      write.onsuccess = () => resolve()
      write.onerror = () => reject(write.error)
    }
    read.onerror = () => reject(read.error)
  })
}

// The same read-then-write in one transaction as the clip claim, on the key instead of the record: two
// tabs appending to one composer would otherwise lose one of the two transcripts.
function claimKeyInStore(locks: IDBObjectStore, key: string, now: number, ttl: number): Promise<boolean> {
  return new Promise((resolve, reject) => {
    const read = locks.get(key) as IDBRequest<{ key: string; at: number } | undefined>
    read.onsuccess = () => {
      const held = read.result
      if (held && now - held.at < ttl) {
        resolve(false)
        return
      }
      const write = locks.put({ key, at: now })
      write.onsuccess = () => resolve(true)
      write.onerror = () => reject(write.error)
    }
    read.onerror = () => reject(read.error)
  })
}

function indexedDbBackend(): PendingClipsBackend {
  return {
    all: () => inStore(STORE, 'readonly', (clips) => request(clips.getAll() as IDBRequest<PendingClip[]>)),
    put: (record) =>
      inStore(STORE, 'readwrite', async (clips) => {
        await request(clips.put(record))
      }),
    remove: (id) => inStore(STORE, 'readwrite', (clips) => request(clips.delete(id))),
    claim: (id, now, ttl) => inStore(STORE, 'readwrite', (clips) => claimInStore(clips, id, now, ttl)),
    release: (id) => inStore(STORE, 'readwrite', (clips) => releaseInStore(clips, id)),
    resetAttempts: (id) => inStore(STORE, 'readwrite', (clips) => resetAttemptsInStore(clips, id)),
    claimKey: (key, now, ttl) => inStore(LOCKS, 'readwrite', (locks) => claimKeyInStore(locks, key, now, ttl)),
    releaseKey: (key) => inStore(LOCKS, 'readwrite', (locks) => request(locks.delete(key))),
  }
}

/** The fallback for a browser without IndexedDB: the same rules, kept for this page only. */
export function memoryBackend(seed: readonly PendingClip[] = []): PendingClipsBackend {
  const clips = new Map<string, PendingClip>(seed.map((record) => [record.id, { ...record }]))
  const locks = new Map<string, number>()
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
      if (!record) return { state: 'gone' }
      if (record.claimedAt !== null && now - record.claimedAt < ttl) return { state: 'held' }
      const claimed: PendingClip = { ...record, claimedAt: now }
      clips.set(id, claimed)
      return { state: 'claimed', record: claimed }
    },
    async release(id) {
      const record = clips.get(id)
      if (!record) return
      clips.set(id, { ...record, claimedAt: null, attempts: record.attempts + 1 })
    },
    async resetAttempts(id) {
      const record = clips.get(id)
      if (!record) return
      clips.set(id, { ...record, attempts: 0 })
    },
    async claimKey(key, now, ttl) {
      const at = locks.get(key)
      if (at !== undefined && now - at < ttl) return false
      locks.set(key, now)
      return true
    },
    async releaseKey(key) {
      locks.delete(key)
    },
  }
}

let backend: PendingClipsBackend | null = null
let fellBack = false

function store(): PendingClipsBackend {
  if (!backend) backend = typeof indexedDB === 'undefined' ? memoryBackend() : indexedDbBackend()
  return backend
}

/**
 * Runs one write. A refusal latches the memory backend for the rest of the page and the write is tried
 * again there: a blocked, private or corrupt database keeps the clip rather than losing it. The owner
 * hears about it once, through the notice, because memory does not survive a reload.
 */
async function write<T>(op: (backend: PendingClipsBackend) => Promise<T>): Promise<T> {
  try {
    return await op(store())
  } catch (e) {
    // The fallback already took a write, so there is nothing further to try.
    if (fellBack) throw e
    return op(fellBackStore())
  }
}

/** The memory fallback for this page, latching it on the way. */
function fellBackStore(): PendingClipsBackend {
  if (!fellBack) {
    fellBack = true
    // What the page still shows is what the fallback keeps, so a clip loaded before the refusal is not
    // reported gone by the next claim.
    backend = memoryBackend(records)
    setNotice(STORAGE_NOTICE)
  }
  return store()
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
// Ids the owner discarded: an attempt already waiting on the server must not deliver them afterwards.
const discarded = new Set<string>()
let activated = false
let watching = false

function publish() {
  storeListeners.forEach((listener) => listener())
}

/**
 * The one place an outcome the owner must see is set. A composer is usually not mounted for a clip's
 * key at retry time, so this notice — not `report` — is what keeps a dropped clip from vanishing.
 */
function setNotice(message: string | null) {
  pendingNotice = message
  publish()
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

/** One timer for the earliest due attempt; no polling loop. A due whose clip is gone is dropped. */
function schedule() {
  if (timer !== null) {
    clearTimeout(timer)
    timer = null
  }
  let earliest: number | null = null
  for (const [id, at] of dues) {
    if (!records.some((record) => record.id === id)) {
      dues.delete(id)
      continue
    }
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
  try {
    // One at a time, so a clip that fails cannot stop the ones behind it, and the schedule below runs
    // whatever happens.
    for (const record of due) {
      try {
        await attempt(record.id)
      } catch {
        // attempt() keeps its own failures; nothing is left to say here.
      }
    }
  } finally {
    schedule()
  }
}

async function remove(id: string): Promise<void> {
  dues.delete(id)
  records = records.filter((record) => record.id !== id)
  await write((backend) => backend.remove(id))
}

/**
 * Resets the automatic budget for a release, in memory and in the store. Only `attempts` moves, and
 * only inside the store's own transaction: a claim another tab holds and a clip it already delivered
 * are both left alone.
 */
async function resetAttempts(id: string): Promise<void> {
  records = records.map((record) => (record.id === id ? { ...record, attempts: 0 } : record))
  await write((backend) => backend.resetAttempts(id))
}

async function attempt(id: string): Promise<void> {
  const saved = records.find((record) => record.id === id)
  // Already delivering here or in another tab: at most once.
  if (!saved || inFlight.has(id)) return
  dues.delete(id)
  inFlight.add(id)
  try {
    const claim = await write((backend) => backend.claim(id, Date.now(), CLAIM_TTL_MS))
    if (claim.state === 'held') {
      // Another tab holds it. It comes due again once that claim runs out, so a tab that died in the
      // middle of its request does not park this clip forever.
      dues.set(id, Date.now() + CLAIM_TTL_MS)
      return
    }
    if (claim.state === 'gone') {
      // The store no longer has it, so the note that still shows it goes with it.
      dues.delete(id)
      records = records.filter((record) => record.id !== id)
      return
    }
    const claimed = claim.record
    const result = await transcribeClip(claimed.blob)
    // The owner may have discarded it, or another tab delivered it, while the request was in flight.
    if (discarded.has(id) || !records.some((record) => record.id === id)) return
    if (result.ok) {
      const text = result.text.trim()
      if (text === '') {
        await remove(id)
        setNotice(EMPTY_NOTICE)
        return
      }
      if (!(await write((backend) => backend.claimKey(claimed.key, Date.now(), KEY_LEASE_MS)))) {
        // Another tab is appending to this key right now: the claim is handed back and the clip comes
        // due again in a moment, so the two transcripts land in sequence, never one over the other.
        await write((backend) => backend.release(id))
        records = records.map((record) => (record.id === id ? { ...record, attempts: claimed.attempts + 1, claimedAt: null } : record))
        dues.set(id, Date.now() + KEY_BUSY_MS)
        return
      }
      try {
        // Appended before the record goes: a crash between the two re-delivers after the claim TTL,
        // which is the ordering that never loses a clip.
        appendDraft(claimed.key, text)
        await remove(id)
      } finally {
        await write((backend) => backend.releaseKey(claimed.key))
      }
      return
    }
    if (result.retryable) {
      // Kept, not reported: the saved note is the state, and the next attempt may still land.
      await write((backend) => backend.release(id))
      backOff(id, claimed.attempts + 1)
      return
    }
    // A clip the server cannot read is gone for good: it is dropped and its error said once, in the
    // notice as well as the composer, because a composer for that key is usually not mounted here.
    await remove(id)
    setNotice(`${READ_FAILED_PREFIX}${result.error}`)
    report(claimed.key, result.error)
  } catch {
    // The store refused mid-attempt: the clip is still kept, so it comes due again rather than staying
    // parked with nothing to wake it.
    dues.set(id, Date.now() + backoffDelay(0))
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
  // One clip bigger than the whole budget can never fit beside anything, so it is not kept, and the
  // owner hears why instead of the clip quietly going missing.
  if (record.size > MAX_BYTES) {
    setNotice(TOO_LARGE_NOTICE)
    return
  }
  let dropped: PendingClip[] = []
  try {
    const stored = await store().all()
    // Pruned with the new clip in it, so the store never holds MAX_CLIPS + 1 or one clip over the budget.
    const pruned = prune([...stored, record], now)
    dropped = pruned.dropped
    for (const gone of dropped) {
      dues.delete(gone.id)
      await write((backend) => backend.remove(gone.id))
    }
    await write((backend) => backend.put(record))
  } catch {
    // The read failed, so the page falls back to memory and keeps the clip there: a retry can still
    // deliver it, and the notice says it will not survive a reload.
    await fellBackStore().put(record)
  }
  const removed = new Set(dropped.map((gone) => gone.id))
  // Merged, not replaced: a save that was in flight beside another must not drop that one's clip, and
  // must not bring back one that a concurrent delivery already took away.
  records = [...records.filter((saved) => saved.id !== record.id && !removed.has(saved.id)), record]
  discarded.delete(record.id)
  pendingNotice = fellBack ? STORAGE_NOTICE : dropped.length > 0 ? PRUNE_NOTICE : null
  dues.set(record.id, now + backoffDelay(0))
  publish()
  schedule()
}

async function activate(opts: { report: (key: string, message: string) => void }): Promise<void> {
  report = opts.report
  installTriggers()
  if (activated) return
  let loaded: PendingClip[]
  try {
    loaded = await store().all()
  } catch {
    // The store did not answer, so nothing is claimed as loaded: a later activation asks again, and
    // the notice says why the owner sees no saved clips.
    setNotice(LOAD_NOTICE)
    return
  }
  activated = true
  const { kept, dropped } = prune(loaded, Date.now())
  for (const gone of dropped) {
    dues.delete(gone.id)
    await write((backend) => backend.remove(gone.id))
  }
  for (const record of kept) discarded.delete(record.id)
  // A clip saved while this load was in flight is newer than the read, so it is kept too.
  records = [...kept, ...records.filter((saved) => !kept.some((record) => record.id === saved.id))]
  // Only a prune this load did is said: a notice the owner has not dismissed survives a reload.
  if (dropped.length > 0) pendingNotice = PRUNE_NOTICE
  publish()
  // A relaunched PWA on a live network needs no `online` event; offline, the triggers wait for one.
  if (navigator.onLine !== false) await Promise.all(kept.map((record) => attempt(record.id)))
  schedule()
}

async function retryAll(): Promise<void> {
  try {
    const all = records.map((record) => record.id)
    await Promise.all(all.map((id) => resetAttempts(id)))
    await Promise.all(all.map((id) => attempt(id)))
  } finally {
    schedule()
  }
}

async function retry(id: string): Promise<void> {
  await resetAttempts(id)
  await attempt(id)
  schedule()
}

async function discard(id: string): Promise<void> {
  // The tombstone: an attempt already waiting on the server must not append what the owner discarded.
  discarded.add(id)
  await remove(id)
  // The owner's own action is what clears a notice; a delivery in the background does not.
  pendingNotice = null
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
  fellBack = false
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
  discarded.clear()
  records = []
  pendingNotice = null
  activated = false
  fellBack = false
  backend = null
  removeTriggers()
}
