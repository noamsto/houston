import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { transcribeClip } from '../api/transcribe'
import { holdMic, releaseMic } from '../fleet/micSession'
import { memoryBackend, setPendingClipsBackendForTest } from './pendingClips'
import { dictation, resetDictationForTest } from './dictation'

vi.mock('../api/transcribe')

const RATE = 16_000
const audio = vi.hoisted(() => ({ node: null as null | { onaudioprocess: ((e: unknown) => void) | null } }))
vi.mock('../fleet/voiceCues', () => ({
  voiceAudioContext: () => ({
    sampleRate: 16_000,
    destination: {},
    createMediaStreamSource: () => ({ connect: () => {}, disconnect: () => {} }),
    createScriptProcessor: () => {
      audio.node = { onaudioprocess: null, connect: () => {}, disconnect: () => {} } as never
      return audio.node
    },
    // The recorder's own clip: 0.5 s of "later speech", level -0.3.
    decodeAudioData: async () => ({ sampleRate: 16_000, getChannelData: () => new Float32Array(RATE / 2).fill(-0.3) }),
  }),
}))

class FakeRecorder {
  static isTypeSupported = () => true
  mimeType = 'audio/webm'
  ondataavailable: ((e: { data: Blob }) => void) | null = null
  onstop: (() => void) | null = null
  start() {}
  stop() {
    this.ondataavailable?.({ data: new Blob(['audio']) })
    this.onstop?.()
  }
}

const track = { readyState: 'live', stop: vi.fn() }
const stream = { getAudioTracks: () => [track], getTracks: () => [track] } as unknown as MediaStream

/** Microphone audio the ring hears: `ms` of constant `level`. */
function hear(level: number, ms: number) {
  const chunk = 2048
  for (let i = 0; i < (ms / 1000) * (RATE / chunk); i++) audio.node?.onaudioprocess?.({ inputBuffer: { getChannelData: () => new Float32Array(chunk).fill(level) } })
}

async function turn(onStream = vi.fn()) {
  const handle = { key: 'chat:A', sink: { onTranscript: vi.fn(), onError: vi.fn(), onStream } }
  dictation.subscribe(handle)
  dictation.start(handle, { capture: 'clip' })
  await vi.waitFor(() => expect(onStream).toHaveBeenCalled())
  dictation.stop('chat:A')
  await vi.waitFor(() => expect(transcribeClip).toHaveBeenCalled())
  return { onStream, clip: vi.mocked(transcribeClip).mock.calls[0][0] }
}

beforeEach(() => {
  vi.stubGlobal('MediaRecorder', FakeRecorder)
  vi.stubGlobal('navigator', { ...navigator, mediaDevices: { getUserMedia: vi.fn().mockResolvedValue(stream) } })
  setPendingClipsBackendForTest(memoryBackend())
  vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: 'hello there' })
  dictation.subscribeStore(() => {})
})
afterEach(() => {
  releaseMic()
  resetDictationForTest()
  vi.unstubAllGlobals()
})

describe('a conversation turn clip', () => {
  it('leads with the speech heard before the recorder started', async () => {
    holdMic()
    // The first acquire opens the shared stream and starts the ring.
    const first = await (await import('../fleet/micSession')).acquireMic(true)
    expect(first).toBe(stream)
    // Owner speaks right after a reply (or while barge-in is still detecting): the recorder is not running yet.
    hear(0.4, 512)

    const { onStream, clip } = await turn()

    const view = new DataView(await clip.arrayBuffer())
    expect(clip.type).toBe('audio/wav')
    // 512 ms of pre-roll followed by the recorder's 0.5 s, no overlap at the join.
    const pre = 8192
    expect(view.byteLength).toBe(44 + (pre + RATE / 2) * 2)
    expect(view.getInt16(44, true)).toBeGreaterThan(0)
    expect(view.getInt16(44 + (pre - 1) * 2, true)).toBeGreaterThan(0)
    expect(view.getInt16(44 + pre * 2, true)).toBeLessThan(0)
    // The turn's voice minimum can count the pre-roll too.
    expect(onStream.mock.calls[0][1].loudMs(0.1)).toBeGreaterThan(500)
  })

  it('is the recorder\'s own clip outside a conversation', async () => {
    const { clip } = await turn()
    expect(clip.type).toBe('audio/webm')
  })
})
