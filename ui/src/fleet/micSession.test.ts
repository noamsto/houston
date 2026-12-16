import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { acquireMic, holdMic, isSharedMic, releaseMic, stopOwnMic } from './micSession'

const getUserMedia = vi.fn()
const makeStream = () => {
  const track = { readyState: 'live', stop: vi.fn() }
  return { track, stream: { getAudioTracks: () => [track], getTracks: () => [track] } as unknown as MediaStream }
}

beforeEach(() => {
  getUserMedia.mockReset()
  vi.stubGlobal('navigator', { ...navigator, mediaDevices: { getUserMedia } })
})
afterEach(() => {
  releaseMic()
  vi.unstubAllGlobals()
})

describe('micSession', () => {
  it('asks for the microphone once for a whole conversation and never stops it between turns', async () => {
    const { stream, track } = makeStream()
    getUserMedia.mockResolvedValue(stream)
    holdMic()
    const turns = await Promise.all([acquireMic(), acquireMic()])
    expect(turns[0]).toBe(stream)
    expect(turns[1]).toBe(stream)
    for (let i = 0; i < 3; i++) {
      const s = await acquireMic()
      stopOwnMic(s)
    }
    expect(getUserMedia).toHaveBeenCalledTimes(1)
    expect(track.stop).not.toHaveBeenCalled()
    expect(isSharedMic(stream)).toBe(true)
    releaseMic()
    expect(track.stop).toHaveBeenCalledTimes(1)
  })

  it('asks again only when the device dropped the stream', async () => {
    const first = makeStream()
    const second = makeStream()
    getUserMedia.mockResolvedValueOnce(first.stream).mockResolvedValueOnce(second.stream)
    holdMic()
    await acquireMic()
    first.track.readyState = 'ended'
    expect(await acquireMic()).toBe(second.stream)
    expect(getUserMedia).toHaveBeenCalledTimes(2)
  })

  it('gives each caller its own stream outside a conversation, which they stop', async () => {
    const { stream, track } = makeStream()
    getUserMedia.mockResolvedValue(stream)
    const s = await acquireMic()
    stopOwnMic(s)
    expect(track.stop).toHaveBeenCalledTimes(1)
    await acquireMic()
    expect(getUserMedia).toHaveBeenCalledTimes(2)
  })

  it('stops a stream whose prompt was answered after the conversation ended', async () => {
    const { stream, track } = makeStream()
    let grant!: (s: MediaStream) => void
    getUserMedia.mockReturnValue(new Promise((r) => { grant = r }))
    holdMic()
    const pending = acquireMic()
    releaseMic()
    grant(stream)
    await pending
    expect(track.stop).toHaveBeenCalledTimes(1)
    expect(isSharedMic(stream)).toBe(false)
  })
})
