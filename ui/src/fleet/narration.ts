import { fetchSpeechPart } from '../api/speech'
import type { AssistantItem, ChatItem } from './chatModel'
import { pausesIn } from './speechTiming'

/** Run states in which a turn is still in progress. */
export const WORKING_STATES: ReadonlySet<string> = new Set(['thinking', 'running', 'compacting'])

export type NarrationState = {
  id: string | null
  phase: 'idle' | 'loading' | 'playing' | 'paused' | 'error'
  error?: string
  truncated?: boolean
}

/** Where playback is inside the message being read. */
export interface SpeechPosition {
  id: string
  /** Counts `play` calls, so a replay of one message is told apart. */
  play: number
  part: number
  /** The spoken text of each part up to this one; '' where the server sent none. */
  texts: readonly string[]
  time: number
  duration: number
  silences: [number, number][]
}

export interface MessageRef {
  id: string
  epoch: string
  seq: number
}

// 44-byte WAV header plus 240 zero samples: just enough for play() to count as a user-gesture unlock.
const SILENT_CLIP = 'data:audio/wav;base64,UklGRgQCAABXQVZFZm10IBAAAAABAAEAQB8AAIA+AAACABAAZGF0YeABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA='

const IDLE: NarrationState = { id: null, phase: 'idle' }

interface Run {
  ctl: AbortController
  finish: () => void
  wake: (() => void) | null
  url: string | null
  /** A pause is in force: `narrate` waits instead of starting the next clip. */
  paused: boolean
  /** The current part's audio has been started and has not ended. */
  playing: boolean
  truncated: boolean
  /** Set while `narrate` waits at the pause gate. */
  release: (() => void) | null
  id: string
  play: number
  part: number
  texts: string[]
  /** The loaded clip's length and pauses; null when it could not be read. */
  clip: ReturnType<typeof pausesIn>
}

const speaking = new Set<NarrationPlayer>()

/** Whether any run's narration is loading or playing right now. */
export function isNarrating(): boolean {
  return speaking.size > 0
}

/** Plays one assistant message at a time from object URLs on a single shared audio element. */
export class NarrationPlayer {
  readonly runId: string
  private audio: HTMLAudioElement | null = null
  private current: Run | null = null
  private state: NarrationState = IDLE
  private listeners = new Set<() => void>()
  private plays = 0

  constructor(runId: string) {
    this.runId = runId
  }

  /** Call inside the user's gesture, before any await: iOS only honours play() there. */
  prime = (): void => {
    if (this.state.phase !== 'idle' && this.state.phase !== 'error') return
    const audio = this.element()
    audio.src = SILENT_CLIP
    audio.play().catch(() => {})
  }

  play = (ref: MessageRef): Promise<void> => {
    this.stop()
    const run: Run = { ctl: new AbortController(), finish: () => {}, wake: null, url: null, paused: false, playing: false, truncated: false, release: null, id: ref.id, play: ++this.plays, part: 0, texts: [], clip: null }
    this.current = run
    this.set({ id: ref.id, phase: 'loading' })
    return new Promise<void>((resolve) => {
      run.finish = resolve
      void this.narrate(run, ref)
    })
  }

  stop = (): void => {
    const run = this.current
    if (!run) {
      this.set(IDLE)
      return
    }
    this.end(run, IDLE)
  }

  /** Holds the clip where it is. While a clip still loads the pause is armed: it loads and waits at its start. */
  pause = (): void => {
    const run = this.current
    if (!run || run.paused) return
    run.paused = true
    if (run.playing) this.audio?.pause()
    this.set(this.shown(run, 'paused'))
  }

  resume = (): void => {
    const run = this.current
    if (!run?.paused) return
    run.paused = false
    if (run.release) {
      run.release()
      this.set(this.shown(run, 'loading'))
      return
    }
    this.set(this.shown(run, run.playing ? 'playing' : 'loading'))
    if (!run.playing) return
    this.audio?.play().catch(() => this.end(run, { id: this.state.id, phase: 'error', error: 'tap play to allow audio' }))
  }

  getState = (): NarrationState => this.state

  /** Null unless a clip with known spoken text has started. */
  position = (): SpeechPosition | null => {
    const run = this.current
    const audio = this.audio
    if (!run?.playing || !audio || !run.texts[run.part]) return null
    const duration = run.clip?.duration ?? audio.duration
    if (!Number.isFinite(duration) || duration <= 0) return null
    const { id, play, part, texts, clip } = run
    return { id, play, part, texts, time: audio.currentTime, duration, silences: clip?.silences ?? [] }
  }

  subscribe = (fn: () => void): (() => void) => {
    this.listeners.add(fn)
    return () => {
      this.listeners.delete(fn)
    }
  }

  dispose = (): void => {
    this.stop()
    const audio = this.audio
    if (!audio) return
    audio.pause()
    audio.removeAttribute('src')
    this.audio = null
  }

  private element(): HTMLAudioElement {
    this.audio ??= new Audio()
    return this.audio
  }

  private shown(run: Run, phase: 'loading' | 'playing' | 'paused'): NarrationState {
    const id = this.state.id
    return run.truncated ? { id, phase, truncated: true } : { id, phase }
  }

  private set(next: NarrationState): void {
    if (next === this.state || (next.phase === 'idle' && this.state.phase === 'idle')) return
    this.state = next
    if (next.phase === 'loading' || next.phase === 'playing') speaking.add(this)
    else speaking.delete(this)
    for (const fn of [...this.listeners]) fn()
  }

  private end(run: Run, next: NarrationState): void {
    if (this.current !== run) return
    this.current = null
    run.ctl.abort()
    this.audio?.pause()
    this.revoke(run)
    this.set(next)
    run.wake?.()
    run.release?.()
    run.finish()
  }

  private waitForResume(run: Run): Promise<void> {
    return new Promise<void>((release) => {
      run.release = () => {
        run.release = null
        release()
      }
    })
  }

  private revoke(run: Run): void {
    if (!run.url) return
    URL.revokeObjectURL(run.url)
    run.url = null
  }

  private ended(run: Run, audio: HTMLAudioElement): Promise<boolean> {
    return new Promise<boolean>((resolve) => {
      const settle = (ok: boolean) => () => {
        audio.removeEventListener('ended', onEnded)
        audio.removeEventListener('error', onError)
        run.wake = null
        resolve(ok)
      }
      const onEnded = settle(true)
      const onError = settle(false)
      audio.addEventListener('ended', onEnded)
      audio.addEventListener('error', onError)
      run.wake = onEnded
    })
  }

  private async narrate(run: Run, ref: MessageRef): Promise<void> {
    type PartPromise = Promise<Awaited<ReturnType<typeof fetchSpeechPart>>>
    const inflight = new Map<number, PartPromise>()
    let part = 0
    let parts = 1
    const fetchPart = (index: number): PartPromise => {
      const existing = inflight.get(index)
      if (existing) return existing
      const p = fetchSpeechPart(this.runId, ref.epoch, ref.seq, index, run.ctl.signal, (meta) => {
        if (this.current !== run) return
        if (index === part && index + 1 < meta.parts) void fetchPart(index + 1)
      })
      inflight.set(index, p)
      return p
    }
    void fetchPart(0)
    while (part < parts) {
      const got = await fetchPart(part)
      inflight.delete(part)
      if (this.current !== run) return
      if (!got.ok) return this.end(run, { id: ref.id, phase: 'error', error: got.error })
      parts = got.parts
      if (got.truncated) run.truncated = true
      if (part + 1 < parts) void fetchPart(part + 1)
      // Read before the pause gate, so a stop or pause meanwhile is still honoured.
      const clip = got.text ? await got.blob.arrayBuffer().then(pausesIn, () => null) : null
      if (this.current !== run) return

      const previous = run.url
      run.url = URL.createObjectURL(got.blob)
      const audio = this.element()
      audio.src = run.url
      if (previous) URL.revokeObjectURL(previous)
      run.part = part
      run.texts = [...run.texts.slice(0, part), got.text ?? '']
      run.clip = clip
      // A pause that lands while a clip loads, or between two parts, keeps the phase `paused`
      // and holds the next clip at its start until Resume.
      if (run.paused) await this.waitForResume(run)
      if (this.current !== run) return
      this.set(this.shown(run, 'playing'))

      const done = this.ended(run, audio)
      run.playing = true
      for (;;) {
        try {
          await audio.play()
          break
        } catch {
          if (this.current !== run) return
          // pause() during the start rejects play() with an AbortError: start again on Resume.
          if (!run.paused) return this.end(run, { id: ref.id, phase: 'error', error: 'tap play to allow audio' })
          await this.waitForResume(run)
          if (this.current !== run) return
          this.set(this.shown(run, 'playing'))
        }
      }
      const finished = await done
      run.playing = false
      if (this.current !== run) return
      if (!finished) return this.end(run, { id: ref.id, phase: 'error', error: 'audio failed' })
      part++
    }
    this.end(run, IDLE)
  }
}

/** How long nothing may be narrated before an interim note is spoken. */
export const QUIET_MS = 20_000

const liveNew = (items: ChatItem[], liveIds: ReadonlySet<string>, narrated: ReadonlySet<string>, sinceSeq: number): AssistantItem[] =>
  items
    .filter((it): it is AssistantItem => it.kind === 'assistant')
    .filter((it) => liveIds.has(it.id) && it.seq > sinceSeq && !narrated.has(it.id) && it.narrate !== false)
    .sort((a, b) => a.seq - b.seq)

/** Assistant items that arrived live after `sinceSeq` and are still worth speaking to the owner, oldest first. */
export function listenCandidates(
  items: ChatItem[],
  liveIds: ReadonlySet<string>,
  narrated: ReadonlySet<string>,
  sinceSeq: number,
): AssistantItem[] {
  return liveNew(items, liveIds, narrated, sinceSeq).filter((it) => !it.commentary)
}

/** Interim notes (commentary) that arrived live after `sinceSeq` and were not yet spoken or dropped, oldest first. */
export function interimCandidates(
  items: ChatItem[],
  liveIds: ReadonlySet<string>,
  narrated: ReadonlySet<string>,
  sinceSeq: number,
): AssistantItem[] {
  return liveNew(items, liveIds, narrated, sinceSeq).filter((it) => it.commentary)
}
