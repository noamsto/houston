# Spec: the super crew as one continuous conversation (#422)

## The problem, in the owner's words

> You returned an answer in the previous session, and it disappeared because you started a new
> session. Houston needs to show the super agent session as something continuous. Even if you
> restart windows in the middle, I want to be able to scroll back and see messages, maybe have
> Garage read them aloud. It should be like one long session. Restarts, compaction and so on
> should be transparent to me.

The super dispatcher (`dispatcher --super`, `docs/reference/fleet-runs.md` "Super agent
(#419)") replaces its own engine session at quiet points: `dispatcher --fresh` ends one
engine session and starts the next in the same pane, or in a new tmux window when the pane
moves. It also restarts (houston's restart route, the crash relaunch) and compacts
(autocompact). Today houston's Chat tab is bound to exactly one engine session, so a reply the
agent wrote before a handoff is unreachable from the owner's view the moment the next session
starts.

## Current mechanism (verified against the code)

- **One run, one session.** `runs.Run.Session` (`runs/run.go`) is the hub session id the hooks
  layer names for the pane; `composeLocked` falls back to the crew layer's `CrewSession`
  (`runs/registry.go`). `run` → session is the only mapping the chat routes use.
- **Chat is per hub session.** `hub/chat.go` keys `chatState` (reader, transcript path, ring,
  epoch, subscribers) by hub session id; `chatState.epoch` = `chatEpoch(sessionID, path,
  headHash, gen)`, `increment seq` = the update's ordinal in that transcript. `seq` numbering and
  the epoch are per session, by construction.
- **Routes.** `server/runs_chat.go` `chatRun` resolves the run and requires `run.Session`;
  `handleRunChat` (`GET /api/runs/{id}/chat?before=&limit=`), `handleRunChatStream`
  (`/chat/stream?after=<epoch>.<seq>`, resets on epoch mismatch, on a page the ring can't serve,
  and every 2 s when the run's `Session` changes or the source the run re-resolves to names a
  different epoch than the cursor's), `handleRunChatTool`
  (`/chat/tool/{callId}`). `server/speech.go` `handleRunChatSpeech`
  (`/chat/speech?epoch=&seq=&part=`) maps a message's first-chunk `(epoch, seq)` back to text via
  two `ChatPage` windows around `seq`. All of them go through `s.chat` (`chatSource` interface,
  `s.chat = s.hub`).
- **A handoff is a new session with a fixed opening turn.** `dispatcher --fresh` writes one
  prompt whose first words are exactly
  `Handoff: you are a fresh dispatcher session for crew <crew id>` (`dispatcher` launcher,
  `_handoff_prompt`), both for the normal handoff and for the crash relaunch ("ended without a
  handoff"). The crew id in it is the crew's own id, stable across handoffs of one crew.
  The crew's *first* session (the initial `dispatcher --super` launch) opens with a different
  prompt that names no crew id.
- **Compaction is not a new session.** Claude writes the summary into the same transcript
  (`isCompactSummary` → `_meta.origin` `claude-compaction`), pi writes a `compaction` entry
  (`pi-compaction`); both already render as dividers (`ui/src/fleet/chatModel.ts`,
  `DIVIDER_LABELS`). Nothing is needed for compaction beyond it staying in one chain.
- **The super run is keyed by pane** (`runs/registry.go` `idFor`: `pane-<id>`), with `crew.super`
  and `crew.name` (the crew id) coming from the crew layer's pid-verified discovery
  (`runs/crewsuper.go`). A pane move creates a new run id; the crew id is the same.
- **The transcript directory** of the current session is the hub's `Session.transcriptPath`
  parent: claude `~/.claude/projects/<munged-cwd>/<uuid>.jsonl`, pi the prepared agent dir's
  `sessions/<cwd-key>/<ts>_<id>.jsonl`. Both engines' readers are `chat.For(agent)`.

## Chain source: decision

**Chosen: scan the current session's transcript directory for sessions whose first user turn
opens with the handoff prompt for this crew id, ordered by that turn's time, plus the current
session.** Verified on this host for the live super crew `1796128187-2191556`: 32 of the 37
transcripts in `~/.claude/projects/-home-noams-git-noamsto/` open with that exact string (spanning
2026-12-01 → today, including today's previous session), and no transcript of another crew
matches it. The whole directory decodes in 1.7 s (178 MB → 22 428 chat updates), so a one-time
count per file is affordable and a size/mtime cache keeps later scans to `stat`s.

Why not the alternatives named in the task:

- **Crew bus rows.** `dispatch`/`resume` rows carry `engine_session` per *branch*
  (`runs/crewidentity.go`), i.e. for workers. The super dispatcher's own engine session is not
  written to the bus (no branch), so the bus cannot name the chain.
- **Handoff files under the crew store.** `<crew state dir>/handoff/<crew>.session` holds only the
  newest session (`<engine> <uuid>`), rewritten at every handoff — no history, so it cannot
  stitch either.

The scan is a deterministic signal (the prompt's fixed opening + the crew id), not a heuristic
over message content, as item 3 asks. Consequences, stated as residuals below: the crew's
*initial* launch session (different prompt, no crew id) is not in the chain, and a session whose
cwd changed to another project directory is not found.

## Mechanism: a thread composed in the server, one global seq axis

The UI, the hub ring and the SSE protocol all speak one monotone `seq` per epoch. Keep that
invariant and let the server compose the chain behind it, so paging (`before`), the live stream
(`after`), scroll-back, optimistic reconciliation and narration keep working unchanged.

1. **Segments.** For a super run (`run.Crew.Super && run.Crew.Name != "" && run.Session != ""`)
   the server builds an ordered list of segments: every chain transcript older than the current
   session's file, ascending by start time, then the current session (the live segment). Each
   segment carries `path`, `sessionID` (the file's identity), `count` (number of chat updates) and
   `startTS` (ms of its first user turn). A segment whose `startTS` cannot be parsed (`0`) sorts
   **last**, never first: 0 is no time, not the oldest time, and the front of the chain is where
   the conversation starts.
1a. **Where the path and the live segment's classification come from.** `chatSource` gains one
   accessor, `ChatPath(sessionID) (string, error)`, implemented by the hub from
   `Session.transcriptPath` (`hub/chat.go` already owns it; nothing else in the hub changes). The
   reader is `chat.For(run.Agent)` — the same dir implies the same engine. The live file's first
   user turn and `startTS` come from the same one-pass classification as an older file, cached by
   **`(path, hub epoch)`**, never by size/mtime: a live transcript grows on every append, but its
   first user turn cannot change while that session lives, and a hub epoch bump is exactly the
   case (rewrite, truncation, restart) where it can. So one full read of the live file per session
   lifetime, plus the mutex that guards the cache — no read of it per poll. The cache keeps that
   first turn's **reader identity** (`offset:n`, stable across appends because it is minted from
   byte 0) as well as `startTS` and the matched crew, so the hub's update for that same turn can be
   flagged hidden; the cached text is a short prefix and is never logged. A *negative* result (no
   user turn in the file yet — a brand-new session whose head holds only bookkeeping lines, a case
   the `(path, epoch)` key would otherwise latch forever) is not cached: it is recomputed on the
   next request until it turns positive, then kept.
   `count` for the live segment never comes from the file: it is the hub's `total`. A live session
   with no complete line yet classifies to `startTS = 0, hidden = ""`: the marker renders without a
   time.
1b. **What matches.** The rule is an exact prefix `Handoff: you are a fresh dispatcher session for
   crew <crew id>`, and the character after it must be absent or not word-ish (`!letter, !digit,
   !'_', !'-'`, so `,` in the real prompt): crew ids are `<unix>-<suffix>`, so one id can be a
   prefix of another and a bare `HasPrefix` would stitch two crews together. No fuzzy matching on
   transcript content.
2. **Global seq.** Segment *i* (1-based) occupies a contiguous global range. A boundary marker
   sits before every segment after the first:
   - `prefix_1 = 0`; `prefix_i = prefix_{i-1} + count_{i-1} + 1` for *i ≥ 2*;
   - the marker for segment *i* is at global `seq = prefix_i`; the segment's own updates are
     `prefix_i+1 … prefix_i+count_i`;
   - `total = prefix_n + count_n`.
   Appending a segment (a handoff) or a live update never moves an existing global seq; only an
   older segment's file changing does, and that also changes the epoch (below), so a client never
   reads two different things at one seq.
3. **Epoch.** `threadEpoch = sha256(chain identity)` where the chain identity is
   `("thread-v1", each older segment's path+size+mtime)` plus the live hub epoch. Live appends do
   not change it (the live segment contributes its hub epoch, not its size); a handoff appends a
   segment and bumps it; a rewritten/truncated live transcript bumps it through the hub epoch.
   An epoch bump is exactly today's `reset` path: the client reloads the newest page.
4. **Boundary marker update.** A `user_message_chunk` with `_meta.origin = "session-start"`, its
   `ts` = that segment's start time, `id` = `session-start:<segment key>` and empty text. The UI
   renders it as the existing quiet one-line divider, labelled `new session · HH:MM` (just
   `new session` when the marker's `ts` is 0, i.e. unparseable).
5. **Hidden handoff turn.** An update is marked hidden when it is the first user turn of its
   segment and its text starts with the handoff opening. It is emitted with
   `_meta.hidden = "handoff"` (not dropped) so the seq arithmetic stays exact and reader
   chunking-independence is preserved. **The skip is display-only**: `buildItems` omits hidden
   updates, and nothing else in the UI model treats them as absent — `deriveBubbles`/optimistic
   reconciliation still runs over the raw list, and the handoff chunk is excluded there by the
   divider-`origin` rule it already applies, not by `hidden`.
5a. **Cursorless starts.** `chatStart` (`server/chatStart`, `server/runs_chat.go`) currently asks
   `s.chat` — the process-wide hub source — so it must change by **signature only**: it takes the
   run's resolved `chatSource` and keeps its algorithm (`ChatSince(epoch, 0)`, else the newest page
   and its oldest seq minus one). Otherwise a cursorless super-run stream would get the hub's epoch
   and every first pull would mismatch-and-reset. With the source wired, the thread gives
   `after == 0` — the only meaning of a cursorless cursor — its own answer: the **live segment's
   whole held region**, i.e. its marker (when the chain has more than one segment) plus the ring's
   updates from its oldest held seq. It never serves the older segments (a page holds those;
   replaying 22 428 updates into one batch is not a catch-up). The same rule covers a trimmed live
   ring (more than 500 updates): the answer is the ring's oldest held seq, exactly what `ChatSince`
   can serve, instead of a page end that might sit below the marker. Every non-zero `after` below
   the marker is not-ok (step 8). The shipped client always sends `after=<epoch>.<seq>`
   (`ui/src/api/chat.ts` `chatStreamURL`), so this path only serves other callers — but it is pinned
   by an acceptance test, not left to that argument.
6. **IDs never collide across segments.** Readers mint ids from the byte offset
   (`offset:n`), which repeats across files. Every emitted update's `id` is namespaced
   `<segmentKey>:<id>`; `_meta.messageId` and `toolCallId` stay untouched (engine-global ids).
   Every `Seq` is rewritten to the global axis, and every `_meta` map is copied before adding a
   key (the hub's ring shares it).
7. **Reads.** The live segment is served by the existing hub (`ChatPage`/`ChatSince`), so the ring,
   its tick and its subscribers are untouched. Older segments are immutable files, re-read with
   `chat.Reader.Read` for the page that needs them (`≤ 100` updates, the hub's own precedent for
   pages older than its ring); a per-file `(size, mtime) → count/startTS` cache bounds the scan and
   the counts, and it holds the negative classification of a file with no first user turn yet as
   well as the positive one — so a file that gains its prompt later is re-decoded when it grows and
   never latches. A separate first-line-head cache answers only a *positive* classification of a
   file whose head names another crew, so a neighbour session still growing beside the chain with
   an unchanged first line is not re-decoded. `count` for an older segment is computed once per
   file version, in a *single* pass that also classifies its first user turn.
8. **The chatSource methods** for a thread: `ChatPage` walks segments backwards to fill the page
   and computes `More` on the global axis (the page's oldest seq is not 1), never inheriting it
   from the hub page, which reports `ups[0].Seq > 1` for the live segment alone;
   `ChatSince` first compares the caller's cursor epoch with the **thread** epoch and answers
   not-ok on any mismatch (never handing the hub's own epoch back, which is what a stale
   pre-handoff cursor would otherwise sail past), then serves `after == 0` per step 5a and any
   `after` at or above the live marker (below it not-ok, which the route turns into `reset` and
   the client's reload — the same contract the ring already has); `ChatEpoch` returns the thread
   epoch; `ChatSubscribe` delegates to the live segment's hub session (older segments never
   change); `ChatTool` tries the live segment, then each older segment's `Reader.Tool`, so a tool
   detail in a past session still opens; `ChatPath` delegates to the hub. A local `before` of 0 is
   never passed down to the hub (it means "the newest page" there, not "the start of this
   segment"): a page sub-range that lands on the live segment's marker only, or on nothing, is
   answered by the thread itself. **A page is stamped with the epoch it was built under**: the
   thread re-reads the chain identity after assembling a page and, if it moved (an older file
   changed under the read), returns the newest page for the *new* epoch instead of a page whose
   numbering no longer matches its epoch — the guard `hub.ChatPage` already keeps for a restarted
   stream. The 2 s stream tick re-resolves the run's source and compares **that source's** epoch
   with the cursor's, resetting on a mismatch or an error: the one comparison covers a new session,
   a super thread appearing (hub → thread, when the handoff prompt lands) or going away (thread →
   hub), and a chain move inside the thread. It is not a `Session`-and-thread-epoch comparison and
   there is no separate chain-moved probe — the freshly resolved epoch already names all three.
9. **Speech.** `handleRunChatSpeech` uses the thread source for a super run, so
   `foldAssistantMessage` runs over the global axis and a message from an earlier session can be
   read aloud. Nothing else in `speech/` changes.
10. **Wiring.** `chatRun` (and the speech handler) pick the source: thread for a super run with a
    chain of ≥ 2 segments, else `s.chat` with `run.Session` exactly as today. Any chain failure
    (no hub path, unreadable directory, one segment only) degrades to today's behavior with no
    error shown to the owner. The composer and `/input` are untouched: sends still target the
    run's live pane.

## Contract map (shared contract change)

| stage | symbol / file | disposition |
| --- | --- | --- |
| producers | `chat/claude.go`, `chat/pi.go` `Reader.Read` | unchanged; the thread only re-sequences their output |
| transform | `hub/chat.go` `chatState` (ring, gen, epoch, subs) | unchanged; the thread reads the live segment through it |
| transform | new `server/chat_thread.go`, `server/chat_chain.go` | new: global seq, markers, hidden flag, id namespacing, chain scan + cache |
| validator | `server/runs_chat.go` `parseChatCursor` | unchanged (cursor shape is `<epoch>.<seq>`) |
| validator | `server/runs_chat.go` `chatStart` | changed by signature only: it takes the run's resolved `chatSource` instead of reading `s.chat`, so a cursorless super-run stream asks the thread |
| consumer | `GET /api/runs/{id}/chat` | changed for super runs: global pages; identical shape |
| consumer | `GET /api/runs/{id}/chat/stream` | changed for super runs: the 2 s check re-resolves the run's source every tick and compares that source's epoch with the cursor's (mismatch or error → `reset`), which covers a new session, a thread appearing or going away and a chain move; `reset` semantics kept |
| consumer | `GET /api/runs/{id}/chat/tool/{callId}` | changed for super runs: searches the whole chain |
| consumer | `GET /api/runs/{id}/chat/speech` | changed for super runs: the thread source; `epoch` is the thread epoch |
| consumer | `POST /api/runs/{id}/answer`, `runs_answer.go` `ChatTool` | unchanged, deliberately: a pending question is on the live pane/session |
| seam | `server/runs_chat.go` `chatSource` interface, `server/runs_chat_test.go` `fakeChat` | changed: one new method (`ChatPath`), the fake implements it; every other method keeps its shape |
| seam | `hub/chat.go` | changed by one accessor only (the transcript path for a hub session); ring, epoch, tick and subscribers untouched |
| consumer | `ui/src/api/chat.ts`, `ui/src/hooks/useRunChat.ts` | unchanged: one epoch, one monotone seq; `ChatMeta` gains one optional typed `hidden?: string` beside its existing index signature (polish, not required) |
| consumer | `ui/src/fleet/chatModel.ts` (`buildItems`) | changed: `session-start` divider label, skip `_meta.hidden`, the divider's time folded into `DividerItem.text` (no `ts` field is added: `ChatTab.tsx` renders `item.text`) |
| consumer | `ui/src/fleet/ChatTab.tsx` | unchanged: the divider component already renders a one-line marker and the "Show earlier" button already drives scroll-back |
| consumer | `ui/src/hooks/useNarration.ts`, `useVoiceTalk.tsx` | unchanged: they key on `(epoch, item id, seq)` |
| consumer | peer forwarding (`server.go` `peerOr`), `localOnlyRun` for speech | unchanged: a peer host composes its own thread |
| failure paths | 404 `no chat`, 404 `no such tool call`, 409 `chat restarted`, 503 no registry | unchanged in shape |

Empty/missing/malformed edges to cover: no chain (1 segment) → today's behavior, page, stream and
`404 no chat` included, and pinned by a test; a chain file that fails to parse → that segment is
dropped, not an error; a chain scan on a missing directory → no thread; a live session with zero
updates → the newest page is the marker plus the previous segment's tail; a page sub-range that
ends on the marker, or falls inside it alone → answered by the thread (never a local `before` of 0
to the hub); a non-zero cursor below the live marker, or under any other epoch → not-ok → `reset`;
the same file reachable twice → deduped; a live segment whose classification is not yet positive
(just started) → recomputed on the next request, never latched, while an older file's negative is
kept on its version and re-decoded as soon as it grows.

## Requirements

In scope (item 1, 2, 3; item 4 cut as "skip if it adds risk"):

- One Chat thread per super crew id that stitches the successive engine-session transcripts (claude
  and pi) in time order; scrollback reaches earlier sessions; the composer targets the live pane; a
  restart in a new tmux window keeps serving the same thread content.
- Earlier-session messages are ordinary chat messages: same bubbles, tool rows, and a working Play
  button (narration).
- A quiet `new session` divider with the time at each boundary, and the handoff prompt turn hidden.
- Bounded cost: no full re-read of old transcripts on each poll (size/mtime cached counts); old
  pages read on demand; measured 1.7 s / 178 MB for this crew's whole history, once. A full scroll
  through 22 428 updates costs ~224 one-file decodes — the hub's own precedent for pages past its
  ring, and the task allows paging older sessions on scroll. A 2 s tick per open stream re-resolves
  the run's source, and the source decides what the tick costs: a *super* run pays one `os.ReadDir`
  of the live session's transcript directory, one `stat` and a canonical-path resolution per
  `*.jsonl` in it, a first-line hash for every file the version cache does not answer, and (once a
  thread builds) one hub page for the live segment's count — every tick, even while the plain hub
  is what answers, because the scan is what decides that; a non-super run pays a mode check and
  nothing else.

**Files this branch may touch** (and nothing else): `server/chat_chain.go`,
`server/chat_thread.go`, `server/runs_chat.go`, `server/speech.go`, `hub/chat.go` (the accessor),
`server/*_test.go` for those, `ui/src/api/chat.ts`, `ui/src/fleet/chatModel.ts`,
`ui/src/fleet/chatModel.test.ts`, `ui/src/fleet/ChatTab.test.tsx` (one appended test),
`docs/reference/chat.md`. The concurrent workers own `ui/src/fleet/ChatTab.tsx` + `chatMarkdown*`
+ the block CSS (#445), `speech/clock.go`/`speakable.go` (#446) and the voice/dictation path
(#447): this branch does not touch those files, mints no clock formatter of its own, and expects
one rebase on them. The divider's time is formatted from the marker's own `ts` in `chatModel.ts`
(the same `HH:MM` shape `CrewFeedList.tsx`'s private `clock()` already builds); reusing that helper
means editing `CrewFeedList.tsx`, which #445 owns, so the duplication is deliberate in this branch
and the shared helper is adopted once #445 and #446 have landed theirs.

Out of scope: the handoff note behind an expander (item 4); any dispatcher protocol change; any
signature/`crew` CLI change; the same stitching for non-super (repo) dispatchers — the mechanism is
gated on `crew.super`, and widening it later is a one-line predicate.

## Residuals (stated, not fixed)

- The crew's initial launch session is not in the chain: its first prompt is the engine's own
  launch prompt (for claude/pi the protocol rides `--append-system-prompt-file`, so the first user
  turn may not even exist), which names no crew id, and `handoff/<crew>.session` keeps only the
  newest session. So the thread starts at the first handoff — the incident's shape is fixed for
  every handoff after the first, not for a crew's very first conversation. Making the launch prompt
  carry the crew id is a dispatcher change, out of scope here (task: "a dispatcher protocol change
  is out of scope").
- A handoff whose new session runs in another project directory starts a chain that misses the
  earlier directory's sessions.
- `seq` is assigned from the oldest segment, so the first Chat open of a houston process reads
  every chain transcript once (~1.7 s for 178 MB here), and again after every houston restart;
  later opens are `stat`-cheap.
- An optimistic bubble whose `epoch` was recorded before a handoff can be flagged "not delivered —
  the session ended first" — true, the session did end, though the composer's target is live.
- A pane move mints a new run id (`pane-<id>`), so the tab the owner had open on the old run reports
  it gone (`RunDetail.tsx`) even though the crew — and so the thread content on the new run — is
  unchanged. Opening the new pane's card shows the same continuous thread; the window does not
  follow the pane.
- Past `AskUserQuestion` calls in an earlier session render as completed question cards, i.e.
  read-only: `/answer` and `runs_answer.go`'s `ChatTool` stay pinned to the live session and pane on
  purpose, and a stale card cannot type into the new session (it fails closed).
- pi's chain is proven by a hand-written pi transcript fixture, not by a live host sample: this host
  has no pi dispatcher history (`~/.pi/dispatcher-worker/sessions` holds none; the owner routes
  dispatchers to another engine). A super run whose chain degrades to the plain hub logs once at
  **`Info`, counts only** (`super chat chain`, `run`, `crew`, `segments`, `matched`, `err` — the
  empty string when there is no error) — one line per run id per houston process, and no transcript
  text — so drift in either engine's prompt or directory shape is observable at the default log
  level rather than silent. Three cases stay distinct: the live transcript has no first user turn yet
  — the window between a handoff's bookkeeping lines and its prompt landing, where chat serves the
  plain hub — is **not logged at all**, whatever older segments the chain already holds, and it
  spends none of the once-per-run guard (it is not a degradation; the next request builds the
  thread); a live transcript the reader cannot read at all is a real failure and is logged once with
  that error in `err`; and a chain that cannot be scanned at all — no chat reader for the run's
  agent, or a transcript directory that cannot be listed — is logged once with `segments=0
  matched=0` and, for the listing failure, the error in `err`. When the scan did run, `segments` and
  `matched` describe the chain it found: the older segments plus one (`segments`) and the older ones
  alone (`matched`).
- Nodes: a chain file that changes after its session ended (rewritten by the engine) renumbers the
  global axis and bumps the epoch once; the client reloads once.
- A thread page's tool rows resolve through the chain; `/chat/tool` for an id that exists in two
  sessions resolves newest-first (engine ids are globally unique in practice).

## Acceptance

- Go test: a super run whose crew has two hand-written transcripts (one from an older pane, one the
  live session) → `GET /chat` returns updates from both in order, boundary marker between them,
  handoff prompt hidden, `more` and the `before` page reach the older session, `/chat/stream`
  catches up and resets as the contract says, `/chat/tool` finds a call in the older session, and
  the run's tmux ref still names the live pane (the composer's target).
- Go test (narration, `server/speech_test.go`'s fake upstream): each page's `epoch` is the thread
  epoch, and `GET /chat/speech?epoch=<thread epoch>&seq=<first chunk of an assistant message in the
  older segment>` answers 200 `audio/wav` synthesized from exactly that message's text; a later
  chunk of the same message 404s; a stale (pre-handoff) epoch 409s `chat restarted`.
- Go test (degradation): a super run whose directory holds no second matching transcript serves
  exactly the hub's page and stream, and a super run whose `Session` names no hub session still
  answers 404 `no chat`.
- Go test (cursorless stream): a cursorless `GET /chat/stream` on a super run answers `id:
  <thread epoch>.N` with `updates` (never `reset`), starting at the live segment's oldest held seq
  and never handing the hub a local `before` of 0; a >500-update live ring behaves the same way.
- pi chain: a hand-written pi session fixture (its `session`/`message` entry shape) whose first user
  turn is the handoff prompt is matched by the same scan, with its count and start time as expected.
- UI test (rendered, in `ChatTab.test.tsx` beside the existing "Show earlier" case): with a page
  holding the live session's messages and an `earlier` page holding the previous session's, the
  earlier message is absent until "Show earlier" is clicked, then appears before the `new session`
  marker and the live message in DOM order; a hidden handoff update renders nothing; `chatModel`
  unit cases pin the marker label, the divider time and the hidden skip.
- `docs/reference/chat.md` documents the thread, the chain source and the divider.
- Every CI command in the task's `## Acceptance` passes.
