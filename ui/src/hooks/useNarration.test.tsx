import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook } from '@testing-library/react'
import { StrictMode } from 'react'
import { useNarration } from './useNarration'
import type { AssistantItem, ChatItem } from '../fleet/chatModel'
import type { MessageRef, NarrationState } from '../fleet/narration'

interface MockPlayer {
  runId: string
  plays: { ref: MessageRef; resolve: () => void }[]
  state: NarrationState
  prime: ReturnType<typeof vi.fn>
  play: ReturnType<typeof vi.fn>
  stop: ReturnType<typeof vi.fn>
  pause: ReturnType<typeof vi.fn>
  resume: ReturnType<typeof vi.fn>
  dispose: ReturnType<typeof vi.fn>
}

const h = vi.hoisted(() => ({ players: [] as MockPlayer[] }))

vi.mock('../fleet/narration', async (importActual) => {
  const actual = await importActual<typeof import('../fleet/narration')>()
  class FakePlayer {
    readonly runId: string
    plays: { ref: MessageRef; resolve: () => void }[] = []
    state: NarrationState = { id: null, phase: 'idle' }
    prime = vi.fn()
    stop = vi.fn(() => {
      const open = this.plays.splice(0)
      for (const p of open) p.resolve()
    })
    pause = vi.fn()
    resume = vi.fn()
    dispose = vi.fn()
    play = vi.fn((ref: MessageRef) => new Promise<void>((resolve) => {
      for (const p of this.plays.splice(0)) p.resolve()
      this.plays.push({ ref, resolve })
    }))
    getState = () => this.state
    subscribe = () => () => {}
    constructor(runId: string) {
      this.runId = runId
      h.players.push(this as unknown as MockPlayer)
    }
  }
  return { ...actual, NarrationPlayer: FakePlayer }
})

const asst = (id: string, seq: number, commentary = false): AssistantItem => ({ kind: 'assistant', id, text: id, commentary, seq })
const user = (seq: number): ChatItem => ({ kind: 'user', id: `u${seq}`, text: 'hi', seq })

interface Props {
  enabled: boolean
  runId: string
  handoff?: string
  epoch: string | null
  items: ChatItem[]
  liveIds: ReadonlySet<string>
  runState: string | undefined
  hold: boolean
  forced?: boolean
}

const base: Props = { enabled: true, runId: 'r1', epoch: 'e1', items: [], liveIds: new Set(), runState: 'idle', hold: false, forced: false }

let lastProps: Props
function mount(over: Partial<Props> = {}, opts: { strict?: boolean } = {}) {
  lastProps = { ...base, ...over }
  const hook = renderHook((p: Props) => useNarration(p), {
    initialProps: lastProps,
    ...(opts.strict ? { wrapper: StrictMode } : {}),
  })
  return {
    result: hook.result,
    unmount: hook.unmount,
    update: (next: Partial<Props>) => {
      lastProps = { ...lastProps, ...next }
      hook.rerender(lastProps)
    },
  }
}
const player = () => h.players[h.players.length - 1]
const ids = (p: MockPlayer) => p.play.mock.calls.map((c) => (c[0] as MessageRef).id)

async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

async function finishPlay(p: MockPlayer) {
  await act(async () => {
    p.plays.shift()?.resolve()
    await vi.advanceTimersByTimeAsync(0)
  })
}

beforeEach(() => {
  h.players.length = 0
  vi.useFakeTimers()
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

describe('useNarration when disabled', () => {
  it('does nothing', async () => {
    const { result } = mount({ enabled: false, items: [asst('a', 1)], liveIds: new Set(['a']) })
    act(() => {
      result.current.play(asst('a', 1))
      result.current.toggleListen()
    })
    await advance(2000)
    expect(result.current.listening).toBe(false)
    expect(player().prime).not.toHaveBeenCalled()
    expect(player().play).not.toHaveBeenCalled()
  })

  it('stops playback and turns listening off when enabled goes false', () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    expect(m.result.current.listening).toBe(true)
    const stops = player().stop.mock.calls.length

    m.update({ enabled: false })
    expect(m.result.current.listening).toBe(false)
    expect(player().stop.mock.calls.length).toBeGreaterThan(stops)
  })
})

describe('useNarration controls', () => {
  it('toggleListen primes synchronously and flips listening; toggling off stops and clears the queue', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    expect(player().prime).toHaveBeenCalledTimes(1)
    expect(m.result.current.listening).toBe(true)

    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(ids(player())).toEqual(['a'])

    const stops = player().stop.mock.calls.length
    act(() => m.result.current.toggleListen())
    expect(m.result.current.listening).toBe(false)
    expect(player().stop.mock.calls.length).toBeGreaterThan(stops)
    await advance(2000)
    expect(ids(player())).toEqual(['a'])
  })

  it('play primes, then plays the item now and keeps the queued replies behind it', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(ids(player())).toEqual(['a'])
    const prime = player().prime.mock.calls.length

    act(() => m.result.current.play(asst('x', 9)))
    expect(player().prime.mock.calls.length).toBe(prime + 1)
    expect(player().prime.mock.invocationCallOrder.at(-1)).toBeLessThan(player().play.mock.invocationCallOrder.at(-1) ?? 0)
    expect(player().play).toHaveBeenLastCalledWith({ id: 'x', epoch: 'e1', seq: 9 })
    await advance(0)
    expect(ids(player())).toEqual(['a', 'x'])

    await finishPlay(player())
    expect(ids(player())).toEqual(['a', 'x', 'b'])
    await finishPlay(player())
    await advance(2000)
    expect(ids(player())).toEqual(['a', 'x', 'b'])
  })

  it('play of an item that is itself queued plays it once', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)

    act(() => m.result.current.play(asst('b', 2)))
    await finishPlay(player())
    await advance(2000)
    expect(ids(player())).toEqual(['a', 'b'])
  })

  it('a reply that settles while a manual play is active queues behind it', async () => {
    const m = mount({ runState: 'running' })
    act(() => m.result.current.toggleListen())
    act(() => m.result.current.play(asst('x', 9)))
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']), runState: 'idle' })
    const stops = player().stop.mock.calls.length
    await advance(2000)
    expect(ids(player())).toEqual(['x'])
    expect(player().stop.mock.calls.length).toBe(stops)

    await finishPlay(player())
    await advance(2000)
    expect(ids(player())).toEqual(['x', 'a'])
  })

  it('play works with Listen off', async () => {
    const m = mount()
    act(() => m.result.current.play(asst('x', 9)))
    expect(ids(player())).toEqual(['x'])
    await finishPlay(player())
    act(() => m.result.current.play(asst('y', 10)))
    expect(ids(player())).toEqual(['x', 'y'])
  })

  it('interrupt stops playback and empties the queue but keeps listening on', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)

    const stops = player().stop.mock.calls.length
    await act(async () => {
      m.result.current.interrupt()
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(player().stop.mock.calls.length).toBeGreaterThan(stops)
    expect(m.result.current.listening).toBe(true)
    await advance(2000)
    expect(ids(player())).toEqual(['a'])
  })
})

describe('useNarration pause, resume and skip', () => {
  it('hands pause and resume to the player without touching the queue', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)

    const stops = player().stop.mock.calls.length
    act(() => m.result.current.pause())
    expect(player().pause).toHaveBeenCalledTimes(1)
    expect(player().stop.mock.calls.length).toBe(stops)
    // The paused clip's play promise is still pending, so the queue is held in order.
    await advance(2000)
    expect(ids(player())).toEqual(['a'])
    expect(m.result.current.waiting).toBe(1)

    act(() => m.result.current.resume())
    expect(player().resume).toHaveBeenCalledTimes(1)
    await finishPlay(player())
    expect(ids(player())).toEqual(['a', 'b'])
    expect(m.result.current.waiting).toBe(0)
  })

  it('counts a reply that arrives while a clip is held as waiting', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(700)
    expect(m.result.current.waiting).toBe(0)

    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(m.result.current.waiting).toBe(1)
  })

  it('skip drops the current clip and speaks the next waiting reply, even with a hold still set', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    m.update({ hold: true })

    const stops = player().stop.mock.calls.length
    await act(async () => {
      m.result.current.skip()
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(player().stop.mock.calls.length).toBe(stops + 1)
    expect(ids(player())).toEqual(['a', 'b'])
    expect(m.result.current.waiting).toBe(0)
  })

  it('skip with nothing waiting just ends the clip and leaves the hold gate shut', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(700)

    await act(async () => {
      m.result.current.skip()
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(ids(player())).toEqual(['a'])

    // A reply that comes later is still gated by hold and the working state.
    m.update({ hold: true, items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(2000)
    expect(ids(player())).toEqual(['a'])
  })

  it('stop still empties the queue, which skip must not', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(m.result.current.waiting).toBe(1)
    act(() => m.result.current.stop())
    expect(m.result.current.waiting).toBe(0)
    await advance(2000)
    expect(ids(player())).toEqual(['a'])
  })
})

describe('useNarration listening', () => {
  it('waits for the turn to end and the stream to settle, then plays once', async () => {
    const m = mount({ runState: 'running' })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(2000)
    expect(player().play).not.toHaveBeenCalled()

    m.update({ runState: 'idle' })
    await advance(699)
    expect(player().play).not.toHaveBeenCalled()
    await advance(1)
    expect(player().play).toHaveBeenCalledTimes(1)
    expect(player().play).toHaveBeenCalledWith({ id: 'a', epoch: 'e1', seq: 1 })

    m.update({ liveIds: new Set(['a']) })
    await finishPlay(player())
    await advance(2000)
    expect(player().play).toHaveBeenCalledTimes(1)
  })

  it('counts compacting as working', async () => {
    const m = mount({ runState: 'compacting' })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(2000)
    expect(player().play).not.toHaveBeenCalled()

    m.update({ runState: 'idle' })
    await advance(700)
    expect(player().play).toHaveBeenCalledTimes(1)
  })

  it('never plays an item that becomes commentary inside the settle window', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(300)
    m.update({ items: [asst('a', 1, true)] })
    await advance(2000)
    expect(player().play).not.toHaveBeenCalled()
  })

  it('ignores items at or below the newest seq at toggle time', async () => {
    const m = mount({ items: [asst('old', 3), user(4)], liveIds: new Set(['old']) })
    act(() => m.result.current.toggleListen())
    await advance(2000)
    expect(player().play).not.toHaveBeenCalled()

    m.update({ items: [asst('old', 3), user(4), asst('new', 5)], liveIds: new Set(['old', 'new']) })
    await advance(700)
    expect(ids(player())).toEqual(['new'])
  })

  it('plays two eligible items in seq order, the second after the first finishes', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('b', 2), asst('a', 1)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(ids(player())).toEqual(['a'])

    await finishPlay(player())
    expect(ids(player())).toEqual(['a', 'b'])
    await finishPlay(player())
    await advance(2000)
    expect(ids(player())).toEqual(['a', 'b'])
  })

  it('starts nothing while held and starts the queue when the hold lifts', async () => {
    const m = mount({ hold: true })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(2000)
    expect(player().play).not.toHaveBeenCalled()

    m.update({ hold: false })
    await advance(700)
    expect(ids(player())).toEqual(['a'])
  })

  it('does not start the next queued item when the hold begins during playback', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    m.update({ hold: true })
    await finishPlay(player())
    await advance(2000)
    expect(ids(player())).toEqual(['a'])

    m.update({ hold: false })
    await advance(700)
    expect(ids(player())).toEqual(['a', 'b'])
  })

  it('does nothing without an epoch', async () => {
    const m = mount({ epoch: null })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(2000)
    expect(player().play).not.toHaveBeenCalled()
  })
})

describe('useNarration forced (driving mode)', () => {
  it('speaks a reply that arrives after the settle without the owner toggling Listen', async () => {
    const m = mount({ forced: true })
    expect(m.result.current.listening).toBe(true)
    expect(player().play).not.toHaveBeenCalled()

    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(699)
    expect(player().play).not.toHaveBeenCalled()
    await advance(1)
    expect(ids(player())).toEqual(['a'])
    await finishPlay(player())
    await advance(2000)
    expect(ids(player())).toEqual(['a'])
  })

  it('does not speak an item that already existed when forced listening began', async () => {
    const m = mount({ items: [asst('old', 3), user(4)], liveIds: new Set(['old']) })
    m.update({ forced: true })
    await advance(2000)
    expect(player().play).not.toHaveBeenCalled()

    m.update({ items: [asst('old', 3), user(4), asst('new', 5)], liveIds: new Set(['old', 'new']) })
    await advance(700)
    expect(ids(player())).toEqual(['new'])
  })

  it('leaving the forced mode stops playback and plays nothing further', async () => {
    const m = mount({ forced: true })
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(ids(player())).toEqual(['a'])

    const stops = player().stop.mock.calls.length
    m.update({ forced: false })
    expect(m.result.current.listening).toBe(false)
    expect(player().stop.mock.calls.length).toBeGreaterThan(stops)

    await finishPlay(player())
    await advance(2000)
    expect(ids(player())).toEqual(['a'])
  })

  it('the owner toggling Listen off inside the forced mode leaves it off and stopped after exit', async () => {
    const m = mount({ forced: true })
    act(() => m.result.current.toggleListen())
    expect(m.result.current.listening).toBe(true)

    const stops = player().stop.mock.calls.length
    act(() => m.result.current.toggleListen())
    // The owner's own setting is off again, but forced listening keeps the hook listening until exit.
    expect(player().stop.mock.calls.length).toBeGreaterThan(stops)

    const stopsBeforeExit = player().stop.mock.calls.length
    m.update({ ...base, forced: false })
    expect(m.result.current.listening).toBe(false)
    expect(player().stop.mock.calls.length).toBeGreaterThan(stopsBeforeExit)
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(2000)
    expect(m.result.current.listening).toBe(false)
    expect(player().play).not.toHaveBeenCalled()
  })
})

describe('useNarration replies that land around a recording', () => {
  it('queues a reply that lands while the owner records and reads it when the recording ends, even if the next turn already works', async () => {
    const m = mount({ forced: true })
    m.update({ hold: true })
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(2000)
    expect(player().play).not.toHaveBeenCalled()
    expect(m.result.current.waiting).toBe(1)

    // The send put the run back to work before the hold lifted.
    m.update({ runState: 'running', hold: false })
    await advance(0)
    expect(ids(player())).toEqual(['a'])
  })

  it('queues a reply that lands while the clip is sending, behind the hold, and reads every one in order', async () => {
    const m = mount({ forced: true, runState: 'idle' })
    m.update({ hold: true, items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(700)
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(player().play).not.toHaveBeenCalled()

    m.update({ hold: false })
    await advance(0)
    expect(ids(player())).toEqual(['a'])
    await finishPlay(player())
    expect(ids(player())).toEqual(['a', 'b'])
  })
})

describe('useNarration identity changes', () => {
  it('a same-pane handoff keeps the clip playing and the queue, and narrates the successor’s replies', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(ids(player())).toEqual(['a'])
    expect(m.result.current.waiting).toBe(1)

    const stops = player().stop.mock.calls.length
    // The run learns of its predecessor first; the successor's thread lands under a new epoch.
    m.update({ handoff: 'sess-old' })
    m.update({ epoch: 'e2', items: [asst('a2', 5), asst('b2', 6)], liveIds: new Set(['b2']) })
    await advance(700)
    expect(player().stop.mock.calls.length).toBe(stops)
    expect(m.result.current.listening).toBe(true)
    expect(ids(player())).toEqual(['a'])

    // The clip in progress finishes, then the reply queued before the handoff, under its own epoch.
    await finishPlay(player())
    expect(player().play).toHaveBeenLastCalledWith({ id: 'b', epoch: 'e1', seq: 2 })
    await finishPlay(player())
    expect(player().play).toHaveBeenLastCalledWith({ id: 'b2', epoch: 'e2', seq: 6 })
  })

  it('an epoch change with no handoff still stops playback and clears the queue', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    m.update({ handoff: 'sess-old' })
    await advance(61_000)
    const stops = player().stop.mock.calls.length
    m.update({ epoch: 'e2' })
    expect(player().stop.mock.calls.length).toBeGreaterThan(stops)
    expect(m.result.current.waiting).toBe(0)
  })

  it('a new epoch stops playback, clears the queue and forgets what was narrated', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    expect(ids(player())).toEqual(['a'])

    const stops = player().stop.mock.calls.length
    m.update({ epoch: 'e2' })
    expect(player().stop.mock.calls.length).toBeGreaterThan(stops)
    await advance(700)
    expect(player().play).toHaveBeenLastCalledWith({ id: 'a', epoch: 'e2', seq: 1 })
    expect(m.result.current.listening).toBe(true)
  })

  it('a new runId disposes the old player and uses a fresh one', () => {
    const m = mount()
    const first = player()
    m.update({ runId: 'r2' })
    expect(first.dispose).toHaveBeenCalled()
    expect(player().runId).toBe('r2')
    expect(player()).not.toBe(first)
  })

  it('unmount disposes the player and nothing plays afterwards', async () => {
    const m = mount()
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1), asst('b', 2)], liveIds: new Set(['a', 'b']) })
    await advance(700)
    const p = player()
    m.unmount()
    expect(p.dispose).toHaveBeenCalled()
    await act(async () => {
      p.plays.shift()?.resolve()
      await vi.advanceTimersByTimeAsync(2000)
    })
    expect(ids(p)).toEqual(['a'])
  })

  it('keeps working under StrictMode, whose cleanups run on a component that continues', async () => {
    const m = mount({}, { strict: true })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('a', 1)], liveIds: new Set(['a']) })
    await advance(700)
    expect(m.result.current.listening).toBe(true)
    // StrictMode builds two players in the state initialiser; only the kept one is used
    expect(h.players.flatMap(ids)).toEqual(['a'])
  })
})

describe('useNarration interim notes', () => {
  const live = (...ids: string[]) => new Set(ids)

  it('speaks a note after 20 s of silence, but not one inside the threshold', async () => {
    const m = mount({ runState: 'running' })
    act(() => m.result.current.toggleListen())
    await advance(5000)
    m.update({ items: [asst('n1', 1, true)], liveIds: live('n1') })
    await advance(10000)
    expect(player().play).not.toHaveBeenCalled()
    await advance(6000)
    expect(ids(player())).toEqual(['n1'])
  })

  it('speaks only the newest of two notes in one gap', async () => {
    const m = mount({ runState: 'running' })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('n1', 1, true)], liveIds: live('n1') })
    await advance(10000)
    m.update({ items: [asst('n1', 1, true), asst('n2', 2, true)], liveIds: live('n1', 'n2') })
    await advance(11000)
    expect(ids(player())).toEqual(['n2'])
    await finishPlay(player())
    await advance(25000)
    expect(ids(player())).toEqual(['n2'])
  })

  it('measures the gap from the end of the last clip', async () => {
    const m = mount({ runState: 'running' })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('n1', 1, true)], liveIds: live('n1') })
    await advance(20000)
    expect(ids(player())).toEqual(['n1'])
    await advance(15000)
    m.update({ items: [asst('n1', 1, true), asst('n2', 2, true)], liveIds: live('n1', 'n2') })
    await finishPlay(player())
    await advance(10000)
    expect(ids(player())).toEqual(['n1'])
    await advance(11000)
    expect(ids(player())).toEqual(['n1', 'n2'])
  })

  it('cuts a note that has not started when a final reply arrives, and plays the reply', async () => {
    const m = mount({ runState: 'running' })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('n1', 1, true)], liveIds: live('n1') })
    await advance(20000)
    expect(ids(player())).toEqual(['n1'])
    player().state = { id: 'n1', phase: 'loading' }
    const stops = player().stop.mock.calls.length
    m.update({ items: [asst('n1', 1, true), asst('f', 2)], liveIds: live('n1', 'f'), runState: 'idle' })
    await advance(1000)
    expect(player().stop.mock.calls.length).toBe(stops + 1)
    expect(ids(player())).toEqual(['n1', 'f'])
  })

  it('lets a note that is playing finish before the final reply', async () => {
    const m = mount({ runState: 'running' })
    act(() => m.result.current.toggleListen())
    m.update({ items: [asst('n1', 1, true)], liveIds: live('n1') })
    await advance(20000)
    expect(ids(player())).toEqual(['n1'])
    m.update({ items: [asst('n1', 1, true), asst('f', 2)], liveIds: live('n1', 'f'), runState: 'idle' })
    const stops = player().stop.mock.calls.length
    await advance(1000)
    expect(player().stop.mock.calls.length).toBe(stops)
    expect(ids(player())).toEqual(['n1'])
    await finishPlay(player())
    expect(ids(player())).toEqual(['n1', 'f'])
  })

  it('does not speak a note that was already shown when listening began', async () => {
    const m = mount({ runState: 'running', items: [asst('old', 1, true)], liveIds: live('old') })
    act(() => m.result.current.toggleListen())
    await advance(60000)
    expect(player().play).not.toHaveBeenCalled()
  })
})
