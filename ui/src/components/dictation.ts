import { transcribeClip } from '../api/transcribe'
import { acquireMic, isSharedMic, stopOwnMic } from '../fleet/micSession'
import { clearPreRoll, takePreRoll, type PreRoll } from '../fleet/preRoll'
import { prependPreRoll } from '../fleet/wavClip'
import { pendingClips, resetPendingClipsForTest } from './pendingClips'
import { appendDraft } from './useComposerDraft'

// Web Speech API types (not in TS lib by default)
interface SpeechRecognitionEvent extends Event {
  results: SpeechRecognitionResultList
}
interface SpeechRecognitionResultList {
  readonly length: number
  item(index: number): SpeechRecognitionResult
  [index: number]: SpeechRecognitionResult
}
interface SpeechRecognitionResult {
  readonly length: number
  item(index: number): SpeechRecognitionAlternative
  [index: number]: SpeechRecognitionAlternative
  readonly isFinal: boolean
}
interface SpeechRecognitionAlternative {
  readonly transcript: string
  readonly confidence: number
}

type SpeechRecognitionLike = {
  lang: string
  continuous: boolean
  interimResults: boolean
  start: () => void
  stop: () => void
  onresult: ((e: SpeechRecognitionEvent) => void) | null
  onerror: ((e: { error?: string }) => void) | null
  onend: (() => void) | null
}

// Safari (iOS included) only ships the prefixed constructor.
function speechRecognitionCtor(): (new () => SpeechRecognitionLike) | undefined {
  // SAFETY: Web Speech has no TS lib types, so both constructors are read off `window` by name;
  // the cast only names the shape the spec defines, and validates nothing at runtime.
  const w = window as unknown as Record<string, (new () => SpeechRecognitionLike) | undefined>
  return w.SpeechRecognition ?? w.webkitSpeechRecognition
}

// Opus-in-webm where available (Chrome, Firefox); Safari records mp4.
const RECORDING_TYPES = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4']
const MAX_RECORDING_MS = 180_000
// A tap shorter than this is an accidental touch: its clip is dropped without a request or a saved note.
const MIN_RECORDING_MS = 700
// Off under vitest, where recordings start and stop in one tick.
let minRecordingMs = import.meta.env.MODE === 'test' ? 0 : MIN_RECORDING_MS

export function setMinRecordingMsForTest(ms: number): void {
  minRecordingMs = ms
}

export { MIN_RECORDING_MS }

function stopTracks(stream: MediaStream) {
  stopOwnMic(stream)
}

export type DictationSink = {
  onTranscript(text: string): void
  onError(message: string): void
  /** The live clip's microphone stream, once its recorder has started: hands-free conversation meters it. */
  onStream?(stream: MediaStream, preRoll?: PreRoll | null): void
  /** A clip too short or empty to transcribe was dropped without a word. */
  onDropped?(): void
}

/** One mounted hook: its composer key plus where its transcript should be delivered. */
export interface DictationHandle {
  key: string
  sink: DictationSink
}

/** A saved clip as the shell renders it: the record's blob stays in the store, never in the snapshot. */
export interface PendingClipView {
  id: string
  key: string
  label: string
  createdAt: number
  size: number
}

export interface DictationSnapshot {
  recording: { key: string; label: string } | null
  transcribing: readonly string[]
  /** A mounted composer is subscribed for the live capture's key: it names the capture itself. */
  claimed: boolean
  /** Clips whose transcription failed retryably: they are delivered to their key's draft by a retry. */
  pending: readonly PendingClipView[]
  /** Set when the caps or a day dropped saved clips; the owner dismisses it. */
  pendingNotice: string | null
}

export interface DictationStore {
  /** Begin recording for handle.key; finish any other live capture to its draft first. */
  start(handle: DictationHandle, opts: { label?: string; capture: 'clip' | 'speech' }): void
  /**
   * Finish the live capture for key (or the Web Speech session) and transcribe it; a capture still
   * waiting on the microphone is cancelled instead, since it holds no audio yet.
   */
  stop(key: string): void
  /** The only path that discards audio. */
  cancel(key: string): void
  subscribe(handle: DictationHandle): () => void
  subscribeStore(listener: () => void): () => void
  /** The owner's Retry for one saved clip: a fresh attempt budget, then a delivery to its key's draft. */
  retryPending(id: string): Promise<void>
  /** The owner's Discard: the clip is dropped undelivered. */
  discardPending(id: string): Promise<void>
  dismissPendingNotice(): void
  /** One cached object, swapped on change: a fresh object per call loops `useSyncExternalStore`. */
  getSnapshot(): DictationSnapshot
}

type CaptureBase = {
  key: string
  label: string
  /** The handle that started the capture; it alone may receive the transcript, and only while subscribed. */
  owner: DictationHandle | null
  /** Bumped by cancel and reset: a start, a stream or a transcription from an older attempt drops its result. */
  generation: number
  /** A hidden page must never feed a mounted sink, which would auto-send. */
  forced: boolean
}

type Capture =
  | (CaptureBase & { kind: 'starting' })
  | (CaptureBase & { kind: 'clip'; recorder: MediaRecorder; stream: MediaStream; timer: ReturnType<typeof setTimeout> })
  | (CaptureBase & { kind: 'speech'; recognition: SpeechRecognitionLike; stopped: boolean })

let live: Capture | null = null
const transcribing = new Set<string>()
const generations = new Map<string, number>()
let subscribed = new Set<DictationHandle>()
let storeListeners = new Set<() => void>()
let snapshot: DictationSnapshot = { recording: null, transcribing: [], claimed: false, pending: [], pendingNotice: null }
let watching = false
let engineStarted = false

function generationOf(key: string): number {
  return generations.get(key) ?? 0
}

function bumpGeneration(key: string): number {
  const next = generationOf(key) + 1
  generations.set(key, next)
  return next
}

function snapshotOf(): DictationSnapshot {
  const capture = live
  return {
    recording: capture ? { key: capture.key, label: capture.label } : null,
    transcribing: [...transcribing],
    claimed: capture !== null && [...subscribed].some((h) => h.key === capture.key),
    pending: pendingClips.clips().map((clip) => ({
      id: clip.id,
      key: clip.key,
      label: clip.label,
      createdAt: clip.createdAt,
      size: clip.size,
    })),
    pendingNotice: pendingClips.notice(),
  }
}

function unchanged(a: DictationSnapshot, b: DictationSnapshot): boolean {
  return (
    a.recording?.key === b.recording?.key &&
    a.recording?.label === b.recording?.label &&
    a.claimed === b.claimed &&
    a.transcribing.length === b.transcribing.length &&
    a.transcribing.every((key, i) => key === b.transcribing[i]) &&
    // A saved clip and its notice are the shell's only other state.
    a.pendingNotice === b.pendingNotice &&
    a.pending.length === b.pending.length &&
    a.pending.every((clip, i) => clip.id === b.pending[i].id)
  )
}

function publish() {
  syncWatching()
  const next = snapshotOf()
  if (unchanged(next, snapshot)) return
  snapshot = next
  storeListeners.forEach((listener) => listener())
}

// Idle apps hold no listeners, so only a live capture installs them.
function syncWatching() {
  const want = live !== null
  if (want === watching) return
  watching = want
  if (want) {
    document.addEventListener('visibilitychange', onVisibilityChange)
    window.addEventListener('pagehide', onPageHide)
  } else {
    document.removeEventListener('visibilitychange', onVisibilityChange)
    window.removeEventListener('pagehide', onPageHide)
  }
}

function onVisibilityChange() {
  if (document.visibilityState === 'hidden') hidePage()
}

function onPageHide() {
  hidePage()
}

function hidePage() {
  if (live) finish(live, true)
}

function deliver(capture: Capture, text: string) {
  const owner = capture.owner
  // Read here, not at finish time: a clip already with the backend was out of `live` when the page hid.
  if (capture.forced || document.visibilityState === 'hidden') {
    appendDraft(capture.key, text)
    return
  }
  if (owner && subscribed.has(owner)) {
    owner.sink.onTranscript(text)
    return
  }
  appendDraft(capture.key, text)
}

function report(key: string, owner: DictationHandle | null, message: string) {
  if (owner && subscribed.has(owner)) {
    owner.sink.onError(message)
    return
  }
  // The starting handle can be gone (a run switch) while this key's composer is mounted anew.
  for (const handle of subscribed) {
    if (handle.key === key) {
      handle.sink.onError(message)
      return
    }
  }
}

async function transcribe(capture: Capture, clip: Blob) {
  const result = await transcribeClip(clip)
  if (capture.generation !== generationOf(capture.key)) return
  transcribing.delete(capture.key)
  publish()
  if (!result.ok) {
    if (result.retryable) {
      // Offline, a timeout or a 5xx: the clip is kept and nothing is reported, because the saved note
      // is the state and a retry may still deliver it.
      try {
        await pendingClips.save({ key: capture.key, label: capture.label, blob: clip })
      } catch {
        // A clip that could not be kept reports where its failure would have gone.
        report(capture.key, capture.owner, result.error)
      }
      publish()
      return
    }
    report(capture.key, capture.owner, result.error)
    return
  }
  const text = result.text.trim()
  if (text) deliver(capture, text)
  else report(capture.key, capture.owner, 'no speech detected')
}

function finish(capture: Capture, forced: boolean) {
  if (forced) capture.forced = true
  if (capture.kind === 'starting') {
    // No audio exists before the stream arrives, so there is nothing to record or report.
    bumpGeneration(capture.key)
    live = null
    publish()
    return
  }
  if (capture.kind === 'clip') {
    live = null
    transcribing.add(capture.key)
    publish()
    clearTimeout(capture.timer)
    capture.recorder.stop()
    return
  }
  if (capture.stopped) return
  capture.stopped = true
  live = null
  transcribing.add(capture.key)
  publish()
  capture.recognition.stop()
}

async function startClip(handle: DictationHandle, label: string, generation: number): Promise<void> {
  const key = handle.key
  let stream: MediaStream
  try {
    stream = await acquireMic()
  } catch (e) {
    if (generation !== generationOf(key)) return
    live = null
    publish()
    report(key, handle, e instanceof DOMException && e.name === 'NotAllowedError' ? 'microphone permission denied' : 'microphone unavailable')
    return
  }
  if (generation !== generationOf(key)) {
    stopTracks(stream)
    return
  }
  live = null
  let timer: ReturnType<typeof setTimeout> | undefined
  try {
    const type = RECORDING_TYPES.find((t) => MediaRecorder.isTypeSupported(t))
    // Speech stays intelligible at 24 kbps Opus; the browser default is several times larger to upload.
    const recorder = new MediaRecorder(stream, { ...(type && { mimeType: type }), audioBitsPerSecond: 24_000 })
    const chunks: Blob[] = []
    // Taken before the recorder starts: what the owner said while the mic was closed to it leads the clip.
    const preRoll = isSharedMic(stream) ? takePreRoll() : null
    const startedAt = Date.now()
    recorder.ondataavailable = (e) => {
      if (e.data.size > 0) chunks.push(e.data)
    }
    timer = setTimeout(() => recorder.stop(), MAX_RECORDING_MS)
    const capture: Capture = { kind: 'clip', key, label, owner: handle, generation, forced: false, recorder, stream, timer }
    recorder.onstop = () => {
      // What the ring holds now is this turn's own tail: the next turn's pre-roll starts fresh.
      if (preRoll) clearPreRoll()
      stopTracks(stream)
      clearTimeout(capture.timer)
      if (live === capture) {
        // The recorder can end on its own, e.g. a headset disconnecting.
        live = null
        transcribing.add(key)
        publish()
      }
      if (generation !== generationOf(key)) return
      if (Date.now() - startedAt < minRecordingMs || chunks.length === 0) {
        transcribing.delete(key)
        publish()
        if (subscribed.has(handle)) handle.sink.onDropped?.()
        return
      }
      const clip = new Blob(chunks, { type: recorder.mimeType || 'audio/webm' })
      void (preRoll ? prependPreRoll(clip, preRoll) : Promise.resolve(clip)).then((full) => {
        if (generation !== generationOf(key)) return
        return transcribe(capture, full)
      })
    }
    live = capture
    recorder.start()
    publish()
    if (subscribed.has(handle)) handle.sink.onStream?.(stream, preRoll)
  } catch {
    if (timer) clearTimeout(timer)
    live = null
    stopTracks(stream)
    publish()
    report(key, handle, 'microphone unavailable')
  }
}

function startSpeech(handle: DictationHandle, label: string, generation: number) {
  const SpeechRecognitionCtor = speechRecognitionCtor()
  if (!SpeechRecognitionCtor) return
  const capture: Capture = {
    kind: 'speech',
    key: handle.key,
    label,
    owner: handle,
    generation,
    forced: false,
    stopped: false,
    recognition: new SpeechRecognitionCtor(),
  }
  const rec = capture.recognition
  // A stopped capture is no longer `live`, so a later cancel() cannot null these handlers; the
  // generation check is what stops it from delivering, reporting or clearing another capture's state.
  const stale = () => capture.generation !== generationOf(capture.key)
  rec.lang = 'en-US'
  rec.continuous = false
  rec.interimResults = false
  rec.onresult = (e: SpeechRecognitionEvent) => {
    if (stale()) return
    deliver(capture, e.results[0]?.[0]?.transcript ?? '')
  }
  rec.onerror = (e) => {
    if (stale()) return
    if (live === capture) live = null
    transcribing.delete(capture.key)
    publish()
    const code = e.error
    if (code !== 'no-speech' && code !== 'aborted') {
      report(capture.key, capture.owner, code === 'not-allowed' || code === 'service-not-allowed' ? 'microphone permission denied' : 'speech recognition failed')
    }
  }
  rec.onend = () => {
    if (stale()) return
    if (live === capture) live = null
    transcribing.delete(capture.key)
    publish()
  }
  live = capture
  publish()
  rec.start()
}

function start(handle: DictationHandle, opts: { label?: string; capture: 'clip' | 'speech' }) {
  const key = handle.key
  if (live?.key === key) return
  if (transcribing.has(key)) return
  // Another key starting supersedes a pending getUserMedia (nothing recorded yet); a live clip still
  // goes to its owner.
  if (live) finish(live, live.kind === 'starting')
  const generation = bumpGeneration(key)
  const label = opts.label ?? ''
  if (opts.capture === 'speech') {
    startSpeech(handle, label, generation)
    return
  }
  live = { kind: 'starting', key, label, owner: handle, generation, forced: false }
  publish()
  void startClip(handle, label, generation)
}

function stop(key: string) {
  if (!live || live.key !== key) return
  // A stop before the stream arrives has no audio: it discards the attempt, like a cancel.
  if (live.kind === 'starting') return cancel(key)
  finish(live, false)
}

function cancel(key: string) {
  bumpGeneration(key)
  const capture = live?.key === key ? live : null
  if (capture) live = null
  if (capture?.kind === 'clip') {
    clearTimeout(capture.timer)
    capture.recorder.stop()
    stopTracks(capture.stream)
  }
  if (capture?.kind === 'speech') {
    // stop() still delivers a final result, which a cancel must discard.
    capture.recognition.onresult = null
    capture.recognition.onend = null
    capture.recognition.onerror = null
    capture.recognition.stop()
  }
  transcribing.delete(key)
  publish()
}

function subscribe(handle: DictationHandle) {
  subscribed.add(handle)
  // A mounting or unmounting composer takes over, or gives back, the note the shell shows.
  if (live) publish()
  return () => {
    subscribed.delete(handle)
    if (live) publish()
  }
}

// A bad clip's error reaches the composer mounted for its key through the engine's `report` seam, as
// a live failure does.
function startEngine() {
  if (engineStarted) return
  engineStarted = true
  void pendingClips.activate({ report: (key, message) => report(key, null, message) })
  pendingClips.onChange(publish)
}

function subscribeStore(listener: () => void) {
  storeListeners.add(listener)
  startEngine()
  return () => {
    storeListeners.delete(listener)
  }
}

async function retryPending(id: string) {
  await pendingClips.retry(id)
  publish()
}

async function discardPending(id: string) {
  await pendingClips.discard(id)
  publish()
}

function dismissPendingNotice() {
  pendingClips.dismissNotice()
  publish()
}

function getSnapshot(): DictationSnapshot {
  return snapshot
}

export const dictation: DictationStore = {
  start,
  stop,
  cancel,
  subscribe,
  subscribeStore,
  retryPending,
  discardPending,
  dismissPendingNotice,
  getSnapshot,
}

/** Test isolation, matching `resetTranscribeEnabledForTest` in `../api/transcribe`: silent, so nothing is delivered or appended. */
export function resetDictationForTest(): void {
  const capture = live
  live = null
  if (capture) {
    bumpGeneration(capture.key)
    if (capture.kind === 'clip') {
      clearTimeout(capture.timer)
      capture.recorder.onstop = null
      capture.recorder.stop()
      stopTracks(capture.stream)
    }
    if (capture.kind === 'speech') {
      capture.recognition.onresult = null
      capture.recognition.onend = null
      capture.recognition.onerror = null
      capture.recognition.stop()
    }
  }
  for (const key of [...generations.keys()]) bumpGeneration(key)
  transcribing.clear()
  subscribed = new Set()
  storeListeners = new Set()
  engineStarted = false
  resetPendingClipsForTest()
  snapshot = { recording: null, transcribing: [], claimed: false, pending: [], pendingNotice: null }
  syncWatching()
}
