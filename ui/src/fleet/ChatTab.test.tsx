import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { ChatTab } from './ChatTab'
import { transcribeClip } from '../api/transcribe'
import { appendDraft } from '../components/useComposerDraft'
import { dictation, resetDictationForTest } from '../components/dictation'
import { QuestionCard } from './QuestionCard'
import type { Run } from '../api/runs'
import type { Prompt, QuestionState } from '../api/answer'
import type { ChatPage, ChatToolDetail, ChatUpdate } from '../api/chat'
import type { MediaItem } from '../api/media'
import { installFakeEventSource } from '../testing/fakeEventSource'
import type { FakeEventSourceHandle } from '../testing/fakeEventSource'

// Keeps the composer's capability probe out of the fetch mock these tests assert on.
const transcribe = vi.hoisted(() => ({ enabled: false }))
vi.mock('../api/transcribe', () => ({
  fetchTranscribeEnabled: () => Promise.resolve(transcribe.enabled),
  transcribeClip: vi.fn(),
}))

// Narration capability and clips are scripted per test; off unless a test turns it on.
// `pending` holds the `fetchSpeechEnabled` answer back, for the cases that need the
// capability to be unknown for a while.
const speech = vi.hoisted(() => ({ enabled: false, pending: null as Promise<boolean> | null, gender: null as 'f' | 'm' | null, part: vi.fn() }))
vi.mock('../api/speech', () => ({
  fetchSpeechEnabled: () => speech.pending ?? Promise.resolve(speech.enabled),
  fetchVoiceGender: () => Promise.resolve(speech.gender),
  fetchSpeechPart: speech.part,
}))

// The audible cues belong to the Talk path only; dictation must never touch them.
const cues = vi.hoisted(() => ({
  ready: vi.fn(), sent: vi.fn(), prime: vi.fn(), listen: vi.fn(),
  working: vi.fn(), replyReady: vi.fn(), newReply: vi.fn(), needsYou: vi.fn(), offline: vi.fn(), error: vi.fn(),
}))
vi.mock('../fleet/voiceCues', () => ({
  cueReady: cues.ready, cueSent: cues.sent, primeVoiceCues: cues.prime,
  cueWorking: cues.working, cueReplyReady: cues.replyReady, cueNewReply: cues.newReply,
  cueNeedsYou: cues.needsYou, cueOffline: cues.offline, cueError: cues.error,
  cueListen: cues.listen, voiceAudioContext: () => null,
}))

const now = 1_800_000_000_000 // fixed ms
const REVEAL_TICK_MS = 1000 / 16

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'r1', agent: 'claude', state: 'idle',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true, chat: true },
    updated_at: Math.floor(now / 1000),
    ...p,
  } as Run
}

function textUpdate(id: string, seq: number, text: string, extra: Partial<ChatUpdate> = {}): ChatUpdate {
  return {
    id, seq, ts: seq * 1000, sessionUpdate: 'agent_message_chunk',
    content: [{ type: 'content', content: { type: 'text', text } }],
    ...extra,
  }
}

function userChunk(id: string, seq: number, text: string, extra: Partial<ChatUpdate> = {}): ChatUpdate {
  return { ...textUpdate(id, seq, text, extra), sessionUpdate: 'user_message_chunk' }
}

function toolCall(id: string, seq: number, tool: string, extra: Partial<ChatUpdate> = {}): ChatUpdate {
  return { id, seq, ts: seq * 1000, sessionUpdate: 'tool_call', toolCallId: id, status: 'completed', _meta: { tool }, ...extra }
}

function page(epoch: string, updates: ChatUpdate[], more = false): ChatPage {
  return { epoch, updates, more }
}

function jsonResponse(body: unknown): Response {
  return { status: 200, ok: true, json: async () => body, text: async () => JSON.stringify(body) } as Response
}

function okResponse(): Response {
  return { status: 204, ok: true, json: async () => ({}), text: async () => '' } as Response
}

interface FetchOpts {
  page: ChatPage
  earlier?: ChatPage
  tool?: ChatToolDetail
  toolStatus?: number
  answer?: AnswerReply | ((req: { kind: string; index?: number }) => AnswerReply)
  // What a `state` read of the pending question answers; other kinds use `answer`.
  // null: the pane shows no dialog for the call (404).
  questionState?: QuestionState | null
  prompt?: Prompt
  // Status the send-now route refuses with; absent means 204.
  sendNow?: number
  // Text on the agent's terminal prompt; a number is an HTTP error status.
  pendingInput?: string | number
  // Each pending-input read takes the next entry (the last repeats); overrides pendingInput.
  pendingInputReads?: (string | Promise<string>)[]
  // Reply to POST /input; default 204.
  inputReply?: AnswerReply
  // Media the run's listing reports; empty means the run has none.
  media?: MediaItem[]
}

interface AnswerReply { status: number; body?: string }

function installFetch(opts: FetchOpts): ReturnType<typeof vi.fn> {
  let pendingReads = 0
  const mock = vi.fn((url: string, init?: RequestInit) => {
    // Before `/chat`: a run's media listing rides the same API prefix.
    if (url.includes('/media')) return Promise.resolve(jsonResponse({ media: opts.media ?? [] }))
    if (url.includes('/chat/tool/')) {
      if (opts.toolStatus) return Promise.resolve({ status: opts.toolStatus, ok: false, text: async () => 'boom' } as Response)
      return Promise.resolve(jsonResponse(opts.tool ?? {}))
    }
    if (url.includes('before=')) return Promise.resolve(jsonResponse(opts.earlier ?? opts.page))
    if (url.includes('/chat')) return Promise.resolve(jsonResponse(opts.page))
    if (url.endsWith('/pending-input')) {
      if (opts.pendingInputReads) {
        const reads = opts.pendingInputReads
        const next = reads[Math.min(pendingReads++, reads.length - 1)]
        return Promise.resolve(next).then((text) => jsonResponse({ text }))
      }
      if (typeof opts.pendingInput === 'number') return Promise.resolve({ status: opts.pendingInput, ok: false, json: async () => ({}) } as Response)
      return Promise.resolve(jsonResponse({ text: opts.pendingInput ?? '' }))
    }
    if (url.includes('/send-now')) return Promise.resolve(opts.sendNow ? ({ status: opts.sendNow, ok: false, text: async () => 'no message is queued' } as Response) : okResponse())
    if (url.includes('/input')) {
      if (!opts.inputReply) return Promise.resolve(okResponse())
      const { status, body = '' } = opts.inputReply
      return Promise.resolve({ status, ok: status < 300, text: async () => body, json: async () => ({}) } as Response)
    }
    if (url.includes('/prompt')) {
      return Promise.resolve(opts.prompt ? jsonResponse(opts.prompt) : ({ status: 404, ok: false, text: async () => '' } as Response))
    }
    if (url.includes('/answer')) {
      const req = JSON.parse(String(init?.body)) as { kind: string; index?: number }
      if (req.kind === 'state' && opts.questionState === null) return Promise.resolve({ status: 404, ok: false, text: async () => '' } as Response)
      if (req.kind === 'state' && opts.questionState) return Promise.resolve(jsonResponse(opts.questionState))
      const reply = typeof opts.answer === 'function' ? opts.answer(req) : opts.answer
      const { status, body = '' } = reply ?? { status: 204 }
      return Promise.resolve({
        status, ok: status < 300, text: async () => body, json: async () => JSON.parse(body),
      } as Response)
    }
    throw new Error(`unexpected fetch: ${url}`)
  })
  vi.stubGlobal('fetch', mock)
  return mock
}

function mockMatchMedia(matches: boolean) {
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  })) as unknown as typeof window.matchMedia
}

let fake: FakeEventSourceHandle

beforeEach(() => {
  transcribe.enabled = false
  speech.enabled = false
  speech.pending = null
  speech.gender = null
  speech.part.mockReset()
  for (const cue of Object.values(cues)) cue.mockClear()
  localStorage.clear()
  fake = installFakeEventSource()
  mockMatchMedia(false)
})

afterEach(() => {
  // The dictation store keeps a capture alive across unmounts by design, so a leftover
  // recording would leak into the next test.
  resetDictationForTest()
  cleanup()
  fake.uninstall()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function renderReady(p: Partial<Run>, opts: FetchOpts) {
  const fetchMock = installFetch(opts)
  const r = run(p)
  const view = render(<ChatTab run={r} now={now} />)
  await waitFor(() => expect(screen.queryByText(/loading chat/i)).toBeNull())
  if (opts.media?.length) await waitFor(() => expect(view.container.querySelector('.media-strip')).not.toBeNull())
  return { ...view, fetchMock, run: r }
}

describe('ChatTab', () => {
  it('renders a user bubble', async () => {
    const { container } = await renderReady({}, { page: page('e1', [userChunk('u1', 1, 'hello there')]) })
    const bubble = container.querySelector('[data-id="u1"]')!
    expect(bubble.className).toContain('chat-user')
    expect(bubble.textContent).toBe('hello there')
  })

  it('renders assistant text as markdown', async () => {
    const { container } = await renderReady({}, { page: page('e1', [textUpdate('a1', 1, 'a **note**\n\n- one\n- two')]) })
    const bubble = container.querySelector('[data-id="a1"]')!
    await waitFor(() => expect(bubble.querySelectorAll('li')).toHaveLength(2))
  })

  it('marks the composer textarea dir="auto" so a right-to-left draft reads right-to-left', async () => {
    const { container } = await renderReady({}, { page: page('e1', []) })
    expect(container.querySelector('.chat-composer-textarea')?.getAttribute('dir')).toBe('auto')
  })

  it('applies the commentary class to a dimmer assistant chunk', async () => {
    const { container } = await renderReady({}, {
      page: page('e1', [textUpdate('a1', 1, 'about to look', { _meta: { phase: 'commentary' } })]),
    })
    expect(container.querySelector('[data-id="a1"]')!.className).toContain('commentary')
  })

  it('renders a task-notification chunk as a centred divider', async () => {
    const { container } = await renderReady({}, {
      page: page('e1', [userChunk('d1', 1, 'ignored', { _meta: { origin: 'task-notification' } })]),
    })
    const el = container.querySelector('[data-id="d1"]')!
    expect(el.className).toContain('chat-divider')
    expect(el.textContent).toMatch(/background task finished/i)
  })

  it('renders a pi-compaction divider label', async () => {
    const { container } = await renderReady({}, {
      page: page('e1', [userChunk('d1', 1, '', { _meta: { origin: 'pi-compaction' } })]),
    })
    expect(container.querySelector('[data-id="d1"]')!.textContent).toMatch(/context compacted/i)
    expect(screen.queryByRole('button', { name: /context compacted/i })).toBeNull()
    expect(document.querySelector('.chat-divider-chevron')).toBeNull()
  })

  it('toggles a pi-branch divider summary', async () => {
    await renderReady({}, {
      page: page('e1', [userChunk('d1', 1, 'abandoned branch gist', { _meta: { origin: 'pi-branch' } })]),
    })
    const toggle = screen.getByRole('button', { name: /switched branch/i })
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByText('abandoned branch gist')).toBeNull()

    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-expanded')).toBe('true')
    expect(await screen.findByText('abandoned branch gist')).toBeTruthy()

    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByText('abandoned branch gist')).toBeNull()
  })

  it('folds a claude-compaction summary behind a toggle', async () => {
    await renderReady({}, {
      page: page('e1', [userChunk('d1', 1, 'invented compaction gist', { _meta: { origin: 'claude-compaction' } })]),
    })
    const toggle = screen.getByRole('button', { name: /context compacted/i })
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(toggle.querySelector('.chat-divider-chevron')!.textContent).toBe('▸')
    expect(screen.queryByText('invented compaction gist')).toBeNull()

    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-expanded')).toBe('true')
    expect(toggle.querySelector('.chat-divider-chevron')!.textContent).toBe('▾')
    expect(await screen.findByText('invented compaction gist')).toBeTruthy()

    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByText('invented compaction gist')).toBeNull()
  })

  it('collapses consecutive tool calls into one row and expands to per-call rows', async () => {
    const { container } = await renderReady({}, {
      page: page('e1', [
        toolCall('t1', 1, 'Read'),
        toolCall('t2', 2, 'Read'),
        toolCall('t3', 3, 'Edit'),
      ]),
    })

    const toggle = screen.getByRole('button', { name: 'Read ×2 · Edit' })
    expect(toggle.getAttribute('aria-expanded')).toBe('false')

    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-expanded')).toBe('true')

    const rows = container.querySelectorAll('.chat-tool-call-row')
    expect(rows).toHaveLength(3)
    expect(Array.from(rows).map((r) => r.querySelector('.chat-tool-name')?.textContent)).toEqual(['Read', 'Read', 'Edit'])
  })

  it('prefixes tool rows with aria-hidden kind icons and marks a failed call with a failed icon', async () => {
    const { container } = await renderReady({}, {
      page: page('e1', [
        toolCall('t1', 1, 'Read', { kind: 'read' }),
        toolCall('t2', 2, 'Read', { kind: 'read' }),
        toolCall('t3', 3, 'Bash', { kind: 'execute', status: 'failed' }),
        toolCall('t4', 4, 'Mystery', { kind: 'switch_mode', status: 'in_progress' }),
      ]),
    })

    const toggle = screen.getByRole('button', { name: 'Read ×2 · Bash · Mystery' })
    expect(toggle.textContent).toBe('Read ×2 · Bash · Mystery')
    const hidden = Array.from(toggle.querySelectorAll('svg[aria-hidden="true"]')).map((el) => el.getAttribute('data-icon'))
    expect(hidden).toEqual(['read', 'execute', 'failed', 'diamond'])

    fireEvent.click(toggle)
    const calls = within(container.querySelector('.chat-tools-calls')!)
    const failedRow = calls.getByRole('button', { name: 'Bash failed' })
    expect(failedRow.querySelector('.chat-tool-kind svg')?.getAttribute('data-icon')).toBe('execute')
    const status = failedRow.querySelector('.chat-tool-status')!
    expect(status.getAttribute('data-status')).toBe('failed')
    expect(status.querySelector('svg[aria-hidden="true"]')?.getAttribute('data-icon')).toBe('failed')
    expect(calls.getAllByRole('button', { name: 'Read completed' })[0].querySelector('.chat-tool-status svg')?.getAttribute('data-icon')).toBe('check')
    expect(calls.getByRole('button', { name: 'Mystery in_progress' }).querySelector('.chat-tool-status svg')?.getAttribute('data-icon')).toBe('pending')
  })

  it('gives the subagent tag, divider and working line aria-hidden glyphs', async () => {
    const { container } = await renderReady({ state: 'running' }, {
      page: page('e1', [
        userChunk('d1', 1, 'ignored', { _meta: { origin: 'task-notification' } }),
        toolCall('t1', 2, 'Task', { kind: 'think', _meta: { tool: 'Task', subagent: 'explorer' } }),
      ]),
    })

    const divider = container.querySelector('[data-id="d1"]')!
    expect(divider.querySelector('svg[aria-hidden="true"]')?.getAttribute('data-icon')).toBe('sparkle')

    fireEvent.click(screen.getByRole('button', { name: 'Task' }))
    const row = within(container.querySelector('.chat-tools-calls')!).getByRole('button', { name: 'Task completed subagent' })
    expect(row.querySelector('.chat-tool-subagent svg[aria-hidden="true"]')?.getAttribute('data-icon')).toBe('fork')

    const working = container.querySelector('.composer-working')!
    expect(working.querySelector('.chat-working-dot')?.getAttribute('aria-hidden')).toBe('true')
    expect(working.textContent).toBe('working…')
  })

  describe('Stop control', () => {
    it.each(['running', 'thinking'] as const)('shows the indicator beside Send, not in the message list, while %s', async (state) => {
      const { container } = await renderReady({ state }, { page: page('e1', [textUpdate('a1', 1, 'hi')]) })
      expect(screen.getByRole('button', { name: 'Stop agent' })).toBeTruthy()
      expect(container.querySelector('.composer-actions .composer-working')).not.toBeNull()
      expect(container.querySelector('.chat-timeline .chat-working-dot')).toBeNull()
      expect(container.querySelector('.chat-working')).toBeNull()
    })

    it('takes Esc\'s place while working, so the row gains no button', async () => {
      await renderReady({ state: 'running' }, { page: page('e1', []) })
      expect(screen.getByRole('button', { name: 'Stop agent' })).toBeTruthy()
      expect(screen.queryByRole('button', { name: 'Esc' })).toBeNull()
      expect(screen.getByRole('button', { name: 'Send' })).toBeTruthy()
    })

    it('shows Esc, not Stop, while idle', async () => {
      await renderReady({ state: 'idle' }, { page: page('e1', []) })
      expect(screen.getByRole('button', { name: 'Esc' })).toBeTruthy()
      expect(screen.queryByRole('button', { name: 'Stop agent' })).toBeNull()
    })

    it.each(['idle', 'done', 'failed'] as const)('is absent while %s', async (state) => {
      const { container } = await renderReady({ state }, { page: page('e1', []) })
      expect(screen.queryByRole('button', { name: 'Stop agent' })).toBeNull()
      expect(container.querySelector('.composer-working')).toBeNull()
    })

    it('one tap posts an Escape key to the run input route', async () => {
      const { fetchMock } = await renderReady({ state: 'running' }, { page: page('e1', []) })
      fireEvent.click(screen.getByRole('button', { name: 'Stop agent' }))
      await waitFor(() => expect(fetchMock.mock.calls.some((c: unknown[]) => String(c[0]).endsWith('/api/runs/r1/input'))).toBe(true))
      const [, init] = fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/input')).at(-1) as [string, RequestInit]
      expect(JSON.parse(String(init.body))).toMatchObject({ type: 'key', key: 'Escape' })
    })
  })

  it('fetches and shows a diff when an edit call is tapped', async () => {
    const { container, fetchMock } = await renderReady({}, {
      page: page('e1', [toolCall('t1', 1, 'Edit')]),
      tool: {
        toolCallId: 't1', name: 'edit',
        diff: { path: 'a.ts', oldText: 'foo\nbar', newText: 'foo\nbaz' },
      },
    })

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    const row = within(container.querySelector('.chat-tools-calls')!).getByRole('button', { name: /Edit/ })
    fireEvent.click(row)

    await waitFor(() => expect(container.querySelector('.chat-diff')).toBeTruthy())
    expect(container.querySelector('.chat-diff')!.textContent).toBe('- foo\n- bar\n+ foo\n+ baz')
    expect(fetchMock).toHaveBeenCalledWith(expect.stringContaining('/chat/tool/t1'), expect.anything())
  })

  async function expandTool(container: HTMLElement, tool: string) {
    fireEvent.click(screen.getByRole('button', { name: tool }))
    fireEvent.click(within(container.querySelector('.chat-tools-calls')!).getByRole('button', { name: `${tool} completed` }))
  }

  it('folds an opened tool call back and reuses its loaded detail', async () => {
    const { container, fetchMock } = await renderReady({}, {
      page: page('e1', [toolCall('t1', 1, 'Write')]),
      tool: { toolCallId: 't1', name: 'write', output: 'written' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Write' }))
    const row = within(container.querySelector('.chat-tools-calls')!).getByRole('button', { name: 'Write completed' })

    fireEvent.click(row)
    expect(row.getAttribute('aria-expanded')).toBe('true')
    await waitFor(() => expect(container.querySelector('.chat-tool-output')).toBeTruthy())

    fireEvent.click(row)
    expect(row.getAttribute('aria-expanded')).toBe('false')
    expect(container.querySelector('.chat-tool-detail')).toBeNull()

    fireEvent.click(row)
    expect(row.getAttribute('aria-expanded')).toBe('true')
    expect(container.querySelector('.chat-tool-output')!.textContent).toBe('written')
    const toolFetches = fetchMock.mock.calls.filter(([url]) => String(url).includes('/chat/tool/'))
    expect(toolFetches).toHaveLength(1)
  })

  it('labels a truncated output but not a kept input', async () => {
    const { container } = await renderReady({}, {
      page: page('e1', [toolCall('t1', 1, 'Write')]),
      tool: { toolCallId: 't1', name: 'write', output: 'cut here', truncated: true },
    })
    await expandTool(container, 'Write')

    await waitFor(() => expect(container.querySelector('.chat-tool-truncated')).toBeTruthy())
    expect(container.querySelector('.chat-tool-truncated')!.textContent).toBe('(truncated)')
    expect(container.querySelector('.chat-tool-input-omitted')).toBeNull()
  })

  it('notes an omitted input but does not label it truncated', async () => {
    const { container } = await renderReady({}, {
      page: page('e1', [toolCall('t1', 1, 'Write')]),
      tool: { toolCallId: 't1', name: 'write', output: 'short', inputOmitted: true },
    })
    await expandTool(container, 'Write')

    await waitFor(() => expect(container.querySelector('.chat-tool-input-omitted')).toBeTruthy())
    expect(container.querySelector('.chat-tool-input-omitted')!.textContent).toBe('input omitted (over 16 KiB)')
    expect(container.querySelector('.chat-tool-truncated')).toBeNull()
  })

  it('shows both labels, each in its own place, when both flags are set', async () => {
    const { container } = await renderReady({}, {
      page: page('e1', [toolCall('t1', 1, 'Write')]),
      tool: { toolCallId: 't1', name: 'write', output: 'cut here', truncated: true, inputOmitted: true },
    })
    await expandTool(container, 'Write')

    await waitFor(() => expect(container.querySelector('.chat-tool-truncated')).toBeTruthy())
    const detail = container.querySelector('.chat-tool-detail')!
    expect(Array.from(detail.children).map((el) => el.className)).toEqual([
      'chat-tool-input-omitted', 'chat-tool-output', 'chat-tool-truncated',
    ])
  })

  it('shows "Couldn\'t load tool detail" when the tool fetch fails', async () => {
    const fetchMock = installFetch({ page: page('e1', [toolCall('t1', 1, 'Edit')]) })
    fetchMock.mockImplementation((url: string) => {
      if (url.includes('/chat/tool/')) return Promise.resolve({ status: 404, ok: false, json: async () => ({}), text: async () => 'no' } as Response)
      if (url.includes('/chat')) return Promise.resolve(jsonResponse(page('e1', [toolCall('t1', 1, 'Edit')])))
      return Promise.resolve(okResponse())
    })
    const r = run()
    const { container } = render(<ChatTab run={r} now={now} />)
    await waitFor(() => expect(screen.queryByText(/loading chat/i)).toBeNull())

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
    fireEvent.click(within(container.querySelector('.chat-tools-calls')!).getByRole('button', { name: /Edit/ }))

    await waitFor(() => expect(screen.getByText(/Couldn't load tool detail/i)).toBeTruthy())
  })

  it('Show earlier loads the previous page with before=<oldest seq>', async () => {
    const { fetchMock } = await renderReady({}, {
      page: page('e1', [userChunk('u5', 5, 'five'), userChunk('u6', 6, 'six')], true),
      earlier: page('e1', [userChunk('u3', 3, 'three'), userChunk('u4', 4, 'four')], false),
    })

    fireEvent.click(screen.getByRole('button', { name: /show earlier/i }))

    await waitFor(() => expect(screen.getByText('three')).toBeTruthy())
    const calledWithBefore = fetchMock.mock.calls.some((call: unknown[]) => typeof call[0] === 'string' && call[0].includes('before=5'))
    expect(calledWithBefore).toBe(true)
  })

  it('Show earlier says Loading while the request runs, then names a failure and offers Retry', async () => {
    const { fetchMock } = await renderReady({}, {
      page: page('e1', [userChunk('u5', 5, 'five'), userChunk('u6', 6, 'six')], true),
    })
    const base = fetchMock.getMockImplementation() as (u: string, i?: RequestInit) => Promise<Response>
    let release!: (r: Response) => void
    fetchMock.mockImplementation((url: string, init?: RequestInit) =>
      url.includes('before=') ? new Promise<Response>((res) => { release = res }) : base(url, init))

    fireEvent.click(screen.getByRole('button', { name: /show earlier/i }))
    const loading = await screen.findByRole('button', { name: 'Loading…' })
    expect((loading as HTMLButtonElement).disabled).toBe(true)
    expect(loading.getAttribute('aria-busy')).toBe('true')

    await act(async () => { release({ status: 500, ok: false, text: async () => 'boom' } as Response) })
    expect((await screen.findByRole('alert')).textContent).toContain('Couldn’t load earlier messages')

    fetchMock.mockImplementation(base)
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull())
  })

  it('composer Send posts input and shows an optimistic bubble that reconciles on the matching chunk', async () => {
    const { fetchMock } = await renderReady({}, { page: page('e1', []) })

    const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
    fireEvent.change(textarea, { target: { value: 'ping the server' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))

    expect(document.querySelector('.chat-optimistic')?.textContent).toBe('ping the serverSending…')
    await waitFor(() => expect(textarea.value).toBe(''))
    const [url, init] = fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/input')).at(-1) as [string, RequestInit?]
    expect(url).toBe('/api/runs/r1/input')
    expect(JSON.parse(String(init?.body))).toEqual({ type: 'text', text: 'ping the server' })

    const es = fake.instances[0]
    act(() => {
      es.emit('updates', [userChunk('confirmed', 100, 'ping the server', { ts: Date.now() })])
    })

    await waitFor(() => expect(document.querySelector('.chat-optimistic')).toBeNull())
    expect(screen.getByText('ping the server')).toBeTruthy()
  })

  it('a message queued behind a long turn is flagged not confirmed, then reconciles when its chunk lands late', async () => {
    await renderReady({}, { page: page('e1', []) })
    const es = fake.instances[0]

    vi.useFakeTimers()
    try {
      const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
      fireEvent.change(textarea, { target: { value: 'queued message' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await act(async () => {})
      expect(document.querySelector('.chat-optimistic')?.textContent).toBe('queued messageSending…')

      act(() => { vi.advanceTimersByTime(35_000) })
      expect(document.querySelector('.chat-optimistic-flag')?.textContent).toBe('not confirmed')
      // An unconfirmed bubble is never stuck: it can be resent or dismissed.
      expect(screen.getByRole('button', { name: /^Resend/ })).toBeTruthy()
      expect(screen.getByRole('button', { name: /^Dismiss/ })).toBeTruthy()

      act(() => { vi.advanceTimersByTime(25_000) })
      act(() => {
        es.emit('updates', [userChunk('late', 100, 'queued message', { ts: Date.now() })])
      })

      expect(document.querySelector('.chat-optimistic')).toBeNull()
      expect(screen.getByText('queued message')).toBeTruthy()
    } finally {
      vi.useRealTimers()
    }
  })

  it('Dismiss clears an unconfirmed bubble', async () => {
    await renderReady({}, { page: page('e1', []) })
    vi.useFakeTimers()
    try {
      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: '/odd command' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await act(async () => {})
      act(() => { vi.advanceTimersByTime(35_000) })
      fireEvent.click(screen.getByRole('button', { name: /^Dismiss/ }))
      expect(document.querySelector('.chat-optimistic')).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('re-pins when the working row appears, so it is not left below the fold', async () => {
    const height = vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1000)
    try {
      const view = await renderReady({ state: 'idle' }, { page: page('e1', [textUpdate('a1', 1, 'hello')]) })
      const timeline = view.container.querySelector('.chat-timeline') as HTMLElement
      timeline.scrollTop = 900
      height.mockReturnValue(1023)
      view.rerender(<ChatTab run={{ ...view.run, state: 'thinking' }} now={now} />)
      expect(screen.getByText(/working…/)).toBeTruthy()
      expect(timeline.scrollTop).toBe(1023)
    } finally {
      height.mockRestore()
    }
  })

  it('sending while scrolled up moves the view to the new message and hides the Latest pill', async () => {
    const height = vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1000)
    const client = vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(200)
    try {
      const { container } = await renderReady({}, { page: page('e1', [textUpdate('a1', 1, 'hello')]) })
      const timeline = container.querySelector('.chat-timeline') as HTMLElement
      timeline.scrollTop = 100
      fireEvent.scroll(timeline)
      expect(screen.getByRole('button', { name: /Latest/ })).toBeTruthy()

      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'check' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(document.querySelector('.chat-optimistic')).toBeTruthy())
      expect(timeline.scrollTop).toBe(1000)
      expect(screen.queryByRole('button', { name: /Latest/ })).toBeNull()
    } finally {
      height.mockRestore()
      client.mockRestore()
    }
  })

  it('a failed Send keeps the text and shows the error in the composer and on a failed bubble', async () => {
    const { fetchMock } = await renderReady({}, { page: page('e1', []) })
    fetchMock.mockImplementation((url: string) => {
      if (url.includes('/input')) return Promise.resolve({ status: 500, ok: false, json: async () => ({}), text: async () => 'boom' } as Response)
      return Promise.resolve(jsonResponse(page('e1', [])))
    })

    const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
    fireEvent.change(textarea, { target: { value: 'ping the server' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))

    await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('HTTP 500'))
    expect(textarea.value).toBe('ping the server')
    const bubble = document.querySelector('.chat-optimistic.failed') as HTMLElement
    expect(bubble.querySelector('.chat-optimistic-flag')?.textContent).toBe('Not sent: HTTP 500')
  })

  it('a successful retry from the composer removes the stale Not sent bubble of the same text', async () => {
    const { fetchMock } = await renderReady({}, { page: page('e1', []) })
    let fail = true
    fetchMock.mockImplementation((url: string) => {
      if (url.includes('/input')) return Promise.resolve(fail ? ({ status: 500, ok: false, json: async () => ({}), text: async () => 'boom' } as Response) : okResponse())
      return Promise.resolve(jsonResponse(page('e1', [])))
    })
    const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
    fireEvent.change(textarea, { target: { value: 'ping one' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(document.querySelector('.chat-optimistic.failed')).toBeTruthy())

    fail = false
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(document.querySelector('.chat-optimistic.failed')).toBeNull())
    const bubbles = document.querySelectorAll('.chat-optimistic')
    expect(bubbles).toHaveLength(1)
    expect(bubbles[0].classList.contains('pending')).toBe(true)
  })

  it('a failed bubble offers Resend (fresh pending bubble, old one gone) and Dismiss', async () => {
    const { fetchMock } = await renderReady({}, { page: page('e1', []) })
    let fail = true
    fetchMock.mockImplementation((url: string) => {
      if (url.includes('/input')) return Promise.resolve(fail ? ({ status: 500, ok: false, json: async () => ({}), text: async () => 'boom' } as Response) : okResponse())
      return Promise.resolve(jsonResponse(page('e1', [])))
    })
    fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'ping' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(document.querySelector('.chat-optimistic.failed')).toBeTruthy())
    const oldId = document.querySelector('.chat-optimistic')?.getAttribute('data-id')

    fail = false
    fireEvent.click(screen.getByRole('button', { name: /^Resend/ }))
    await waitFor(() => expect(document.querySelector('.chat-optimistic.failed')).toBeNull())
    const bubbles = document.querySelectorAll('.chat-optimistic')
    expect(bubbles).toHaveLength(1)
    expect(bubbles[0].getAttribute('data-id')).not.toBe(oldId)
    expect(bubbles[0].classList.contains('pending')).toBe(true)
    const posts = fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).includes('/input'))
    expect(posts).toHaveLength(2)
    expect(JSON.parse(String((posts[1] as [string, RequestInit])[1].body))).toEqual({ type: 'text', text: 'ping' })

    fail = true
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'again' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(document.querySelector('.chat-optimistic.failed')).toBeTruthy())
    fireEvent.click(screen.getByRole('button', { name: /^Dismiss/ }))
    expect(document.querySelector('.chat-optimistic.failed')).toBeNull()
  })

  describe('queued and undelivered messages', () => {
    const enqueue = (id: string, seq: number, text: string): ChatUpdate => ({
      id, seq, ts: seq * 1000, sessionUpdate: 'queue_operation', _meta: { operation: 'enqueue' },
      content: [{ type: 'content', content: { type: 'text', text } }],
    })
    const QUEUED = "Queued \u2014 sends when the agent's turn ends"
    const UNDELIVERED = 'Not delivered \u2014 the session ended first'

    it('a sent message matching an enqueue row shows the queued flag', async () => {
      await renderReady({}, { page: page('e1', [enqueue('q1', 1, 'later')]) })
      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'later' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      // anchorTs is the enqueue row's ts, so only a later enqueue matches.
      act(() => { fake.instances[0].emit('updates', [enqueue('q2', 2, 'later')]) })
      await waitFor(() => expect(document.querySelector('.chat-optimistic.queued .chat-optimistic-flag')?.textContent).toBe(QUEUED))
    })

    it('a queued bubble on a Claude run offers Send now, asking before it interrupts', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', [enqueue('q1', 1, 'typed there')]) })
      const url = `/api/runs/${encodeURIComponent('r1')}/send-now`
      const calls = () => fetchMock.mock.calls.filter(([u]) => String(u) === url)
      fireEvent.click(screen.getByRole('button', { name: 'Send now: typed there' }))
      expect(calls()).toHaveLength(0)
      expect(screen.getByText("Cuts the agent's current step")).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: 'Interrupt and send: typed there' }))
      await waitFor(() => expect(calls()).toHaveLength(1))
      expect(calls()[0][1]).toMatchObject({ method: 'POST' })
    })

    it('shows why Send now was refused', async () => {
      await renderReady({}, { page: page('e1', [enqueue('q1', 1, 'typed there')]), sendNow: 409 })
      fireEvent.click(screen.getByRole('button', { name: 'Send now: typed there' }))
      fireEvent.click(screen.getByRole('button', { name: 'Interrupt and send: typed there' }))
      await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Not sent now'))
    })

    it('offers no Send now on a run that is not Claude', async () => {
      await renderReady({ agent: 'pi' }, { page: page('e1', [enqueue('q1', 1, 'typed there')]) })
      expect(screen.queryByRole('button', { name: /^Send now/ })).toBeNull()
    })

    it('a terminal-typed queue entry renders without a bubble of ours, undelivered once the session ends', async () => {
      const r = await renderReady({}, { page: page('e1', [enqueue('q1', 1, 'typed there')]) })
      expect(document.querySelector('.chat-optimistic.queued .chat-optimistic-flag')?.textContent).toBe(QUEUED)
      r.rerender(<ChatTab run={{ ...r.run, state: 'done' }} now={now} />)
      expect(document.querySelector('.chat-optimistic.undelivered .chat-optimistic-flag')?.textContent).toBe(UNDELIVERED)
      expect(screen.queryByRole('button', { name: /^Resend/ })).toBeNull()
      fireEvent.click(screen.getByRole('button', { name: 'Dismiss: typed there' }))
      expect(document.querySelector('.chat-optimistic')).toBeNull()
    })

    it('labels the dismiss button of a voice bubble without the marker', async () => {
      const r = await renderReady({}, { page: page('e1', [enqueue('q1', 1, '[voice:driving f] typed there')]) })
      r.rerender(<ChatTab run={{ ...r.run, state: 'done' }} now={now} />)
      expect(screen.getByRole('button', { name: 'Dismiss: typed there' })).toBeTruthy()
    })

    it('undelivered after the session ends, with no Resend (nothing to resend into)', async () => {
      const r = await renderReady({}, { page: page('e1', []) })
      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'later' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(document.querySelector('.chat-optimistic.pending')).toBeTruthy())
      act(() => { fake.instances[0].emit('updates', [enqueue('q2', 2, 'later')]) })
      expect(document.querySelector('.chat-optimistic.queued')).toBeTruthy()
      r.rerender(<ChatTab run={{ ...r.run, state: 'done' }} now={now} />)
      expect(document.querySelector('.chat-optimistic.undelivered .chat-optimistic-flag')?.textContent).toBe(UNDELIVERED)
      expect(screen.queryByRole('button', { name: /^Resend/ })).toBeNull()
    })

    it('undelivered when the chat epoch changes while the message is unconfirmed', async () => {
      const r = await renderReady({}, { page: page('e1', []) })
      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'later' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(document.querySelector('.chat-optimistic.pending')).toBeTruthy())
      r.fetchMock.mockImplementation(() => Promise.resolve(jsonResponse(page('e2', []))))
      act(() => { fake.instances[0].emit('reset', '') })
      await waitFor(() => expect(document.querySelector('.chat-optimistic.undelivered')).toBeTruthy())
      r.fetchMock.mockClear()
      fireEvent.click(screen.getByRole('button', { name: /^Resend/ }))
      await waitFor(() => expect(document.querySelector('.chat-optimistic.undelivered')).toBeNull())
      const posts = r.fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).includes('/input'))
      expect(posts).toHaveLength(1)
      expect(JSON.parse(String((posts[0] as [string, RequestInit])[1].body))).toEqual({ type: 'text', text: 'later' })
      expect(document.querySelectorAll('.chat-optimistic.pending')).toHaveLength(1)
    })
  })

  describe('text already typed in the terminal', () => {
    const textarea = () => screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
    const posts = (m: ReturnType<typeof vi.fn>) =>
      (m.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/input')) as [string, RequestInit][]).map((c) => JSON.parse(String(c[1].body)) as Record<string, unknown>)

    it('shows the pending text with its label; Keep posts without clear_first', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []), pendingInput: 'half a thought' })
      await screen.findByText('Already typed in the terminal')
      expect(screen.getByText('half a thought')).toBeTruthy()
      fireEvent.change(textarea(), { target: { value: 'more' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(posts(fetchMock)).toHaveLength(1))
      expect(posts(fetchMock)[0]).toEqual({ type: 'text', text: 'more' })
    })

    it('Clear first posts clear_first: true', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []), pendingInput: 'stale' })
      await screen.findByText('stale')
      fireEvent.click(screen.getByRole('button', { name: 'Clear first' }))
      fireEvent.change(textarea(), { target: { value: 'fresh' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(posts(fetchMock)).toHaveLength(1))
      expect(posts(fetchMock)[0]).toEqual({ type: 'text', text: 'fresh', clear_first: true })
    })

    it('a staged image with Clear first carries clear_first in the image body', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []), pendingInput: 'stale' })
      await screen.findByText('stale')
      fireEvent.click(screen.getByRole('button', { name: 'Clear first' }))
      fireEvent.change(document.querySelector('input[type=file]') as HTMLInputElement, { target: { files: [new File(['x'], 'shot.png', { type: 'image/png' })] } })
      await waitFor(() => expect(screen.getByTestId('staged-image')).toBeTruthy())
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(posts(fetchMock)).toHaveLength(1))
      expect(posts(fetchMock)[0]).toMatchObject({ type: 'image', clear_first: true })
    })

    it('re-reads the pending input after a draft append', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []), pendingInputReads: ['', 'typed meanwhile'] })
      const reads = () => fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/pending-input')).length
      await waitFor(() => expect(reads()).toBe(1))
      expect(screen.queryByText('Already typed in the terminal')).toBeNull()

      act(() => appendDraft('chat:r1', 'dictated'))

      await screen.findByText('Already typed in the terminal')
      expect(reads()).toBe(2)
      expect(textarea().value).toBe('dictated')
    })

    it('shows no block when nothing is typed', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      await waitFor(() => expect(fetchMock.mock.calls.some((c: unknown[]) => String(c[0]).endsWith('/pending-input'))).toBe(true))
      await act(async () => {})
      expect(document.querySelector('.chat-pending-input')).toBeNull()
      expect(screen.queryByText('Already typed in the terminal')).toBeNull()
    })

    it('shows no block when the read fails', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []), pendingInput: 404 })
      await waitFor(() => expect(fetchMock.mock.calls.some((c: unknown[]) => String(c[0]).endsWith('/pending-input'))).toBe(true))
      await act(async () => {})
      expect(screen.queryByText('Already typed in the terminal')).toBeNull()
    })

    it('Clear first with an empty block sends no clear_first', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []), pendingInputReads: ['stale', ''] })
      await screen.findByText('stale')
      fireEvent.click(screen.getByRole('button', { name: 'Clear first' }))
      fireEvent.change(textarea(), { target: { value: 'x' } })
      fireEvent.focus(textarea())
      await waitFor(() => expect(screen.queryByText('Already typed in the terminal')).toBeNull())
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(posts(fetchMock)).toHaveLength(1))
      expect(posts(fetchMock)[0]).toEqual({ type: 'text', text: 'x' })
    })

    it('after a send the choice resets to Keep and the block refreshes away', async () => {
      await renderReady({}, { page: page('e1', []), pendingInputReads: ['stale', ''] })
      await screen.findByText('stale')
      fireEvent.click(screen.getByRole('button', { name: 'Clear first' }))
      expect(screen.getByRole('button', { name: 'Clear first' }).getAttribute('aria-pressed')).toBe('true')
      fireEvent.change(textarea(), { target: { value: 'go' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(screen.queryByText('Already typed in the terminal')).toBeNull())
    })

    it('a 409 shows the server text', async () => {
      await renderReady({}, { page: page('e1', []), pendingInput: 'stale', inputReply: { status: 409, body: 'run is working' } })
      await screen.findByText('stale')
      fireEvent.click(screen.getByRole('button', { name: 'Clear first' }))
      fireEvent.change(textarea(), { target: { value: 'go' } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await screen.findByText("can't send: run is working")
    })

    it('drops a stale out-of-order pending-input result', async () => {
      let release: (t: string) => void = () => {}
      const slow = new Promise<string>((r) => { release = r })
      await renderReady({}, { page: page('e1', []), pendingInputReads: [slow, ''] })
      fireEvent.focus(textarea())
      await act(async () => {})
      release('stale')
      await act(async () => {})
      expect(screen.queryByText('Already typed in the terminal')).toBeNull()
    })
  })

  describe('durable drafts and staged attachments', () => {
    const textarea = () => screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
    const input = () => document.querySelector('input[type=file]') as HTMLInputElement
    const png = () => new File(['x'], 'shot.png', { type: 'image/png' })
    // Staging normalizes the image first, so the chips land a tick after the pick.
    const pick = async () => {
      fireEvent.change(input(), { target: { files: [png()] } })
      await waitFor(() => expect(screen.getByTestId('staged-image')).toBeTruthy())
    }
    const storedDraft = () => {
      const raw = localStorage.getItem('houston-draft:chat:r1')
      return raw === null ? null : (JSON.parse(raw) as { t: string }).t
    }
    const inputCalls = (fetchMock: ReturnType<typeof vi.fn>) =>
      fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).includes('/input')) as [string, RequestInit][]

    it('restores the typed draft after the tab remounts for the same run, and not for another run', async () => {
      const first = await renderReady({}, { page: page('e1', []) })
      fireEvent.change(textarea(), { target: { value: 'half-typed' } })
      first.unmount()

      render(<ChatTab run={run()} now={now} />)
      await waitFor(() => expect(textarea().value).toBe('half-typed'))
      cleanup()

      render(<ChatTab run={run({ id: 'r2' })} now={now} />)
      await waitFor(() => expect(textarea().value).toBe(''))
    })

    it('does not restore a draft written for another session on the same run id', async () => {
      const first = await renderReady({ draft_key: 'sess-a' }, { page: page('e1', []) })
      fireEvent.change(textarea(), { target: { value: 'for agent A' } })
      first.unmount()

      render(<ChatTab run={run({ draft_key: 'sess-b' })} now={now} />)
      await waitFor(() => expect(textarea().value).toBe(''))
      cleanup()

      render(<ChatTab run={run({ draft_key: 'sess-a' })} now={now} />)
      await waitFor(() => expect(textarea().value).toBe('for agent A'))
    })

    it('a draft_key change on a mounted chat tab does not carry the text over', async () => {
      const view = await renderReady({ draft_key: 'sess-a' }, { page: page('e1', []) })
      fireEvent.change(textarea(), { target: { value: 'for agent A' } })

      view.rerender(<ChatTab run={run({ draft_key: 'sess-b' })} now={now} />)
      await waitFor(() => expect(textarea().value).toBe(''))
      fireEvent.change(textarea(), { target: { value: 'x' } })
      expect(JSON.parse(localStorage.getItem('houston-draft:chat:sess-b') ?? '{}').t).toBe('x')
      expect(JSON.parse(localStorage.getItem('houston-draft:chat:sess-a') ?? '{}').t).toBe('for agent A')
    })

    it('keeps the draft and focus when a handoff successor keeps the draft_key', async () => {
      const view = await renderReady({ draft_key: 'lineage-a' }, { page: page('e1', []) })
      textarea().focus()
      fireEvent.change(textarea(), { target: { value: 'half typed' } })
      const el = textarea()

      view.rerender(<ChatTab run={run({ draft_key: 'lineage-a', continued_from: 'sess-old' })} now={now} />)
      await waitFor(() => expect(screen.getByText('Continued from previous session')).toBeTruthy())
      expect(textarea()).toBe(el)
      expect(textarea().value).toBe('half typed')
      expect(document.activeElement).toBe(el)
      expect(screen.getByText('Continued from previous session').getAttribute('href')).toBe('#/fleet/sess-old/chat')
    })

    it('shows one timeline, with no link out, when the thread reaches into the previous session', async () => {
      const marker = userChunk('session-start:ab12', 3, '', { _meta: { origin: 'session-start' } })
      const view = await renderReady(
        { draft_key: 'lineage-a', continued_from: 'sess-old' },
        { page: page('t1', [textUpdate('old:a1', 2, 'from the earlier session'), marker, textUpdate('live:a1', 4, 'from the new session')]) },
      )
      expect(view.container.querySelector('[data-id="old:a1"]')).not.toBeNull()
      expect(view.container.querySelector('[data-id="live:a1"]')).not.toBeNull()
      expect(screen.queryByText('Continued from previous session')).toBeNull()
      expect(view.container.querySelector('a[href="#/fleet/sess-old/chat"]')).toBeNull()
    })

    it('shows no link out while earlier messages are still to load', async () => {
      await renderReady({ draft_key: 'lineage-a', continued_from: 'sess-old' }, { page: page('t1', [textUpdate('live:a1', 4, 'new')], true) })
      expect(screen.getByRole('button', { name: 'Show earlier' })).toBeTruthy()
      expect(screen.queryByText('Continued from previous session')).toBeNull()
    })

    it('drops the stored draft after a successful send', async () => {
      await renderReady({}, { page: page('e1', []) })
      fireEvent.change(textarea(), { target: { value: 'ping the server' } })
      expect(storedDraft()).toBe('ping the server')
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(textarea().value).toBe(''))
      expect(storedDraft()).toBeNull()
    })

    it('a timed-out send keeps the full multi-line text, stored draft and a failed bubble', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      fetchMock.mockImplementation((url: string) => {
        if (url.includes('/input')) return Promise.reject(new DOMException('x', 'TimeoutError'))
        return Promise.resolve(jsonResponse(page('e1', [])))
      })
      const body = 'line one\nline two\n\nline four'
      fireEvent.change(textarea(), { target: { value: body } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))

      await waitFor(() =>
        expect(screen.getByRole('alert').textContent).toBe(
          'timed out — the text may have been partly sent; check the agent before resending',
        ),
      )
      expect(textarea().value).toBe(body)
      expect(document.querySelector('.chat-optimistic.failed')).toBeTruthy()
      expect(storedDraft()).toBe(body)
    })

    it('picking a file only stages it: no /input request, chip shown, × removes it', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      await pick()
      await waitFor(() => expect(screen.getByTestId('staged-image').textContent).toContain('shot.png'))
      expect(inputCalls(fetchMock)).toHaveLength(0)

      fireEvent.click(screen.getByRole('button', { name: 'Remove attachment' }))
      expect(screen.queryByTestId('staged-image')).toBeNull()
    })

    it('Send with a chip and text posts the image, then clears the chip and the field', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      fireEvent.change(textarea(), { target: { value: 'look at this' } })
      await pick()
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))

      await waitFor(() => expect(screen.queryByTestId('staged-image')).toBeNull())
      expect(textarea().value).toBe('')
      const calls = inputCalls(fetchMock)
      expect(calls).toHaveLength(1)
      expect(JSON.parse(String(calls[0][1].body))).toEqual({
        type: 'image',
        text: 'look at this',
        images: [{ name: 'shot.png', type: 'image/png', data: 'eA==' }],
      })
      expect(document.querySelector('.chat-optimistic')).toBeNull()
    })

    const pickTwo = async () => {
      fireEvent.change(input(), {
        target: { files: [new File(['x'], 'a.png', { type: 'image/png' }), new File(['x'], 'b.png', { type: 'image/png' })] },
      })
      await waitFor(() => expect(screen.getAllByTestId('staged-image')).toHaveLength(2))
    }

    it('keeps Send disabled while a second attach is still decoding after the first settles, then stages both', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      const decodes: ((bitmap: ImageBitmap) => void)[] = []
      const decode = vi.fn(() => new Promise<ImageBitmap>((r) => decodes.push(r)))
      vi.stubGlobal('createImageBitmap', decode)
      const send = () => screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement
      const pick = (name: string) =>
        fireEvent.change(input(), { target: { files: [new File(['heic'], name, { type: 'image/heic' })] } })
      const bitmap = () => ({ width: 4000, height: 3000, close: () => {} }) as unknown as ImageBitmap

      try {
        fireEvent.change(textarea(), { target: { value: 'look at this' } })
        pick('IMG_1.HEIC')
        await waitFor(() => expect(decode).toHaveBeenCalledTimes(1))
        // A second attach arrives while the first is still decoding; it queues behind it.
        pick('IMG_2.HEIC')
        await waitFor(() => expect(send().disabled).toBe(true))

        // The first attach settling must not open the gate: the second is still decoding.
        await act(async () => decodes[0](bitmap()))
        expect(send().disabled).toBe(true)
        fireEvent.click(send())
        fireEvent.keyDown(textarea(), { key: 'Enter', ctrlKey: true })
        expect(inputCalls(fetchMock)).toHaveLength(0)
        expect(screen.queryByRole('alert')).toBeNull()

        await act(async () => decodes[1](bitmap()))
        await waitFor(() => expect(screen.getAllByTestId('staged-image')).toHaveLength(2))
        const chips = screen.getAllByTestId('staged-image')
        expect(chips[0].textContent).toContain('IMG_1')
        expect(chips[1].textContent).toContain('IMG_2')
        expect(send().disabled).toBe(false)
      } finally {
        vi.unstubAllGlobals()
      }
    })

    it('two files in one pick show two chips; one Send posts both in order with the text', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      fireEvent.change(textarea(), { target: { value: 'both' } })
      await pickTwo()
      expect(screen.getAllByTestId('staged-image')).toHaveLength(2)
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))

      await waitFor(() => expect(screen.queryByTestId('staged-image')).toBeNull())
      expect(textarea().value).toBe('')
      const calls = inputCalls(fetchMock)
      expect(calls).toHaveLength(1)
      expect(JSON.parse(String(calls[0][1].body))).toEqual({
        type: 'image',
        text: 'both',
        images: [
          { name: 'a.png', type: 'image/png', data: 'eA==' },
          { name: 'b.png', type: 'image/png', data: 'eA==' },
        ],
      })
    })

    it('a failed send keeps both chips', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      fetchMock.mockImplementation((url: string) => {
        if (url.includes('/input')) return Promise.resolve({ status: 500, ok: false, json: async () => ({}), text: async () => '' } as Response)
        return Promise.resolve(jsonResponse(page('e1', [])))
      })
      await pickTwo()
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('HTTP 500'))
      expect(screen.getAllByTestId('staged-image')).toHaveLength(2)
    })

    it('removing one chip leaves the other', async () => {
      await renderReady({}, { page: page('e1', []) })
      await pickTwo()
      fireEvent.click(screen.getAllByRole('button', { name: 'Remove attachment' })[0])
      const chips = screen.getAllByTestId('staged-image')
      expect(chips).toHaveLength(1)
      expect(chips[0].textContent).toContain('b.png')
    })

    it('a pick past the size cap keeps the files that fit and names how many were skipped', async () => {
      await renderReady({}, { page: page('e1', []) })
      const big = new File(['x'], 'big.png', { type: 'image/png' })
      Object.defineProperty(big, 'size', { value: 40 * 1024 * 1024 })
      fireEvent.change(input(), { target: { files: [png(), big] } })
      await waitFor(() => expect(screen.getAllByTestId('staged-image')).toHaveLength(1))
      expect(screen.getByRole('alert').textContent).toContain('1 file skipped')
    })

    it('Send with only a chip (no text) is allowed', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      await pick()
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await waitFor(() => expect(screen.queryByTestId('staged-image')).toBeNull())
      expect(JSON.parse(String(inputCalls(fetchMock)[0][1].body))).toMatchObject({ type: 'image', text: '' })
    })

    it('a failed image send keeps the chip and the text', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      fetchMock.mockImplementation((url: string) => {
        if (url.includes('/input')) return Promise.resolve({ status: 500, ok: false, json: async () => ({}), text: async () => '' } as Response)
        return Promise.resolve(jsonResponse(page('e1', [])))
      })
      fireEvent.change(textarea(), { target: { value: 'look at this' } })
      await pick()
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))

      await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('HTTP 500'))
      expect(screen.getByTestId('staged-image')).toBeTruthy()
      expect(textarea().value).toBe('look at this')
    })
  })

  it('a failed Esc shows the error inline', async () => {
    const { fetchMock } = await renderReady({}, { page: page('e1', []) })
    fetchMock.mockImplementation((url: string) => {
      if (url.includes('/input')) return Promise.resolve({ status: 401, ok: false, json: async () => ({}), text: async () => '' } as Response)
      return Promise.resolve(jsonResponse(page('e1', [])))
    })

    fireEvent.click(screen.getByRole('button', { name: 'Esc' }))
    await waitFor(() => expect(screen.getByRole('alert').textContent).toBe('session expired — reload'))
  })

  describe('overlapping composer actions', () => {
    function deferredInput() {
      const pending: { body: { type: string }; resolve: (r: Response) => void }[] = []
      return {
        pending,
        impl: (url: string, init?: RequestInit) => {
          if (!url.includes('/input')) return Promise.resolve(jsonResponse(page('e1', [])))
          return new Promise<Response>((resolve) => pending.push({ body: JSON.parse(String(init?.body)), resolve }))
        },
      }
    }
    const fail = (status: number) => ({ status, ok: false, json: async () => ({}), text: async () => '' }) as Response
    const sendBtn = () => screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement
    const attachBtn = () => screen.getByRole('button', { name: 'Attach image' }) as HTMLButtonElement

    async function startSendThenEsc() {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      const d = deferredInput()
      fetchMock.mockImplementation(d.impl)
      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'hello' } })
      fireEvent.click(sendBtn())
      fireEvent.click(screen.getByRole('button', { name: 'Esc' }))
      await waitFor(() => expect(d.pending).toHaveLength(2))
      return d
    }

    it('keeps Send and Attach disabled when Esc settles before the Send does', async () => {
      const d = await startSendThenEsc()
      expect(sendBtn().disabled).toBe(true)
      expect(attachBtn().disabled).toBe(true)

      await act(async () => d.pending[1].resolve(okResponse()))
      expect(sendBtn().disabled).toBe(true)
      expect(attachBtn().disabled).toBe(true)

      await act(async () => d.pending[0].resolve(okResponse()))
      expect(sendBtn().disabled).toBe(false)
      expect(attachBtn().disabled).toBe(false)
    })

    it('does not block Esc while a Send is in flight', async () => {
      const d = await startSendThenEsc()
      expect((screen.getByRole('button', { name: 'Esc' }) as HTMLButtonElement).disabled).toBe(false)
      await act(async () => d.pending.forEach((p) => p.resolve(okResponse())))
    })

    it('two synchronous Sends post only once', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      const d = deferredInput()
      fetchMock.mockImplementation(d.impl)
      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'hello' } })
      fireEvent.click(sendBtn())
      fireEvent.keyDown(screen.getByPlaceholderText('Message…'), { key: 'Enter', ctrlKey: true })
      fireEvent.keyDown(screen.getByPlaceholderText('Message…'), { key: 'Enter', ctrlKey: true })
      await waitFor(() => expect(d.pending).toHaveLength(1))
      await act(async () => d.pending[0].resolve(okResponse()))
      expect(d.pending).toHaveLength(1)
    })

    function stubFileReader(mode: 'ok' | 'error') {
      let finish: () => void = () => {}
      const spy = vi.spyOn(FileReader.prototype, 'readAsDataURL').mockImplementation(function (this: FileReader) {
        finish = () => {
          if (mode === 'error') {
            this.onerror?.(new ProgressEvent('error') as ProgressEvent<FileReader>)
            return
          }
          Object.defineProperty(this, 'result', { value: 'data:image/png;base64,AAAA' })
          this.onload?.(new ProgressEvent('load') as ProgressEvent<FileReader>)
        }
      })
      return { finish: () => finish(), restore: () => spy.mockRestore() }
    }
    const pickFile = () => {
      const input = document.querySelector('input[type=file]') as HTMLInputElement
      fireEvent.change(input, { target: { files: [new File(['x'], 'a.png', { type: 'image/png' })] } })
    }

    it('a Send with a staged image holds the gate while the file is read, so another Send cannot overlap or drop it', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      const d = deferredInput()
      fetchMock.mockImplementation(d.impl)
      const reader = stubFileReader('ok')
      try {
        const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
        fireEvent.change(textarea, { target: { value: 'hello' } })
        pickFile()
        await waitFor(() => expect(screen.getByTestId('staged-image')).toBeTruthy())
        fireEvent.click(sendBtn())
        await waitFor(() => expect(sendBtn().disabled).toBe(true))
        fireEvent.keyDown(textarea, { key: 'Enter', ctrlKey: true })
        expect(d.pending).toHaveLength(0)
        await act(async () => reader.finish())
        await waitFor(() => expect(d.pending).toHaveLength(1))
        expect(d.pending[0].body).toMatchObject({ type: 'image', text: 'hello' })
        await act(async () => d.pending[0].resolve(okResponse()))
        expect(textarea.value).toBe('')
      } finally {
        reader.restore()
      }
    })

    it('a failed file read shows an error, keeps the chip and releases the gate', async () => {
      await renderReady({}, { page: page('e1', []) })
      const reader = stubFileReader('error')
      try {
        pickFile()
        await waitFor(() => expect(screen.getByTestId('staged-image')).toBeTruthy())
        fireEvent.click(sendBtn())
        await waitFor(() => expect(sendBtn().disabled).toBe(true))
        await act(async () => reader.finish())
        expect(screen.getByRole('alert').textContent).toBe('could not read file')
        expect(screen.getByTestId('staged-image')).toBeTruthy()
        expect(sendBtn().disabled).toBe(false)
      } finally {
        reader.restore()
      }
    })

    it('keeps text typed while a Send was in flight', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      const d = deferredInput()
      fetchMock.mockImplementation(d.impl)
      const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
      fireEvent.change(textarea, { target: { value: 'hello' } })
      fireEvent.click(sendBtn())
      await waitFor(() => expect(d.pending).toHaveLength(1))
      fireEvent.change(textarea, { target: { value: 'hello again' } })
      await act(async () => d.pending[0].resolve(okResponse()))
      expect(textarea.value).toBe('hello again')
    })

    it('a send that succeeds after the composer remounted does not leave the sent text in the new one', async () => {
      const first = await renderReady({}, { page: page('e1', []) })
      const d = deferredInput()
      first.fetchMock.mockImplementation(d.impl)
      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'deploy prod' } })
      fireEvent.click(sendBtn())
      await waitFor(() => expect(d.pending).toHaveLength(1))
      first.unmount()

      render(<ChatTab run={run()} now={now} />)
      const textarea = await screen.findByPlaceholderText('Message…') as HTMLTextAreaElement
      expect(textarea.value).toBe('deploy prod')

      await act(async () => d.pending[0].resolve(okResponse()))
      expect(textarea.value).toBe('')
      expect(localStorage.getItem('houston-draft:chat:r1')).toBeNull()
    })

    it('picking a file after a Send started (before the button disabled) reports busy', async () => {
      const { fetchMock } = await renderReady({}, { page: page('e1', []) })
      const d = deferredInput()
      fetchMock.mockImplementation(d.impl)
      fireEvent.change(screen.getByPlaceholderText('Message…'), { target: { value: 'hello' } })
      fireEvent.click(sendBtn())
      await waitFor(() => expect(d.pending).toHaveLength(1))
      pickFile()
      expect(screen.getByRole('alert').textContent).toBe('busy — pick the file again')
      expect(d.pending).toHaveLength(1)
      await act(async () => d.pending[0].resolve(okResponse()))
    })

    it('a later successful settle does not clear an earlier-settling failure', async () => {
      const d = await startSendThenEsc()
      await act(async () => d.pending[1].resolve(fail(500)))
      expect(screen.getByRole('alert').textContent).toBe('HTTP 500')
      await act(async () => d.pending[0].resolve(okResponse()))
      expect(screen.getByRole('alert').textContent).toBe('HTTP 500')
    })

    it('the last failure to settle wins', async () => {
      const d = await startSendThenEsc()
      await act(async () => d.pending[1].resolve(fail(500)))
      await act(async () => d.pending[0].resolve(fail(401)))
      expect(screen.getByRole('alert').textContent).toBe('session expired — reload')
    })
  })

  it('Esc chip sends the Escape key', async () => {
    const { fetchMock } = await renderReady({}, { page: page('e1', []) })
    fireEvent.click(screen.getByRole('button', { name: 'Esc' }))

    const [url, init] = fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/input')).at(-1) as [string, RequestInit?]
    expect(url).toBe('/api/runs/r1/input')
    expect(JSON.parse(String(init?.body))).toEqual({ type: 'key', key: 'Escape' })
  })

  it('disables the composer with a reason when caps.terminal is false', async () => {
    await renderReady({ caps: { terminal: false, reply: true, kill: true, chat: true } }, { page: page('e1', []) })

    expect(screen.getByText('No live terminal for this run')).toBeTruthy()
    expect((screen.getByPlaceholderText('Message…') as HTMLTextAreaElement).disabled).toBe(true)
    expect((screen.getByRole('button', { name: 'Esc' }) as HTMLButtonElement).disabled).toBe(true)
    expect((screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('shows the status strip and a crew question both while loading and once loaded', async () => {
    installFetch({ page: page('e1', []) })
    const r = run({ state: 'blocked', question: { text: 'Ship it?', via: 'crew' } })
    render(<ChatTab run={r} now={now} />)

    expect(screen.getByText(/loading chat/i)).toBeTruthy()
    expect(screen.getByText('needs you')).toBeTruthy()
    expect(screen.getByText('Ship it?')).toBeTruthy()

    await waitFor(() => expect(screen.queryByText(/loading chat/i)).toBeNull())
    expect(screen.getByText('needs you')).toBeTruthy()
    expect(screen.getByText('Ship it?')).toBeTruthy()
  })

  it('shows no pinned question card or Reply in Terminal for a turn-end question', async () => {
    await renderReady(
      { state: 'blocked', question: { text: 'A or B?', via: 'pane', kind: 'turn' } },
      { page: page('e1', [textUpdate('m1', 1, 'Which?\n\nA or B?')]) },
    )
    expect(screen.getByText('needs you')).toBeTruthy()
    expect(document.querySelector('.run-detail-question')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Reply in Terminal' })).toBeNull()
  })

  it('keeps the turn-end question card while the transcript is not loaded', () => {
    installFetch({ page: page('e1', []) })
    render(<ChatTab run={run({ state: 'blocked', question: { text: 'A or B?', via: 'pane', kind: 'turn' } })} now={now} />)
    expect(screen.getByText('A or B?')).toBeTruthy()
  })

  it('keeps the crew question with its reply composer', async () => {
    await renderReady(
      { state: 'blocked', question: { text: 'Ship it?', via: 'crew', kind: 'crew' } },
      { page: page('e1', []) },
    )
    expect(screen.getByText('Ship it?')).toBeTruthy()
    expect(screen.getByLabelText('Reply to the crew')).toBeTruthy()
  })

  it('keeps the card and Reply in Terminal for a dialog with no permission bar', async () => {
    await renderReady(
      { state: 'blocked', question: { text: 'Pick one?', via: 'pane', kind: 'dialog' } },
      { page: page('e1', []) },
    )
    expect(document.querySelector('.run-detail-question')?.textContent).toBe('Pick one?')
    expect(screen.getByRole('button', { name: 'Reply in Terminal' })).toBeTruthy()
  })

  it('shows a provisional tool row from run.activity while running, gone once the matching tool_call arrives', async () => {
    const { container } = await renderReady(
      { state: 'running', activity: { tool: 'Edit', hint: 'foo.ts' } },
      { page: page('e1', []) },
    )

    expect(container.querySelector('.chat-provisional')).toBeTruthy()
    expect(container.querySelector('.chat-provisional')!.textContent).toContain('Edit')

    const es = fake.instances[0]
    act(() => {
      es.emit('updates', [toolCall('t1', 1, 'Edit')])
    })

    await waitFor(() => expect(container.querySelector('.chat-provisional')).toBeNull())
  })

  it('typewriter: a live chunk is partially revealed mid-way and complete by 1s', async () => {
    const { container } = await renderReady({}, { page: page('e1', []) })
    const es = fake.instances[0]
    const full = 'a fairly long streamed sentence being revealed live'

    vi.useFakeTimers()
    try {
      act(() => {
        es.emit('updates', [textUpdate('live1', 1, full)])
      })

      act(() => { vi.advanceTimersByTime(500) })
      const mid = container.querySelector('[data-id="live1"]')!.textContent!
      expect(mid.length).toBeGreaterThan(0)
      expect(mid.length).toBeLessThan(full.length)

      act(() => { vi.advanceTimersByTime(600) })
      expect(container.querySelector('[data-id="live1"]')!.textContent).toBe(full)
    } finally {
      vi.useRealTimers()
    }
  })

  it('typewriter: a live item that grows mid-reveal keeps its progress and finishes within ~1s of the growth', async () => {
    const { container } = await renderReady({}, { page: page('e1', []) })
    const es = fake.instances[0]
    const first = 'the first streamed paragraph of this reply'
    const second = 'a second paragraph folded into the same message'

    vi.useFakeTimers()
    try {
      act(() => {
        es.emit('updates', [textUpdate('a1', 1, first, { _meta: { messageId: 'm1' } })])
      })
      act(() => { vi.advanceTimersByTime(500) })
      const mid = container.querySelector('[data-id="a1"]')!.textContent!
      expect(mid.length).toBeGreaterThan(0)

      act(() => {
        es.emit('updates', [textUpdate('a2', 2, second, { _meta: { messageId: 'm1' } })])
      })
      act(() => { vi.advanceTimersByTime(REVEAL_TICK_MS) })
      const afterGrowth = container.querySelector('[data-id="a1"]')!.textContent!
      expect(afterGrowth.startsWith(mid)).toBe(true)
      expect(afterGrowth.length).toBeGreaterThan(mid.length)

      act(() => { vi.advanceTimersByTime(1100) })
      vi.useRealTimers()
      await waitFor(() => expect(container.querySelectorAll('[data-id="a1"] p')).toHaveLength(2))
      const paragraphs = container.querySelectorAll('[data-id="a1"] p')
      expect(Array.from(paragraphs).map((p) => p.textContent)).toEqual([first, second])
    } finally {
      vi.useRealTimers()
    }
  })

  it('a page-loaded chunk renders complete immediately, no reveal', async () => {
    const full = 'a chunk that arrived on the initial page load'
    const { container } = await renderReady({}, { page: page('e1', [textUpdate('page1', 1, full)]) })
    expect(container.querySelector('[data-id="page1"]')!.textContent).toBe(full)
  })

  it('prefers-reduced-motion skips the reveal for a live chunk', async () => {
    mockMatchMedia(true)
    const { container } = await renderReady({}, { page: page('e1', []) })
    const es = fake.instances[0]
    const full = 'a live chunk that should render whole under reduced motion'

    act(() => {
      es.emit('updates', [textUpdate('live1', 1, full)])
    })

    expect(container.querySelector('[data-id="live1"]')!.textContent).toBe(full)
  })

  describe('AskUserQuestion', () => {
    const input = {
      questions: [
        {
          header: 'Scope', question: 'Which scope?', multiSelect: false,
          options: [{ label: 'A', description: 'Small' }, { label: 'Z', description: 'Large' }],
        },
        {
          header: 'Extras', question: 'Which extras?', multiSelect: true,
          options: [{ label: 'B', description: 'Bee' }, { label: 'C', description: 'Sea' }, { label: 'D' }],
        },
      ],
    }
    const askCall = (extra: Partial<ChatUpdate> = {}) =>
      toolCall('q1', 1, 'AskUserQuestion', { title: 'Scope', ...extra })
    const stateQuestions: QuestionState['questions'] = [
      { question: 'Which scope?', header: 'Scope', multiSelect: false, preview: false, options: [{ label: 'A', description: 'Small' }, { label: 'Z', description: 'Large' }] },
      { question: 'Which extras?', header: 'Extras', multiSelect: true, preview: false, options: [{ label: 'B', description: 'Bee' }, { label: 'C', description: 'Sea' }, { label: 'D' }] },
    ]
    const at = (step: number): QuestionState => ({ tabbed: true, step, count: 2, questions: stateQuestions })

    it('renders the questions and highlights the chosen answers once completed', async () => {
      const { container } = await renderReady({}, {
        page: page('e1', [askCall()]),
        tool: {
          toolCallId: 'q1', name: 'AskUserQuestion', input,
          output: 'User has answered your questions: "Which scope?"="A", "Which extras?"="B, C". You can now continue with the user\'s answers in mind.',
        },
      })
      await waitFor(() => expect(container.querySelectorAll('.chat-question-block')).toHaveLength(2))
      expect(screen.getByText('Which scope?')).toBeTruthy()
      expect(screen.getByText('Select all that apply')).toBeTruthy()
      const chosen = Array.from(container.querySelectorAll('.chat-question-option.chosen .chat-question-option-label')).map((e) => e.textContent)
      expect(chosen).toEqual(['A', 'B', 'C'])
      expect(screen.queryByText(/answer in the terminal/i)).toBeNull()
    })

    it.each([
      ['no terminal', { caps: { terminal: false, reply: false, kill: false, chat: true } }],
      ['an ended run', { state: 'done' as const }],
      ['a failed run', { state: 'failed' as const }],
    ])('says not answered, with no terminal hint, for a pending question on %s', async (_name, over) => {
      const { container } = await renderReady(over, {
        page: page('e1', [askCall({ status: 'in_progress' })]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input },
      })
      await waitFor(() => expect(container.querySelectorAll('.chat-question-block')).toHaveLength(2))
      expect(screen.queryByText(/answer in the terminal/i)).toBeNull()
      expect(container.querySelector('.chat-question-declined')!.textContent).toContain('Not answered')
    })

    it('shows the terminal hint while pending for an agent houston cannot answer for', async () => {
      const { container } = await renderReady({ agent: 'pi' }, {
        page: page('e1', [askCall({ status: 'in_progress' })]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input },
      })
      await waitFor(() => expect(container.querySelectorAll('.chat-question-block')).toHaveLength(2))
      expect(screen.getByText(/answer in the terminal tab/i)).toBeTruthy()
      expect(container.querySelector('.chat-question-option.chosen')).toBeNull()
    })

    describe('answering', () => {
      const pending = (answer?: FetchOpts['answer'], step = 0): FetchOpts => ({
        page: page('e1', [askCall({ status: 'in_progress' })]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input },
        questionState: at(step),
        answer,
      })
      const answerCalls = (fetchMock: ReturnType<typeof vi.fn>) =>
        (fetchMock.mock.calls.filter(([url]) => String(url).includes('/answer')) as [string, RequestInit][])
          .map(([url, init]) => ({ url, body: JSON.parse(String(init.body)) as { kind: string; index?: number; answer?: unknown } }))
      const nextBtn = () => screen.getByRole('button', { name: /^(Next|Review)$/ }) as HTMLButtonElement

      it('replaces the terminal hint with the first step: a picker of radios, Next disabled', async () => {
        await renderReady({}, pending())
        await screen.findByText('Which scope?')
        expect(screen.queryByText(/answer in the terminal/i)).toBeNull()
        expect(screen.getByText('1 of 2')).toBeTruthy()
        expect(screen.getAllByRole('radio').map((e) => e.getAttribute('aria-checked'))).toEqual(['false', 'false', 'false'])
        expect(screen.queryByRole('checkbox')).toBeNull()
        expect(nextBtn().disabled).toBe(true)
      })

      it('posts each step with its staged answer and moves to the step the pane reports', async () => {
        const { fetchMock } = await renderReady({}, pending((req) => ({
          status: 200, body: JSON.stringify(req.index === 0 ? at(1) : { ...at(2), review: ['Z', 'D'] }),
        })))
        await screen.findByText('Which scope?')
        fireEvent.click(screen.getByRole('radio', { name: /Z/ }))
        expect(screen.getByRole('radio', { name: /Z/ }).getAttribute('aria-checked')).toBe('true')
        expect(answerCalls(fetchMock).filter((c) => c.body.kind === 'step')).toHaveLength(0)
        fireEvent.click(nextBtn())
        await screen.findByText('2 of 2')
        expect(screen.getAllByRole('checkbox')).toHaveLength(4)
        expect(nextBtn().disabled).toBe(true)
        fireEvent.click(screen.getByRole('checkbox', { name: /^D/ }))
        fireEvent.click(nextBtn())
        await screen.findByRole('button', { name: 'Submit' })
        const steps = answerCalls(fetchMock).filter((c) => c.body.kind === 'step')
        expect(steps[0].url).toBe('/api/runs/r1/answer')
        expect(steps.map((c) => c.body)).toEqual([
          { kind: 'step', toolCallId: 'q1', index: 0, answer: { options: [1] } },
          { kind: 'step', toolCallId: 'q1', index: 1, answer: { options: [2] } },
        ])
      })

      it('posts multi-select options together with trimmed Other text', async () => {
        const { fetchMock } = await renderReady({}, pending({ status: 200, body: JSON.stringify({ ...at(2), review: ['A', 'B, my own'] }) }, 1))
        await screen.findByText('Which extras?')
        fireEvent.click(screen.getByRole('checkbox', { name: /^B/ }))
        fireEvent.click(screen.getByRole('checkbox', { name: 'Other' }))
        expect(nextBtn().disabled).toBe(true) // Other on with blank text
        fireEvent.change(screen.getByLabelText('Other answer: Which extras?'), { target: { value: '  my own  ' } })
        expect(nextBtn().disabled).toBe(false)
        fireEvent.click(nextBtn())
        await screen.findByRole('button', { name: 'Submit' })
        expect(answerCalls(fetchMock).find((c) => c.body.kind === 'step')!.body.answer).toEqual({ options: [0], text: 'my own' })
      })

      it('single-select Other clears the chosen option', async () => {
        const { fetchMock } = await renderReady({}, pending({ status: 200, body: JSON.stringify(at(1)) }))
        await screen.findByText('Which scope?')
        fireEvent.click(screen.getByRole('radio', { name: /A/ }))
        fireEvent.click(screen.getByRole('radio', { name: 'Other' }))
        expect(screen.getByRole('radio', { name: /A/ }).getAttribute('aria-checked')).toBe('false')
        fireEvent.change(screen.getByLabelText('Other answer: Which scope?'), { target: { value: 'neither' } })
        fireEvent.click(nextBtn())
        await screen.findByText('2 of 2')
        expect(answerCalls(fetchMock).find((c) => c.body.kind === 'step')!.body.answer).toEqual({ options: [], text: 'neither' })
      })

      it('a 409 with nothing typed says so and re-reads the state, not the tool', async () => {
        const { fetchMock } = await renderReady({}, pending({ status: 409, body: 'prompt changed' }))
        await screen.findByText('Which scope?')
        fireEvent.click(screen.getByRole('radio', { name: /A/ }))
        const stateReads = () => answerCalls(fetchMock).filter((c) => c.body.kind === 'state').length
        const before = stateReads()
        fireEvent.click(nextBtn())
        await screen.findByText('Step 1: the terminal moved on — nothing was typed')
        expect(screen.getByRole('link', { name: 'Terminal tab' }).getAttribute('href')).toBe('#/fleet/r1/terminal')
        await waitFor(() => expect(stateReads()).toBe(before + 1))
        expect(answerCalls(fetchMock).filter((c) => c.body.kind === 'step')).toHaveLength(1)
        expect(nextBtn().disabled).toBe(false)
      })

      it('a partial 409 names the step and offers the Terminal tab and Re-check', async () => {
        const { fetchMock } = await renderReady({}, pending({ status: 409, body: '{"partial":true}' }))
        await screen.findByText('Which scope?')
        fireEvent.click(screen.getByRole('radio', { name: /A/ }))
        fireEvent.click(nextBtn())
        const link = await screen.findByRole('link', { name: 'Terminal tab' })
        expect(link.getAttribute('href')).toBe('#/fleet/r1/terminal')
        expect(screen.getByText(/step 1 didn't finish/i)).toBeTruthy()
        expect(screen.getByRole('button', { name: 'Re-check' })).toBeTruthy()
        expect(answerCalls(fetchMock).filter((c) => c.body.kind === 'step')).toHaveLength(1)
      })

      it('shows the server text on an error and keeps the staging', async () => {
        await renderReady({}, pending({ status: 429, body: 'busy' }))
        await screen.findByText('Which scope?')
        fireEvent.click(screen.getByRole('radio', { name: /A/ }))
        fireEvent.click(nextBtn())
        await screen.findByText('busy')
        expect(nextBtn().disabled).toBe(false)
        expect(screen.getByRole('radio', { name: /A/ }).getAttribute('aria-checked')).toBe('true')
      })

      it('moves focus and selection with the arrow keys, wrapping through Other, with a roving tabindex', async () => {
        await renderReady({}, pending())
        await screen.findByText('Which scope?')
        const group = screen.getByRole('radiogroup', { name: 'Which scope?' })
        const radios = () => within(group).getAllByRole('radio') as HTMLButtonElement[]
        const tabStops = () => radios().map((r) => r.tabIndex)
        expect(tabStops()).toEqual([0, -1, -1])

        radios()[0].focus()
        fireEvent.keyDown(radios()[0], { key: 'ArrowDown' })
        expect(radios()[1].getAttribute('aria-checked')).toBe('true')
        expect(document.activeElement).toBe(radios()[1])
        expect(tabStops()).toEqual([-1, 0, -1])

        fireEvent.keyDown(radios()[1], { key: 'ArrowRight' })
        expect(radios()[2].getAttribute('aria-checked')).toBe('true')
        expect(document.activeElement).toBe(radios()[2])

        fireEvent.keyDown(radios()[2], { key: 'ArrowDown' })
        expect(radios()[0].getAttribute('aria-checked')).toBe('true')
        expect(document.activeElement).toBe(radios()[0])

        fireEvent.keyDown(radios()[0], { key: 'ArrowUp' })
        expect(radios()[2].getAttribute('aria-checked')).toBe('true')
        fireEvent.keyDown(radios()[2], { key: 'ArrowLeft' })
        expect(radios()[1].getAttribute('aria-checked')).toBe('true')
        expect(document.activeElement).toBe(radios()[1])
      })

      it('tapping Other focuses its input, and a viewport resize scrolls the focused input back into view', async () => {
        const viewport = new EventTarget()
        vi.stubGlobal('visualViewport', viewport)
        await renderReady({}, pending())
        await screen.findByText('Which scope?')
        fireEvent.click(screen.getByRole('radio', { name: 'Other' }))
        const input = screen.getByLabelText('Other answer: Which scope?') as HTMLInputElement
        expect(document.activeElement).toBe(input)
        const scroll = vi.fn()
        input.scrollIntoView = scroll
        act(() => { viewport.dispatchEvent(new Event('resize')) })
        expect(scroll).toHaveBeenCalledWith({ block: 'nearest' })
      })

      it('offers no picker for an agent houston cannot answer for', async () => {
        await renderReady({ agent: 'pi' }, pending())
        await screen.findByText('Which scope?')
        expect(screen.getByText(/answer in the terminal tab/i)).toBeTruthy()
        expect(screen.queryByRole('button', { name: 'Send answer' })).toBeNull()
        expect(screen.queryByRole('radio')).toBeNull()
      })
    })

    it('falls back to the raw output when a label contains a comma', async () => {
      const commaInput = { questions: [{ question: 'Pick?', options: [{ label: 'A, B' }, { label: 'C' }] }] }
      const { container } = await renderReady({}, {
        page: page('e1', [askCall()]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input: commaInput, output: 'User has answered: "Pick?"="A, B".' },
      })
      await waitFor(() => expect(container.querySelector('.chat-tool-output')).not.toBeNull())
      expect(container.querySelector('.chat-tool-output')!.textContent).toContain('"Pick?"="A, B"')
      expect(container.querySelector('.chat-question-option.chosen')).toBeNull()
    })

    it('falls back to the plain title row when the input is omitted', async () => {
      await renderReady({}, {
        page: page('e1', [askCall()]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', inputOmitted: true },
      })
      const row = await screen.findByTestId('question-fallback')
      expect(row.textContent).toContain('Scope')
    })

    it('a pending question whose detail fails to load points to the Terminal tab', async () => {
      await renderReady({ state: 'blocked', question: { text: 'Which?', via: 'pane' } }, {
        page: page('e1', [askCall({ status: 'in_progress' })]),
        toolStatus: 500,
      })
      const link = await screen.findByRole('link', { name: 'Open Terminal' })
      expect(link.getAttribute('href')).toBe('#/fleet/r1/terminal')
      expect(screen.getByTestId('question-fallback').textContent).toMatch(/answer it in the terminal tab/i)
      expect(screen.queryByRole('button', { name: 'Reply in Terminal' })).toBeNull()
    })

    it('reports a layout change once the tool detail loads', async () => {
      installFetch({ page: page('e1', []), tool: { toolCallId: 'q1', name: 'AskUserQuestion', input } })
      const onLayout = vi.fn()
      const item = { kind: 'question' as const, id: 'q1', seq: 1, call: { toolCallId: 'q1', tool: 'AskUserQuestion', status: 'in_progress', seq: 1 } }
      render(<QuestionCard item={item} runId="r1" canAnswer answerable onLayout={onLayout} />)
      await screen.findByText('Which scope?')
      expect(onLayout).toHaveBeenCalled()
    })

    it('fetches the answers when the pending call completes live', async () => {
      const opts: FetchOpts = {
        page: page('e1', [askCall({ status: 'in_progress' })]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input },
        questionState: at(0),
      }
      const { container } = await renderReady({}, opts)
      await screen.findByRole('button', { name: 'Next' })
      opts.tool = {
        toolCallId: 'q1', name: 'AskUserQuestion', input,
        output: 'User has answered your questions: "Which scope?"="Z", "Which extras?"="D".',
      }
      act(() => {
        fake.instances[0].emit('updates', [{ id: 'q1u', seq: 2, ts: 2, sessionUpdate: 'tool_call_update', toolCallId: 'q1', status: 'completed' }])
      })
      await waitFor(() => expect(container.querySelectorAll('.chat-question-option.chosen')).toHaveLength(2))
      expect(screen.queryByText(/answer in the terminal tab/i)).toBeNull()
      expect(screen.queryByRole('button', { name: 'Next' })).toBeNull()
    })

    describe('question mode', () => {
      const askBanner = { text: 'Asking you a question — answer it in its terminal.', via: 'pane', kind: 'ask' as const }
      const blockedAsk = { state: 'blocked' as const, question: askBanner }
      const draftKey = 'houston-draft:chat:r1'
      const message = () => screen.queryByPlaceholderText('Message…')
      const sendBtn = () => screen.queryByRole('button', { name: 'Send' })
      const pendingOpts = (questionState: FetchOpts['questionState'] = at(0)): FetchOpts => ({
        page: page('e1', [askCall({ status: 'in_progress' })]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input },
        questionState,
      })

      it('points the banner at the wizard and leaves only Esc of the composer', async () => {
        await renderReady(blockedAsk, pendingOpts())
        await screen.findByText('1 of 2')
        await waitFor(() => expect(message()).toBeNull())
        expect(sendBtn()).toBeNull()
        expect(screen.queryByRole('button', { name: 'Attach image' })).toBeNull()
        expect(screen.getByRole('button', { name: 'Esc' })).toBeTruthy()
        expect(screen.getByText('Asking you a question — answer it below.')).toBeTruthy()
        expect(screen.queryByText(/in its terminal/i)).toBeNull()
      })

      it('Esc in question mode sends the key and shows a failure', async () => {
        const { fetchMock } = await renderReady(blockedAsk, pendingOpts())
        await waitFor(() => expect(message()).toBeNull())
        fetchMock.mockImplementationOnce(() => Promise.resolve({ status: 500, ok: false, text: async () => 'tmux down' } as Response))
        fireEvent.click(screen.getByRole('button', { name: 'Esc' }))
        expect((await screen.findByRole('alert')).className).toContain('chat-composer-error')
      })

      it('brings the composer back with its draft once the question resolves', async () => {
        const opts = pendingOpts()
        localStorage.setItem(draftKey, JSON.stringify({ t: 'half a thought', at: Date.now() }))
        const stored = localStorage.getItem(draftKey)
        await renderReady(blockedAsk, opts)
        await waitFor(() => expect(message()).toBeNull())
        expect(localStorage.getItem(draftKey)).toBe(stored)
        opts.tool = { toolCallId: 'q1', name: 'AskUserQuestion', input, output: 'User has answered your questions: "Which scope?"="Z", "Which extras?"="D".' }
        act(() => {
          fake.instances[0].emit('updates', [{ id: 'q1u', seq: 2, ts: 2, sessionUpdate: 'tool_call_update', toolCallId: 'q1', status: 'completed' }])
        })
        await waitFor(() => expect(message()).toBeTruthy())
        expect((message() as HTMLTextAreaElement).value).toBe('half a thought')
        expect(sendBtn()).toBeTruthy()
        expect(localStorage.getItem(draftKey)).toBe(stored)
      })

      it('keeps the composer and the terminal wording when the pane shows no dialog', async () => {
        await renderReady(blockedAsk, pendingOpts(null))
        await screen.findByText(/terminal isn't showing this question/i)
        expect(message()).toBeTruthy()
        expect(sendBtn()).toBeTruthy()
        expect(screen.getByText(askBanner.text)).toBeTruthy()
      })

      it('returns to the composer when a later poll finds the dialog gone', async () => {
        const opts = pendingOpts()
        localStorage.setItem(draftKey, JSON.stringify({ t: 'kept', at: Date.now() }))
        const stored = localStorage.getItem(draftKey)
        const { fetchMock } = await renderReady(blockedAsk, opts)
        await waitFor(() => expect(message()).toBeNull())
        const base = fetchMock.getMockImplementation() as (url: string, init?: RequestInit) => Promise<Response>
        fetchMock.mockImplementation((url: string, init?: RequestInit) =>
          String(url).includes('/answer') && String(init?.body).includes('"state"')
            ? Promise.resolve({ status: 404, ok: false, text: async () => '' } as Response)
            : base(url, init))
        await waitFor(() => expect(message()).toBeTruthy(), { timeout: 4000 })
        expect((message() as HTMLTextAreaElement).value).toBe('kept')
        expect(screen.getByText(askBanner.text)).toBeTruthy()
        expect(localStorage.getItem(draftKey)).toBe(stored)
      })

      it('keeps the composer and terminal wording for an agent houston cannot answer for', async () => {
        await renderReady({ ...blockedAsk, agent: 'pi' }, pendingOpts())
        await screen.findByText(/answer in the terminal tab/i)
        expect(message()).toBeTruthy()
        expect(sendBtn()).toBeTruthy()
        expect(screen.getByText(askBanner.text)).toBeTruthy()
      })

      // A recorder whose stop event fires synchronously, as the browser's does not.
      function stubRecording() {
        transcribe.enabled = true
        const track = { stop: vi.fn() }
        vi.stubGlobal('navigator', {
          ...navigator,
          mediaDevices: { getUserMedia: vi.fn(() => Promise.resolve({ getTracks: () => [track] })) },
        })
        vi.stubGlobal('MediaRecorder', class {
          static isTypeSupported = () => true
          mimeType = 'audio/webm'
          ondataavailable: ((e: { data: Blob }) => void) | null = null
          onstop: (() => void) | null = null
          start() {}
          stop() {
            this.ondataavailable?.({ data: new Blob(['audio']) })
            this.onstop?.()
          }
        })
        localStorage.setItem(draftKey, JSON.stringify({ t: 'half a thought', at: Date.now() }))
        // The page loads without the question; it arrives live after the recording began.
        const opts = { ...pendingOpts(), page: page('e1', [userChunk('u1', 1, 'hello there')]) }
        return { track, opts, stored: localStorage.getItem(draftKey) }
      }

      it('drops a clip that finishes transcribing after question mode began', async () => {
        const { opts, stored } = stubRecording()
        let finish: (r: { ok: true; text: string }) => void = () => {}
        vi.mocked(transcribeClip).mockReturnValue(new Promise((r) => { finish = r }))
        await renderReady(blockedAsk, opts)

        fireEvent.click(await screen.findByTitle('Voice input'))
        fireEvent.click(await screen.findByTitle('Stop recording'))
        await screen.findByTitle('Transcribing…')
        // The plain dictation path says it in words, not only on the mic button.
        expect(screen.getByText('Transcribing…').getAttribute('aria-live')).toBe('polite')
        expect((message() as HTMLTextAreaElement).readOnly).toBe(true)

        act(() => {
          fake.instances[0].emit('updates', [askCall({ status: 'in_progress' })])
        })
        await waitFor(() => expect(message()).toBeNull())
        await act(async () => finish({ ok: true, text: 'dictated words' }))

        expect(transcribeClip).toHaveBeenCalledTimes(1)
        expect(localStorage.getItem(draftKey)).toBe(stored)
        expect(cues.ready).not.toHaveBeenCalled()
        expect(cues.sent).not.toHaveBeenCalled()
      })

      it('discards a recording still live when question mode begins, without transcribing it', async () => {
        const { track, opts, stored } = stubRecording()
        await renderReady(blockedAsk, opts)

        fireEvent.click(await screen.findByTitle('Voice input'))
        await screen.findByTitle('Stop recording')
        expect(track.stop).not.toHaveBeenCalled()

        act(() => {
          fake.instances[0].emit('updates', [askCall({ status: 'in_progress' })])
        })
        await waitFor(() => expect(message()).toBeNull())

        expect(track.stop).toHaveBeenCalled()
        expect(transcribeClip).not.toHaveBeenCalled()
        expect(localStorage.getItem(draftKey)).toBe(stored)
      })

      it('keeps a recording across a draft_key change and lands its transcript in the old draft', async () => {
        const { track, opts } = stubRecording()
        vi.mocked(transcribeClip).mockReset().mockResolvedValue({ ok: true, text: 'dictated words' })
        const view = await renderReady({ draft_key: 'sess-a' }, opts)

        fireEvent.click(await screen.findByTitle('Voice input'))
        await screen.findByTitle('Stop recording')

        view.rerender(<ChatTab run={run({ draft_key: 'sess-2' })} now={now} />)

        // The remount left the clip alone: no stop, no loss, no transcription yet.
        expect(track.stop).not.toHaveBeenCalled()
        expect(transcribeClip).not.toHaveBeenCalled()

        // No composer holds the old key any more, so its only stop is the store's.
        await act(async () => {
          dictation.stop('chat:sess-a')
        })

        expect(track.stop).toHaveBeenCalledTimes(1)
        expect(transcribeClip).toHaveBeenCalledTimes(1)
        const stored = JSON.parse(localStorage.getItem('houston-draft:chat:sess-a') ?? 'null') as { t: string } | null
        expect(stored?.t).toBe('dictated words')
      })

      it('keeps a dialog-kind note as is even in question mode', async () => {
        await renderReady({ state: 'blocked', question: { text: 'Allow Bash?', via: 'pane', kind: 'dialog' } }, pendingOpts())
        await waitFor(() => expect(message()).toBeNull())
        expect(screen.getByText('Allow Bash?')).toBeTruthy()
      })
    })

    it('shows a failed call as not answered with its output', async () => {
      const { container } = await renderReady({}, {
        page: page('e1', [askCall({ status: 'failed' })]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input, output: 'The user dismissed the question' },
      })
      await waitFor(() => expect(container.querySelector('.chat-question-declined')).not.toBeNull())
      expect(container.querySelector('.chat-question-declined')!.textContent).toContain('Not answered')
      expect(container.querySelector('.chat-question-declined')!.textContent).toContain('dismissed')
    })

    it('falls back to the raw output when a free-text answer contains a quote', async () => {
      const { container } = await renderReady({}, {
        page: page('e1', [askCall()]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input: { questions: [{ question: 'Pick?', options: [{ label: 'A' }, { label: 'Z' }] }] }, output: 'User has answered: "Pick?"="say "hi"".' },
      })
      await waitFor(() => expect(container.querySelector('.chat-tool-output')).not.toBeNull())
      expect(container.querySelector('.chat-question-other')).toBeNull()
    })

    it('does not split a single-select free-text answer on commas', async () => {
      const { container } = await renderReady({}, {
        page: page('e1', [askCall()]),
        tool: { toolCallId: 'q1', name: 'AskUserQuestion', input: { questions: [{ question: 'Pick?', options: [{ label: 'A' }, { label: 'Z' }] }] }, output: 'User has answered: "Pick?"="A, but smaller".' },
      })
      await waitFor(() => expect(container.querySelector('.chat-question-other')).not.toBeNull())
      expect(container.querySelector('.chat-question-option.chosen')).toBeNull()
      expect(container.querySelector('.chat-question-other')!.textContent).toContain('A, but smaller')
    })
  })
})

describe('ChatTab quick commands', () => {
  const fenced = (cmd: string) => `Compact first:\n\n\`\`\`\n${cmd}\n\`\`\`\n`

  it('offers the suggestion when the latest assistant message has a fenced slash command', async () => {
    await renderReady({ state: 'idle' }, { page: page('e1', [textUpdate('a1', 1, fenced('/compact keep the plan'))]) })
    expect(screen.getByRole('button', { name: '↳ suggested' })).toBeTruthy()
  })

  it('offers none without a fenced command', async () => {
    await renderReady({ state: 'idle' }, { page: page('e1', [textUpdate('a1', 1, 'nothing to run')]) })
    expect(screen.queryByRole('button', { name: '↳ suggested' })).toBeNull()
  })

  it('/compact… prefills an empty draft but never overwrites one', async () => {
    await renderReady({ state: 'idle' }, { page: page('e1', []) })
    const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
    fireEvent.click(screen.getByRole('button', { name: 'Commands' }))
    fireEvent.click(screen.getByRole('button', { name: '/compact…' }))
    expect(textarea.value).toBe('/compact ')

    fireEvent.change(textarea, { target: { value: 'my draft' } })
    fireEvent.click(screen.getByRole('button', { name: '/compact…' }))
    expect(textarea.value).toBe('my draft')
    expect(screen.getByText('Clear the draft and attachment first, then tap /compact…')).toBeTruthy()
  })

  it('is absent for a non-claude run', async () => {
    await renderReady({ state: 'idle', agent: 'pi' }, { page: page('e1', [textUpdate('a1', 1, fenced('/compact'))]) })
    expect(screen.queryByRole('button', { name: 'Commands' })).toBeNull()
  })
})

describe('ChatTab permission bar', () => {
  const dialog: Prompt = {
    question: 'Do you want to proceed?',
    choices: ['Yes', 'Yes, and don\'t ask again', 'No'],
    detail: 'rm -rf build\nls',
    frame: 'f1',
  }
  const withPrompt = (extra: Partial<FetchOpts> = {}): FetchOpts => ({ page: page('e1', []), prompt: dialog, ...extra })
  const barText = 'Do you want to proceed?'
  const promptFetches = (m: ReturnType<typeof vi.fn>) => m.mock.calls.filter(([u]) => String(u).includes('/prompt')).length
  const answerCalls = (m: ReturnType<typeof vi.fn>) =>
    m.mock.calls.filter(([u]) => String(u).includes('/answer')) as [string, RequestInit][]

  it('shows the question, detail and one numbered button per choice when blocked', async () => {
    await renderReady({ state: 'blocked' }, withPrompt())
    await screen.findByText(barText)
    expect(screen.getByRole('button', { name: '1. Yes' })).toBeTruthy()
    expect(screen.getByRole('button', { name: "2. Yes, and don't ask again" })).toBeTruthy()
    expect(screen.getByRole('button', { name: '3. No' })).toBeTruthy()
    expect(screen.getByText(/rm -rf build/)).toBeTruthy()
  })

  it('does not print the question twice: the bar carries it and the banner text goes', async () => {
    await renderReady({ state: 'blocked', question: { text: barText, via: 'pane', kind: 'dialog' } }, withPrompt())
    await screen.findByText(barText)
    expect(document.querySelector('.run-detail-question')).toBeNull()
    expect(document.querySelectorAll('.permission-bar-question')).toHaveLength(1)
  })

  it('drops the status strip and the Driving row while the bar shows, to keep the thread room', async () => {
    await renderReady({ state: 'blocked', crew: { super: true } as Run['crew'] }, withPrompt())
    await screen.findByText(barText)
    expect(screen.queryByRole('button', { name: 'Driving' })).toBeNull()
    expect(document.querySelector('.run-status')).toBeNull()
  })

  it('shows no toggle for a short detail', async () => {
    await renderReady({ state: 'blocked' }, withPrompt())
    await screen.findByText(/rm -rf build/)
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull()
  })

  it('shows for an idle run with a prompt', async () => {
    await renderReady({ state: 'idle' }, withPrompt())
    await screen.findByText(barText)
  })

  it('is hidden when the prompt route says 404', async () => {
    const { fetchMock } = await renderReady({ state: 'blocked' }, { page: page('e1', []) })
    await waitFor(() => expect(promptFetches(fetchMock)).toBe(1))
    expect(screen.queryByText(barText)).toBeNull()
  })

  it.each([
    ['a non-claude agent', { state: 'blocked' as const, agent: 'pi' }],
    ['no terminal', { state: 'blocked' as const, caps: { terminal: false, reply: false, kill: false, chat: true } }],
    ['a running run', { state: 'running' as const }],
  ])('is hidden and never polls for %s', async (_name, over) => {
    const { fetchMock } = await renderReady(over, withPrompt())
    expect(screen.queryByText(barText)).toBeNull()
    expect(promptFetches(fetchMock)).toBe(0)
  })

  it('hides when the run leaves blocked and idle', async () => {
    const { rerender, run: r } = await renderReady({ state: 'blocked' }, withPrompt())
    await screen.findByText(barText)
    rerender(<ChatTab run={{ ...r, state: 'running' }} now={now} />)
    expect(screen.queryByText(barText)).toBeNull()
  })

  it('polls every 2 s while active and stops when the run leaves blocked', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    const { rerender, fetchMock, run: r } = await renderReady({ state: 'blocked' }, withPrompt())
    await waitFor(() => expect(promptFetches(fetchMock)).toBe(1))
    await act(async () => { vi.advanceTimersByTime(2000) })
    expect(promptFetches(fetchMock)).toBe(2)
    rerender(<ChatTab run={{ ...r, state: 'running' }} now={now} />)
    await act(async () => { vi.advanceTimersByTime(6000) })
    expect(promptFetches(fetchMock)).toBe(2)
  })

  it('posts the tapped ordinal with the frame, then hides until the frame changes', async () => {
    const { fetchMock } = await renderReady({ state: 'blocked' }, withPrompt({ answer: { status: 204 } }))
    fireEvent.click(await screen.findByRole('button', { name: '2. Yes, and don\'t ask again' }))
    await waitFor(() => expect(screen.queryByText(barText)).toBeNull())
    const calls = answerCalls(fetchMock)
    expect(calls).toHaveLength(1)
    expect(calls[0][0]).toBe('/api/runs/r1/answer')
    expect(JSON.parse(String(calls[0][1].body))).toEqual({ kind: 'choice', ordinal: 2, frame: 'f1' })
  })

  it('stays hidden while the answered frame is still on screen, and shows an identical dialog after it went away', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    await renderReady({ state: 'blocked' }, withPrompt({ answer: { status: 204 } }))
    let current: Prompt | null = dialog
    const base = globalThis.fetch
    vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
      if (!url.includes('/prompt')) return base(url, init)
      return Promise.resolve(current ? jsonResponse(current) : ({ status: 404, ok: false, text: async () => '' } as Response))
    }))
    fireEvent.click(await screen.findByRole('button', { name: '1. Yes' }))
    await waitFor(() => expect(screen.queryByText(barText)).toBeNull())

    await act(async () => { vi.advanceTimersByTime(2000) })
    expect(screen.queryByText(barText)).toBeNull()

    current = null
    await act(async () => { vi.advanceTimersByTime(2000) })
    expect(screen.queryByText(barText)).toBeNull()

    current = dialog
    await act(async () => { vi.advanceTimersByTime(2000) })
    expect(screen.getByText(barText)).toBeTruthy()
  })

  it('disables every choice while the answer is in flight', async () => {
    await renderReady({ state: 'blocked' }, withPrompt())
    let release: (r: Response) => void = () => {}
    const base = globalThis.fetch
    vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) =>
      url.includes('/answer') ? new Promise<Response>((res) => { release = res }) : base(url, init)))
    fireEvent.click(await screen.findByRole('button', { name: '1. Yes' }))
    await waitFor(() => expect((screen.getByRole('button', { name: '3. No' }) as HTMLButtonElement).disabled).toBe(true))
    expect((screen.getByRole('button', { name: '1. Yes' }) as HTMLButtonElement).disabled).toBe(true)
    await act(async () => { release({ status: 204, ok: true, text: async () => '' } as Response) })
  })

  it('a 409 shows the moved message and re-fetches the prompt', async () => {
    const { fetchMock } = await renderReady({ state: 'blocked' }, withPrompt({ answer: { status: 409, body: 'moved' } }))
    fireEvent.click(await screen.findByRole('button', { name: '1. Yes' }))
    await screen.findByText('The session moved on — refresh')
    await waitFor(() => expect(promptFetches(fetchMock)).toBe(2))
    expect((screen.getByRole('button', { name: '1. Yes' }) as HTMLButtonElement).disabled).toBe(false)
  })

  describe('moved notice', () => {
    const moved = 'The session moved on — refresh'

    it('stays when the re-fetch finds no prompt, until dismissed', async () => {
      const opts = withPrompt({ answer: { status: 409, body: 'moved' } })
      const { fetchMock } = await renderReady({ state: 'blocked' }, opts)
      fireEvent.click(await screen.findByRole('button', { name: '1. Yes' }))
      opts.prompt = undefined
      await waitFor(() => expect(promptFetches(fetchMock)).toBe(2))
      await waitFor(() => expect(screen.queryByText(barText)).toBeNull())
      expect(screen.getByText(moved)).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
      expect(screen.queryByText(moved)).toBeNull()
    })

    it('stays above a new prompt from the re-fetch, until a later answer is sent', async () => {
      const opts = withPrompt({ answer: { status: 409, body: 'moved' } })
      await renderReady({ state: 'blocked' }, opts)
      fireEvent.click(await screen.findByRole('button', { name: '1. Yes' }))
      opts.prompt = { ...dialog, question: 'Run the tests?', frame: 'f2' }
      await screen.findByText('Run the tests?')
      expect(screen.getByText(moved)).toBeTruthy()
      opts.answer = { status: 204 }
      fireEvent.click(screen.getByRole('button', { name: '1. Yes' }))
      expect(screen.queryByText(moved)).toBeNull()
    })
  })

  it('shows the answered frame again once three polls after the answer still return it', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    await renderReady({ state: 'blocked' }, withPrompt({ answer: { status: 204 } }))
    fireEvent.click(await screen.findByRole('button', { name: '1. Yes' }))
    await waitFor(() => expect(screen.queryByText(barText)).toBeNull())
    await act(async () => { vi.advanceTimersByTime(2000) })
    await act(async () => { vi.advanceTimersByTime(2000) })
    expect(screen.queryByText(barText)).toBeNull()
    await act(async () => { vi.advanceTimersByTime(2000) })
    expect(screen.getByText(barText)).toBeTruthy()
  })

  it('skips a poll while the previous one is still in flight', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    installFetch(withPrompt())
    const base = globalThis.fetch
    let release: (r: Response) => void = () => {}
    const fetchMock = vi.fn((url: string, init?: RequestInit) =>
      url.includes('/prompt') ? new Promise<Response>((res) => { release = res }) : base(url, init))
    vi.stubGlobal('fetch', fetchMock)
    render(<ChatTab run={run({ state: 'blocked' })} now={now} />)
    await waitFor(() => expect(promptFetches(fetchMock)).toBe(1))
    await act(async () => { vi.advanceTimersByTime(4000) })
    expect(promptFetches(fetchMock)).toBe(1)
    await act(async () => { release(jsonResponse(dialog)) })
    await screen.findByText(barText)
    await act(async () => { vi.advanceTimersByTime(2000) })
    expect(promptFetches(fetchMock)).toBe(2)
  })

  it('shows an answer error and re-enables the choices', async () => {
    await renderReady({ state: 'blocked' }, withPrompt({ answer: { status: 500, body: 'boom' } }))
    fireEvent.click(await screen.findByRole('button', { name: '1. Yes' }))
    await screen.findByText('boom')
    expect((screen.getByRole('button', { name: '1. Yes' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('keeps the composer usable while the bar shows', async () => {
    await renderReady({ state: 'blocked' }, withPrompt())
    await screen.findByText(barText)
    const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
    expect(textarea.disabled).toBe(false)
  })

  describe('header Reply in Terminal', () => {
    const blocked = { state: 'blocked' as const, question: { text: 'Allow it?', via: 'pane' as const } }
    const replyBtn = () => screen.queryByRole('button', { name: 'Reply in Terminal' })

    it('is hidden while the bar shows, and the banner does not repeat the question', async () => {
      await renderReady(blocked, withPrompt())
      await screen.findByText(barText)
      expect(replyBtn()).toBeNull()
      expect(screen.queryByText('Allow it?')).toBeNull()
    })

    it('is present when there is no prompt', async () => {
      const { fetchMock } = await renderReady(blocked, { page: page('e1', []) })
      await waitFor(() => expect(promptFetches(fetchMock)).toBe(1))
      expect(replyBtn()).toBeTruthy()
    })

    it('is hidden while an answerable AskUserQuestion card is pending', async () => {
      const { container } = await renderReady(blocked, {
        page: page('e1', [toolCall('q1', 1, 'AskUserQuestion', { status: 'in_progress' })]),
        tool: {
          toolCallId: 'q1', name: 'AskUserQuestion',
          input: { questions: [{ question: 'Which?', options: [{ label: 'A' }] }] },
        },
      })
      await waitFor(() => expect(container.querySelector('.chat-question-block')).not.toBeNull())
      expect(replyBtn()).toBeNull()
    })

    it('stays for a pending question card on a run houston cannot answer for', async () => {
      const { container } = await renderReady({ ...blocked, agent: 'pi' }, {
        page: page('e1', [toolCall('q1', 1, 'AskUserQuestion', { status: 'in_progress' })]),
        tool: {
          toolCallId: 'q1', name: 'AskUserQuestion',
          input: { questions: [{ question: 'Which?', options: [{ label: 'A' }] }] },
        },
      })
      await waitFor(() => expect(container.querySelector('.chat-question-block')).not.toBeNull())
      expect(replyBtn()).toBeTruthy()
    })
  })
})

describe('ChatTab long user messages', () => {
  const long = Array.from({ length: 12 }, (_, i) => `line ${i + 1}`).join('\n')

  it('collapses a long user message behind Show more and expands/collapses on click', async () => {
    const { container } = await renderReady({}, { page: page('e1', [userChunk('u1', 1, long)]) })
    const bubble = container.querySelector('.chat-user') as HTMLElement
    const btn = within(bubble).getByRole('button', { name: 'Show more' })
    expect(btn.getAttribute('aria-expanded')).toBe('false')
    expect(bubble.textContent).toContain('line 6')
    expect(bubble.textContent).not.toContain('line 7')
    fireEvent.click(btn)
    expect(bubble.textContent).toContain('line 12')
    const less = within(bubble).getByRole('button', { name: 'Show less' })
    expect(less.getAttribute('aria-expanded')).toBe('true')
    fireEvent.click(less)
    expect(bubble.textContent).not.toContain('line 12')
  })

  it('links a URL in a user bubble', async () => {
    const { container } = await renderReady({}, { page: page('e1', [userChunk('u1', 1, 'see https://x.y/a.')]) })
    const a = container.querySelector('.chat-user a') as HTMLAnchorElement
    expect(a.getAttribute('href')).toBe('https://x.y/a')
    expect(a.getAttribute('target')).toBe('_blank')
  })

  it('does not link the preview ellipsis when a long message is cut after a URL', async () => {
    const text = ['a', 'b', 'c', 'd', 'e', 'see https://x.y/abc', 'g', 'h', 'i'].join('\n')
    const { container } = await renderReady({}, { page: page('e1', [userChunk('u1', 1, text)]) })
    expect(container.querySelector('.chat-user a')?.getAttribute('href')).toBe('https://x.y/abc')
  })

  it('takes a voice message direction from the text after the marker', async () => {
    const { container } = await renderReady({}, { page: page('e1', [userChunk('u1', 1, '[voice:driving f] שלום world')]) })
    expect(container.querySelector('.chat-user')?.getAttribute('dir')).toBe('rtl')
  })

  it('hides the voice marker in a user bubble', async () => {
    const { container } = await renderReady({}, { page: page('e1', [userChunk('u1', 1, '[voice:driving f] שלום world')]) })
    const text = container.querySelector('.chat-user')?.textContent
    expect(text).toBe('שלום world')
    expect(text).not.toContain('[voice')
  })

  it('shows no button on a short message', async () => {
    const { container } = await renderReady({}, { page: page('e1', [userChunk('u1', 1, 'short')]) })
    expect(container.querySelector('.chat-user button')).toBeNull()
  })

  it('collapses a long optimistic message and keeps the not confirmed flag', async () => {
    await renderReady({}, { page: page('e1', []) })
    vi.useFakeTimers()
    try {
      const textarea = screen.getByPlaceholderText('Message…') as HTMLTextAreaElement
      fireEvent.change(textarea, { target: { value: long } })
      fireEvent.click(screen.getByRole('button', { name: 'Send' }))
      await act(async () => {})
      const bubble = document.querySelector('.chat-optimistic') as HTMLElement
      expect(within(bubble).getByRole('button', { name: 'Show more' }).getAttribute('aria-expanded')).toBe('false')
      expect(bubble.textContent).not.toContain('line 12')
      act(() => { vi.advanceTimersByTime(35_000) })
      expect(document.querySelector('.chat-optimistic-flag')?.textContent).toBe('not confirmed')
    } finally {
      vi.useRealTimers()
    }
  })
})

class FakeAudio {
  static all: FakeAudio[] = []
  playCalls = 0
  src = ''
  private listeners = new Map<string, Set<() => void>>()
  constructor() {
    FakeAudio.all.push(this)
  }
  play() {
    this.playCalls++
    return Promise.resolve()
  }
  pause() {}
  removeAttribute() {}
  addEventListener(type: string, fn: () => void) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set())
    this.listeners.get(type)?.add(fn)
  }
  removeEventListener(type: string, fn: () => void) {
    this.listeners.get(type)?.delete(fn)
  }
  fire(type: string) {
    for (const fn of [...(this.listeners.get(type) ?? [])]) fn()
  }
}

describe('narration', () => {
  const realCreate = URL.createObjectURL
  const realRevoke = URL.revokeObjectURL
  const reply = [userChunk('u1', 1, 'hi'), textUpdate('a1', 2, 'the answer'), textUpdate('a2', 3, 'about to look', { _meta: { phase: 'commentary' } })]
  const clip = (extra: { parts?: number; truncated?: boolean } = {}) => ({ ok: true as const, blob: new Blob(['wav']), parts: 1, truncated: false, ...extra })

  beforeEach(() => {
    FakeAudio.all = []
    vi.stubGlobal('Audio', FakeAudio)
    URL.createObjectURL = () => 'blob:clip'
    URL.revokeObjectURL = () => {}
  })

  afterEach(() => {
    URL.createObjectURL = realCreate
    URL.revokeObjectURL = realRevoke
  })

  it('shows no play control when speech is disabled', async () => {
    const { container } = await renderReady({}, { page: page('e1', reply) })
    await act(async () => {})
    expect(container.querySelector('.chat-speak')).toBeNull()
  })

  it('shows no play control on a peer run', async () => {
    speech.enabled = true
    const { container } = await renderReady({ id: 'peer-h.r1' }, { page: page('e1', reply) })
    await act(async () => {})
    expect(container.querySelector('.chat-speak')).toBeNull()
  })

  it('puts a Play button on each non-commentary assistant bubble only', async () => {
    speech.enabled = true
    const { container } = await renderReady({}, { page: page('e1', reply) })
    await screen.findByRole('button', { name: 'Play' })
    expect(screen.getAllByRole('button', { name: 'Play' })).toHaveLength(1)
    expect(container.querySelectorAll('.chat-speak')).toHaveLength(1)
  })

  it('primes audio inside the press, requests part 0 of the bubble, and toggles Stop', async () => {
    speech.enabled = true
    let resolve: (v: ReturnType<typeof clip>) => void = () => {}
    speech.part.mockReturnValue(new Promise((r) => { resolve = r }))
    await renderReady({}, { page: page('e1', reply) })

    fireEvent.click(await screen.findByRole('button', { name: 'Play' }))

    expect(FakeAudio.all).toHaveLength(1)
    expect(FakeAudio.all[0].playCalls).toBe(1)
    expect(speech.part).toHaveBeenCalledWith('r1', 'e1', 2, 0, expect.any(AbortSignal), expect.any(Function))
    expect(screen.getByRole('button', { name: 'Stop' })).toBeTruthy()

    await act(async () => resolve(clip()))
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    expect(screen.getByRole('button', { name: 'Play' })).toBeTruthy()
  })

  it('highlights the word being read and clears it on Stop', async () => {
    const marked = new Map<string, { range: Range }>()
    vi.stubGlobal('Highlight', class {
      range: Range
      constructor(range: Range) {
        this.range = range
      }
    })
    vi.stubGlobal('CSS', { highlights: marked })
    speech.enabled = true
    speech.part.mockResolvedValue({ ...clip(), text: 'the answer' })
    await renderReady({}, { page: page('e1', reply) })
    await screen.findByText('the answer')
    Object.assign(FakeAudio.prototype, { duration: 2, currentTime: 0 })

    fireEvent.click(await screen.findByRole('button', { name: 'Play' }))
    await waitFor(() => expect(marked.get('narration')?.range.toString()).toBe('the'))

    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    expect(marked.size).toBe(0)
  })

  it('shows a failed clip as an alert next to the bubble', async () => {
    speech.enabled = true
    speech.part.mockResolvedValue({ ok: false, error: 'upstream down' })
    await renderReady({}, { page: page('e1', reply) })

    fireEvent.click(await screen.findByRole('button', { name: 'Play' }))

    expect((await screen.findByRole('alert')).textContent).toBe('upstream down')
    expect(screen.getByRole('button', { name: 'Play' })).toBeTruthy()
  })

  it('says so when the narration was shortened', async () => {
    speech.enabled = true
    speech.part.mockResolvedValue(clip({ truncated: true }))
    await renderReady({}, { page: page('e1', reply) })

    fireEvent.click(await screen.findByRole('button', { name: 'Play' }))

    expect(await screen.findByText('narration shortened')).toBeTruthy()
  })

  describe('listen', () => {
    const turn = [userChunk('u1', 1, 'hi'), textUpdate('a0', 2, 'earlier reply')]

    it('shows no voice bar when speech is disabled or on a peer run', async () => {
      await renderReady({}, { page: page('e1', turn) })
      await act(async () => {})
      expect(screen.queryByRole('button', { name: 'Listen' })).toBeNull()
      cleanup()
      speech.enabled = true
      await renderReady({ id: 'peer-h.r1' }, { page: page('e1', turn) })
      await act(async () => {})
      expect(screen.queryByRole('button', { name: 'Listen' })).toBeNull()
    })

    it('puts the mic next to Send in the composer row and renders no voice bar', async () => {
      const view = await renderReady({ crew: { name: 'c', super: true } }, { page: page('e1', turn) })
      const talk = await screen.findByRole('button', { name: /^Talk/ })
      const row = talk.closest('.composer-actions')
      expect(row?.contains(screen.getByRole('button', { name: 'Send' }))).toBe(true)
      expect(talk.nextElementSibling).toBe(screen.getByRole('button', { name: 'Send' }))
      expect(view.container.querySelector('.chat-voice')).toBeNull()
      expect(view.container.querySelector('.chat > .chat-voice-toggle, .chat > .chat-voice-talk')).toBeNull()
    })

    it('offers Talk without Listen on the super run when speech is disabled, and sends the recording', async () => {
      transcribe.enabled = true
      // The narrator voice's gender rides along in the marker (Hebrew needs it).
      speech.gender = 'f'
      const track = { stop: vi.fn() }
      vi.stubGlobal('navigator', {
        ...navigator,
        mediaDevices: { getUserMedia: vi.fn(() => Promise.resolve({ getTracks: () => [track] })) },
      })
      vi.stubGlobal('MediaRecorder', class {
        static isTypeSupported = () => true
        mimeType = 'audio/webm'
        ondataavailable: ((e: { data: Blob }) => void) | null = null
        onstop: (() => void) | null = null
        start() {}
        stop() {
          this.ondataavailable?.({ data: new Blob(['audio']) })
          this.onstop?.()
        }
      })
      vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: 'status please' })
      const view = await renderReady({ crew: { name: 'c', super: true } }, { page: page('e1', turn) })
      expect(screen.queryByRole('button', { name: /^Listen/ })).toBeNull()
      const talk = await screen.findByRole('button', { name: /^Talk/ })
      expect(talk.getAttribute('aria-pressed')).toBe('false')
      expect(talk.className).not.toContain('composer-btn--recording')
      expect(talk.getAttribute('title')).toBe('Talk: off')

      fireEvent.click(talk)
      await act(async () => {})
      expect(talk.getAttribute('aria-pressed')).toBe('true')
      expect(talk.className).toContain('composer-btn--recording')
      expect(talk.getAttribute('title')).toBe('Talk: recording')

      fireEvent.click(await screen.findByRole('button', { name: 'Stop' }))

      vi.useFakeTimers()
      await act(async () => { await vi.advanceTimersByTimeAsync(0) })
      expect(screen.getByText('Sending in 3')).toBeTruthy()
      await act(async () => { await vi.advanceTimersByTimeAsync(3000) })
      const posts = view.fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/input')) as [string, RequestInit][]
      expect(posts).toHaveLength(1)
      expect(JSON.parse(String(posts[0][1].body))).toEqual({ type: 'text', text: '[voice f] status please' })
    })

    describe('talk with staged images', () => {
      const talkSend = async (stage: boolean) => {
        transcribe.enabled = true
        vi.stubGlobal('navigator', {
          ...navigator,
          mediaDevices: { getUserMedia: vi.fn(() => Promise.resolve({ getTracks: () => [{ stop: vi.fn() }] })) },
        })
        vi.stubGlobal('MediaRecorder', class {
          static isTypeSupported = () => true
          mimeType = 'audio/webm'
          ondataavailable: ((e: { data: Blob }) => void) | null = null
          onstop: (() => void) | null = null
          start() {}
          stop() {
            this.ondataavailable?.({ data: new Blob(['audio']) })
            this.onstop?.()
          }
        })
        vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: 'look at this' })
        const view = await renderReady({ crew: { name: 'c', super: true } }, { page: page('e1', turn) })
        if (stage) {
          fireEvent.change(document.querySelector('input[type=file]') as HTMLInputElement, { target: { files: [new File(['x'], 'shot.png', { type: 'image/png' })] } })
          await waitFor(() => expect(screen.getByTestId('staged-image')).toBeTruthy())
        }
        fireEvent.click(await screen.findByRole('button', { name: /^Talk/ }))
        await act(async () => {})
        fireEvent.click(await screen.findByRole('button', { name: 'Stop' }))
        vi.useFakeTimers()
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        await act(async () => { await vi.advanceTimersByTimeAsync(3000) })
        // Reading the image file takes real time.
        vi.useRealTimers()
        const inputs = () => (view.fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/input')) as [string, RequestInit][])
          .map((c) => JSON.parse(String(c[1].body)))
        await waitFor(() => expect(inputs()).toHaveLength(1))
        return inputs()
      }

      it('sends the transcript with the staged image as one image message and clears the image', async () => {
        const bodies = await talkSend(true)
        expect(bodies).toHaveLength(1)
        expect(bodies[0]).toMatchObject({ type: 'image', text: '[voice] look at this' })
        expect(bodies[0].images).toHaveLength(1)
        expect(screen.queryByTestId('staged-image')).toBeNull()
      })

      it('sends text only when nothing is staged', async () => {
        const bodies = await talkSend(false)
        expect(bodies).toEqual([{ type: 'text', text: '[voice] look at this' }])
      })
    })

    it('marks the Listen toggle on and speaking while a clip plays', async () => {
      speech.enabled = true
      speech.part.mockResolvedValue(clip())
      await renderReady({}, { page: page('e1', turn) })

      const listen = await screen.findByRole('button', { name: 'Listen' })
      expect(listen.getAttribute('aria-pressed')).toBe('false')
      expect(listen.className).not.toContain('composer-btn--on')
      expect(listen.getAttribute('title')).toBe('Listen: off')

      fireEvent.click(listen)
      expect(listen.getAttribute('aria-pressed')).toBe('true')
      expect(listen.className).toContain('composer-btn--on')
      expect(listen.getAttribute('title')).toBe('Listen: on')

      fireEvent.click(await screen.findByRole('button', { name: 'Play' }))
      await act(async () => {})
      expect(listen.className).toContain('composer-btn--speaking')
      expect(listen.getAttribute('aria-pressed')).toBe('true')
    })

    it('narrates a reply that arrived during the turn once, after the run goes idle and the delay passes', async () => {
      speech.enabled = true
      speech.part.mockResolvedValue(clip())
      const view = await renderReady({ state: 'running' }, { page: page('e1', turn) })
      fireEvent.click(await screen.findByRole('button', { name: 'Listen' }))
      expect(FakeAudio.all[0].playCalls).toBe(1)

      vi.useFakeTimers()
      act(() => { fake.instances[0].emit('updates', [textUpdate('a1', 3, 'fresh reply')]) })
      act(() => { vi.advanceTimersByTime(2000) })
      expect(speech.part).not.toHaveBeenCalled()

      view.rerender(<ChatTab run={{ ...view.run, state: 'idle' }} now={now} />)
      act(() => { vi.advanceTimersByTime(699) })
      expect(speech.part).not.toHaveBeenCalled()
      await act(async () => { vi.advanceTimersByTime(1) })
      expect(speech.part).toHaveBeenCalledTimes(1)
      expect(speech.part).toHaveBeenCalledWith('r1', 'e1', 3, 0, expect.any(AbortSignal), expect.any(Function))

      view.rerender(<ChatTab run={{ ...view.run, state: 'idle', updated_at: 1 }} now={now} />)
      await act(async () => { vi.advanceTimersByTime(5000) })
      expect(speech.part).toHaveBeenCalledTimes(1)
    })

    it('sends a spoken message after the grace, and holds narration of a reply until then', async () => {
      speech.enabled = true
      speech.part.mockResolvedValue(clip())
      transcribe.enabled = true
      const track = { stop: vi.fn() }
      vi.stubGlobal('navigator', {
        ...navigator,
        mediaDevices: { getUserMedia: vi.fn(() => Promise.resolve({ getTracks: () => [track] })) },
      })
      vi.stubGlobal('MediaRecorder', class {
        static isTypeSupported = () => true
        mimeType = 'audio/webm'
        ondataavailable: ((e: { data: Blob }) => void) | null = null
        onstop: (() => void) | null = null
        start() {}
        stop() {
          this.ondataavailable?.({ data: new Blob(['audio']) })
          this.onstop?.()
        }
      })
      vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: 'merge the pull request' })
      const view = await renderReady({ state: 'running' }, { page: page('e1', turn) })
      fireEvent.click(await screen.findByRole('button', { name: 'Listen' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Talk' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Stop' }))

      vi.useFakeTimers()
      act(() => { fake.instances[0].emit('updates', [textUpdate('a1', 3, 'fresh reply')]) })
      view.rerender(<ChatTab run={{ ...view.run, state: 'idle' }} now={now} />)
      await act(async () => { await vi.advanceTimersByTimeAsync(0) })
      expect(screen.getByText('Sending in 3')).toBeTruthy()
      expect(screen.getByText('merge the pull request')).toBeTruthy()
      await act(async () => { await vi.advanceTimersByTimeAsync(2000) })
      expect(speech.part).not.toHaveBeenCalled()
      const posts = () => view.fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/input')) as [string, RequestInit][]
      expect(posts()).toHaveLength(0)

      await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
      expect(document.querySelector('.chat-optimistic')?.textContent).toBe('merge the pull requestSending…')
      expect(posts()).toHaveLength(1)
      expect(JSON.parse(String(posts()[0][1].body))).toEqual({ type: 'text', text: '[voice] merge the pull request' })

      // The reply was queued during the hold and starts the moment the hold lifts.
      await act(async () => { await vi.advanceTimersByTimeAsync(0) })
      expect(speech.part).toHaveBeenCalledTimes(1)
      expect(speech.part).toHaveBeenCalledWith('r1', 'e1', 3, 0, expect.any(AbortSignal), expect.any(Function))
    })
  })

  describe('driving', () => {
    // One turn already on screen; the watermark on entry is the newest of these.
    const turn = [userChunk('u1', 1, 'hi'), textUpdate('a0', 2, 'earlier reply')]
    const superRun = { crew: { name: 'c', super: true } }

    // The composer-level Talk button is labelled `Talk to <name>` on the super run,
    // so every query here is a prefix match.
    const listen = () => screen.getByRole('button', { name: /^Listen/ })
    const composerTalk = () => screen.queryByRole('button', { name: /^Talk/ })
    const driveTalk = () => document.querySelector('.drive-talk') as HTMLElement
    const driveStatus = () => document.querySelector('.drive-status') as HTMLElement
    // Tapping into driving starts hands-free once clips can be recorded; a hold-to-talk case turns it off first.
    const handsFree = () => screen.getByRole('button', { name: 'Hands-free' })
    const handsFreeOff = () => {
      expect(handsFree().getAttribute('aria-pressed')).toBe('true')
      fireEvent.click(handsFree())
    }
    const posts = (fetchMock: ReturnType<typeof vi.fn>) =>
      fetchMock.mock.calls.filter((c: unknown[]) => String(c[0]).endsWith('/input')) as [string, RequestInit][]

    // `describe('narration')` has no recorder stubs and the file-level `beforeEach`
    // turns dictation off, so a case that records installs both itself.
    const stubRecorder = (transcript = 'merge the pull request') => {
      const track = { stop: vi.fn() }
      vi.stubGlobal('navigator', {
        ...navigator,
        mediaDevices: { getUserMedia: vi.fn(() => Promise.resolve({ getTracks: () => [track] })) },
      })
      vi.stubGlobal('MediaRecorder', class {
        static isTypeSupported = () => true
        mimeType = 'audio/webm'
        ondataavailable: ((e: { data: Blob }) => void) | null = null
        onstop: (() => void) | null = null
        start() {}
        stop() {
          this.ondataavailable?.({ data: new Blob(['audio']) })
          this.onstop?.()
        }
      })
      transcribe.enabled = true
      vi.mocked(transcribeClip).mockResolvedValue({ ok: true, text: transcript })
    }

    it('puts the Driving toggle in the status header and Send in the composer button row', async () => {
      await renderReady(superRun, { page: page('e1', turn) })
      const toggle = screen.getByRole('button', { name: 'Driving' })
      expect(toggle.closest('.chat-head')?.querySelector('.run-status')).not.toBeNull()
      const send = screen.getByRole('button', { name: 'Send' })
      const actions = send.closest('.composer-actions')
      expect(actions?.querySelector('[aria-label="Attach image"]')).not.toBeNull()
      fireEvent.click(toggle)
      expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()
    })

    it('draws every button in the composer and the driving view with svg icons, no emoji', async () => {
      speech.enabled = true
      await renderReady(superRun, { page: page('e1', turn) })
      const emoji = /\p{Extended_Pictographic}/u
      const buttonsText = () => Array.from(document.querySelectorAll('button')).map((b) => b.textContent ?? '')
      expect(buttonsText().filter((t) => emoji.test(t))).toEqual([])
      expect(document.querySelector('.chat-composer button svg[data-icon]')).not.toBeNull()
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      const dialog = screen.getByRole('dialog', { name: 'Driving mode' })
      expect(Array.from(dialog.querySelectorAll('button')).some((b) => emoji.test(b.textContent ?? ''))).toBe(false)
      expect(dialog.querySelector('.drive-talk svg[data-icon="mic"]')).not.toBeNull()
    })

    it('stays in driving mode when a same-pane successor session replaces the run’s session', async () => {
      speech.enabled = true
      const view = await renderReady({ ...superRun, draft_key: 'lineage-a' }, { page: page('e1', turn) })
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()

      view.rerender(<ChatTab run={run({ ...superRun, draft_key: 'lineage-a', continued_from: 'sess-old' })} now={now} />)
      await waitFor(() => expect(fake.instances.length).toBeGreaterThan(0))
      expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()
    })

    it('opens the driving layout from the header toggle and keeps the owner’s Listen setting', async () => {
      speech.enabled = true
      await renderReady(superRun, { page: page('e1', turn) })
      expect(listen().getAttribute('aria-pressed')).toBe('false')

      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()
      // A modal <dialog> in the top layer, not a fixed div inside the run detail's scroller.
      const overlay = screen.getByRole('dialog', { name: 'Driving mode' }) as HTMLDialogElement
      expect(overlay.tagName).toBe('DIALOG')
      expect(overlay.open).toBe(true)
      // The chat behind the overlay leaves the tab order, toggle included.
      expect(screen.queryByRole('button', { name: 'Driving' })).toBeNull()
      expect(composerTalk()).toBeNull()
      expect(screen.queryByRole('button', { name: 'Send' })).toBeNull()

      fireEvent.click(screen.getByRole('button', { name: 'Exit' }))
      expect(screen.queryByRole('dialog', { name: 'Driving mode' })).toBeNull()
      expect(composerTalk()).toBeTruthy()
      expect(screen.getByRole('button', { name: 'Send' })).toBeTruthy()
      expect(listen().getAttribute('aria-pressed')).toBe('false')

      // Listen on, enter, leave: the forced narration must not have flipped the owner's setting.
      fireEvent.click(listen())
      expect(listen().getAttribute('aria-pressed')).toBe('true')
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()
      fireEvent.click(screen.getByRole('button', { name: 'Exit' }))
      expect(screen.queryByRole('dialog', { name: 'Driving mode' })).toBeNull()
      expect(listen().getAttribute('aria-pressed')).toBe('true')
      expect(screen.getByRole('button', { name: 'Driving' }).getAttribute('aria-pressed')).toBe('false')
    })

    it('shows a saved offline clip inside the overlay with Retry and Discard that act', async () => {
      const clip = { id: 'c1', key: 'chat:r1', label: 'moss', createdAt: 1, size: 10 }
      const snap = { ...dictation.getSnapshot(), pending: [clip] }
      const spies = [
        vi.spyOn(dictation, 'getSnapshot').mockReturnValue(snap),
        vi.spyOn(dictation, 'retryPending').mockResolvedValue(),
        vi.spyOn(dictation, 'discardPending').mockResolvedValue(),
      ]
      try {
        await renderReady(superRun, { page: page('e1', turn) })
        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))

        const overlay = screen.getByRole('dialog', { name: 'Driving mode' })
        // The band says so, and the action row carries the two 72 px buttons.
        expect(driveStatus().textContent).toBe('Saved offline')
        const note = within(overlay).getByRole('group', { name: 'Saved dictation for moss' })
        const retryBtn = within(note).getByRole('button', { name: 'Retry' })
        expect(retryBtn.className).toContain('drive-btn')
        fireEvent.click(retryBtn)
        expect(spies[1]).toHaveBeenCalledWith('c1')
        fireEvent.click(within(note).getByRole('button', { name: 'Discard' }))
        expect(spies[2]).toHaveBeenCalledWith('c1')
      } finally {
        cleanup()
        spies.forEach((spy) => spy.mockRestore())
      }
    })

    it('says Reply ready while a clip is fetched, with Pause and Stop in the action row', async () => {
      speech.enabled = true
      speech.part.mockReturnValue(new Promise(() => {}))
      await renderReady({ ...superRun, state: 'idle' }, { page: page('e1', turn) })
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      expect(screen.queryByRole('button', { name: 'Pause' })).toBeNull()

      fireEvent.click(screen.getByRole('button', { name: 'Replay' }))
      await waitFor(() => expect(driveStatus().textContent).toBe('Reply ready'))
      expect((screen.getByRole('button', { name: 'Stop' }) as HTMLButtonElement).disabled).toBe(false)
      expect(screen.getByRole('button', { name: 'Pause' })).toBeTruthy()
    })

    describe('agent activity', () => {
      const open = async (p: Partial<Run>) => {
        const view = await renderReady({ ...superRun, ...p }, { page: page('e1', turn), questionState: null })
        // A mode left on reopens by itself, so a second open in one test has no toggle to press.
        const toggle = screen.queryByRole('button', { name: 'Driving' })
        if (toggle) fireEvent.click(toggle)
        return view
      }

      it('reads a quiet run as Your turn, never a blank Idle', async () => {
        await open({ state: 'idle' })
        expect(driveStatus().textContent).toBe('Your turn')
        expect(driveStatus().getAttribute('data-state')).toBe('your-turn')
      })

      it('shows Working with the elapsed time and the tool, and follows the clock', async () => {
        // The clock reads the phone's own time, so the run's `since` is set relative to it.
        const began = Date.now() / 1000 - 42
        const view = await open({ state: 'running', since: began, activity: { tool: 'Bash' } })
        expect(driveStatus().textContent).toMatch(/^Working 0:4[23] · Bash$/)
        view.rerender(<ChatTab run={{ ...view.run, state: 'thinking', since: Date.now() / 1000, activity: {} }} now={now} />)
        expect(driveStatus().textContent).toMatch(/^Working 0:4[23]$/)
      })

      it('shows Working, not Reply ready, while the run works and a clip is fetched', async () => {
        speech.enabled = true
        speech.part.mockReturnValue(new Promise(() => {}))
        const view = await open({ state: 'idle' })
        fireEvent.click(screen.getByRole('button', { name: 'Replay' }))
        await waitFor(() => expect(driveStatus().textContent).toBe('Reply ready'))
        view.rerender(<ChatTab run={{ ...view.run, state: 'running', activity: { tool: 'Bash' } }} now={now} />)
        expect(driveStatus().getAttribute('data-state')).toBe('working')
        expect(driveStatus().textContent).toMatch(/^Working.* · Bash$/)
        // The clip's controls stay.
        expect(screen.getByRole('button', { name: 'Pause' })).toBeTruthy()
      })

      it('shows the background task count on an idle run', async () => {
        await open({ state: 'idle', background: [{ id: 'b1', kind: 'shell' }, { id: 'b2', kind: 'monitor' }] })
        expect(driveStatus().getAttribute('data-state')).toBe('background')
        expect(driveStatus().textContent).toBe('Background task running2 bg')
      })

      it('shows how many messages are queued behind the running turn', async () => {
        const enq = (id: string, seq: number, text: string): ChatUpdate => ({
          id, seq, ts: seq * 1000, sessionUpdate: 'queue_operation', _meta: { operation: 'enqueue' },
          content: [{ type: 'content', content: { type: 'text', text } }],
        })
        await renderReady({ ...superRun, state: 'running' }, { page: page('e1', [enq('q1', 1, 'one'), enq('q2', 2, 'two')]) })
        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
        await waitFor(() => expect(driveStatus().textContent).toMatch(/2 queued$/))
      })

      it('says how many workers are running while the super is idle', async () => {
        await open({ state: 'idle', crew: { name: 'c', super: true, live_workers: 2 } })
        expect(driveStatus().textContent).toBe('2 workers running — a report may come')
      })

      it('asks for a spoken answer to a turn question, and sends the owner out for a dialog', async () => {
        await open({ state: 'blocked', question: { text: 'Which one?', via: 'pane', kind: 'turn' } })
        expect(driveStatus().textContent).toBe('Answer by voice')
        expect(driveTalk().hasAttribute('disabled')).toBe(false)
        cleanup()

        await open({ state: 'blocked', question: { text: 'Allow Bash?', via: 'pane', kind: 'dialog' } })
        expect(driveStatus().textContent).toBe('Needs you — exit')
        expect(driveStatus().getAttribute('data-state')).toBe('needs-you')
      })

      it('ends the session band on done and failed', async () => {
        const view = await open({ state: 'done' })
        expect(driveStatus().textContent).toBe('Session ended — exit')
        view.rerender(<ChatTab run={{ ...view.run, state: 'failed' }} now={now} />)
        expect(driveStatus().textContent).toBe('Session ended — exit')
      })

      it('goes offline only once the stream has been down past the debounce, and comes back at once', async () => {
        const view = await open({ state: 'idle' })
        vi.useFakeTimers()
        try {
          view.rerender(<ChatTab run={view.run} now={now} streamConnected={false} />)
          await act(async () => { await vi.advanceTimersByTimeAsync(3000) })
          expect(driveStatus().textContent).toBe('Your turn')
          // A reopen blip: back before the debounce, never offline.
          view.rerender(<ChatTab run={view.run} now={now} streamConnected />)
          await act(async () => { await vi.advanceTimersByTimeAsync(5000) })
          expect(driveStatus().textContent).toBe('Your turn')

          view.rerender(<ChatTab run={view.run} now={now} streamConnected={false} />)
          await act(async () => { await vi.advanceTimersByTimeAsync(4000) })
          expect(driveStatus().textContent).toBe('Offline')
          expect(cues.offline).toHaveBeenCalledTimes(1)

          view.rerender(<ChatTab run={view.run} now={now} streamConnected />)
          expect(driveStatus().textContent).toBe('Your turn')
        } finally {
          vi.useRealTimers()
        }
      })

      it('sounds a cue as the agent starts working, and not for a run that was already working on entry', async () => {
        const view = await open({ state: 'idle' })
        expect(cues.working).not.toHaveBeenCalled()
        view.rerender(<ChatTab run={{ ...view.run, state: 'running' }} now={now} />)
        expect(cues.working).toHaveBeenCalledTimes(1)
        view.rerender(<ChatTab run={{ ...view.run, state: 'thinking' }} now={now} />)
        expect(cues.working).toHaveBeenCalledTimes(1)
        cleanup()

        cues.working.mockClear()
        await open({ state: 'running' })
        expect(cues.working).not.toHaveBeenCalled()
      })

      it('sounds the needs-you cue when a dialog opens, once', async () => {
        const view = await open({ state: 'running' })
        const blocked = { ...view.run, state: 'blocked' as const, question: { text: 'Allow Bash?', via: 'pane', kind: 'dialog' as const } }
        view.rerender(<ChatTab run={blocked} now={now} />)
        expect(cues.needsYou).toHaveBeenCalledTimes(1)
        view.rerender(<ChatTab run={{ ...blocked }} now={now + 1000} />)
        expect(cues.needsYou).toHaveBeenCalledTimes(1)
      })
    })

    describe('pause and resume', () => {
      const speak = async (p: Partial<Run> = {}) => {
        speech.enabled = true
        speech.part.mockResolvedValue(clip())
        const view = await renderReady({ ...superRun, state: 'idle', ...p }, { page: page('e1', turn) })
        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
        fireEvent.click(screen.getByRole('button', { name: 'Replay' }))
        await waitFor(() => expect(driveStatus().textContent).toBe('Speaking'))
        return view
      }

      it('pauses a clip mid-sentence, resumes the same clip, and Stop ends it', async () => {
        await speak()
        const audio = FakeAudio.all[0]
        expect(cues.replyReady).toHaveBeenCalledTimes(1)

        fireEvent.click(screen.getByRole('button', { name: 'Pause' }))
        expect(driveStatus().textContent).toBe('Paused')
        expect(driveStatus().getAttribute('data-state')).toBe('paused')
        expect(screen.queryByRole('button', { name: 'Pause' })).toBeNull()

        const plays = audio.playCalls
        fireEvent.click(screen.getByRole('button', { name: 'Resume' }))
        expect(driveStatus().textContent).toBe('Speaking')
        expect(audio.playCalls).toBe(plays + 1)
        expect(FakeAudio.all).toHaveLength(1)

        fireEvent.click(screen.getByRole('button', { name: 'Pause' }))
        fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
        expect(driveStatus().textContent).toBe('Your turn')
        expect(screen.getByRole('button', { name: 'Replay' })).toBeTruthy()
      })

      it('arms a pause pressed while the clip loads', async () => {
        speech.enabled = true
        let resolve: (v: ReturnType<typeof clip>) => void = () => {}
        speech.part.mockReturnValue(new Promise((r) => { resolve = r }))
        await renderReady({ ...superRun, state: 'idle' }, { page: page('e1', turn) })
        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
        fireEvent.click(screen.getByRole('button', { name: 'Replay' }))
        await waitFor(() => expect(driveStatus().textContent).toBe('Reply ready'))

        fireEvent.click(screen.getByRole('button', { name: 'Pause' }))
        expect(driveStatus().textContent).toBe('Paused')
        // `play()` also ran once to unlock audio inside the Replay press.
        const plays = FakeAudio.all[0].playCalls
        await act(async () => resolve(clip()))
        expect(driveStatus().textContent).toBe('Paused')
        expect(FakeAudio.all[0].playCalls).toBe(plays)

        fireEvent.click(screen.getByRole('button', { name: 'Resume' }))
        await waitFor(() => expect(driveStatus().textContent).toBe('Speaking'))
        expect(FakeAudio.all[0].playCalls).toBe(plays + 1)
        // The same reply resuming is not a new "reply ready".
        expect(cues.replyReady).toHaveBeenCalledTimes(1)
      })

      it('a Talk press pauses the clip instead of stopping it, and a cancelled recording resumes it', async () => {
        stubRecorder()
        const view = await speak()

        fireEvent.pointerDown(driveTalk(), { pointerId: 1, clientX: 10, clientY: 10 })
        await act(async () => {})
        fireEvent.pointerCancel(driveTalk(), { pointerId: 1 })
        await act(async () => {})
        await waitFor(() => expect(driveStatus().textContent).toBe('Speaking'))
        expect(posts(view.fetchMock)).toHaveLength(0)
      })

      it('shows a reply that lands while paused as "1 new", with a short cue, and speaks it after Resume', async () => {
        const view = await speak()
        fireEvent.click(screen.getByRole('button', { name: 'Pause' }))

        vi.useFakeTimers()
        try {
          act(() => { fake.instances[0].emit('updates', [textUpdate('a2', 5, 'newer reply')]) })
          view.rerender(<ChatTab run={{ ...view.run, state: 'idle' }} now={now} />)
          await act(async () => { await vi.advanceTimersByTimeAsync(700) })
          expect(driveStatus().textContent).toBe('Paused · 1 new')
          expect(cues.newReply).toHaveBeenCalledTimes(1)
          // Nothing starts under the paused clip.
          expect(speech.part).toHaveBeenCalledTimes(1)
        } finally {
          vi.useRealTimers()
        }
      })

      it('does not sound cues over narration, except needs-you', async () => {
        const view = await speak()
        cues.working.mockClear()
        view.rerender(<ChatTab run={{ ...view.run, state: 'running' }} now={now} />)
        expect(cues.working).not.toHaveBeenCalled()
        const blocked = { ...view.run, state: 'blocked' as const, question: { text: 'Allow?', via: 'pane', kind: 'dialog' as const } }
        view.rerender(<ChatTab run={blocked} now={now} />)
        expect(cues.needsYou).toHaveBeenCalledTimes(1)
      })

      it('a failed clip reads Could not speak with Replay and Dismiss, and Dismiss clears it', async () => {
        speech.enabled = true
        speech.part.mockResolvedValue({ ok: false as const, error: 'upstream down' })
        await renderReady({ ...superRun, state: 'idle' }, { page: page('e1', turn) })
        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
        fireEvent.click(screen.getByRole('button', { name: 'Replay' }))
        await waitFor(() => expect(driveStatus().textContent).toBe('Could not speak'))
        expect(cues.error).toHaveBeenCalledTimes(1)
        expect(screen.getByRole('button', { name: 'Replay' })).toBeTruthy()

        fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
        expect(driveStatus().textContent).toBe('Your turn')
        expect(screen.queryByRole('button', { name: 'Dismiss' })).toBeNull()
      })

      it('turns a refused start into a "Tap to turn sound on" Replay', async () => {
        speech.enabled = true
        speech.part.mockResolvedValue(clip())
        const play = vi.spyOn(FakeAudio.prototype, 'play').mockRejectedValue(new Error('NotAllowedError'))
        try {
          await renderReady({ ...superRun, state: 'idle' }, { page: page('e1', turn) })
          fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
          fireEvent.click(screen.getByRole('button', { name: 'Replay' }))
          await waitFor(() => expect(driveStatus().textContent).toBe('Could not speak'))
          expect(screen.getByRole('button', { name: 'Tap to turn sound on' })).toBeTruthy()
        } finally {
          play.mockRestore()
        }
      })
    })

    it('re-pins the chat to the latest message when driving is left', async () => {
      const height = vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1000)
      try {
        const { container } = await renderReady(superRun, { page: page('e1', turn) })
        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
        fireEvent.click(screen.getByRole('button', { name: 'Exit' }))
        expect((container.querySelector('.chat-timeline') as HTMLElement).scrollTop).toBe(1000)
      } finally {
        height.mockRestore()
      }
    })

    it('narrates a reply that arrives while driving is on, and nothing while it is off', async () => {
      speech.enabled = true
      speech.part.mockResolvedValue(clip())
      const view = await renderReady(superRun, { page: page('e1', turn) })

      vi.useFakeTimers()
      try {
        // Off: a live reply lands and the turn ends, but nothing is spoken.
        act(() => { fake.instances[0].emit('updates', [textUpdate('a1', 3, 'fresh reply')]) })
        view.rerender(<ChatTab run={{ ...view.run, state: 'idle' }} now={now} />)
        await act(async () => { await vi.advanceTimersByTimeAsync(700) })
        expect(speech.part).not.toHaveBeenCalled()

        // On: only replies after the entry are spoken — a1 is older than the watermark.
        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
        expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()
        act(() => { fake.instances[0].emit('updates', [textUpdate('a2', 4, 'newer reply')]) })
        view.rerender(<ChatTab run={{ ...view.run, state: 'idle' }} now={now} />)
        await act(async () => { await vi.advanceTimersByTimeAsync(700) })
        expect(speech.part).toHaveBeenCalledTimes(1)
        expect(speech.part).toHaveBeenCalledWith('r1', 'e1', 4, 0, expect.any(AbortSignal), expect.any(Function))
      } finally {
        vi.useRealTimers()
      }
    })

    it('holds a reply that arrives during a driving recording until the recording has been sent', async () => {
      speech.enabled = true
      speech.part.mockResolvedValue(clip())
      stubRecorder()
      const view = await renderReady(superRun, { page: page('e1', turn) })
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      await act(async () => {})
      handsFreeOff()

      vi.useFakeTimers()
      try {
        fireEvent.pointerDown(driveTalk(), { pointerId: 1, clientX: 10, clientY: 10 })
        await act(async () => { await vi.advanceTimersByTimeAsync(400) })
        fireEvent.pointerUp(driveTalk(), { pointerId: 1 })
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(screen.getByText('Sending in 3')).toBeTruthy()

        // The reply lands while the transcript still counts down: the recording holds it.
        act(() => { fake.instances[0].emit('updates', [textUpdate('a1', 3, 'fresh reply')]) })
        view.rerender(<ChatTab run={{ ...view.run, state: 'idle' }} now={now} />)
        await act(async () => { await vi.advanceTimersByTimeAsync(2000) })
        expect(speech.part).not.toHaveBeenCalled()

        await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
        expect(posts(view.fetchMock)).toHaveLength(1)
        const sent = JSON.parse(String(posts(view.fetchMock)[0][1].body)) as { text: string }
        expect(sent.text.startsWith('[voice:driving] ')).toBe(true)
        expect(sent.text).toContain('merge the pull request')

        // Queued during the hold, read as soon as the message is out.
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(speech.part).toHaveBeenCalledTimes(1)
        expect(speech.part).toHaveBeenCalledWith('r1', 'e1', 3, 0, expect.any(AbortSignal), expect.any(Function))
      } finally {
        vi.useRealTimers()
      }
    })

    it('holds a screen wake lock while driving and drops it on exit and on hide', async () => {
      const sentinel = { release: vi.fn(() => Promise.resolve()) }
      const request = vi.fn(() => Promise.resolve(sentinel))
      vi.stubGlobal('navigator', { ...navigator, wakeLock: { request } })
      Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
      try {
        await renderReady(superRun, { page: page('e1', turn) })
        expect(request).not.toHaveBeenCalled()

        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
        await act(async () => {})
        expect(request).toHaveBeenCalledWith('screen')

        fireEvent.click(screen.getByRole('button', { name: 'Exit' }))
        await act(async () => {})
        expect(sentinel.release).toHaveBeenCalledTimes(1)

        // The browser takes the lock away on a hide; houston must let go of it explicitly.
        fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
        await act(async () => {})
        expect(request).toHaveBeenCalledTimes(2)
        Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true })
        act(() => { document.dispatchEvent(new Event('visibilitychange')) })
        expect(sentinel.release).toHaveBeenCalledTimes(2)
      } finally {
        Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
      }
    })

    it('gives a peer’s super run no driving toggle and no driving layout', async () => {
      speech.enabled = true
      const { container } = await renderReady(
        { id: 'peer-h.r1', crew: { name: 'c', super: true }, caps: { terminal: true, reply: true, kill: true, chat: true } },
        { page: page('e1', turn) },
      )
      expect(screen.queryByRole('button', { name: 'Driving' })).toBeNull()
      expect(container.querySelector('.chat-driving-toggle')).toBeNull()
      expect(container.querySelector('.drive')).toBeNull()
      expect(screen.queryByRole('dialog', { name: 'Driving mode' })).toBeNull()
      // The normal composer, untouched: dictation and narration never reach a peer.
      expect(container.querySelector('.chat-composer-textarea')).toBeTruthy()
      expect(screen.getByRole('button', { name: 'Send' })).toBeTruthy()
      expect(composerTalk()).toBeNull()
      expect(screen.queryByRole('button', { name: /^Listen/ })).toBeNull()
    })

    it('ignores the click that trails a release on the driving talk button', async () => {
      speech.enabled = true
      stubRecorder()
      const view = await renderReady(superRun, { page: page('e1', turn) })
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      await act(async () => {})
      handsFreeOff()

      vi.useFakeTimers()
      try {
        fireEvent.pointerDown(driveTalk(), { pointerId: 1, clientX: 10, clientY: 10 })
        await act(async () => { await vi.advanceTimersByTimeAsync(400) })
        expect(driveTalk().getAttribute('aria-label')).toBe('Listening — release to send')
        fireEvent.pointerUp(driveTalk(), { pointerId: 1 })
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(driveTalk().getAttribute('aria-label')).toBe('Hold to talk')
        // The trailing click the browser sends after the release must not start a new recording.
        fireEvent.click(driveTalk(), { detail: 0 })
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(driveTalk().getAttribute('aria-label')).toBe('Hold to talk')
        const status = driveStatus()
        expect(status.getAttribute('role')).toBe('status')
        expect(status.textContent).toMatch(/^Sending in \d+$/)
        expect(status.textContent).not.toContain('Listening')

        // A tap shorter than the minimum hold is an accidental touch: it records nothing, and the
        // click that trails its release starts nothing either.
        await act(async () => { await vi.advanceTimersByTimeAsync(3000) })
        expect(posts(view.fetchMock)).toHaveLength(1)
        fireEvent.pointerDown(driveTalk(), { pointerId: 2, clientX: 10, clientY: 10 })
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(driveTalk().getAttribute('aria-label')).toBe('Listening — release to send')
        fireEvent.pointerUp(driveTalk(), { pointerId: 2 })
        fireEvent.click(driveTalk(), { detail: 0 })
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(driveTalk().getAttribute('aria-label')).toBe('Hold to talk')
        expect(driveStatus().textContent).not.toContain('Listening')
        expect(screen.queryByText(/Saved dictation/)).toBeNull()
      } finally {
        vi.useRealTimers()
      }
    })

    it('warns that a question is waiting, and keeps Talk off, while a question is pending', async () => {
      speech.enabled = true
      // No pane state, so the wizard's picker is never on screen: before entry the
      // `interactiveIds` gate is false, and entering unmounts the wizard entirely.
      // The note has to come from the pending tool call, not from the mounted wizard.
      await renderReady(superRun, {
        page: page('e1', [userChunk('u1', 1, 'hi'), toolCall('q1', 2, 'AskUserQuestion', { title: 'Scope', status: 'in_progress' })]),
        questionState: null,
      })
      expect(screen.queryByText('A question is waiting — exit driving to answer')).toBeNull()

      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      expect(screen.getByText('A question is waiting — exit driving to answer')).toBeTruthy()
      expect(driveTalk().hasAttribute('disabled')).toBe(true)
    })

    it('disables the Driving toggle while a transcript is in flight, so a mode switch cannot drop it', async () => {
      stubRecorder()
      const view = await renderReady(superRun, { page: page('e1', turn) })
      const toggle = () => screen.getByRole('button', { name: 'Driving' }) as HTMLButtonElement

      // Dictation support resolves from an async capability check; a click before it lands is a no-op.
      await waitFor(() => expect(screen.getByRole('button', { name: /^Talk/ }).hasAttribute('data-unavailable')).toBe(false))
      fireEvent.click(screen.getByRole('button', { name: /^Talk/ }))
      fireEvent.click(await screen.findByRole('button', { name: 'Stop' }))

      vi.useFakeTimers()
      try {
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(screen.getByText('Sending in 3')).toBeTruthy()
        expect(toggle().disabled).toBe(true)
        expect(toggle().getAttribute('title')).toBe('Driving mode: finish the recording first')

        await act(async () => { await vi.advanceTimersByTimeAsync(3000) })
        expect(posts(view.fetchMock)).toHaveLength(1)
        expect(toggle().disabled).toBe(false)
        expect(toggle().getAttribute('title')).toBe('Driving mode: off')
      } finally {
        vi.useRealTimers()
      }
    })

    it('says narration is unavailable, and disables the speaking controls, without a key', async () => {
      // `speech.enabled` stays false throughout: a super run still drives and still talks.
      await renderReady(superRun, { page: page('e1', turn) })
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))

      // The note follows the capability answer instead of racing it: unknown is not "no".
      expect(await screen.findByText('Narration is unavailable on this server — replies are not spoken')).toBeTruthy()
      expect((screen.getByRole('button', { name: 'Replay' }) as HTMLButtonElement).disabled).toBe(true)
      expect(driveTalk().hasAttribute('disabled')).toBe(false)
    })

    it('does not call narration unavailable while the capability is still unknown', async () => {
      localStorage.setItem('houston-chat-driving:r1', 'true')
      let resolve: (on: boolean) => void = () => {}
      speech.pending = new Promise<boolean>((r) => { resolve = r })
      try {
        // Reopened from the stored flag: the overlay is up while `/api/speech` is silent.
        await renderReady(superRun, { page: page('e1', turn) })
        expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()
        expect(screen.queryByText(/Narration is unavailable/)).toBeNull()
        // The buttons are genuine no-ops meanwhile, so they stay disabled.
        expect((screen.getByRole('button', { name: 'Replay' }) as HTMLButtonElement).disabled).toBe(true)

        await act(async () => { resolve(true); await speech.pending })
        expect(screen.queryByText(/Narration is unavailable/)).toBeNull()
      } finally {
        localStorage.removeItem('houston-chat-driving:r1')
      }
    })

    it('keeps the driving Talk shut and types nothing while a permission dialog is live', async () => {
      stubRecorder()
      const view = await renderReady(
        { ...superRun, state: 'blocked', question: { text: 'Allow Bash?', via: 'pane', kind: 'dialog' } },
        { page: page('e1', turn), questionState: null },
      )
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      await act(async () => {})

      expect(screen.getByText('A question is waiting — exit driving to answer')).toBeTruthy()
      expect(driveTalk().hasAttribute('disabled')).toBe(true)

      // A transcript typed into a live dialog is a keystroke: Enter would confirm it.
      vi.useFakeTimers()
      try {
        fireEvent.pointerDown(driveTalk(), { pointerId: 1, clientX: 10, clientY: 10 })
        await act(async () => { await vi.advanceTimersByTimeAsync(400) })
        fireEvent.pointerUp(driveTalk(), { pointerId: 1 })
        fireEvent.click(driveTalk(), { detail: 0 })
        await act(async () => { await vi.advanceTimersByTimeAsync(4000) })
        expect(posts(view.fetchMock)).toHaveLength(0)
      } finally {
        vi.useRealTimers()
      }
    })

    it('still sends a transcript while the run waits on a turn question', async () => {
      stubRecorder()
      const view = await renderReady(
        { ...superRun, state: 'blocked', question: { text: 'Shall I merge it?', via: 'pane', kind: 'turn' } },
        { page: page('e1', turn) },
      )
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      await act(async () => {})
      handsFreeOff()
      expect(screen.queryByText('A question is waiting — exit driving to answer')).toBeNull()

      vi.useFakeTimers()
      try {
        fireEvent.pointerDown(driveTalk(), { pointerId: 1, clientX: 10, clientY: 10 })
        await act(async () => { await vi.advanceTimersByTimeAsync(400) })
        fireEvent.pointerUp(driveTalk(), { pointerId: 1 })
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(driveStatus().textContent).toMatch(/^Sending in \d+$/)
        await act(async () => { await vi.advanceTimersByTimeAsync(4000) })
        expect(posts(view.fetchMock)).toHaveLength(1)
        expect(JSON.parse(String(posts(view.fetchMock)[0][1].body)).text).toContain('merge the pull request')
      } finally {
        vi.useRealTimers()
      }
    })

    it('starts hands-free when the owner taps into driving, and opens the mic with the listen cue', async () => {
      stubRecorder()
      await renderReady(superRun, { page: page('e1', turn) })
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      await act(async () => {})
      expect(handsFree().getAttribute('aria-pressed')).toBe('true')
      expect(cues.prime).toHaveBeenCalled()

      // The mic opens REOPEN_MS after entry.
      await waitFor(() => expect(cues.listen).toHaveBeenCalledTimes(1))
      expect(navigator.mediaDevices.getUserMedia).toHaveBeenCalledTimes(1)
      // Without Web Audio the meter cannot run: the mode stops and says why.
      await waitFor(() => expect(screen.getByRole('alert').textContent).toBe("Hands-free off — can't measure the microphone in this browser"))
      expect(handsFree().getAttribute('aria-pressed')).toBe('false')
    })

    it('leaves hands-free off in a driving view restored on load', async () => {
      stubRecorder()
      localStorage.setItem('houston-chat-driving:r1', 'true')
      await renderReady(superRun, { page: page('e1', turn) })
      await act(async () => {})
      expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()
      expect(handsFree().getAttribute('aria-pressed')).toBe('false')
    })

    it('hands a waiting transcript to the composer instead of dropping it on exit', async () => {
      stubRecorder()
      const view = await renderReady(superRun, { page: page('e1', turn) })
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      await act(async () => {})
      handsFreeOff()

      vi.useFakeTimers()
      try {
        fireEvent.pointerDown(driveTalk(), { pointerId: 1, clientX: 10, clientY: 10 })
        await act(async () => { await vi.advanceTimersByTimeAsync(400) })
        fireEvent.pointerUp(driveTalk(), { pointerId: 1 })
        await act(async () => { await vi.advanceTimersByTimeAsync(0) })
        expect(driveStatus().textContent).toMatch(/^Sending in \d+$/)

        // Exit instead of Send: nothing goes out, and the words are still there to send.
        fireEvent.click(screen.getByRole('button', { name: 'Exit' }))
        await act(async () => { await vi.advanceTimersByTimeAsync(5000) })
        expect(posts(view.fetchMock)).toHaveLength(0)
        const field = view.container.querySelector('.chat-composer-textarea') as HTMLTextAreaElement
        expect(field.value).toBe('merge the pull request')
      } finally {
        vi.useRealTimers()
      }
    })

    it('focuses Exit on entry, leaves on Esc and gives focus back to the toggle', async () => {
      speech.enabled = true
      await renderReady(superRun, { page: page('e1', turn) })
      fireEvent.click(screen.getByRole('button', { name: 'Driving' }))
      await act(async () => {})
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Exit' }))

      // A modal dialog's Esc fires `cancel`: it leaves the mode instead of closing the dialog.
      fireEvent(document.querySelector('.drive') as HTMLElement, new Event('cancel', { cancelable: true }))
      await act(async () => {})
      expect(screen.queryByRole('dialog', { name: 'Driving mode' })).toBeNull()
      const toggle = screen.getByRole('button', { name: 'Driving' }) as HTMLButtonElement
      expect(document.activeElement).toBe(toggle)
      expect(toggle.disabled).toBe(false)
    })

    it('reopens in driving mode from the stored flag and stores the exit', async () => {
      localStorage.setItem('houston-chat-driving:r1', 'true')
      try {
        await renderReady(superRun, { page: page('e1', turn) })
        // No toggle was clicked: the mode comes from the mount-time read.
        expect(screen.getByRole('dialog', { name: 'Driving mode' })).toBeTruthy()

        fireEvent.click(screen.getByRole('button', { name: 'Exit' }))
        expect(screen.queryByRole('dialog', { name: 'Driving mode' })).toBeNull()
        expect(localStorage.getItem('houston-chat-driving:r1')).toBe('false')
      } finally {
        localStorage.removeItem('houston-chat-driving:r1')
      }
    })
  })

  it('an earlier session appears after Show earlier, above the new-session marker', async () => {
    // The live session's page: the session-start marker as its oldest update,
    // then the handoff turn (hidden, no bubble) and a reply. The router serves
    // this page for the newest read and `earlier` for `before=`.
    const { container } = await renderReady({}, {
      page: page('e1', [
        userChunk('s1', 4, '', { ts: now - 60_000, _meta: { origin: 'session-start' } }),
        userChunk('h1', 5, 'Handoff: you are a fresh dispatcher session for crew 1-2', { _meta: { hidden: 'handoff' } }),
        textUpdate('live1', 6, 'live reply after the handoff'),
      ], true),
      earlier: page('e1', [
        userChunk('old-u1', 1, 'earlier session question'),
        textUpdate('old-a1', 2, 'earlier session answer'),
      ], false),
    })

    // Nothing from the previous session is on screen before the click, and the
    // hidden handoff turn renders no bubble at all.
    expect(screen.queryByText('earlier session question')).toBeNull()
    expect(screen.queryByText(/Handoff: you are a fresh dispatcher session/)).toBeNull()
    expect(container.querySelector('[data-id="h1"]')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: /show earlier/i }))

    await waitFor(() => expect(screen.getByText('earlier session question')).toBeTruthy())
    expect(screen.getByText('earlier session answer')).toBeTruthy()

    const earlier = container.querySelector('[data-id="old-u1"]')!
    const marker = container.querySelector('[data-id="s1"]')!
    const live = container.querySelector('[data-id="live1"]')!
    expect(marker.textContent).toMatch(/new session · \d\d:\d\d/)
    expect(earlier.compareDocumentPosition(marker) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(marker.compareDocumentPosition(live) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})


describe('ChatTab jump to my messages', () => {
  const tops = [100, 700, 1300]

  async function setup() {
    const view = await renderReady({ state: 'idle' }, {
      page: page('e1', [
        userChunk('u1', 1, 'first'), textUpdate('a1', 2, 'reply one'),
        userChunk('u2', 3, 'second'), textUpdate('a2', 4, 'reply two'),
        userChunk('u3', 5, 'third'), textUpdate('a3', 6, 'reply three'),
      ]),
    })
    const timeline = view.container.querySelector('.chat-timeline') as HTMLElement
    const users = Array.from(view.container.querySelectorAll('.chat-user')) as HTMLElement[]
    expect(users).toHaveLength(3)
    users.forEach((el, i) => {
      el.getBoundingClientRect = () => ({ top: tops[i] - timeline.scrollTop } as DOMRect)
    })
    timeline.getBoundingClientRect = () => ({ top: 0 } as DOMRect)
    const scrollTo = vi.fn(({ top }: { top: number }) => { timeline.scrollTop = top })
    timeline.scrollTo = scrollTo as unknown as typeof timeline.scrollTo
    return { timeline, scrollTo }
  }

  it('jumps to my latest message, then steps to previous and next', async () => {
    const { timeline, scrollTo } = await setup()
    fireEvent.click(screen.getByRole('button', { name: 'My latest message' }))
    expect(scrollTo).toHaveBeenLastCalledWith(expect.objectContaining({ top: 1300 }))
    fireEvent.click(screen.getByRole('button', { name: 'Previous message of mine' }))
    expect(scrollTo).toHaveBeenLastCalledWith(expect.objectContaining({ top: 700 }))
    fireEvent.click(screen.getByRole('button', { name: 'Previous message of mine' }))
    expect(scrollTo).toHaveBeenLastCalledWith(expect.objectContaining({ top: 100 }))
    scrollTo.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Previous message of mine' }))
    expect(scrollTo).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Next message of mine' }))
    expect(scrollTo).toHaveBeenLastCalledWith(expect.objectContaining({ top: 700 }))
    expect(timeline.scrollTop).toBe(700)
  })

  it('shows the jump row only while scrolled up and not composing', async () => {
    const { timeline } = await setup()
    const bar = () => document.querySelector('.chat-jump-bar') as HTMLElement
    // At the bottom: resting, so the phone layout hides it.
    expect(bar().className).toContain('chat-jump-bar--rest')
    const height = vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1000)
    const client = vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(200)
    try {
      timeline.scrollTop = 100
      fireEvent.scroll(timeline)
      expect(bar().className).not.toContain('chat-jump-bar--rest')
      expect(bar().parentElement?.className).toBe('chat-timeline-wrap')
      const field = screen.getByPlaceholderText('Message…')
      fireEvent.focus(field)
      expect(bar().className).toContain('chat-jump-bar--rest')
      fireEvent.blur(field)
      expect(bar().className).not.toContain('chat-jump-bar--rest')
    } finally {
      height.mockRestore()
      client.mockRestore()
    }
  })

  it('steps with Alt+Arrow keys', async () => {
    const { scrollTo } = await setup()
    fireEvent.keyDown(window, { key: 'ArrowUp', altKey: true, shiftKey: true })
    expect(scrollTo).toHaveBeenLastCalledWith(expect.objectContaining({ top: 1300 }))
    fireEvent.keyDown(window, { key: 'ArrowUp', altKey: true })
    expect(scrollTo).toHaveBeenLastCalledWith(expect.objectContaining({ top: 700 }))
    fireEvent.keyDown(window, { key: 'ArrowDown', altKey: true })
    expect(scrollTo).toHaveBeenLastCalledWith(expect.objectContaining({ top: 1300 }))
    scrollTo.mockClear()
    fireEvent.keyDown(window, { key: 'ArrowUp' })
    expect(scrollTo).not.toHaveBeenCalled()
  })
})
