import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { fetchTranscribeEnabled, transcribeClip } from '../api/transcribe'
import { dictation, resetDictationForTest } from './dictation'
import { useVoiceInput } from './composerHooks'
import { memoryBackend, resetPendingClipsForTest, setPendingClipsBackendForTest } from './pendingClips'

vi.mock('../api/transcribe')

class FakeRecorder {
  static instances: FakeRecorder[] = []
  static supported = ['audio/webm']
  static deferStop = false
  static emptyClip = false
  static startThrows = false
  static isTypeSupported = (type: string) => FakeRecorder.supported.includes(type)
  state: 'inactive' | 'recording' = 'inactive'
  mimeType: string
  ondataavailable: ((e: { data: Blob }) => void) | null = null
  onstop: (() => void) | null = null
  options: { mimeType?: string; audioBitsPerSecond?: number } | undefined
  constructor(_stream: MediaStream, options?: { mimeType?: string; audioBitsPerSecond?: number }) {
    this.options = options
    this.mimeType = options?.mimeType ?? ''
    FakeRecorder.instances.push(this)
  }
  start() {
    if (FakeRecorder.startThrows) throw new DOMException('x', 'InvalidStateError')
    this.state = 'recording'
  }
  stop() {
    this.state = 'inactive'
    if (!FakeRecorder.emptyClip) this.ondataavailable?.({ data: new Blob(['audio'], { type: this.mimeType }) })
    if (FakeRecorder.deferStop) queueMicrotask(() => this.onstop?.())
    else this.onstop?.()
  }
}

const track = { stop: vi.fn() }
const getUserMedia = vi.fn()

// The store outlives a mount, so it outlives a test too. Each module graph that can record holds
// its own instance; the static one stays first, the ones a `load()` builds are appended.
const resets: Array<() => void> = [resetDictationForTest]

// The store finishes a live capture when the page goes hidden; happy-dom keeps the getter on Document.prototype.
const visibilityDescriptor = Object.getOwnPropertyDescriptor(document, 'visibilityState')

function hidePage() {
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' })
  document.dispatchEvent(new Event('visibilitychange'))
}

function restoreVisibility() {
  if (visibilityDescriptor) Object.defineProperty(document, 'visibilityState', visibilityDescriptor)
  else delete (document as unknown as Record<string, unknown>).visibilityState
}

function draftText(key: string): string | null {
  const raw = localStorage.getItem(`houston-draft:${key}`)
  return raw === null ? null : (JSON.parse(raw) as { t: string }).t
}

function setup(onTranscript = vi.fn(), onError = vi.fn(), key = 'chat:A', label?: string) {
  const view = renderHook(() => useVoiceInput(onTranscript, onError, key, label))
  return { ...view, onTranscript, onError }
}

async function ready(view: ReturnType<typeof setup>) {
  await waitFor(() => expect(view.result.current.supported).toBe(true))
}

async function toggle(view: ReturnType<typeof setup>) {
  await act(async () => {
    view.result.current.toggle()
  })
}

beforeEach(() => {
  FakeRecorder.instances = []
  FakeRecorder.supported = ['audio/webm']
  FakeRecorder.deferStop = false
  FakeRecorder.emptyClip = false
  FakeRecorder.startThrows = false
  track.stop.mockClear()
  getUserMedia.mockReset()
  getUserMedia.mockResolvedValue({ getTracks: () => [track] })
  vi.stubGlobal('MediaRecorder', FakeRecorder)
  vi.stubGlobal('navigator', { ...navigator, mediaDevices: { getUserMedia } })
  vi.mocked(fetchTranscribeEnabled).mockResolvedValue(true)
  vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: 'hello world' })
  // A saved clip's engine must never reach a real IndexedDB in a test.
  setPendingClipsBackendForTest(memoryBackend())
})

afterEach(() => {
  // Drain every graph's store; the static instance stays put for the next test.
  resets.forEach((reset) => reset())
  resets.length = 1
  resetPendingClipsForTest()
  restoreVisibility()
  localStorage.clear()
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('useVoiceInput recorded path', () => {
  it('is supported once the server reports a transcription endpoint, without Web Speech', async () => {
    const view = setup()
    expect(view.result.current.supported).toBe(false)
    await ready(view)
  })

  it('records and posts audio/mp4 when the recorder supports only mp4, as on iOS Safari', async () => {
    FakeRecorder.supported = ['audio/mp4']
    const view = setup()
    await ready(view)
    await toggle(view)
    expect(FakeRecorder.instances[0].options).toEqual({ mimeType: 'audio/mp4', audioBitsPerSecond: 24000 })
    await toggle(view)
    await waitFor(() => expect(view.onTranscript).toHaveBeenCalledWith('hello world'))
    expect(vi.mocked(transcribeClip).mock.calls[0][0].type).toBe('audio/mp4')
  })

  it('records on the first toggle and delivers the transcript on the second', async () => {
    const view = setup()
    await ready(view)

    await toggle(view)
    expect(getUserMedia).toHaveBeenCalledWith({ audio: true })
    expect(FakeRecorder.instances[0].options).toEqual({ mimeType: 'audio/webm', audioBitsPerSecond: 24000 })
    expect(view.result.current.listening).toBe(true)

    await toggle(view)
    await waitFor(() => expect(view.onTranscript).toHaveBeenCalledWith('hello world'))
    expect(view.result.current).toMatchObject({ listening: false, transcribing: false })
    expect(track.stop).toHaveBeenCalled()
    expect(view.onError).not.toHaveBeenCalled()
  })

  it('ignores a second tap while the recorder is still stopping', async () => {
    FakeRecorder.deferStop = true
    const view = setup()
    await ready(view)
    await toggle(view)

    // Synchronous acts: the recorder's stop event has not fired yet.
    act(() => view.result.current.toggle())
    expect(view.result.current).toMatchObject({ listening: false, transcribing: true })
    act(() => view.result.current.toggle())
    await act(async () => {})

    expect(FakeRecorder.instances).toHaveLength(1)
    expect(getUserMedia).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(view.onTranscript).toHaveBeenCalledWith('hello world'))
    expect(transcribeClip).toHaveBeenCalledTimes(1)
    expect(view.result.current.transcribing).toBe(false)
  })

  it('clears busy when the recorder produced an empty clip', async () => {
    FakeRecorder.deferStop = true
    FakeRecorder.emptyClip = true
    const view = setup()
    await ready(view)

    await toggle(view)
    await toggle(view)

    expect(view.onError).toHaveBeenCalledWith('no speech detected')
    expect(transcribeClip).not.toHaveBeenCalled()
    expect(view.result.current).toMatchObject({ listening: false, transcribing: false })
  })

  it('posts a clip typed by the recorder, falling back to audio/webm', async () => {
    FakeRecorder.supported = []
    const view = setup()
    await ready(view)

    await toggle(view)
    expect(FakeRecorder.instances[0].options).toEqual({ audioBitsPerSecond: 24000 })
    await toggle(view)

    await waitFor(() => expect(transcribeClip).toHaveBeenCalled())
    const clip = vi.mocked(transcribeClip).mock.calls[0][0]
    expect(clip.type).toBe('audio/webm')
    expect(clip.size).toBeGreaterThan(0)
  })

  it('is busy while the clip is being transcribed', async () => {
    let finish: (r: { ok: true; text: string }) => void = () => {}
    vi.mocked(transcribeClip).mockReturnValue(new Promise((r) => { finish = r }))
    const view = setup()
    await ready(view)

    await toggle(view)
    await toggle(view)
    expect(view.result.current).toMatchObject({ listening: false, transcribing: true })

    await act(async () => finish({ ok: true, text: 'done' }))
    expect(view.result.current.transcribing).toBe(false)
    expect(view.onTranscript).toHaveBeenCalledWith('done')
  })

  it.each([
    ['NotAllowedError', 'microphone permission denied'],
    ['NotFoundError', 'microphone unavailable'],
  ])('reports %s as "%s" and records nothing', async (name, message) => {
    getUserMedia.mockRejectedValue(new DOMException('x', name))
    const view = setup()
    await ready(view)

    await toggle(view)
    expect(view.onError).toHaveBeenCalledWith(message)
    expect(FakeRecorder.instances).toHaveLength(0)
    expect(view.result.current.listening).toBe(false)
  })

  it('reports an empty transcript as no speech detected', async () => {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: '  ' })
    const view = setup()
    await ready(view)

    await toggle(view)
    await toggle(view)
    await waitFor(() => expect(view.onError).toHaveBeenCalledWith('no speech detected'))
    expect(view.onTranscript).not.toHaveBeenCalled()
  })

  it('keeps a clip whose endpoint answered 5xx as a saved note instead of reporting it', async () => {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'transcription endpoint returned HTTP 502: quota', retryable: true })
    const view = setup()
    await ready(view)

    await toggle(view)
    await toggle(view)

    await waitFor(() => expect(dictation.getSnapshot().pending).toHaveLength(1))
    expect(dictation.getSnapshot().pending[0]).toMatchObject({ key: 'chat:A' })
    expect(view.onError).not.toHaveBeenCalled()
    expect(view.onTranscript).not.toHaveBeenCalled()
    expect(view.result.current.transcribing).toBe(false)
    expect(draftText('chat:A')).toBeNull()
  })

  it('surfaces a bad clip\'s error verbatim and keeps nothing', async () => {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'content type must be audio/*', retryable: false })
    const view = setup()
    await ready(view)

    await toggle(view)
    await toggle(view)
    await waitFor(() => expect(view.onError).toHaveBeenCalledWith('content type must be audio/*'))
    expect(view.onTranscript).not.toHaveBeenCalled()
    expect(view.result.current.transcribing).toBe(false)
    expect(dictation.getSnapshot().pending).toEqual([])
    expect(draftText('chat:A')).toBeNull()
  })

  it('cancel discards the recording without posting it and stops the microphone', async () => {
    const view = setup()
    await ready(view)

    await toggle(view)
    act(() => view.result.current.cancel())

    expect(view.result.current.listening).toBe(false)
    expect(track.stop).toHaveBeenCalled()
    expect(transcribeClip).not.toHaveBeenCalled()
    expect(view.onTranscript).not.toHaveBeenCalled()
    expect(view.onError).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBeNull()
  })

  it('cancel while transcribing drops the late result', async () => {
    let finish: (r: { ok: true; text: string }) => void = () => {}
    vi.mocked(transcribeClip).mockReturnValue(new Promise((r) => { finish = r }))
    const view = setup()
    await ready(view)

    await toggle(view)
    await toggle(view)
    act(() => view.result.current.cancel())
    expect(view.result.current.transcribing).toBe(false)

    await act(async () => finish({ ok: true, text: 'late' }))
    expect(view.onTranscript).not.toHaveBeenCalled()
  })

  it('cancel while the permission prompt is open stops the stream once it arrives', async () => {
    let grant: (s: unknown) => void = () => {}
    getUserMedia.mockReturnValue(new Promise((r) => { grant = r }))
    const view = setup()
    await ready(view)

    await toggle(view)
    act(() => view.result.current.cancel())
    await act(async () => grant({ getTracks: () => [track] }))

    expect(track.stop).toHaveBeenCalled()
    expect(FakeRecorder.instances).toHaveLength(0)
    expect(view.result.current.listening).toBe(false)
  })

  it('cancels a stop during the permission prompt without recording, reporting or drafting', async () => {
    let grant: (s: unknown) => void = () => {}
    getUserMedia.mockReturnValue(new Promise((r) => { grant = r }))
    const view = setup()
    await ready(view)

    await toggle(view)
    // The stream is still pending, so no audio exists: a stop must discard the attempt.
    await toggle(view)
    await act(async () => grant({ getTracks: () => [track] }))

    expect(FakeRecorder.instances).toHaveLength(0)
    expect(track.stop).toHaveBeenCalled()
    expect(transcribeClip).not.toHaveBeenCalled()
    expect(view.onTranscript).not.toHaveBeenCalled()
    expect(view.onError).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBeNull()
    expect(view.result.current).toMatchObject({ listening: false, transcribing: false })
  })

  it('stops by itself at the maximum clip length', async () => {
    const view = setup()
    await ready(view)
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })

    await toggle(view)
    expect(FakeRecorder.instances[0].state).toBe('recording')
    await act(async () => {
      vi.advanceTimersByTime(180_000)
    })

    expect(FakeRecorder.instances[0].state).toBe('inactive')
    expect(view.result.current.listening).toBe(false)
    expect(transcribeClip).toHaveBeenCalled()
  })

  it('drops the auto-stop timer and releases the microphone when the recorder fails to start', async () => {
    FakeRecorder.startThrows = true
    const view = setup()
    await ready(view)
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })

    await toggle(view)

    expect(view.onError).toHaveBeenCalledWith('microphone unavailable')
    expect(track.stop).toHaveBeenCalled()
    expect(vi.getTimerCount()).toBe(0)
    expect(view.result.current.listening).toBe(false)
  })

  it('keeps the recorder and the microphone alive on unmount', async () => {
    const view = setup()
    await ready(view)
    await toggle(view)

    view.unmount()

    expect(FakeRecorder.instances[0].state).toBe('recording')
    expect(track.stop).not.toHaveBeenCalled()

    act(() => dictation.stop('chat:A'))
    await waitFor(() => expect(transcribeClip).toHaveBeenCalledTimes(1))
    expect(draftText('chat:A')).toBe('hello world')
  })

  it('a result that arrives after unmount goes to the draft', async () => {
    let finish: (r: { ok: true; text: string }) => void = () => {}
    vi.mocked(transcribeClip).mockReturnValue(new Promise((r) => { finish = r }))
    const view = setup()
    await ready(view)
    await toggle(view)
    await toggle(view)

    view.unmount()
    await act(async () => finish({ ok: true, text: 'late' }))

    expect(view.onTranscript).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBe('late')
  })

  it('starts the recording when the stream is granted after unmount', async () => {
    let grant: (s: unknown) => void = () => {}
    getUserMedia.mockReturnValue(new Promise((r) => { grant = r }))
    const view = setup()
    await ready(view)
    await toggle(view)

    view.unmount()
    await act(async () => grant({ getTracks: () => [track] }))

    expect(FakeRecorder.instances).toHaveLength(1)
    expect(FakeRecorder.instances[0].state).toBe('recording')
    expect(track.stop).not.toHaveBeenCalled()

    act(() => dictation.stop('chat:A'))
    await waitFor(() => expect(transcribeClip).toHaveBeenCalledTimes(1))
    expect(draftText('chat:A')).toBe('hello world')
  })

  it('finishes a clip for the run whose composer went away and puts the transcript in its draft', async () => {
    const a = setup(vi.fn(), vi.fn(), 'chat:A')
    await ready(a)
    await toggle(a)

    a.unmount()

    const b = setup(vi.fn(), vi.fn(), 'chat:B')
    await ready(b)
    await toggle(b)

    await waitFor(() => expect(transcribeClip).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(draftText('chat:A')).toBe('hello world'))
    expect(b.onTranscript).not.toHaveBeenCalled()
  })

  it('leaves a live capture alone when a second hook for the same key mounts', async () => {
    const a = setup(vi.fn(), vi.fn(), 'chat:A')
    await ready(a)
    await toggle(a)

    const twin = setup(vi.fn(), vi.fn(), 'chat:A')
    await ready(twin)

    expect(FakeRecorder.instances[0].state).toBe('recording')
    expect(track.stop).not.toHaveBeenCalled()

    act(() => dictation.stop('chat:A'))
    await waitFor(() => expect(transcribeClip).toHaveBeenCalledTimes(1))
    expect(a.onTranscript).toHaveBeenCalledWith('hello world')
    expect(twin.onTranscript).not.toHaveBeenCalled()
  })

  it('stops the recording on a hidden page and puts the transcript in the draft without sending', async () => {
    const view = setup()
    await ready(view)
    await toggle(view)

    act(() => hidePage())

    await waitFor(() => expect(transcribeClip).toHaveBeenCalledTimes(1))
    expect(vi.mocked(transcribeClip).mock.calls[0][0].size).toBeGreaterThan(0)
    expect(view.onTranscript).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBe('hello world')
  })

  it('sends a clip the page hid while transcribing to the draft, not to the composer', async () => {
    const view = setup()
    await ready(view)
    await toggle(view)

    let finish: (r: { ok: true; text: string }) => void = () => {}
    vi.mocked(transcribeClip).mockReturnValue(new Promise((r) => { finish = r }))
    await toggle(view)
    expect(view.result.current).toMatchObject({ listening: false, transcribing: true })

    act(() => hidePage())
    await act(async () => finish({ ok: true, text: 'hid while transcribing' }))

    expect(view.onTranscript).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBe('hid while transcribing')
  })

  it('keeps an offline clip as a saved note after the composer for its key remounts', async () => {
    const first = setup()
    await ready(first)
    await toggle(first)
    first.unmount()

    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    const second = setup()
    await ready(second)

    act(() => dictation.stop('chat:A'))

    await waitFor(() => expect(dictation.getSnapshot().pending).toHaveLength(1))
    expect(dictation.getSnapshot().pending[0]).toMatchObject({ key: 'chat:A' })
    expect(transcribeClip).toHaveBeenCalledTimes(1)
    expect(second.onError).not.toHaveBeenCalled()
    expect(second.onTranscript).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBeNull()
  })
})

describe('useVoiceInput without a transcription endpoint', () => {
  const speech = {
    instances: [] as {
      onresult: ((e: unknown) => void) | null
      onend: (() => void) | null
      onerror: ((e: { error?: string }) => void) | null
      stop: ReturnType<typeof vi.fn>
    }[],
  }
  beforeEach(() => {
    speech.instances = []
  })

  // The Web Speech constructor is captured when composerHooks loads.
  async function load(withSpeech: boolean, ctorName = 'SpeechRecognition') {
    vi.resetModules()
    // A fresh graph gets its own store instance, so it needs its own reset.
    const d = await import('./dictation')
    resets.push(d.resetDictationForTest)
    vi.mocked(fetchTranscribeEnabled).mockResolvedValue(false)
    if (withSpeech) {
      vi.stubGlobal(ctorName, class {
        onresult: ((e: unknown) => void) | null = null
        onend: (() => void) | null = null
        onerror: ((e: { error?: string }) => void) | null = null
        start = vi.fn()
        stop = vi.fn()
        constructor() {
          speech.instances.push(this)
        }
      })
    }
    return import('./composerHooks')
  }

  it('is unsupported when the browser has no Web Speech', async () => {
    const { useVoiceInput: hook } = await load(false)
    const { result } = renderHook(() => hook(vi.fn(), vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    expect(result.current.supported).toBe(false)
  })

  it('uses the webkit-prefixed Web Speech constructor iOS Safari ships', async () => {
    const { useVoiceInput: hook } = await load(true, 'webkitSpeechRecognition')
    const { result } = renderHook(() => hook(vi.fn(), vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    expect(result.current.supported).toBe(true)
    expect(result.current.unavailable).toBeNull()
  })

  it('explains why voice input is unavailable', async () => {
    const { useVoiceInput: hook } = await load(false)
    const { result } = renderHook(() => hook(vi.fn(), vi.fn(), 'chat:A'))
    expect(result.current.unavailable).toBeNull()
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    expect(result.current.unavailable).toBe('voice input is not set up')
  })

  it('is unavailable with an https reason outside a secure context, even with a server backend or Web Speech', async () => {
    vi.stubGlobal('isSecureContext', false)
    const { useVoiceInput: hook } = await load(true, 'webkitSpeechRecognition')
    vi.mocked(fetchTranscribeEnabled).mockResolvedValue(true)
    const { result } = renderHook(() => hook(vi.fn(), vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    expect(result.current.supported).toBe(false)
    expect(result.current.unavailable).toBe('needs https for the microphone')
  })

  it.each([
    ['not-allowed', 'microphone permission denied'],
    ['service-not-allowed', 'microphone permission denied'],
    ['network', 'speech recognition failed'],
  ])('reports a %s Web Speech error and stops listening', async (code, message) => {
    const { useVoiceInput: hook } = await load(true)
    const onError = vi.fn()
    const { result } = renderHook(() => hook(vi.fn(), onError, 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    act(() => result.current.toggle())
    expect(result.current.listening).toBe(true)
    act(() => speech.instances[0].onerror?.({ error: code }))
    expect(onError).toHaveBeenCalledWith(message)
    expect(result.current).toMatchObject({ listening: false, transcribing: false })
  })

  it.each(['no-speech', 'aborted'])('stays quiet on a %s Web Speech error', async (code) => {
    const { useVoiceInput: hook } = await load(true)
    const onError = vi.fn()
    const { result } = renderHook(() => hook(vi.fn(), onError, 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    act(() => result.current.toggle())
    act(() => speech.instances[0].onerror?.({ error: code }))
    expect(onError).not.toHaveBeenCalled()
    expect(result.current.listening).toBe(false)
  })

  it('stops a live Web Speech session before recording, then records once it has ended', async () => {
    const { useVoiceInput: hook } = await load(true)
    let answer: (on: boolean) => void = () => {}
    vi.mocked(fetchTranscribeEnabled).mockReturnValue(new Promise((r) => { answer = r }))
    const { result } = renderHook(() => hook(vi.fn(), vi.fn(), 'chat:A'))
    act(() => result.current.toggle())
    expect(speech.instances).toHaveLength(1)
    await act(async () => answer(true))
    expect(result.current.supported).toBe(true)

    act(() => result.current.toggle())
    expect(speech.instances[0].stop).toHaveBeenCalled()
    expect(getUserMedia).not.toHaveBeenCalled()

    act(() => speech.instances[0].onend?.())
    await act(async () => result.current.toggle())
    expect(getUserMedia).toHaveBeenCalled()
    expect(speech.instances).toHaveLength(1)
  })

  it('keeps using Web Speech and never records', async () => {
    const { useVoiceInput: hook } = await load(true)
    const onTranscript = vi.fn()
    const { result } = renderHook(() => hook(onTranscript, vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    expect(result.current.supported).toBe(true)

    act(() => result.current.toggle())

    expect(result.current.listening).toBe(true)
    expect(getUserMedia).not.toHaveBeenCalled()
    expect(FakeRecorder.instances).toHaveLength(0)
  })

  it('stays busy after the stop tap until the recognizer ends, and still delivers its result', async () => {
    const { useVoiceInput: hook } = await load(true)
    const onTranscript = vi.fn()
    const { result } = renderHook(() => hook(onTranscript, vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })

    act(() => result.current.toggle())
    act(() => result.current.toggle())
    expect(speech.instances[0].stop).toHaveBeenCalled()
    expect(result.current).toMatchObject({ listening: false, transcribing: true })

    act(() => speech.instances[0].onresult?.({ results: [[{ transcript: 'spoken' }]] }))
    expect(onTranscript).toHaveBeenCalledWith('spoken')
    expect(result.current.transcribing).toBe(true)

    act(() => speech.instances[0].onend?.())
    expect(result.current).toMatchObject({ listening: false, transcribing: false })
  })

  it('cancel after the stop tap discards the result and clears busy', async () => {
    const { useVoiceInput: hook } = await load(true)
    const onTranscript = vi.fn()
    const { result } = renderHook(() => hook(onTranscript, vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })

    act(() => result.current.toggle())
    act(() => result.current.toggle())
    act(() => result.current.cancel())

    expect(result.current).toMatchObject({ listening: false, transcribing: false })
    speech.instances[0].onresult?.({ results: [[{ transcript: 'late' }]] })
    expect(onTranscript).not.toHaveBeenCalled()
  })

  it('clears listening when the recognizer ends on its own', async () => {
    const { useVoiceInput: hook } = await load(true)
    const { result } = renderHook(() => hook(vi.fn(), vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })

    act(() => result.current.toggle())
    act(() => speech.instances[0].onend?.())

    expect(result.current).toMatchObject({ listening: false, transcribing: false })
  })

  it('cancel discards a late Web Speech result', async () => {
    const { useVoiceInput: hook } = await load(true)
    const onTranscript = vi.fn()
    const { result } = renderHook(() => hook(onTranscript, vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })

    act(() => result.current.toggle())
    act(() => result.current.cancel())

    expect(result.current.listening).toBe(false)
    expect(speech.instances[0].stop).toHaveBeenCalled()
    // SpeechRecognition.stop still delivers a final result, via the handler if one is left.
    speech.instances[0].onresult?.({ results: [[{ transcript: 'late' }]] })
    expect(onTranscript).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBeNull()
  })

  it('puts a Web Speech result that arrives after unmount in the draft', async () => {
    const { useVoiceInput: hook } = await load(true)
    const onTranscript = vi.fn()
    const { result, unmount } = renderHook(() => hook(onTranscript, vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    act(() => result.current.toggle())

    unmount()
    act(() => speech.instances[0].onresult?.({ results: [[{ transcript: 'hello world' }]] }))

    expect(onTranscript).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBe('hello world')
  })

  it('keeps a Web Speech result on a hidden page out of the composer and in the draft', async () => {
    const { useVoiceInput: hook } = await load(true)
    const onTranscript = vi.fn()
    const { result } = renderHook(() => hook(onTranscript, vi.fn(), 'chat:A'))
    await act(async () => {
      await fetchTranscribeEnabled()
    })
    act(() => result.current.toggle())

    act(() => hidePage())
    act(() => speech.instances[0].onresult?.({ results: [[{ transcript: 'hello world' }]] }))

    expect(onTranscript).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBe('hello world')
  })
})
