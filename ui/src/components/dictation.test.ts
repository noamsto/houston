import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { transcribeClip } from '../api/transcribe'
import { MIN_RECORDING_MS, dictation, resetDictationForTest, setMinRecordingMsForTest } from './dictation'
import { memoryBackend, pendingClips, resetPendingClipsForTest, setPendingClipsBackendForTest } from './pendingClips'

vi.mock('../api/transcribe')

// Copied from `composerHooks.test.tsx`: the recorder and the microphone are file-local stubs there.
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

function draftText(key: string): string | null {
  const raw = localStorage.getItem(`houston-draft:${key}`)
  return raw === null ? null : (JSON.parse(raw) as { t: string }).t
}

/** Records a clip for `key` and stops it, the way a composer's hold-to-talk does. */
async function recordClip(key: string, label = 'first take') {
  const sink = { onTranscript: vi.fn(), onError: vi.fn() }
  const handle = { key, sink }
  dictation.subscribe(handle)
  dictation.start(handle, { capture: 'clip', label })
  await vi.waitFor(() => expect(FakeRecorder.instances).toHaveLength(1))
  dictation.stop(key)
  return sink
}

beforeEach(() => {
  localStorage.clear()
  FakeRecorder.instances = []
  FakeRecorder.emptyClip = false
  track.stop.mockClear()
  getUserMedia.mockReset()
  getUserMedia.mockResolvedValue({ getTracks: () => [track] })
  vi.stubGlobal('MediaRecorder', FakeRecorder)
  vi.stubGlobal('navigator', { ...navigator, mediaDevices: { getUserMedia } })
  setPendingClipsBackendForTest(memoryBackend())
  vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: 'hello world' })
  // The engines install on the first subscriber, like a shell mounting.
  dictation.subscribeStore(() => {})
})

afterEach(() => {
  resetDictationForTest()
  resetPendingClipsForTest()
  localStorage.clear()
  vi.unstubAllGlobals()
})

describe('recording', () => {
  it('asks the recorder for a speech-grade bitrate to keep the upload small', async () => {
    await recordClip('chat:A')

    expect(FakeRecorder.instances[0].options).toEqual({ mimeType: 'audio/webm', audioBitsPerSecond: 24000 })
  })
})

describe('a recording too short to be speech', () => {
  beforeEach(() => setMinRecordingMsForTest(MIN_RECORDING_MS))
  afterEach(() => setMinRecordingMsForTest(0))

  it('makes no request and keeps no pending clip', async () => {
    const sink = await recordClip('chat:A')

    await vi.waitFor(() => expect(dictation.getSnapshot().transcribing).toEqual([]))
    expect(transcribeClip).not.toHaveBeenCalled()
    expect(dictation.getSnapshot().pending).toEqual([])
    expect(sink.onError).not.toHaveBeenCalled()
    expect(sink.onTranscript).not.toHaveBeenCalled()
  })

  it('tells the owning handle the clip was dropped', async () => {
    const onDropped = vi.fn()
    const handle = { key: 'chat:A', sink: { onTranscript: vi.fn(), onError: vi.fn(), onDropped } }
    dictation.subscribe(handle)
    dictation.start(handle, { capture: 'clip' })
    await vi.waitFor(() => expect(FakeRecorder.instances).toHaveLength(1))
    dictation.stop('chat:A')

    await vi.waitFor(() => expect(onDropped).toHaveBeenCalledTimes(1))
    expect(handle.sink.onError).not.toHaveBeenCalled()
  })

  it('keeps a retryable clip of real length as a pending note', async () => {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    const now = vi.spyOn(Date, 'now')
    now.mockReturnValue(1_000)
    const sink = { onTranscript: vi.fn(), onError: vi.fn() }
    const handle = { key: 'chat:A', sink }
    dictation.subscribe(handle)
    dictation.start(handle, { capture: 'clip', label: 'long take' })
    await vi.waitFor(() => expect(FakeRecorder.instances).toHaveLength(1))
    now.mockReturnValue(1_000 + MIN_RECORDING_MS + 1)
    dictation.stop('chat:A')
    now.mockRestore()

    await vi.waitFor(() => expect(dictation.getSnapshot().pending).toHaveLength(1))
    expect(sink.onError).not.toHaveBeenCalled()
  })
})

describe('an empty recording', () => {
  it('leaves no pending clip', async () => {
    FakeRecorder.emptyClip = true
    const sink = await recordClip('chat:A')

    await vi.waitFor(() => expect(dictation.getSnapshot().transcribing).toEqual([]))
    expect(transcribeClip).not.toHaveBeenCalled()
    expect(dictation.getSnapshot().pending).toEqual([])
    expect(sink.onError).not.toHaveBeenCalled()
  })
})

describe('the clip stream', () => {
  it('reaches the owning handle once its recorder has started', async () => {
    const stream = { getTracks: () => [track] }
    getUserMedia.mockResolvedValue(stream)
    const onStream = vi.fn()
    const handle = { key: 'chat:A', sink: { onTranscript: vi.fn(), onError: vi.fn(), onStream } }
    dictation.subscribe(handle)
    dictation.start(handle, { capture: 'clip' })
    await vi.waitFor(() => expect(onStream).toHaveBeenCalledWith(stream, null))
    expect(FakeRecorder.instances[0].state).toBe('recording')
  })

  it('never reaches a handle whose attempt was cancelled before the microphone answered', async () => {
    let grant: (s: unknown) => void = () => {}
    getUserMedia.mockReturnValue(new Promise((resolve) => { grant = resolve }))
    const onStream = vi.fn()
    const handle = { key: 'chat:A', sink: { onTranscript: vi.fn(), onError: vi.fn(), onStream } }
    dictation.subscribe(handle)
    dictation.start(handle, { capture: 'clip' })
    dictation.cancel('chat:A')
    grant({ getTracks: () => [track] })
    await vi.waitFor(() => expect(track.stop).toHaveBeenCalled())
    expect(onStream).not.toHaveBeenCalled()
    expect(FakeRecorder.instances).toHaveLength(0)
  })

  it('never reaches a Web Speech capture, which has no stream', () => {
    class FakeRecognition {
      lang = ''
      continuous = false
      interimResults = false
      onresult = null
      onerror = null
      onend = null
      start() {}
      stop() {}
    }
    vi.stubGlobal('SpeechRecognition', FakeRecognition)
    const onStream = vi.fn()
    const handle = { key: 'chat:A', sink: { onTranscript: vi.fn(), onError: vi.fn(), onStream } }
    dictation.subscribe(handle)
    dictation.start(handle, { capture: 'speech' })
    expect(dictation.getSnapshot().recording?.key).toBe('chat:A')
    expect(onStream).not.toHaveBeenCalled()
  })

  it('leaves a sink without a stream handler recording and transcribing as before', async () => {
    const sink = await recordClip('chat:A')
    await vi.waitFor(() => expect(sink.onTranscript).toHaveBeenCalledWith('hello world'))
  })
})

describe('a failed transcription', () => {
  it('keeps a retryable clip as a pending note, reporting nothing and drafting nothing', async () => {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    const sink = await recordClip('chat:A')

    await vi.waitFor(() => expect(dictation.getSnapshot().pending).toHaveLength(1))
    const [pending] = dictation.getSnapshot().pending
    expect(pending).toMatchObject({ key: 'chat:A', label: 'first take' })
    expect(pending).not.toHaveProperty('blob')
    expect(sink.onError).not.toHaveBeenCalled()
    expect(sink.onTranscript).not.toHaveBeenCalled()
    expect(draftText('chat:A')).toBeNull()
    expect(track.stop).toHaveBeenCalled()
  })

  it('drops a clip the server cannot read and reports its error', async () => {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'content type must be audio/*', retryable: false })
    const sink = await recordClip('chat:A')

    await vi.waitFor(() => expect(sink.onError).toHaveBeenCalledWith('content type must be audio/*'))
    expect(dictation.getSnapshot().pending).toEqual([])
    expect(draftText('chat:A')).toBeNull()
  })

  it('reports the error when the clip cannot even be kept', async () => {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    const save = vi.spyOn(pendingClips, 'save').mockRejectedValueOnce(new Error('storage refused'))
    const sink = await recordClip('chat:A')

    await vi.waitFor(() => expect(sink.onError).toHaveBeenCalledWith('offline'))
    expect(dictation.getSnapshot().pending).toEqual([])
    save.mockRestore()
  })
})

describe('a saved clip', () => {
  async function saved(key: string) {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    await recordClip(key)
    await vi.waitFor(() => expect(dictation.getSnapshot().pending).toHaveLength(1))
    return dictation.getSnapshot().pending[0].id
  }

  it('appends the retried transcript to its key\'s draft once and clears pending', async () => {
    const id = await saved('chat:A')
    vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: 'hello again' })

    await dictation.retryPending(id)

    expect(dictation.getSnapshot().pending).toEqual([])
    expect(draftText('chat:A')).toBe('hello again')
  })

  it('discards it without drafting anything', async () => {
    const id = await saved('chat:A')

    await dictation.discardPending(id)

    expect(dictation.getSnapshot().pending).toEqual([])
    expect(pendingClips.clips()).toEqual([])
    expect(draftText('chat:A')).toBeNull()
  })
})

describe('resetDictationForTest', () => {
  it('clears the pending clips and the notice', async () => {
    vi.mocked(transcribeClip).mockResolvedValue({ ok: false, error: 'offline', retryable: true })
    await recordClip('chat:A')
    await vi.waitFor(() => expect(dictation.getSnapshot().pending).toHaveLength(1))

    resetDictationForTest()

    expect(dictation.getSnapshot()).toMatchObject({ pending: [], pendingNotice: null })
    expect(pendingClips.clips()).toEqual([])
  })
})
