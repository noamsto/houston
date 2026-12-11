import { fetchSpeechPart } from '../api/speech'
import type { AssistantItem, ChatItem } from './chatModel'

/** Run states in which a turn is still in progress. */
export const WORKING_STATES: ReadonlySet<string> = new Set(['thinking', 'running', 'compacting'])

export type NarrationState = {
  id: string | null
  phase: 'idle' | 'loading' | 'playing' | 'error'
  error?: string
  truncated?: boolean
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
}

/** Plays one assistant message at a time from object URLs on a single shared audio element. */
export class NarrationPlayer {
  readonly runId: string
  private audio: HTMLAudioElement | null = null
  private current: Run | null = null
  private state: NarrationState = IDLE
  private listeners = new Set<() => void>()

  constructor(runId: string) {
    this.runId = runId
  }

  /** Call inside the user's gesture, before any await: iOS only honours play() there. */
  prime = (): void => {
    if (this.state.phase === 'loading' || this.state.phase === 'playing') return
    const audio = this.element()
    audio.src = SILENT_CLIP
    audio.play().catch(() => {})
  }

  play = (ref: MessageRef): Promise<void> => {
    this.stop()
    const run: Run = { ctl: new AbortController(), finish: () => {}, wake: null, url: null }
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

  getState = (): NarrationState => this.state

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

  private set(next: NarrationState): void {
    if (next === this.state || (next.phase === 'idle' && this.state.phase === 'idle')) return
    this.state = next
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
    run.finish()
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
    const fetchPart = (part: number) => fetchSpeechPart(this.runId, ref.epoch, ref.seq, part, run.ctl.signal)
    let part = 0
    let parts = 1
    let next: Promise<Awaited<ReturnType<typeof fetchSpeechPart>>> | null = fetchPart(0)
    while (part < parts && next) {
      const got = await next
      if (this.current !== run) return
      if (!got.ok) return this.end(run, { id: ref.id, phase: 'error', error: got.error })
      parts = got.parts
      next = part + 1 < parts ? fetchPart(part + 1) : null

      const previous = run.url
      run.url = URL.createObjectURL(got.blob)
      const audio = this.element()
      audio.src = run.url
      if (previous) URL.revokeObjectURL(previous)
      this.set(got.truncated ? { id: ref.id, phase: 'playing', truncated: true } : { id: ref.id, phase: 'playing' })

      const done = this.ended(run, audio)
      try {
        await audio.play()
      } catch {
        if (this.current !== run) return
        return this.end(run, { id: ref.id, phase: 'error', error: 'tap play to allow audio' })
      }
      const finished = await done
      if (this.current !== run) return
      if (!finished) return this.end(run, { id: ref.id, phase: 'error', error: 'audio failed' })
      part++
    }
    this.end(run, IDLE)
  }
}

/** Assistant items that arrived live after `sinceSeq` and are still worth speaking to the owner, oldest first. */
export function listenCandidates(
  items: ChatItem[],
  liveIds: ReadonlySet<string>,
  narrated: ReadonlySet<string>,
  sinceSeq: number,
): AssistantItem[] {
  return items
    .filter((it): it is AssistantItem => it.kind === 'assistant')
    .filter((it) => liveIds.has(it.id) && it.seq > sinceSeq && !it.commentary && !narrated.has(it.id) && it.narrate !== false)
    .sort((a, b) => a.seq - b.seq)
}
