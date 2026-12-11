/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import type { ChatUpdate } from '../api/chat'
import type { AssistantItem, Optimistic } from './chatModel'
import {
  buildItems,
  mergeUpdates,
  deriveBubbles,
  newestTs,
  queuedMessages,
  provisionalTool,
  reconcileOptimistic,
  toolRowLabel,
} from './chatModel'

// A non-literal path keeps Vite from rewriting `new URL(literal, import.meta.url)` into an asset URL.
const read = (rel: string) => readFileSync(new URL(rel, import.meta.url), 'utf8')
const foldFixture = JSON.parse(read('../../../server/testdata/chat_fold.json')) as { updates: ChatUpdate[]; messages: { seq: number; text: string }[] }

function textUpdate(id: string, seq: number, text: string, extra: Partial<ChatUpdate> = {}): ChatUpdate {
  return {
    id,
    seq,
    ts: seq * 1000,
    sessionUpdate: 'agent_message_chunk',
    content: [{ type: 'content', content: { type: 'text', text } }],
    ...extra,
  }
}

function userChunk(id: string, seq: number, text: string, extra: Partial<ChatUpdate> = {}): ChatUpdate {
  return { ...textUpdate(id, seq, text, extra), sessionUpdate: 'user_message_chunk' }
}

function toolCall(id: string, seq: number, extra: Partial<ChatUpdate> = {}): ChatUpdate {
  return { id, seq, ts: seq * 1000, sessionUpdate: 'tool_call', toolCallId: id, status: 'in_progress', ...extra }
}

function toolCallUpdate(id: string, seq: number, toolCallId: string, extra: Partial<ChatUpdate> = {}): ChatUpdate {
  return { id, seq, ts: seq * 1000, sessionUpdate: 'tool_call_update', toolCallId, ...extra }
}

describe('mergeUpdates', () => {
  it('sorts by seq and dedupes by id, incoming wins', () => {
    const existing = [textUpdate('a', 1, 'one'), textUpdate('c', 3, 'three')]
    const incoming = [textUpdate('b', 2, 'two'), textUpdate('a', 1, 'one-updated')]

    expect(mergeUpdates(existing, incoming)).toEqual([
      textUpdate('a', 1, 'one-updated'),
      textUpdate('b', 2, 'two'),
      textUpdate('c', 3, 'three'),
    ])
  })

  it('returns an empty list for two empty inputs', () => {
    expect(mergeUpdates([], [])).toEqual([])
  })
})

describe('commentary classification', () => {
  function commentaryOf(updates: ChatUpdate[], id: string): boolean | undefined {
    const item = buildItems(updates).find((i) => i.id === id)
    return item?.kind === 'assistant' ? item.commentary : undefined
  }

  it('is true when _meta.phase is explicitly commentary', () => {
    const u = textUpdate('a', 1, 'narrating', { _meta: { phase: 'commentary' } })
    expect(commentaryOf([u], 'a')).toBe(true)
  })

  it('is true when a later tool_call shares the messageId', () => {
    const u = textUpdate('a', 1, 'about to read', { _meta: { messageId: 'm1' } })
    const call = toolCall('t1', 2, { _meta: { messageId: 'm1' } })
    expect(commentaryOf([u, call], 'a')).toBe(true)
  })

  it('is false when the shared-messageId tool_call is earlier, not later', () => {
    const call = toolCall('t1', 1, { _meta: { messageId: 'm1' } })
    const u = textUpdate('a', 2, 'final answer', { _meta: { messageId: 'm1' } })
    expect(commentaryOf([call, u], 'a')).toBe(false)
  })

  it('is false with no messageId and no explicit phase', () => {
    const u = textUpdate('a', 1, 'plain text')
    expect(commentaryOf([u], 'a')).toBe(false)
  })

  it('is false when a later tool_call has a different messageId', () => {
    const u = textUpdate('a', 1, 'final answer', { _meta: { messageId: 'm1' } })
    const call = toolCall('t1', 2, { _meta: { messageId: 'm2' } })
    expect(commentaryOf([u, call], 'a')).toBe(false)
  })
})

describe('buildItems', () => {
  it('renders a human user chunk as a user bubble', () => {
    const items = buildItems([userChunk('u1', 1, 'hello')])
    expect(items).toEqual([{ kind: 'user', id: 'u1', text: 'hello', seq: 1 }])
  })

  it('renders a task-notification chunk as a centred divider, not a bubble', () => {
    const items = buildItems([userChunk('u1', 1, 'ignored', { _meta: { origin: 'task-notification' } })])
    expect(items).toEqual([{ kind: 'divider', id: 'u1', text: 'background task finished', seq: 1 }])
  })

  it('renders a pi-branch chunk as a divider carrying the summary', () => {
    const items = buildItems([userChunk('u1', 1, 'abandoned work', { _meta: { origin: 'pi-branch' } })])
    expect(items).toEqual([{ kind: 'divider', id: 'u1', text: 'switched branch', summary: 'abandoned work', seq: 1 }])
  })

  it('renders a pi-compaction chunk as a divider carrying the summary', () => {
    const items = buildItems([userChunk('u1', 1, 'the gist', { _meta: { origin: 'pi-compaction' } })])
    expect(items).toEqual([{ kind: 'divider', id: 'u1', text: 'context compacted', summary: 'the gist', seq: 1 }])
  })

  it('renders a claude-compaction chunk as a divider carrying the summary', () => {
    const items = buildItems([userChunk('u1', 1, 'the gist', { _meta: { origin: 'claude-compaction' } })])
    expect(items).toEqual([{ kind: 'divider', id: 'u1', text: 'context compacted', summary: 'the gist', seq: 1 }])
  })

  it('leaves summary undefined for an empty pi origin chunk', () => {
    const items = buildItems([userChunk('u1', 1, '', { _meta: { origin: 'pi-branch' } })])
    expect(items[0]).toMatchObject({ kind: 'divider', text: 'switched branch' })
    expect(items[0]).not.toHaveProperty('summary')
  })

  it('joins consecutive assistant chunks sharing a messageId into one item', () => {
    const items = buildItems([
      textUpdate('a1', 1, 'first part', { _meta: { messageId: 'm1' } }),
      textUpdate('a2', 2, 'second part', { _meta: { messageId: 'm1' } }),
    ])
    expect(items).toEqual([
      { kind: 'assistant', id: 'a1', text: 'first part\n\nsecond part', commentary: false, seq: 1 },
    ])
  })

  it('keeps assistant chunks with different messageIds as separate items', () => {
    const items = buildItems([
      textUpdate('a1', 1, 'first', { _meta: { messageId: 'm1' } }),
      textUpdate('a2', 2, 'second', { _meta: { messageId: 'm2' } }),
    ])
    expect(items.map((i) => i.id)).toEqual(['a1', 'a2'])
  })

  it('flags an assistant item commentary when its later tool_call shares the messageId', () => {
    const items = buildItems([
      textUpdate('a1', 1, 'about to read the file', { _meta: { messageId: 'm1' } }),
      toolCall('t1', 2, { _meta: { messageId: 'm1', tool: 'Read' } }),
    ])
    const assistant = items.find((i) => i.kind === 'assistant')
    expect(assistant?.commentary).toBe(true)
  })

  it('collapses a run of consecutive tool_calls into one tools item with per-tool rows', () => {
    const items = buildItems([
      toolCall('t1', 1, { kind: 'read', _meta: { tool: 'Read' } }),
      toolCallUpdate('u1', 2, 't1', { status: 'completed' }),
      toolCall('t2', 3, { kind: 'read', _meta: { tool: 'Read' } }),
      toolCallUpdate('u2', 4, 't2', { status: 'completed' }),
      toolCall('t3', 5, { kind: 'edit', _meta: { tool: 'Edit' } }),
      toolCallUpdate('u3', 6, 't3', { status: 'completed' }),
    ])
    expect(items).toHaveLength(1)
    const tools = items[0]
    if (tools.kind !== 'tools') throw new Error('expected a tools item')
    expect(tools.seq).toBe(1)
    expect(tools.calls.map((c) => c.status)).toEqual(['completed', 'completed', 'completed'])
    expect(tools.rows).toEqual([
      { tool: 'Read', kind: 'read', title: undefined, status: 'completed', count: 2, failed: false },
      { tool: 'Edit', kind: 'edit', title: undefined, status: 'completed', count: 1, failed: false },
    ])
    expect(tools.rows.map(toolRowLabel)).toEqual(['Read ×2', 'Edit'])
  })

  it('never merges a failed call into a non-failed row of the same tool', () => {
    const items = buildItems([
      toolCall('t1', 1, { _meta: { tool: 'Bash' } }),
      toolCallUpdate('u1', 2, 't1', { status: 'completed' }),
      toolCall('t2', 3, { _meta: { tool: 'Bash' } }),
      toolCallUpdate('u2', 4, 't2', { status: 'failed' }),
      toolCall('t3', 5, { _meta: { tool: 'Bash' } }),
      toolCallUpdate('u3', 6, 't3', { status: 'completed' }),
    ])
    const tools = items[0]
    if (tools.kind !== 'tools') throw new Error('expected a tools item')
    expect(tools.rows).toEqual([
      { tool: 'Bash', title: undefined, status: 'completed', count: 1, failed: false },
      { tool: 'Bash', title: undefined, status: 'failed', count: 1, failed: true },
      { tool: 'Bash', title: undefined, status: 'completed', count: 1, failed: false },
    ])
  })

  it('a user chunk between two tool_call runs starts a new tools item', () => {
    const items = buildItems([
      toolCall('t1', 1, { _meta: { tool: 'Read' } }),
      userChunk('u1', 2, 'thanks'),
      toolCall('t2', 3, { _meta: { tool: 'Edit' } }),
    ])
    expect(items.map((i) => i.kind)).toEqual(['tools', 'user', 'tools'])
  })

  it('carries a tool_call_update subagent onto its call', () => {
    const items = buildItems([
      toolCall('t1', 1, { _meta: { tool: 'Task' } }),
      toolCallUpdate('u1', 2, 't1', { status: 'completed', _meta: { subagent: 'agent-42' } }),
    ])
    const tools = items[0]
    if (tools.kind !== 'tools') throw new Error('expected a tools item')
    expect(tools.calls[0].subagent).toBe('agent-42')
  })

  it('returns an empty list for no updates', () => {
    expect(buildItems([])).toEqual([])
  })

  it('classifies commentary in linear time: each tool_call _meta is read a bounded number of times', () => {
    const n = 200
    let metaReads = 0
    const updates: ChatUpdate[] = []
    for (let i = 0; i < n; i++) {
      // Odd chunks never match a later tool_call, forcing a full scan per chunk.
      const messageId = i % 2 === 0 ? `m${i}` : `final${i}`
      updates.push(textUpdate(`a${i}`, 2 * i, `text ${i}`, { _meta: { messageId } }))
      const call = toolCall(`t${i}`, 2 * i + 1)
      const meta = { messageId: `m${i}`, tool: 'Read' }
      Object.defineProperty(call, '_meta', { get: () => { metaReads++; return meta } })
      updates.push(call)
    }

    const items = buildItems(updates)

    expect(items.filter((i) => i.kind === 'assistant' && i.commentary)).toHaveLength(n / 2)
    expect(metaReads).toBeLessThanOrEqual(n * 5)
  })
})

describe('the session-start divider', () => {
  // The expectation comes from the update's own `ts`, so it holds in any timezone.
  function hhmm(ts: number): string {
    const d = new Date(ts)
    return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
  }

  it('renders a session-start chunk as a divider carrying the time, not a bubble', () => {
    const ts = 1_764_000_000_000
    const u = userChunk('session-start:k1', 4, '', { ts, _meta: { origin: 'session-start' } })
    const items = buildItems([u])

    expect(items).toEqual([{ kind: 'divider', id: 'session-start:k1', text: `new session · ${hhmm(ts)}`, seq: 4 }])
    const item = items[0]
    if (item.kind !== 'divider') throw new Error('expected a divider')
    expect(item.text).toMatch(/^new session · \d\d:\d\d$/)
  })

  it('renders a bare label when the marker carries no usable ts', () => {
    const items = buildItems([userChunk('session-start:k1', 4, '', { ts: 0, _meta: { origin: 'session-start' } })])

    expect(items).toHaveLength(1)
    expect(items).toEqual([{ kind: 'divider', id: 'session-start:k1', text: 'new session', seq: 4 }])
  })

  it('never becomes a user bubble', () => {
    const items = buildItems([userChunk('session-start:k1', 4, '', { _meta: { origin: 'session-start' } })])
    expect(items.some((i) => i.kind === 'user')).toBe(false)
  })

  it('renders nothing for a hidden handoff chunk while the agent turn after it still renders', () => {
    const items = buildItems([
      userChunk('h1', 1, 'Handoff: you are a fresh dispatcher session for crew 1-2, replacing the previous one', {
        _meta: { hidden: 'handoff' },
      }),
      textUpdate('a1', 2, 'back to work'),
    ])

    expect(items).toEqual([{ kind: 'assistant', id: 'a1', text: 'back to work', commentary: false, seq: 2 }])
  })
})

describe('narration turn classification', () => {
  const reply = (id: string, seq: number) => textUpdate(id, seq, 'the reply')

  /** Shapes the readers emit: `_meta.origin`/`entryId`/`parentId` on user chunks. */
  const owner = (id: string, seq: number, entryId: string) => userChunk(id, seq, 'do it', { _meta: { entryId } })
  const injected = (id: string, seq: number, origin: string, parentId: string) =>
    userChunk(id, seq, 'pasted context', { _meta: { origin, entryId: id, parentId } })
  const divider = (id: string, seq: number, origin: string) =>
    userChunk(id, seq, 'the gist', { _meta: { origin, entryId: id } })

  const cases: { name: string; updates: ChatUpdate[]; narrate: boolean | undefined }[] = [
    { name: 'owner prompt (no origin) → reply narrated', updates: [owner('u1', 1, 's1'), reply('a1', 2)], narrate: undefined },
    {
      name: 'task-notification after an owner chunk, parented outside the turn, is not narrated',
      updates: [owner('u1', 1, 's1'), injected('n1', 2, 'task-notification', 'sys1'), reply('a1', 3)],
      narrate: false,
    },
    {
      name: 'system-reminder after an owner chunk, parented outside the turn, is not narrated',
      updates: [owner('u1', 1, 's1'), injected('r1', 2, 'system-reminder', 's9'), reply('a1', 3)],
      narrate: false,
    },
    {
      name: 'window starting mid-turn: an injected chunk with no owner entry seen rides (fail open)',
      updates: [injected('r1', 1, 'system-reminder', 's1'), reply('a1', 2)],
      narrate: undefined,
    },
    {
      name: 'system-reminder childed to the owner prompt keeps the reply narrated',
      updates: [owner('u1', 1, 's1'), injected('r1', 2, 'system-reminder', 's1'), reply('a1', 3)],
      narrate: undefined,
    },
    {
      name: 'unrecognised user chunk (no origin) → reply narrated',
      updates: [userChunk('u1', 1, 'hello'), reply('a1', 2)],
      narrate: undefined,
    },
    { name: 'assistant-only stream → narrated (fail open)', updates: [reply('a1', 1)], narrate: undefined },
    {
      name: 'claude-compaction divider between owner and reply → narrated',
      updates: [owner('u1', 1, 's1'), divider('c1', 2, 'claude-compaction'), reply('a1', 3)],
      narrate: undefined,
    },
    { name: 'pi owner prompt → narrated', updates: [owner('b1', 1, 'b1'), reply('a1', 2)], narrate: undefined },
    {
      name: 'pi-custom after an owner chunk, parented to the assistant entry, is not narrated',
      updates: [owner('b1', 1, 'b1'), injected('c1', 2, 'pi-custom', 'a1'), reply('a1', 3)],
      narrate: false,
    },
    {
      name: 'pi-custom childed to the owner prompt (hookyard advisory) keeps the reply narrated',
      updates: [owner('b1', 1, 'b1'), injected('c1', 2, 'pi-custom', 'b1'), reply('a1', 3)],
      narrate: undefined,
    },
    {
      name: 'pi-custom chained to the previous injected chunk keeps the reply narrated',
      updates: [owner('b1', 1, 'b1'), injected('c1', 2, 'pi-custom', 'b1'), injected('c2', 3, 'pi-custom', 'c1'), reply('a1', 4)],
      narrate: undefined,
    },
  ]

  it.each(cases)('$name', ({ updates, narrate }) => {
    const assistants = buildItems(updates).filter((i): i is AssistantItem => i.kind === 'assistant')
    // The reply must exist and be the sole assistant item: a vanished item would
    // otherwise pass every fail-open case.
    expect(assistants.map((i) => i.id)).toEqual(['a1'])
    if (narrate === false) expect(assistants[0]).toHaveProperty('narrate', false)
    else expect(assistants[0]).not.toHaveProperty('narrate')
  })

  it('renders no item for a hidden origin chunk, which still breaks the run', () => {
    const items = buildItems([owner('u1', 1, 's1'), injected('r1', 2, 'system-reminder', 's1'), reply('a1', 3)])
    expect(items.map((i) => i.id)).toEqual(['u1', 'a1'])
    expect(items.map((i) => i.kind)).toEqual(['user', 'assistant'])
  })

  it('renders no item for a pi-custom chunk either', () => {
    const items = buildItems([owner('b1', 1, 'b1'), injected('c1', 2, 'pi-custom', 'b1')])
    expect(items.map((i) => i.id)).toEqual(['b1'])
  })

  it('a hidden origin chunk splits two assistant chunks that share a messageId', () => {
    const items = buildItems([
      owner('u1', 1, 's1'),
      textUpdate('a1', 2, 'first', { _meta: { messageId: 'm1' } }),
      injected('r1', 3, 'system-reminder', 's1'),
      textUpdate('a2', 4, 'second', { _meta: { messageId: 'm1' } }),
    ])
    expect(items.map((i) => i.id)).toEqual(['u1', 'a1', 'a2'])
    expect(items.filter((i) => i.kind === 'assistant').map((i) => i.seq)).toEqual([2, 4])
  })
})

// The readers' goldens are the source of truth for the origin strings; only item kinds and narration flags are pinned.
describe('golden transcripts', () => {
  // One ChatUpdate per line; the readers emit `seq: 0` for every line, and
  // buildItems sorts by seq, so the line index is the seq.
  const golden = (rel: string): ChatUpdate[] =>
    read(rel)
      .split('\n')
      .filter((line) => line.trim() !== '')
      .map((line, i) => ({ ...(JSON.parse(line) as ChatUpdate), seq: i }))

  it('claude: the reply to the owner is narrated, the reply to a system-reminder is not', () => {
    const items = buildItems(golden('../../../chat/testdata/claude/system_reminder.golden.jsonl'))
    // The system-reminder chunk renders nothing, and the reply after it is a
    // second assistant item.
    expect(items.map((i) => i.kind)).toEqual(['user', 'assistant', 'assistant'])
    const assistants = items.filter((i): i is AssistantItem => i.kind === 'assistant')
    expect(assistants.map((i) => i.text)).toEqual(['Looking at it.', 'Restarted the watch.'])
    expect(assistants[0]).not.toHaveProperty('narrate')
    expect(assistants[1]).toHaveProperty('narrate', false)
  })

  it('pi: the reply to the owner and to an in-turn advisory are narrated, a wake is not', () => {
    const items = buildItems(golden('../../../chat/testdata/pi/custom_message.golden.jsonl'))
    // Three custom_message chunks render nothing; the trailing one has no reply.
    expect(items.map((i) => i.kind)).toEqual(['user', 'assistant', 'assistant', 'user', 'assistant'])
    const assistants = items.filter((i): i is AssistantItem => i.kind === 'assistant')
    expect(assistants.map((i) => i.text)).toEqual(['Ran it.', 'Restarted the watch.', 'Docs updated.'])
    // Reply to the owner prompt.
    expect(assistants[0]).not.toHaveProperty('narrate')
    // Reply to a hookyard advisory parented to the assistant message: a wake.
    expect(assistants[1]).toHaveProperty('narrate', false)
    // Reply to the in-turn advisory parented to the owner entry.
    expect(assistants[2]).not.toHaveProperty('narrate')
  })
})

describe('reconcileOptimistic', () => {
  it('confirms a pending bubble matched by trimmed text after the anchor', () => {
    const pending = [{ localId: 'p1', text: '  hello  ', sentAt: 10_000, anchorTs: 5_000 }]
    const updates = [userChunk('u1', 1, 'hello', { ts: 10_500 })]
    const result = reconcileOptimistic(pending, updates, 20_000)
    expect(result).toEqual({ confirmed: ['p1'], remaining: [] })
  })

  it('does not confirm via an origin chunk with matching text', () => {
    const pending = [{ localId: 'p1', text: 'hello', sentAt: 10_000, anchorTs: 0 }]
    const updates = [userChunk('u1', 1, 'hello', { ts: 10_500, _meta: { origin: 'pi-compaction' } })]
    const result = reconcileOptimistic(pending, updates, 20_000)
    expect(result.confirmed).toEqual([])
  })

  it('never confirms via a hidden or wake origin chunk with matching text', () => {
    const pending = [{ localId: 'p1', text: 'hello', sentAt: 0, anchorTs: 0 }]
    for (const origin of ['system-reminder', 'pi-custom', 'task-notification']) {
      const updates = [userChunk('u1', 1, 'hello', { ts: 5_000, _meta: { origin } })]
      const result = reconcileOptimistic(pending, updates, 31_000)
      expect(result.confirmed, origin).toEqual([])
      expect(result.remaining[0], origin).toMatchObject({ localId: 'p1', unconfirmed: true })
    }
  })

  it('still confirms via a chunk with an unknown origin', () => {
    const pending = [{ localId: 'p1', text: 'hello', sentAt: 10_000, anchorTs: 0 }]
    const updates = [userChunk('u1', 1, 'hello', { ts: 10_500, _meta: { origin: 'something-new' } })]
    expect(reconcileOptimistic(pending, updates, 20_000).confirmed).toEqual(['p1'])
    expect(buildItems(updates)[0]).toMatchObject({ kind: 'user', text: 'hello' })
  })

  it('confirms a chunk that lands long after the send (a message queued behind a running turn)', () => {
    const pending = [{ localId: 'p1', text: 'hello', sentAt: 10_000, anchorTs: 0 }]
    const before = reconcileOptimistic(pending, [], 41_000)
    expect(before.remaining).toEqual([{ localId: 'p1', text: 'hello', sentAt: 10_000, anchorTs: 0, unconfirmed: true }])

    const updates = [userChunk('u1', 1, 'hello', { ts: 10_000 + 40 * 60_000 })]
    const result = reconcileOptimistic(pending, updates, 10_000 + 41 * 60_000)
    expect(result).toEqual({ confirmed: ['p1'], remaining: [] })
  })

  it('confirms despite client clock skew: chunk ts far before sentAt but after the anchor', () => {
    const pending = [{ localId: 'p1', text: 'hello', sentAt: 100_000, anchorTs: 80_000 }]
    const updates = [userChunk('u1', 1, 'hello', { ts: 90_000 })]
    expect(reconcileOptimistic(pending, updates, 101_000)).toEqual({ confirmed: ['p1'], remaining: [] })
  })

  it('does not confirm a chunk whose ts equals the anchor', () => {
    const pending = [{ localId: 'p1', text: 'yes', sentAt: 10_000, anchorTs: 5_000 }]
    const updates = [userChunk('u1', 1, 'yes', { ts: 5_000 })]
    expect(reconcileOptimistic(pending, updates, 11_000).confirmed).toEqual([])
  })

  it('does not confirm a chunk older than the anchor', () => {
    const pending = [{ localId: 'p1', text: 'yes', sentAt: 10_000, anchorTs: 5_000 }]
    const updates = [userChunk('u1', 1, 'yes', { ts: 4_999 })]
    expect(reconcileOptimistic(pending, updates, 11_000).confirmed).toEqual([])
  })

  it('confirms despite per-line trailing whitespace and CRLF differences', () => {
    const pending = [
      { localId: 'p1', text: 'a  \nb\t\nc', sentAt: 10_000, anchorTs: 0 },
      { localId: 'p2', text: 'x\r\ny\rz', sentAt: 10_001, anchorTs: 0 },
    ]
    const updates = [userChunk('u1', 1, 'a\nb\nc', { ts: 10_500 }), userChunk('u2', 2, 'x \ny\nz ', { ts: 10_600 })]
    expect(reconcileOptimistic(pending, updates, 11_000)).toEqual({ confirmed: ['p1', 'p2'], remaining: [] })
  })

  it('confirms a multi-line bubble against a transcript chunk with the breaks removed or intact', () => {
    const pending = [
      { localId: 'p1', text: 'one thing.\nPicking a place\n\nall set', sentAt: 10_000, anchorTs: 0 },
      { localId: 'p2', text: 'second\nmessage', sentAt: 10_001, anchorTs: 0 },
    ]
    const updates = [
      userChunk('u1', 1, 'one thing.Picking a placeall set', { ts: 10_500 }),
      userChunk('u2', 2, 'second\nmessage', { ts: 10_600 }),
    ]
    expect(reconcileOptimistic(pending, updates, 11_000)).toEqual({ confirmed: ['p1', 'p2'], remaining: [] })
  })

  it('still flags a genuinely different multi-line text unconfirmed after 30s', () => {
    const pending = [{ localId: 'p1', text: 'a\nb', sentAt: 0, anchorTs: 0 }]
    const updates = [userChunk('u1', 1, 'a\nc', { ts: 5_000 })]
    const result = reconcileOptimistic(pending, updates, 31_000)
    expect(result.confirmed).toEqual([])
    expect(result.remaining[0]).toMatchObject({ localId: 'p1', unconfirmed: true })
  })

  it('never confirms a message that is not in the transcript: unconfirmed after 30s', () => {
    const pending = [{ localId: 'p1', text: 'hello', sentAt: 0, anchorTs: 0 }]
    const updates = [userChunk('u1', 1, 'something else', { ts: 5_000 })]
    const result = reconcileOptimistic(pending, updates, 31_000)
    expect(result.confirmed).toEqual([])
    expect(result.remaining).toEqual([{ localId: 'p1', text: 'hello', sentAt: 0, anchorTs: 0, unconfirmed: true }])
  })

  it('flags a pending bubble unconfirmed once 30s have elapsed with no match', () => {
    const pending = [{ localId: 'p1', text: 'hello', sentAt: 0, anchorTs: 0 }]
    const result = reconcileOptimistic(pending, [], 30_001)
    expect(result.remaining).toEqual([{ localId: 'p1', text: 'hello', sentAt: 0, anchorTs: 0, unconfirmed: true }])
  })

  it('does not flag unconfirmed before 30s have elapsed', () => {
    const pending = [{ localId: 'p1', text: 'hello', sentAt: 0, anchorTs: 0 }]
    const result = reconcileOptimistic(pending, [], 29_000)
    expect(result.remaining).toEqual([{ localId: 'p1', text: 'hello', sentAt: 0, anchorTs: 0, unconfirmed: false }])
  })

  it('matches each chunk to at most one pending, oldest pending first', () => {
    const pending = [
      { localId: 'p1', text: 'same', sentAt: 1_000, anchorTs: 0 },
      { localId: 'p2', text: 'same', sentAt: 2_000, anchorTs: 0 },
    ]
    const updates = [userChunk('u1', 1, 'same', { ts: 1_100 })]
    const result = reconcileOptimistic(pending, updates, 3_000)
    expect(result.confirmed).toEqual(['p1'])
    expect(result.remaining.map((r) => r.localId)).toEqual(['p2'])
  })
})

describe('newestTs', () => {
  it('is 0 with no updates', () => {
    expect(newestTs([])).toBe(0)
  })

  it('is the max ts even when the last update by seq has ts 0', () => {
    const updates = [textUpdate('a', 1, 'x', { ts: 7_000 }), textUpdate('b', 2, 'y', { ts: 0 })]
    expect(newestTs(updates)).toBe(7_000)
  })

  it('is the max ts for out-of-order timestamps', () => {
    const updates = [textUpdate('a', 1, 'x', { ts: 9_000 }), textUpdate('b', 2, 'y', { ts: 3_000 })]
    expect(newestTs(updates)).toBe(9_000)
  })
})

describe('provisionalTool', () => {
  it('is null when the run is idle', () => {
    expect(provisionalTool({ state: 'idle', activity: { tool: 'Read' } }, [], 0)).toBeNull()
  })

  it('is null when running with no activity.tool', () => {
    expect(provisionalTool({ state: 'running', activity: {} }, [], 0)).toBeNull()
  })

  it('shows the running activity tool and hint when nothing has matched it yet', () => {
    const result = provisionalTool({ state: 'running', activity: { tool: 'Bash', hint: 'npm test' } }, [], 0)
    expect(result).toEqual({ tool: 'Bash', hint: 'npm test' })
  })

  it('shows while thinking too', () => {
    const result = provisionalTool({ state: 'thinking', activity: { tool: 'Read' } }, [], 0)
    expect(result).toEqual({ tool: 'Read', hint: undefined })
  })

  it('disappears once a matching tool_call arrives at or after it was shown', () => {
    const updates = [toolCall('t1', 1, { ts: 5000, _meta: { tool: 'Bash' } })]
    const result = provisionalTool({ state: 'running', activity: { tool: 'Bash' } }, updates, 4000)
    expect(result).toBeNull()
  })

  it('matches the tool name case-insensitively', () => {
    const updates = [toolCall('t1', 1, { ts: 5000, _meta: { tool: 'bash' } })]
    const result = provisionalTool({ state: 'running', activity: { tool: 'Bash' } }, updates, 4000)
    expect(result).toBeNull()
  })

  it('matches pi find against the Glob activity', () => {
    const updates = [toolCall('t1', 1, { ts: 5000, _meta: { tool: 'find' } })]
    const result = provisionalTool({ state: 'running', activity: { tool: 'Glob' } }, updates, 4000)
    expect(result).toBeNull()
  })

  it('still shows when the matching tool_call is older than shownSince', () => {
    const updates = [toolCall('t1', 1, { ts: 1000, _meta: { tool: 'Bash' } })]
    const result = provisionalTool({ state: 'running', activity: { tool: 'Bash' } }, updates, 4000)
    expect(result).toEqual({ tool: 'Bash', hint: undefined })
  })

  it('still shows when a tool_call for a different tool has arrived', () => {
    const updates = [toolCall('t1', 1, { ts: 5000, _meta: { tool: 'Read' } })]
    const result = provisionalTool({ state: 'running', activity: { tool: 'Bash' } }, updates, 4000)
    expect(result).toEqual({ tool: 'Bash', hint: undefined })
  })
})

describe('buildItems AskUserQuestion', () => {
  it('breaks the tools run: tool -> question -> tool yields three items', () => {
    const items = buildItems([
      toolCall('t1', 1, { _meta: { tool: 'Read' } }),
      toolCall('q1', 2, { _meta: { tool: 'AskUserQuestion' } }),
      toolCall('t2', 3, { _meta: { tool: 'Read' } }),
    ])
    expect(items.map((i) => i.kind)).toEqual(['tools', 'question', 'tools'])
  })

  it('folds a tool_call_update status into the question call', () => {
    const items = buildItems([
      toolCall('q1', 1, { _meta: { tool: 'AskUserQuestion' } }),
      toolCallUpdate('u1', 2, 'q1', { status: 'completed' }),
    ])
    expect(items).toHaveLength(1)
    const item = items[0]
    expect(item.kind === 'question' && item.call.status).toBe('completed')
  })
})

function queueOp(id: string, seq: number, operation: string, text?: string): ChatUpdate {
  return {
    id, seq, ts: seq * 1000, sessionUpdate: 'queue_operation', _meta: { operation },
    ...(text !== undefined && { content: [{ type: 'content' as const, content: { type: 'text' as const, text } }] }),
  }
}

describe('queue_operation', () => {
  it('buildItems ignores queue_operation rows', () => {
    expect(buildItems([queueOp('q1', 1, 'enqueue', 'hi')])).toEqual([])
  })

  it('folds FIFO: enqueue pushes, dequeue takes the oldest, popAll empties', () => {
    const q = (u: ChatUpdate[]) => queuedMessages(u).map((m) => m.text)
    const e = [queueOp('a', 1, 'enqueue', 'one'), queueOp('b', 2, 'enqueue', 'two'), queueOp('c', 3, 'enqueue', 'three')]
    expect(q(e)).toEqual(['one', 'two', 'three'])
    expect(q([...e, queueOp('d', 4, 'dequeue')])).toEqual(['two', 'three'])
    expect(q([...e, queueOp('d', 4, 'popAll')])).toEqual([])
  })

  it('remove deletes the first entry with the same normalized text; no match is a no-op', () => {
    const e = [queueOp('a', 1, 'enqueue', 'one'), queueOp('b', 2, 'enqueue', 'two  x'), queueOp('c', 3, 'enqueue', 'two x')]
    expect(queuedMessages([...e, queueOp('d', 4, 'remove', 'two\nx')]).map((m) => m.id)).toEqual(['a', 'c'])
    expect(queuedMessages([...e, queueOp('d', 4, 'remove', 'nope')]).map((m) => m.id)).toEqual(['a', 'b', 'c'])
  })
})

describe('deriveBubbles', () => {
  const opt = (over: Partial<Optimistic> = {}): Optimistic => ({
    localId: 'p1', text: 'hello', sentAt: 10_000, anchorTs: 0, epoch: 'e1', ...over,
  })
  const ctx = (over = {}) => ({ now: 11_000, epoch: 'e1', sessionEnded: false, ...over })

  it('a task-notification enqueue keeps the FIFO aligned but never shows as a bubble', () => {
    const updates = [
      queueOp('q1', 1, 'enqueue', '<task-notification>x</task-notification>'),
      queueOp('q2', 2, 'enqueue', 'hello'),
      queueOp('q3', 3, 'dequeue'),
    ]
    const { bubbles } = deriveBubbles([], updates, ctx())
    expect(bubbles.map((b) => b.text)).toEqual(['hello'])
  })

  it('pending, then unconfirmed after 30s, when nothing matches', () => {
    expect(deriveBubbles([opt()], [], ctx()).bubbles[0].state).toBe('pending')
    expect(deriveBubbles([opt()], [], ctx({ now: 50_000 })).bubbles[0].state).toBe('unconfirmed')
  })

  it('queued when an enqueue row matches', () => {
    const { bubbles } = deriveBubbles([opt()], [queueOp('q1', 1, 'enqueue', 'hello')], ctx({ now: 50_000 }))
    expect(bubbles).toMatchObject([{ localId: 'p1', queueId: 'q1', state: 'queued' }])
  })

  it('an entry only matches once, oldest bubble first; the rest stay pending', () => {
    const { bubbles } = deriveBubbles(
      [opt(), opt({ localId: 'p2', sentAt: 10_500 })],
      [queueOp('q1', 1, 'enqueue', 'hello')],
      ctx(),
    )
    expect(bubbles.map((b) => b.state)).toEqual(['queued', 'pending'])
  })

  it('undelivered when the session ended with the entry still enqueued', () => {
    const { bubbles } = deriveBubbles([opt()], [queueOp('q1', 1, 'enqueue', 'hello')], ctx({ sessionEnded: true }))
    expect(bubbles[0].state).toBe('undelivered')
  })

  it('session end alone leaves an unmatched bubble pending or unconfirmed', () => {
    expect(deriveBubbles([opt()], [], ctx({ sessionEnded: true })).bubbles[0].state).toBe('pending')
    expect(deriveBubbles([opt()], [], ctx({ sessionEnded: true, now: 50_000 })).bubbles[0].state).toBe('unconfirmed')
  })

  it('undelivered when the epoch changed since send', () => {
    expect(deriveBubbles([opt()], [], ctx({ epoch: 'e2' })).bubbles[0].state).toBe('undelivered')
    expect(deriveBubbles([opt({ epoch: '' })], [], ctx({ epoch: 'e2' })).bubbles[0].state).toBe('pending')
  })

  it('a transcript chunk confirms the bubble even after the queue entry', () => {
    const updates = [queueOp('q1', 1, 'enqueue', 'hello'), queueOp('q2', 2, 'dequeue'), userChunk('u1', 3, 'hello')]
    expect(deriveBubbles([opt()], updates, ctx())).toEqual({ confirmed: ['p1'], bubbles: [] })
  })

  it('a failed send stays failed with its reason', () => {
    const { bubbles } = deriveBubbles([opt({ status: 'failed', reason: 'HTTP 500' })], [], ctx())
    expect(bubbles).toMatchObject([{ state: 'failed', reason: 'HTTP 500' }])
  })

  it('a failed send that the transcript shows arrived is confirmed, not flagged', () => {
    const failed = opt({ status: 'failed', reason: 'timeout' })
    expect(deriveBubbles([failed], [userChunk('u1', 3, 'hello')], ctx())).toEqual({ confirmed: ['p1'], bubbles: [] })
  })

  it('a failed bubble never takes the chunk of a later live send of the same text', () => {
    const failed = opt({ localId: 'p1', status: 'failed', reason: 'timeout', sentAt: 1 })
    const live = opt({ localId: 'p2', sentAt: 2 })
    const r = deriveBubbles([failed, live], [userChunk('u1', 3, 'hello')], ctx())
    expect(r.confirmed).toEqual(['p2'])
    expect(r.bubbles).toMatchObject([{ localId: 'p1', state: 'failed' }])
  })

  it('terminal-typed queue entries render as queued, or undelivered after the session ends', () => {
    const updates = [queueOp('q1', 1, 'enqueue', 'typed there')]
    expect(deriveBubbles([], updates, ctx()).bubbles).toMatchObject([{ key: 'q1', state: 'queued' }])
    expect(deriveBubbles([], updates, ctx({ sessionEnded: true })).bubbles[0].state).toBe('undelivered')
    expect(deriveBubbles([], updates, ctx({ hiddenQueueIds: new Set(['q1']) })).bubbles).toEqual([])
  })
})

describe('shared fold fixture', () => {
  it('folds to the messages the server fold expects', () => {
    const folded = buildItems(foldFixture.updates).flatMap((i) => (i.kind === 'assistant' ? [{ seq: i.seq, text: i.text }] : []))
    expect(folded).toEqual(foldFixture.messages)
  })
})
