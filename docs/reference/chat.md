# Chat and answering from Chat

Read when changing the Chat tab, `chat/` readers, chat routes, or the answer/permission-prompt executor.

Moved verbatim from the root `CLAUDE.md`; section headings are unchanged.

## Chat

A run's Chat tab renders the agent's own session transcript as a
conversation; for a super crew that is the stitched thread of its handoff
sessions — see "The super crew's thread". Design and measured per-engine mapping:
`docs/superpowers/specs/2026-09-27-mobile-chat-and-dispatcher-home.md`
(slice 1); what was built: `docs/superpowers/plans/2026-09-27-chat-tab-slice-1.md`.

- **`chat/` is standalone**: it imports only the standard library
  (`chat/boundary_test.go` fails otherwise) so it can move to its own module.
  It speaks ACP `session/update` shapes (`chat.Update`: `user_message_chunk`,
  `agent_message_chunk`, `tool_call`, `tool_call_update`) plus `id`/`seq`/`ts`.
  `chat.For(agent)` picks the reader; claude-code (`"claude"`,
  `"claude-code"`) and `"pi"` have one, so codex and cursor have no Chat tab yet.
  `chat.ToolTitle` mirrors `hook.ToolHint`; `hub/chat_title_test.go` pins them.
- **Claude compaction**: a `type:"user"` record with `isCompactSummary` becomes
  a `user_message_chunk` with `_meta.origin` `claude-compaction` and the
  summary as content (a collapsed "context compacted" divider that expands
  on demand), never a human chunk.
- **pi mapping** (`chat/pi.go`): `type:"message"` entries count, with
  roles user/assistant/toolResult; `system` and other roles, and other
  non-message entries (`session`, `session_info`, `model_change`,
  `thinking_level_change`), are dropped. `branch_summary` and `compaction`
  entries become a `user_message_chunk` with `_meta.origin` `pi-branch` /
  `pi-compaction` and the summary as content (a `/tree` switch without a
  summary writes no entry, so no divider). Assistant text →
  `agent_message_chunk` with `_meta.messageId` = the entry id, thinking
  blocks dropped, `toolCall` → `tool_call`; a `toolResult`
  pairs by `toolCallId` (`isError` → failed). `Tool()` builds an edit diff from
  the arguments' `edits[]`; `write` gets none. An `aborted`/`error` assistant
  message's tool calls are emitted `failed` (pi never runs them) and an
  `error` message's `errorMessage` becomes an `Error: …` agent chunk.
- **Readers must be chunking-independent**: reading a file in one call or in
  any number of incremental calls yields the same updates. They consume only
  complete lines, never replace an emitted update, and keep no per-file state
  (safe for concurrent use). That is what makes `seq` = the update's ordinal
  from byte 0: the hub ring (`hub/chat.go`, 500 per session) and a scroll-back
  re-read of the file land on the same seqs, across houston restarts too.
  The ring is built lazily: a session has none until its first chat page,
  stream, epoch or subscribe call, which reads the transcript into it (the
  tool route reads the file directly and builds nothing); from then on the
  hub's 2 s tick maintains it. A late-built ring is identical to
  one built at start, so seqs and epochs are unaffected.
- **Epoch**: every cursor is `<epoch>.<seq>`, epoch = a hash of (session id,
  transcript path, hash of the file's first line, ring generation); the raw
  session id never reaches the wire. The generation bumps when the reader
  reports a reset (the file shrank, or the bytes before the cursor changed —
  `chat.Cursor.Pending` fingerprints them) or the path changes; it restarts at
  0 with houston, which is why the file identity is in the hash. A brand-new
  session whose file has no complete line yet resets once when its first line
  lands. A new session in the same pane is a new run `Session`, hence a new
  epoch.
- **`_meta` keys**: `messageId` (on text chunks and tool calls), `tool` (tool
  name — `title` is the human hint), `origin` on user chunks in two classes:
  `task-notification`, `claude-compaction`, `pi-compaction`, `pi-branch` and
  `session-start` (a super crew's boundary divider) render as a divider, while
  `system-reminder` and `pi-custom` are the harness-injected origins that render
  no item at all (they still break an assistant/tool run, so a mid-turn reminder
  splits one reply into two bubbles), `subagent` (on the Agent/Task call's
  update), `hidden` (`handoff`, on a super crew segment's opening handoff turn:
  display-only, the seq stays exact and `buildItems` skips it — see "The super
  crew's thread"). `entryId` is the raw transcript
  entry id of the record a user chunk came from (absent when the reader does
  not know it) and `parentId` is the entry id of the record an injected chunk
  was appended to; every user chunk's `entryId` is parentable, only an
  origin-less chunk starts a new turn, and an injected chunk whose `parentId` is
  one of those ids continues that turn instead of starting one. The fold
  classifies over the loaded window of updates, so in a window that starts
  mid-turn (Chat opened or reconnected inside a long turn) an injected chunk
  with nothing to parent to continues the turn — that reply is narrated rather
  than silenced. The claude reader
  never sets `phase`: the UI treats a text chunk as commentary when
  `_meta.phase == "commentary"` or a later `tool_call` shares its `messageId`.
  Tool input and output never ride the stream; the tool route serves them.
- **Run → session**: `runs.Run.Session` (`json:"-"`) is set by the hooks layer.
  `caps.chat` is true when the key's hooks layer names a Session whose agent
  has a reader, or its crew layer names one (`engine_session`, see "Project and role") for an engine with a reader (`deriveCaps`); the UI offers the tab from it (no probe), and it
  is the default tab when the route names none (`#/fleet/<id>`), except on a joined dispatcher in dispatcher mode, whose default is the Crew tab (see "Navigation").
- **Routes** (`server/runs_chat.go`, behind the `/api/` auth gate; none touches
  tmux): `GET /api/runs/{id}/chat?before=<seq>&limit=<≤100>` →
  `{epoch, updates, more}`; `GET /api/runs/{id}/chat/stream?after=<epoch>.<seq>`
  → SSE `updates` batches with `id: <epoch>.<last seq>` (`Last-Event-ID` wins
  over `after`, so a native EventSource reconnect resumes with no gap), `reset`
  then EOF on an epoch mismatch, a cursor the ring can't serve, the run's
  Session changing, the freshly resolved source's epoch differing from the
  cursor's (both re-checked every 2 s by `handleRunChatStream`'s check tick), including a
  super crew's chain moving (an older transcript rewritten — an error resolving
  the source resets too, fail-closed), or the session going away; the first pull after every connect always sends an `updates` event, `[]` when nothing is missed, so the UI can tell the catch-up batch from live ticks (only the newest update of the catch-up is marked live and animates, `useRunChat`); an idle
  stream gets a named `ping` event every 25 s (see "Stream liveness");
  `GET /api/runs/{id}/chat/tool/{callId}` → name/input/output/diff, each of
  output/oldText/newText capped at 16 KiB (`truncated`), an input over 16 KiB
  omitted rather than cut (`inputOmitted`, since a cut would no longer be
  JSON); a
  failed call carries its error output and no diff. Ladder: 503 no registry ·
  404 `no such run` · 404 `no chat`.
- **Real-transcript check**: `HOUSTON_SAMPLES=<dir> go test -tags samples ./chat/`
  replays `<dir>/claude-code/*.jsonl` and `<dir>/pi/*.jsonl` and logs counts
  only; it skips when unset. Never commit transcript content — fixtures under `chat/testdata/` are
  hand-written. `go run -tags tools ./cmd/sessionlog <file>` prints a file as
  ACP JSONL for eyeballing.

### The super crew's thread

Design, mechanism and residuals: `docs/superpowers/specs/2026-12-11-super-chat-thread.md`. The super
dispatcher (`crew.super`, `crew.name` = the crew's id) replaces its own engine session at
quiet points — `dispatcher --fresh`, the crash relaunch — so one crew's conversation is spread over
several transcripts. Chat stitches them into one thread: scrollback reaches earlier sessions and
narration reads them, while the composer still types into the live pane.

- **The thread**: a super run (`run.Crew.Super && run.Crew.Name != "" && run.Session != ""`) is
  served by a composite `chatSource` (`server/chat_thread.go`) instead of the hub alone. It keeps
  the one monotone `seq` axis and one epoch the routes, the SSE stream and the UI already speak, so
  paging, streaming, scroll-back, optimistic reconciliation and narration are unchanged; the live
  segment is still served by the hub ring (`ChatSubscribe`, the tick and its subscribers are
  untouched), so `/input` still targets the run's own live pane.
- **Chain source** (`server/chat_chain.go`): scan the live session's transcript directory (the
  parent of the hub's `Session.transcriptPath`) for `*.jsonl` files whose **first user turn** opens
  with the launcher's fixed handoff prompt `Handoff: you are a fresh dispatcher session for crew
  <id>`; the id runs to the next non-word rune (`!letter, !digit, !'_', !'-'`), so crew `1-2` never
  matches `1-20`. Segments are ordered by that turn's time, ascending, and a segment whose time
  cannot be parsed (`startTS == 0`) sorts **last** — a missing time is never treated as the oldest
  (`scanChainEpoch`'s sort); the live file is never one of them (it is the live segment) and a
  file listed twice is deduped by its resolved path.
- **Why the scan, not the bus or the store**: crew bus `dispatch`/`resume` rows carry
  `engine_session` per *branch* (`runs/crewjoin.go`), i.e. for workers — the super dispatcher's own
  session has no branch, so the bus never names the chain. `<crew state dir>/handoff/<crew>.session`
  holds only the newest session (`<engine> <uuid>`, rewritten at every handoff) — no history. The
  prompt's fixed opening plus the crew id is a deterministic signal, not a guess at content.
- **Numbering**: `prefix_1 = 0`, `prefix_i = prefix_{i-1} + count_{i-1} + 1`, and segment *i*'s own
  updates take `prefix_i+1 … prefix_i+count_i`; `prefix_i` is the marker's seq for every segment
  after the first, and the first segment has none. Appending a
  live update or a whole handoff segment never moves an existing seq. An older segment is an
  immutable file, re-read for the page that needs it (≤ 100 updates); the live segment's count is
  the hub's newest seq (`liveChatTotal`), never the file.
- **Epoch**: `chainEpoch` (`thread-v1`, each older segment's canonical path + size + mtime, then the
  live hub epoch, 12 hex). A live append never moves it; a handoff appends a segment and bumps it,
  and a rewritten or truncated live transcript bumps it through the hub epoch — an epoch bump is
  exactly today's `reset`.
- **`ChatSince`**: compares the cursor's epoch with the **thread's** first, never the hub's (a stale
  pre-handoff cursor would sail past that one). `after == 0` — the only cursorless cursor — gets the
  live segment's whole held region: its marker plus what the ring can still serve from its oldest
  held seq (`liveHeld`), never the older segments, which are a page's job. A non-zero `after` below
  the live marker is not-ok → `reset`.
- **`ChatPath`**: the one new hub accessor (`hub/chat.go`) — a hub session's transcript path (the
  file), whose parent (`filepath.Dir`) is the directory the chain scans; a session with no transcript
  is an error, not `("", nil)`.
  `chatStart` (`server/runs_chat.go`) now takes the run's **source** rather than reading the
  process-wide `s.chat`, so a cursorless super-run stream asks the thread.
- **Boundary marker**: a `user_message_chunk` with empty text, `_meta.origin` `session-start`, `ts` =
  that segment's first user turn time, `id` `session-start:<segment key>`. The UI's `DIVIDER_LABELS`
  renders it as the quiet `new session · HH:MM` divider, or a bare `new session` when `ts` is 0 (an
  unparseable time, so no fabricated clock is shown) (`buildItems`' divider branch; the time from
  `clock()`, the local clock like `CrewFeedList.tsx`).
- **Hidden handoff turn**: a segment's first user turn is emitted with `_meta.hidden` `handoff` when
  it names this crew — **display-only**: `buildItems` skips it, the seq stays exact, and nothing
  else in the UI model treats it as absent (bubbles and reconciliation run over the raw list).
- **Namespaced ids**: every id is `<segment key>:<reader id>`, because a reader mints ids from the
  transcript's byte offset and those repeat across files. `segmentKey` is the first 8 hex of the
  path's hash, stable across rebuilds; `_meta.messageId` and `toolCallId` stay untouched.
- **Routes**: unchanged in shape — `/chat`, `/chat/stream`, `/chat/tool/{callId}` and `/chat/speech` all
  go through the run's source, `/chat/tool` searches the live segment then the older ones
  newest-first, and speech folds over the global axis, so an earlier session's message can be
  played. The stream's 2 s check (`handleRunChatStream`'s check tick) **re-resolves** the run's
  source and compares *that* source's epoch with the cursor's, resetting on a mismatch or an error —
  so it covers a new session on the run, a thread appearing (a handoff whose prompt has not landed
  yet serves the hub, then the thread), a thread going away, and a chain move inside the thread (an
  older transcript rewritten). A thread's epoch is fixed at build time (`chatThread.epoch`) and
  `chatThread.ChatSince` compares against it, so a move is caught by the fresh resolution, never by
  the constant in the stream.
- **Degradation**: no transcript path, an unreadable directory, a chain of one segment, or a file
  that fails to parse (that segment is dropped, not an error) → the plain hub, exactly today's page,
  stream and epoch. Three cases a reader must tell apart (`chatSourceFor`): a live transcript with no
  first user turn yet — the window between a handoff's bookkeeping lines and its prompt, where chat
  serves the plain hub and the next request builds the thread once the prompt lands — is **not
  logged** and leaves the once-per-run guard unspent, whatever older segments the chain already
  holds; a live transcript the reader cannot read at all is a real failure and **is** logged, once,
  with that error in `err`; a chain that cannot be scanned at all — no chat reader for the run's
  agent, or a transcript directory that cannot be listed — is logged once with `segments=0
  matched=0` and, for the listing failure, the error in `err`. The line is one `Info` `super chat
  chain` (`run`, `crew`, `segments`, `matched`, `err`) per run id per process, so a poll cannot
  flood the log; `err` is also set for a transcript path or a hub epoch that cannot be read and for
  an unreadable hub page, and is `""` when the fallback was no failure
  (`superChainLoggedOnce`). `segments`/`matched` describe the chain the scan found — older + 1 (so
  `segments=1` for the one segment that is not a thread) and the older count — whenever the
  directory could be listed, even when no thread could be built from it. Never transcript or prompt
  text — so drift in either engine's prompt or directory shape shows at the default log level.
- **Residual: the first session**: the crew's initial launch session is not in the chain — its
  launch prompt names no crew id (and `handoff/<crew>.session` keeps only the newest session), so
  the thread starts at the first handoff.
- **Residual: another directory**: a handoff whose session runs in a different project directory
  starts a chain that misses the earlier directory's sessions.
- **Residual: the cost**: the first Chat open per houston process decodes every chain transcript once
  (~1.7 s for 178 MB measured) and later scans are size/mtime `stat`s; a whole-history scroll
  re-reads one file per page.
- **Residual: a pane move**: it mints a new run id (`pane-<id>`), so the open tab reports the old
  run gone while the new run shows the same thread.
- **Residual: past question cards**: an earlier session's `AskUserQuestion` renders read-only;
  `/answer` and `runs_answer.go`'s `ChatTool` stay pinned to the live session and pane on purpose,
  so a stale card fails closed rather than typing into the new session.

### Long user messages

A user bubble (transcript or optimistic) with more than 8 lines or 600 characters renders collapsed: the first 6 lines capped at 400 characters (cut at a word boundary, trailing `…`; `previewText` in `chatPreview.ts`) plus a "Show more" / "Show less" button with `aria-expanded`. Expanded state is per-bubble component state, and only the button toggles. Bubbles use `white-space: pre-wrap`.

### Optimistic bubbles

`handleSend` shows a text send immediately as a pending bubble; `reconcileOptimistic`
(`ui/src/fleet/chatModel.ts`) swaps it for the transcript's `user_message_chunk`.

- **Anchor**: each bubble records `anchorTs = newestTs(updates)` at send, the max
  `ts` over all updates (server clock; not the last update by seq, whose `ts` may be 0).
  A chunk confirms it only if `chunk.ts > anchorTs` (strict). No browser-vs-server
  clock comparison exists, so client clock skew cannot strand a bubble, and a message
  queued behind a running turn confirms however late it lands. Tradeoff: a lost bubble
  can be confirmed by a later identical message, and the anchor is only as fresh as the
  stream the browser has received (a stale stream plus an identical message typed at
  the terminal plus a lost send can show a lost bubble as confirmed).
- **Text**: `normalizeText` on both sides deletes every whitespace run, newlines
  included, so a message whose line breaks or trailing blanks were altered or
  dropped on the way into the agent's input still confirms. A genuinely different
  text never matches.
- **Claiming**: each chunk confirms at most one bubble, oldest-sent first.
- **Unconfirmed**: `sentAt` (browser clock) only drives the flag; a bubble with no
  match 30s after send shows "not confirmed" but is kept.
- Image sends create no bubble, so nothing reconciles for them.
- **Bubble states** (`deriveBubbles`, `chatModel.ts`): every unconfirmed bubble is one of
  `pending` (dimmed, the only dimmed state), `queued`, `unconfirmed`, `undelivered` or
  `failed`. `Optimistic` records the chat `epoch` at send (`useRunChat` exposes it) plus an
  optional `status: 'failed'` and `reason`.
  - `failed`: the send request errored. The bubble stays with "Not sent: <reason>", Resend
    and Dismiss (the composer keeps the draft and shows the error too). Failed bubbles are
    reconciled like any other: a matching user chunk after the anchor (the send really
    arrived) confirms and removes the bubble.
  - `queued`: matches a still-enqueued `queue_operation` entry (`queuedMessages`: FIFO fold
    in seq order; `remove` deletes the first entry with the same normalized text, no match is
    a no-op; `popAll` empties). Matching uses normalized text and `entry.ts > anchorTs`,
    oldest bubble first, each entry once. Flag: "Queued — sends when the agent's turn ends".
  - `undelivered`: the chat epoch differs from the bubble's, or the session ended (run state
    `done`/`failed`) while the bubble is matched to a queue entry; an unmatched bubble stays
    `pending`/`unconfirmed` on a session end alone. Flag: "Not delivered — the session ended
    first" with Dismiss (also hides a terminal-typed queue entry) and Resend, shown only
    while the run can take input (`canAnswer`).
  - Flags are `role="status"`; Resend and Dismiss carry `aria-label`s naming their message.
  - Resend goes through `handleSend`: a fresh pending bubble replaces the old one, and the
    old queue entry is hidden so it cannot reappear as a terminal-typed one.
  - Queue entries no bubble claimed (typed in the terminal) render as their own `queued`
    bubbles, `undelivered` once the session ends. After an epoch change the old session's
    rows leave the stream, so these can no longer show as undelivered.
  - Flagged states use `opacity: 1` and `color: var(--bg)` on the accent bubble (flag and
    action buttons); `src/theme/chatFlagContrast.test.ts` computes the WCAG ratio from the theme tokens.
- **Queue rows** (`chat/claude.go` `decodeQueueOperation`): Claude Code's `queue-operation`
  transcript rows become `sessionUpdate: "queue_operation"` with `_meta.operation` of
  `enqueue`, `dequeue`, `remove` or `popAll` (other operations are dropped). `enqueue` and
  `remove` carry the message text as a text `content` block when the row's `content` is a
  string; a non-string (array) `content` yields an update with no text. An `enqueue` or
  `remove` whose text contains `<task-notification>` is still emitted so the FIFO stays
  aligned with its `dequeue`; the UI hides such entries (the attachment already renders). A
  `remove` with no matching text is a no-op. Rows from a session that has ended leave the stream
  on an epoch change, so a message queued from the terminal cannot later show as undelivered.
  The kind is not a message: `buildItems` ignores it, and the ring and `/chat/tool` treat it
  like any other update.

### Unsent terminal prompt

`GET /api/runs/{id}/pending-input` → 200 `{"text":"..."}`: what was typed into the run's terminal prompt but not sent, `""` when none, for an engine other than Claude or pi, or while a dialog is open (both modes; forwarded to peers; the text is never logged). One `capture-pane` per call, so the UI fetches on composer mount/focus and after a send, never on a timer. `answer.PendingInput` reads the box between the last two full-width `─` rules (a named session's top rule counts): Claude draws `❯ text` with continuation lines indented two spaces, pi draws lines flush left. Claude's dim `Try "..."` placeholder looks like typed text in a plain capture, so text starting `Try "` reads as none. The Composer offers keep (append) or clear first, which sends `clear_first` on `/input` (see `terminal-and-mobile.md`).

### Answering from Chat

Claude runs only (`run.agent` `claude`/`claude-code`; `isClaudeAgent` on both sides). On another engine's live run the card stays read-only with "answer in the Terminal tab". Code: `answer/` (pure text in, keys out), `server/runs_answer.go`, `ui/src/api/answer.ts`, `QuestionCard.tsx` (wraps `QuestionWizard.tsx`) + `questionStage.ts`, `PermissionBar.tsx`. Design, evidence and frame names: `docs/superpowers/specs/2026-11-01-chat-question-wizard.md`.

- **Question wizard** (`QuestionWizard.tsx`, rendered by `QuestionCard.tsx` for a pending `AskUserQuestion` on a live Claude run with a terminal): a step-by-step flow driven by the pane, not a form sent in one request. The pane is the source of truth, and the wizard renders from `state.questions` (the server's own parse of the call, previews omitted), so it has no 16 KiB cap and sends only indexes into that list.
  - **State**: the card posts `state` on mount and re-reads it every 2 s while idle (no request in flight) and the page is visible, so a change made in the Terminal shows up in Chat. A poll reporting another step or review moves the card; a poll on the same step updates the selection only if the user has not touched that step since it was shown; a failed poll keeps the last state. If `state` fails on mount (404, 503) the card shows the questions read-only from the tool detail (if available) with the Terminal link and keeps polling.
  - **Step screen**: progress "N of M", the headers as chips, the question, radio/checkbox rows, Other (not for a preview-layout question), and a bottom Back / Next row of ≥ 44 px buttons (Back hidden on step 0). Next is enabled when the stage is complete (`questionStage.ts`: single-select is exclusive and never unselects; an option or non-blank Other text, and no Other switched on with blank text) and posts `step`; the last tab's Next leads to review. Single-select rows are a radiogroup with a roving tabindex (one tab stop, arrow keys move and select; arrowing onto Other keeps focus on the radio, only a tap moves it into the text field). A step opens with the pane-reported selection; if the pane's Other text normalizes equal to the client's remembered text, the client's exact text is shown. Pressing a button disables it for the request, which drops its focus in browsers, so when focus was inside the card as a request began it is restored (`preventScroll`) once the request settles: to the same control if it is still there, else to the new screen's first control; a poll never moves focus.
  - **Review screen** (`step == count`): each question with the pane's review string. Tapping a row posts `back` repeatedly, one verified request per tab, until that step. Submit posts `submit` with the strings shown. Success shows "Sent — waiting for Claude", tied to the call status.
  - **Plain screen** (`tabbed:false`: one single-select question): the old picker layout and a "Send answer" button (`.chat-question-send-btn`) that posts `step` index 0; 204 means sent. No Back, no review.
  - **Per-step errors**: a 409 with nothing typed re-reads `state` (a read, never a key) and moves the card to what the pane shows, with "The terminal moved on — nothing was typed". A partial failure stays on the step with "Step N didn't finish — check the Terminal", a Terminal link and Re-check (posts `state`). 429, copy mode, 502/503 and timeouts show their messages with the Terminal link. No request is ever retried automatically.
  - **Tool detail**: `fetchTool` has a 10 s timeout. While the call is pending and the detail failed, the card retries every 3 s (GET only) and shows the fallback with the Terminal link meanwhile; the wizard still renders from `state`. A completed or failed call, or a run that is not live (no terminal, `done`, `failed`), renders read-only. The card calls `onLayout` when its detail loads or the picker appears so the sticky timeline stays pinned.
  - **Mobile**: a typical step (≤ 4 options) fits 390×844 without scrolling.
  - **Terminal tab**: the mobile Terminal tab mounts the same `QuestionWizard` in `TerminalQuestionPanel` (`docs/reference/terminal-and-mobile.md` "Question panel"), fed the newest pending call from `RunDetail`'s own chat feed; it uses `onInteractive` to show itself or leave the orange chips in place, and has no question mode.
  - **Question mode** (`ChatTab.tsx`): while a `AskUserQuestion` is pending on an answerable run and the wizard reports itself interactive (`onInteractive`, true only once `state` loaded and the pane shows this call's dialog, not the read-only or "terminal isn't showing this question" branch), Chat switches to question mode. The banner (`RunQuestion` with `answerBelow`) reads "Asking you a question — answer it below." in place of the server's terminal wording, but only for `run.question.kind === 'ask'`; other notes (a `dialog` or crew note) keep their text, as do Fleet cards and a Chat that cannot answer. The composer stays mounted but renders only an Esc button and its error line: the field, attach, voice, `/` and Send are hidden, so the wizard's Other input is the only text entry. The draft (`houston-draft:chat:<key>`) is neither written nor cleared, and returns with the full composer when the question resolves or the wizard stops being interactive (a later poll 404s, drift). Voice input is stopped on entering the mode. On entering it the timeline scrolls so the card's top (the "N of M" label) is at the top of the view, once more after the wizard's first layout change, and the bottom pin is released (`unstick`). The Reply in Terminal shortcut stays hidden while any answerable question is pending.
- **`POST /api/runs/{id}/answer`** (both modes). Body, unknown fields 400, max 64 KiB (413). Kinds: `state`, `step`, `back`, `submit` (each self-contained, the pane is the source of truth) and `{"kind":"choice","ordinal":1..9,"frame":"<64 hex>"}` (permission prompt, unchanged). The whole-wizard `question` kind is removed: a peer still running it answers 400 `unknown answer kind`, which the card shows with the Terminal link. Peer bodies are forwarded verbatim. Same resolution ladder as `/input` (503/404/409/409/409/503, via `runPane`), then body (invalid UTF-8 → 400 before decoding, since `encoding/json` would turn it into U+FFFD), then 422 `only a Claude run can be answered`.

  | Kind | Body | Pane must show (else 409 `prompt changed`, nothing typed) | Keys | Success |
  | --- | --- | --- | --- | --- |
  | `state` | `{kind, toolCallId}` | a tab or review of this call, any cursor | none | 200 state; 404 `no question` when the pane shows none of this call |
  | `step` | `{kind, toolCallId, index, answer:{options, text?}}` | tab `index`, cursor on any row | `Up`×k to row 1 if needed, then that tab's keys only | tabbed: 200 state of the tab it landed on; plain: 204 |
  | `back` | `{kind, toolCallId, index}` | tab `index` (`index` ≥ 1, any cursor) or review when `index` = question count | `Up`×k to row 1 (tabs only), then `Left` | 200 state of tab `index-1` |
  | `submit` | `{kind, toolCallId, review:[string…]}` | review, every box ticked, each answer equal (normalized) to `review[i]`, cursor on either choice | `Up` if on `2. Cancel`, check `1. Submit answers`, then `1` | 204 |

  - **Questions** come from the transcript (`ChatTool` on `toolCallId`), never from the client; the client supplies indexes and text, validated against them. Ladder per kind: 404 `no chat` / `no such tool call`; 400 `tool call is not a question`; 409 `already answered` (transcript says the call finished); 422 unreadable questions, `questions repeat` (two questions with identical normalized text and option rows, since the pane identifies a tab by its text) or more than 8 options on a question.
  - **Validation** (400, never quoting client text): `index` in range; `options` in range and unique; `text` trimmed, ≤ 500 runes, no `Cc` rune and no `✔` (U+2714, the pane's commit mark; `Cf` such as ZWJ and bidi marks is allowed), and must not normalize to the Other placeholder (`Typesomething.` / `Typesomething`, refused on any question, since the pane cannot tell such text from an empty field). Single-select takes exactly one option xor text; multi-select takes any options plus optional text, not neither; a preview question takes one option and no text (422, no Other row). `review` needs exactly `count` strings, each ≤ 2000 runes with no `Cc`.
  - **Cursor normalization**: a step or back starts from wherever the cursor is (`Up` reaches row 1 from anywhere on a tab). `k` is the read cursor row minus one, or n+1 from a multi-select Next/Submit row. After the `Up`s the pane must show row 1 with the tab otherwise unchanged before anything else is typed.
  - **Locking**: `step`, `back` and `submit` hold the per-pane `TryLock` for their whole run (429 when another answer is in progress, no queueing). `state` types nothing and takes no lock, so the card's poll never makes a step answer 429; it logs at Debug (Warn on a capture failure) since the card polls it. A poll during a step may see a mid-step screen, so the UI ignores polls while a request is in flight. Logs carry pane, kind, step count and status, never text, labels or frames.
  - **Statuses**: 200 state; 204 typed and submitted; 400 invalid body/answer/`tool call is not a question`/`unknown answer kind`; 404 `no chat` / `no such tool call` / `no question`; 409 `already answered`, `prompt changed` (first check failed, nothing typed), `pane is in copy mode` (nothing typed), or 409 `{"partial":true}` (a later check mismatched or timed out, the pane entered copy mode, or the request was cancelled, after keys went in); 413; 422 as above; 429; 500 chat read or first-key send failed; 502 `{"partial":true}` a send failed after keys went in; 503 `tmux unavailable` (the first capture or mode probe failed, nothing typed) or 503 `{"partial":true}` (a capture or mode probe failed after keys went in). Partial now means one step: a miss strands at most one tab's keys.
  - **State JSON**: `{"tabbed","step","count","questions":[{"question","header","multiSelect","preview","options":[{"label","description"}]}],"options"?,"text"?,"review"?}`. `tabbed` is `count > 1 || any multiSelect`; `step` is the active tab's index and `step == count` is review; a plain dialog is `tabbed:false, step:0, count:1` with no review; a one-question multi-select is tabbed and has a review. `options` (ascending, 0-based) and `text` are the tab's committed selection as the pane shows it: single-select, the `✔` row or the Other row; multi-select, the ticked boxes and a ticked Other row's text; preview, the `✔` row. A wrapped Other loses its `✔` on re-entry, so it counts as committed when that tab's bar box is ticked, no option row has `✔` and the Other row holds text. `text` joins wrapped lines by one space with the mark removed; `options: []` and no `text` means nothing committed. `review[i]` is the text after `→` for question `i`, wrapped lines joined by one space.
- **Executor** (`typeSteps`): the server captures the pane (`capture-pane -p -e`, 200 lines), reads it with `ReadView` into a `View` (active step, cursor row, committed or ticked options, Other text, review strings, tab-bar boxes, Other line count) and plans from it with `PlanStep`, `PlanBack` or `PlanSubmit`, which return steps of `{Expect, Keys}`. `steps[0].Expect` is "the pane shows exactly this view", checked on the executor's own fresh first capture (else 409 `prompt changed`, nothing typed), so a change between the read and the first key cannot slip through. After every key batch the executor polls (100 ms, 3 s timeout) until the next step's `Expect` passes. A tabbed step or back ends with a keyless **landing** step: an `Expect` with no keys (the next tab on row 1 with this tab's box ticked, review, or tab `index-1` on row 1). `typeSteps` returns the capture and width that passed the last `Expect`, and the 200 state is built from that capture. Before each keyed batch it probes `#{pane_in_mode}` (`PaneInMode`): `capture-pane` shows the live screen under copy mode, so every check would pass while copy mode swallowed the keys; a keyless step has no probe. Any failure (mismatch, timeout, capture or probe error, copy mode, cancel) stops typing; nothing after the last batch is checked. One tmux exec per key, since several keys in one `send-keys` call can be dropped. Key sequences (Claude Code 2.1.293, 2.1.299 and 2.1.310 render these dialogs alike):
  - Cursor prelude, when the view's cursor is not on row 1: `Up`×k, then a check of row 1 against the same view.
  - Single option `k`: digit `k` commits and advances (re-pressing the committed option too), then the landing check. A plain dialog submits with nothing checked after.
  - Preview option `k`: a single-select question where any option has a non-blank `preview` renders side by side (`Question.PreviewLayout`): labels on the left, the focused option's preview box on the right, no description lines, no Other row, an unnumbered `Chat about this` row, a `Notes: press n to add notes` hint. Multi-select ignores previews. Checks compare only the label column (each line cut at the preview box's left border); the preview itself is never compared (it can be clipped), and typed notes fail the check. The digit only moves the cursor, so: digit `k`, check the cursor is on `k`, `Enter`, then as above. Other text on such a question is 422, and the wizard hides the Other row for it (same predicate).
  - Single Other: `Down`×n (n = option count), check the cursor is on Other showing the viewed text; if the field held text, `C-u`×(2·lines+1) and check the placeholder; type the text literally (`send-keys -l --`), check it, `Enter`, then as above. Other is reached with `Down`, never its digit: the field keeps its text after another option is committed, and the digit on such a tab commits that stale text and advances. `C-u` clears one visual line of the field, so a wrapped text needs a press per line; 2·lines+1 also covers a focused field that wraps one line more than the unfocused row, and extra presses on an empty field change nothing.
  - Multi: one digit per box in (ticked ⊕ wanted) (a digit toggles without moving the cursor), check boxes and cursor 1. If the field and the wanted text are both empty: `Down`×(n+1) to Next/Submit. Otherwise `Down`×n, check Other, `C-u`×(2·lines+1) when it held text, check the placeholder, type the text if any, check it, `Down`. Then check the cursor is on Next/Submit with the wanted boxes, `Enter`, then the landing check.
  - Back: `Left`, then tab `index-1` on row 1 (from review too).
  - Submit: check the review against the strings, `Up` if on `2. Cancel` and check `1. Submit answers`, then `1`.
- **Dialog region rule**: checks run only inside the active dialog at the bottom of the pane — the lines after the last `─` rule that is directly followed by a tab bar or `☐`/`☒` header, where only an unindented (column 0) rule line counts, so a `────` line inside an indented command or description cannot move the anchor; the rule must span the pane's full width (`#{pane_width}`, read in the same tmux call as the capture, `tmux.Client.CapturePaneWidth`), so a short column-0 `──` spilled into a command never anchors. A capture with no full-width rule (a dialog taller than the 200 captured lines) holds no dialog: `/prompt` is 404, `state` is 404 `no question`, an answer whose first check sees none is 409 `prompt changed` with nothing typed, and a later step that loses it times out as 409 `{"partial":true}`; an unreadable `#{pane_width}` is a capture failure (503 `tmux unavailable`). This applies to question and permission dialogs alike. A named session (`claude --name`, as the dispatcher launcher starts every dispatcher) keeps its input box's top rule, carrying the name, as the pane's last line under a question dialog (blank rows between): `─…─ <name> ─`, or ` <name, cut with …> ─` when the pane is narrow. Exactly that one line is dropped before the question and review checks, only when it is the capture's last non-blank line and it starts in column 0 (a `─` or one space) and ends in ` ─`; a name it cannot recognise (e.g. one starting with `─`) is not dropped, so the dialog fails closed as 409. Permission dialogs draw no such line. Checks never run against scrollback, which repeats the question in the user's prompt and in earlier answer summaries. Text is compared normalized (`answer.Normalize`: leading `│` dropped, all whitespace deleted; ANSI and OSC 8 are stripped earlier, in `captureLines`) so Claude's hard wrapping cannot matter. The active tab is identified by its question text and rows (hence `questions repeat`), not by tab-bar position. Each option row must be exactly `label+description` or `label+✔+description` (the trailing `✔` marks a committed answer on re-entry; no prefix match; descriptions come from the transcript's tool input); the Other row is the placeholder or free text with an optional `✔`; then the `Chat about this` row and a footer. The tab bar's per-question boxes are read but required clear or ticked only by the landing checks. Footer: after `Chat about this`, 1–4 lines which, normalized and joined, must be one of two pinned shapes. Normal: `Enter to select · <nav>[ · n to add notes][ · Tab to switch questions][ · ctrl+g to edit in <E>] · Esc to cancel`. Vim insert (Other field focused): `-- INSERT -- · Enter to select · <nav>[ · ctrl+g to edit in <E>]`, with no `Esc to cancel` and nothing after. `<nav>` is `Tab/Arrow keys to navigate` or `↑/↓ to navigate`; `<E>` is one editor name with no `·`. Any other footer (e.g. vim `-- NORMAL --`) fails closed. A permission dialog never parses as a question dialog and vice versa.
- **`GET /api/runs/{id}/prompt`** (both modes): the permission-style dialog at the bottom of a Claude run's pane (`answer.PermissionPrompt`: after the last unindented (column 0) full-width `─` rule, a line ending in `?`, consecutive choices `1..m` (2 ≤ m ≤ 9) with exactly one `❯` cursor, then an `Esc to cancel` footer). 200 `{question, choices[], detail (≤ 2 KiB, ending in `… (truncated — open the Terminal tab)` when cut), frame}`; 404 `no prompt`; ladder as above, 422 non-Claude. `frame` is a sha256 of the whole dialog, command included: leading `│` dropped, non-blank lines joined by line breaks, words within a line joined by single spaces (so `rm -rf /tmp/x` and `rm -rf / tmp/x` differ, and a line break that moves changes the frame), and `─`/`╌` runs collapsed to one. A rewrap after a resize therefore also changes the frame, and the UI refetches after the 409. `{"kind":"choice"}` re-captures, requires the same `frame` (else 409 `prompt changed`, nothing typed), 400 `no such choice` past the last choice, probes for copy mode (409 `pane is in copy mode`), and presses the ordinal as one key. The hash covers the command's words and line breaks, so an approval cannot land on a command that differs from the one the user saw. A dialog with `Type something` / `Chat about this` rows is a question dialog, not a permission prompt.
- **`PermissionBar`** (`ui/src/fleet/PermissionBar.tsx`): polls the prompt route every 2 s while the run is Claude, has a terminal and its `state` is `blocked` *or `idle`* — `idle_prompt` demotes a still-open dialog to `idle`, and the route stays the authority on whether one exists. A failed poll keeps the last value; polls never overlap and each times out after 10 s. One tap sends one ordinal with the frame it displayed; success hides that frame until a poll shows none or another, or shows it again after 3 polls that still return it. A 409 shows the notice "The session moved on — refresh" (a ≥44 px dismiss button) and refetches; it lives outside the dialog, so it survives the dialog unmounting, and stays until dismissed, a later answer is sent, or the bar deactivates (the run leaves `blocked`/`idle`). Only polls started after a successful answer count toward the 3-poll re-show; an in-flight poll from before the tap is ignored.
- **`answeredHere`** (`RunQuestion`, `RunStatusStrip.tsx`): `ChatTab.tsx` sets it when the Chat tab already offers the answer (a permission bar is shown, or an answerable `AskUserQuestion` is pending); it hides the Chat header's "Reply in Terminal" button so the two affordances do not compete.
- **UI result handling** (`ui/src/api/answer.ts`: `readQuestionState`, `answerStep`, `answerBack`, `answerSubmit`): 200 → `ok` with the parsed state; 204 → `ok` without one (sent); 404 on `state` → no question on the pane. 409 → `moved` (`partial` from the JSON body), except `pane is in copy mode`, which is an error telling the user to exit copy mode and retry ("The terminal is scrolled back (copy mode) — exit it, then retry"). A non-partial `moved` re-reads `state` and moves the card ("The terminal moved on — nothing was typed"); a 409 `{"partial":true}` leaves the card on its step with "Step N didn't finish — check the Terminal", a Terminal link and Re-check, and nothing is re-sent; a 502/503 `{"partial":true}` shows "may have been partly sent — check the agent before resending" with the Terminal link; other errors show their message with the Terminal link. `state` and `fetchTool` time out after 10 s, answer requests after 15 s (reported as possibly partly sent). Sent state is tied to the call status, so the card unlocks when the status changes.
- **Drift fails closed.** Fixtures are hand-written captures: Claude Code 2.1.293 (`answer/testdata/`), 2.1.299 (`answer/testdata/2.1.299/`, and `answer/testdata/2.1.299-named/` for a named session) and 2.1.310 (`answer/testdata/2.1.310/` in vim editor mode, `answer/testdata/2.1.310-normal/` in normal mode, a named session). 2.1.310 renders these dialogs like 2.1.299; vim editor mode was the drift (the `-- INSERT --` footer once the Other field has focus, which the old `Esc to cancel` footer check rejected). The 2.1.293 and 2.1.299 sets still run as tab-reader, review-reader and named-session tests. A Claude Code UI change that breaks a check answers 409 and types nothing (or stops at the first key batch whose result no longer matches), never guesses. When Claude Code's dialogs change, re-record the fixtures and update the parsers together.



### Narration and talk

Needs a Gemini key (`-gemini-key-file` or `HOUSTON_GEMINI_KEY`); without one there is no Play button or Listen toggle, `GET /api/speech` answers `{"enabled":false,"voice_gender":""}` and the speech route 404s. Code: `speech/` (stdlib only), `server/speech.go`, `ui/src/fleet/useVoiceTalk.tsx`, `ui/src/fleet/voiceTalk.ts`, `ui/src/fleet/voiceCues.ts`, `ui/src/hooks/useNarration.ts`, `ui/src/api/speech.ts`. Egress and cache at rest: `security.md` "Gemini egress".

- **Capability**: `GET /api/speech` → `{"enabled":bool,"voice_gender":"f"|"m"|""}` (both modes, read once by `useSpeechEnabled` / `useVoiceGender`). `voice_gender` is the speaking voice's grammatical gender: `-gemini-tts-voice-gender f|m` when set, else the `speech.VoiceGender` table in `speech/voice.go` (11 prebuilt voices, matched case-insensitively: Sulafat, Kore, Leda, Aoede and Zephyr are `f`, Puck, Charon, Fenrir, Orus, Enceladus and Iapetus `m`), else empty for a voice it does not know. It is empty whenever there is no narrator (no Gemini key), which is why a keyless install stamps the bare `[voice] `. The agent needs it to pick feminine or masculine self-reference in Hebrew; English is unaffected.

- **Route**: `GET /api/runs/{id}/chat/speech?epoch=E&seq=N&part=P` → `audio/wav` (both modes, behind the token gate; `part` defaults to 0). The request names a message, never text: `epoch` and `seq` identify the first chunk of an assistant message, and the server reads the transcript itself (`ChatPage` window of 100 updates ending at `seq+100`). Headers: `X-Houston-Speech-Parts` (K), `X-Houston-Speech-Truncated` (`1` or `0`), `ETag`, `Cache-Control: private, no-cache`. A matching `If-None-Match` gets 304 with no upstream call. The URL names a mutable message (a streaming reply grows), so the client revalidates every time and takes K from each part's response.
- **Errors**: 400 bad `seq`/`part` or `part` out of range · 403 a `peer-` run (`localOnlyRun`, never forwarded) · 404 not configured, no such run or chat, `seq` is not an assistant message, or nothing speakable · 409 `chat restarted` (epoch differs) · 502 upstream failure · 504 upstream timeout. Logs carry the run, its status and the stage durations, never text.
- **Fold**: `foldAssistantMessage` mirrors `buildItems` in `ui/src/fleet/chatModel.ts`. From `seq` it joins later `agent_message_chunk`s with the same non-empty `_meta.messageId` by a blank line, stops at a `user_message_chunk`, a `tool_call` or a chunk with another or an empty messageId, and skips every other update type; a hidden-origin user chunk is a fold boundary like any other `user_message_chunk`. `server/testdata/chat_fold.json` is read by a Go test and a vitest test so the two cannot drift.
- **Parts**: `speech.Speakable` cleans the markdown (code blocks, tables, links, URLs, paths, ids and markup become short spoken forms), splits it at sentence boundaries into parts of at most 600 runes, at most 5 parts; longer text is cut and the last part ends "The rest of this reply is in the chat." (`X-Houston-Speech-Truncated: 1`; the UI shows "narration shortened"). The served leading text is ramped (`partRamp` in `speech/narrator.go`, 100 then 300 runes, then the rest of the part): `splitFirstPart` cuts each head at a sentence boundary when the first sentence fits, inside that sentence otherwise, or exactly at the limit when a single token is longer, so the first clip is short (synthesis time is about 1.5 s plus 2.2 s per MB of audio in the live journal) and each later clip's synthesis hides behind the previous clip's playback; the served count is therefore up to two higher than `speech.Speakable`'s, so `X-Houston-Speech-Parts` reports at most `MaxParts`+2 and equals `speech.Speakable`'s count for a reply that fits under the cap. No words are added, dropped or reordered and the truncation note stays on the last part; the ETag covers the part's words, the served count and the truncation, so it changes whenever any of those does. Each part is still fetched separately. The UI plays parts in order and fetches the next while one plays. Clips are fetched with `fetch` and played from object URLs on one shared `<audio>` element.
- **Timing**: every clip request logs one `slog` line `narration clip` at info level, with the fields `run`, `part`, `parts`, `truncated`, `runes`, `bytes`, `cache`, `split`, `wait`, `model`, `decode`, `store`, `evict`, `total` and `status`; every duration is a Go duration string (`1.2ms`), `cache` is `hit`, `miss`, `shared`, `not-modified` (a 304) or `none` (the request failed before any clip was read or made), `model` and `decode` are zero on a hit or when the request shared another request's synthesis, and `total` is measured from the start of the handler to the end of the single `w.Write` of the WAV body: time to the last byte of the one write, which approximates time to first byte because the chat read, the split, the synthesis and the cache stages all run before that write (a 304 writes no body at all and an error writes only its message, so `total` is the handler's own duration there). A 304 reports `cache=not-modified` and no stage durations, since no clip is read or made. The fields are counts and durations only: the message text, the spoken text, the prompt and the key never reach the log.
- **Pronunciations**: before synthesis the narrator rewrites a built-in pronunciation list (tp-g6, tmux, nix, NixOS, halo, mbp, PR, CI, repo). Machine-specific names belong in `-pronunciations-file`, not in the repo. `-pronunciations-file` adds or overrides entries (`term = spoken`; a malformed line fails startup). On-screen text is unchanged.
- **Play**: a button on each assistant bubble that is not commentary, also while the reply is still streaming (it speaks the text as it stands). Play is unchanged: it speaks any reply the owner taps, including one Listen did not narrate. One clip plays at a time. While Listen is on, Play puts that reply at the front of the queue: it replaces the clip now playing, the replies already queued stay and play after it, and a reply that arrives meanwhile queues behind it. Stop and Talk clear the queue. Every gesture that starts narration primes the shared audio element synchronously inside the click, before any `await`, because iOS refuses `play()` outside the tap.
- **Placement**: there is no separate voice bar. `useVoiceTalk` returns three parts that the Chat composer places: Listen (speaker icon) in the action row after Esc, Talk (microphone icon, same size as the other composer buttons) immediately left of Send, and a panel above the textarea for the countdown, notes and errors. On a run that shows Talk, the composer's own dictation mic is not rendered (Talk replaces it); other runs keep dictation. Nothing voice-related renders above the timeline.
- **Listen**: an icon toggle in the composer row (`aria-pressed`, `aria-label` and `title` are `Listen to <name>` on the super run, `Listen` otherwise). While on, assistant items that arrive over the live stream after it was turned on are narrated once each (tracked by epoch and item id), in order. Only replies to the owner's own messages are narrated: an assistant turn started by harness-injected content (`<task-notification>`, a `<system-reminder>`-only entry, pi's `custom_message`/`custom` message) is still shown and still queued for manual Play but never queued automatically, and an unrecognised entry shape counts as the owner's so nothing the owner asked for is silenced. A candidate is evaluated only after the chat stream and the run state have been quiet for 700 ms and the run is not `thinking`, `running` or `compacting`; commentary at that moment is dropped (a text block turns into commentary when a `tool_call` with its messageId lands just after it). Not persisted; leaving the Chat tab stops playback and turns it off.
- **Talk**: always shown on the super run (and on any non-peer run with narration on), whether Listen is on or off; it shows on the super run even when narration is off (no Gemini key), then without a Listen toggle. Reuses `useVoiceInput` (the configured server backend or Web Speech, including Safari's `webkitSpeechRecognition`). When voice input is unavailable Talk is dimmed (`aria-disabled`, not `disabled`, so a tap still lands) and its reason is its tooltip and, after a tap, a one-line hint above the textarea; the tap starts no recording. Reasons: `needs https for the microphone` outside a secure context (browsers hide the microphone there, so the Web Speech path is unavailable too), `this browser can't record audio`, `microphone unavailable in this browser`, or `voice input is not set up` (no server backend, no Web Speech); no reason shows while the first capability check is still in flight (the tap does nothing). Tapping Talk stops playback and clears the queue; with Listen on, nothing plays while recording, transcribing or a transcript waits to send, and new replies queue, so the microphone never records the speaker. Turning Listen off mid-recording or mid-countdown does not cancel the message; entering question mode does. Leaving the run or backgrounding the page with a transcript that has not been sent does not send it: `useVoiceTalk`'s `saveToDraft` appends it to that run's draft after a space instead (a transcript already sent is left out, `sending`), on both signals, `visibilitychange` → hidden and `pagehide`. Talk is disabled without a live terminal and while a question wizard is up.
- **Push-to-talk**: press and hold records, release stops and transcribes, like a voice note — except that the release cancels only when nothing has been recorded and no transcript has arrived: while `getUserMedia` is still pending there is no audio yet, so it cancels the attempt (an error the microphone already reported stays on screen), and while the clip has already ended and is transcribing, or its transcript already arrived with the finger still down, it leaves it alone. A press under 300 ms (`TAP_MS`) keeps the tap-to-start / tap-to-stop toggle, and so does a keyboard activation (a pointer click carries a `detail` count, so `onClick` only serves the keyboard). Sliding the finger more than 60 px (`SLIDE_OFF_PX`) off the button before release cancels: no transcript, no send, hold released. The button sets `touch-action: none` and `user-select: none` and prevents `contextmenu`, so the long press never opens the text menu or scrolls the page.
- **Countdown**: from the transcript until it sends, `graceSeconds` gives `clamp(ceil(words / 4), 3, 7)` seconds (reading pace, never under 3 s, never over 7 s) and the panel shows `Sending in N`. Hold (a button, or a tap on the transcript text) stops the countdown and keeps the transcript until Send now, Edit or Cancel; nothing is sent while held. The transcript sits in a button but its text stays selectable: a tap holds, a drag selects. The panel's Send now, Edit and Cancel behave as before. At zero the transcript goes through the Chat tab's `handleSend`. Nothing is sent while the page is hidden (`visibilitychange` → hidden, or `pagehide`) or the run is left: the transcript is appended to that run's draft instead (`saveToDraft` in `useVoiceTalk.tsx`).

  ![Hold on the countdown](../images/voice-talk-grace-hold-phone.png)
- **Transcribing**: from the moment the recording stops until the transcript arrives, the `TranscribingPanel` (`ComposerControls`, `aria-live="polite"`, spinner) shows in every composer that dictates: the Talk panel, the Chat composer's own mic path and the mobile input bar. The mic button's own `Transcribing…` label is not the sign. A retryable failure no longer reaches the composer's error line: a clip the store took is kept as the shell's `Saved offline` note and its retried transcript lands in the run's draft, never auto-sent. A clip with no speech still reports `no speech detected` (an empty clip, or a 200 with empty text), and a retried clip that comes back speechless is dropped with the shell notice `Saved dictation had no speech in it`.

  ![Transcribing panel](../images/voice-talk-transcribing-phone.png)
- **Voice marker**: every message Talk sends is prefixed with `[voice] ` (`markVoice` in `fleet/voiceTalk.ts`, one exported `VOICE_MARK`, so another voice mode can send `[voice:driving] `), plus the narrator voice's gender when known: `[voice f] ` / `[voice m] `. Typed messages carry nothing. The prefix is what reaches the run and what the optimistic bubble shows, so its text still reconciles with the transcript's user chunk.
- **Cues**: with Talk on, a short quiet Web Audio tone (`fleet/voiceCues.ts`: `cueReady` when the transcript lands and the countdown starts, `cueSent` when the message left) for eyes-off use; both are synthesised (no audio files), under 200 ms at a low gain, and skipped while narration audio is playing (`narration.state.phase === 'playing'`) or where the browser has no Web Audio. The plain dictation path never cues.
- **Pending text**: before the countdown Talk reads the run's pending input (`GET /api/runs/{id}/pending-input`, with a reader that tells a failed read from an empty prompt). If the terminal prompt holds text, or the read fails, nothing is auto-sent: the transcript is appended to the composer draft after a space (never replacing it) with a notice that the terminal already has typed text, and the composer's Keep / Clear first choice applies.
- **Name**: the super run's labels use `-super-name` (`super_name` on `GET /api/mode`, read through `useSuperName`; `Super` until that fetch answers). A run with `crew.super === true` is the super run; other runs get plain `Talk` / `Listen`. Display only.
- **Known limits**: replies that arrive while the chat stream is reconnecting are not narrated automatically (Play still works). On iOS, playback and the live stream pause when the screen locks or the tab is backgrounded, so hands-free needs the page in the foreground. Peer runs are not narrated and show no Talk or Listen. Safari was not verified (no WebKit on the development host); the browser check ran in Chromium with an iPhone user agent and viewport. The iPhone cause was found from code, not Safari: Talk used to appear only while Listen was on, voice input ignored Safari's prefixed Web Speech constructor, a failed first `GET /api/transcribe` was remembered as "off" until reload, and a non-secure page (plain http) leaves iOS with no microphone and no reason shown.


### Driving mode

A phone propped up in a car: one large reply, one status line, big controls and a hold-to-talk button that owns the lower half of the screen. It renders the composer's own `useVoiceTalk` machine over its own controls, it does not fork it. Code: `ui/src/fleet/DrivingView.tsx`, `ui/src/fleet/driving.ts`, `ui/src/hooks/useWakeLock.ts`, `ui/src/fleet/useVoiceTalk.tsx` (`mechanics`), `ui/src/hooks/useNarration.ts` (`forced`).

- **Entry**: a `Driving` button in the Chat header, rendered only for a super run (`crew.super === true`) with a live terminal whose id is not `peer-` — a peer's super dispatcher carries `crew.super` verbatim, so the peer exclusion is what keeps it out. The choice is remembered per run per device in `localStorage` under `houston-chat-driving:<runId>` (`loadDriving` / `saveDriving`), read once at mount; an absent key means off. Inside the mode the Exit button is the only way back: the chat header is not rendered while the mode is on *and chat is loaded* (`{!drivingOn && header}` on `ChatTab`'s ready branch; its `loading` and `unavailable`/`error` early returns still render the header, so a run reopened in the mode shows the plain header with the toggle until the chat loads, and for good if chat is unavailable), so nothing it holds — status strip, toggle, question card, permission bar — stays in the tab order behind the overlay; the overlay is `role="dialog" aria-modal="true"` and its `Exit` button takes focus on entry through a mount effect (`exitRef` plus `useEffect(() => exitRef.current?.focus(), [])`), not `autoFocus`, because the header button that held focus unmounts in the same commit and focus would otherwise fall to the document body — so Exit is reachable and the only route back from the keyboard too.
- **Mode switch**: the header's `Driving` toggle is `disabled={hold}` — a press, a recording, a countdown or a send in flight (`ChatTab`'s `hold`, set by the machine's `onHold` and cleared when it leaves that stage) — and its tooltip says to finish the recording first. Switching layouts unmounts the current `useVoiceTalk` instance; the recording itself is owned by the shared dictation store (`ui/src/components/dictation.ts`) since #466, keyed by the chat key, so the clip is not cancelled with the unmount and its transcript lands in the composer draft rather than in the layout the owner switched to.
- **Layout** (Option A, fixed zones, `docs/design/driving-mode-redesign.md`): a modal `<dialog class="drive">` in the top layer, safe-area padded with a left gutter wider than the 24 px edge-swipe-back zone, in three zones that never reflow. A top row holds the 56 px status band and Exit (64 px, top right). The reply (the latest non-commentary assistant text at `clamp(22px, 6.5vw, 30px)`, `Waiting for a reply…` when none) is the only scrolling zone and is where the notes, the saved-clip line and a pending transcript (with its error) show. A bottom dock holds one action row of at most two 72 px buttons above the Talk button (`min(236px, 28dvh)`). Notes, the countdown and the saved clip never stack above Talk: `driveRow` in `ui/src/fleet/driving.ts` picks the row by priority — `Send again`/`Cancel` (failed send), `Send now`/`Cancel` (countdown; a tap on the transcript is Hold), `Retry`/`Discard` (a saved offline dictation), `Replay`/`Dismiss` (narration error; `Tap to turn sound on` when the browser refused to start audio), `Pause`/`Stop` (clip loading or playing), `Resume`/`Stop` (paused), `Replay` (idle). Portrait phone is the target; the desk-side header toggle is the one 44 px control.
- **Status band and agent activity**: `driveStatus` picks one state by fixed precedence — `Offline` (runs stream down past a 4 s debounce, `useOnline`; `connected` is plumbed `RunDetail` → `ChatTab` → `DrivingView`), `Session ended — exit` (`done`/`failed`), `Needs you — exit` (`talkBlocked`), a Talk stage (`Listening`, `Transcribing…`, `Sending in N`, `Ready to send`, `Sending…`, `Not sent`), `Saved offline`, narration (`Reply ready` while a clip loads, `Speaking`, `Paused` / `Paused · N new`, `Could not speak`), `Answer by voice` (blocked with a `turn` question), `Working m:ss · <tool>` (`run.since`, `run.activity.tool`, slow pulse), `N workers running — a report may come` (idle with `crew.live_workers`), and `Your turn`, never a blank Idle. "Replying" is folded into Working: no signal tells it from thinking. `useDriveCues` (`ui/src/fleet/useDriveActivity.ts`) sounds the cues from `voiceCues.ts` on transitions only (started working, reply ready, new reply while paused, error, offline once per outage, needs you), mutes all of them while recording, mutes all but needs-you while a clip plays, and stays silent for a state that already held on entry; the two attention cues also vibrate where `navigator.vibrate` exists. The optional 30 s "still working" tick is not built.
- **Pause and resume**: `NarrationPlayer` has a `paused` phase. `pause()` holds the clip (`audio.pause()` keeps `currentTime` and the object URL); before the audio starts it is armed — the clip loads and `narrate` waits at the gate (`waitForResume`) instead of playing, also between two parts. `resume()` continues the same element; `prime()` returns for `paused`, so Listen or entering the mode cannot swap the clip for the silent one. A Talk press in driving calls `pause` (the composer's press still stops: it has no Resume); a cancelled recording leaves it paused; a reply that lands while paused queues (`narration.waiting`) behind it. A successful send while paused calls `skip` (`useNarration`: a new generation, `player.stop()` without `clearQueue`, then an explicit pump), dropping the paused reply and speaking the queue that waits behind it. The pending play promise holds the queue, so `hold` clearing never resumes a paused clip; Stop, Exit and an epoch change still clear everything. A phone call or lock screen on iOS is not verified.
- **Auto narration**: `ChatTab` passes `forced: drivingOn` to `useNarration`, and `listening` is `enabled && (listeningState || forced)`, so the owner's own Listen setting is never touched and exiting restores what it was. The watermark (`sinceSeq`) is raised to the newest seq on entry, and again on an epoch change or an `enabled` flip, so only replies that arrive after entry are spoken — the effect reads `items` through a ref, so a new reply can never move the watermark past itself. A reply that lands during a recording waits for the existing `hold` gate (`ChatTab`'s `hold` state, cleared when the machine leaves the recording), and leaving the mode calls `stop()` and drops the queue. The mechanism is reused, not forked: the entry tap calls `narration.prime()`, so iOS unlocks `play()` inside the gesture, exactly as the composer's Listen toggle does.
- **Voice marker**: messages sent from driving mode carry `[voice:driving] ` plus the voice's grammatical gender when known (`[voice:driving m] `). `DrivingView` passes `mode: DRIVING_VOICE_MODE` to `useVoiceTalk`, which hands it to `markVoice` / `voicePrefix`'s `mode` argument (`ui/src/fleet/voiceTalk.ts`, added in #448); `driving` is the one string the marker and the storage key (`houston-chat-driving:<runId>`) share; the stored value itself is `'true'` / `'false'` (`driving.ts`).
- **Wake lock**: `useWakeLock(voiceOn)` requests `navigator.wakeLock.request('screen')` on entry, releases it on exit and on every `visibilitychange` to hidden, and re-requests it on the way back. A browser without the API is a no-op (the call is wrapped), and a rejected request is swallowed — a lost lock is a nicety, not a failure the driver needs to hear. A sentinel that resolves after cleanup is released, not kept.
- **Mechanics reuse**: the same machine, not a fork. `ChatTab` renders either the `Composer` or `DrivingView`, and each calls `useVoiceTalk` itself, so exactly one instance is mounted at a time: the composer renders the hook's `listen` / `talk` / `panel` nodes and never touches `mechanics`, while `DrivingView` takes `mechanics` and draws the big controls from it (press machine, `TAP_MS` 300 ms, `SLIDE_OFF_PX` 60 px, countdown, cues, pending-input hand-off to the draft). A mode switch therefore unmounts the current instance and mounts the other, which is why the toggle is held while it is busy. The big button keeps the composer's `disabled={!canTalk || busy}` rule, the `aria-disabled`-not-`disabled` treatment when voice input is unavailable, and the click guards that make a keyboard click work while a click trailing a pointer release is ignored (`e.detail`, then 500 ms since the last pointer-up).
- **Release valve**: a question wizard is not shown in driving mode. The gate is pending-question *data*, not the mounted wizard: entering the mode unmounts the timeline and with it the wizard, so the `interactiveIds` set `ChatTab` fills from the wizard's `onInteractive` is empty by then, and Talk would type into a live dialog. `ChatTab` passes `talkBlocked` — `answerBlocksTalk({ state: run.state, questionKind: run.question?.kind, pendingAsk: questionPending })` — to `DrivingView`, which hands it to `useVoiceTalk` as `questionMode`, so `canTalk` is false for a pending `AskUserQuestion` picker and for any `blocked` run whose question kind is not `turn` (a `turn` question is answered by a plain reply and stays talkable); the mode shows a note saying to exit driving to answer. The state machine stays shaped so a voice-command layer ("send", "cancel") can be added later; that is out of scope today.
- **No narration**: without a server that can narrate (no Gemini key) the mode still opens and Talk still works, because Talk needs no key; `Replay` is disabled (`!narrationEnabled`), and a `role="status"` note reads `Narration is unavailable on this server — replies are not spoken`. Without it the button would silently do nothing, leaving the driver no signal that replies will not be spoken.
### Media

A run's images and diagrams are listed beside its transcript, shown as thumbnails in Chat and as a per-run gallery, and opened in a full-screen viewer. `media/` (stdlib only, plus the `chat` readers) owns the merge and the policy — `media.List` returns the listing, `media.Resolve` maps one listed entry's variant to its file, and `server/media_api.go` only marshals and writes bytes. `hub.Transcript(sessionID)` supplies the run's transcript path and reader key. What the readers emit is unchanged: an image block stays the text `[image]` and a tool-result image stays out of the tool detail.

- **Sources.** Two, merged by resolved path (the manifest wins on a collision and takes the transcript's anchor):
  - the **aeye manifest** — `${AEYE_DIR:-${CLAUDE_STATUS_DIR:-/tmp/claude-status}}/images/<key>.jsonl` (aeye's own rule for the images dir), one JSON object per line, where `<key>` is `<tmux server pid>-<pane id>` when the adapter ran in tmux, the bare pane id in the legacy form, else the engine session id, then the run's crew session id when it differs from it. The keys are tried in that order and the first manifest whose `.owner` sidecar admits the run wins: an absent `.owner`, one equal to the run's session, or a different owner whose `<key>.ownerpid` names a running process (aeye's `owner_live`: a nested agent appends to the parent pane's manifest) — anything else is a recycled pane's manifest and the next key is tried. Only `"type":"image"` rows are kept, and a duplicate row collapses onto the path already listed. A `d2` row is a diagram: its `name`, its `path` (the `-dark.png`) and its `vector` (the `-dark.svg`).
  - the **transcript** — a `tool_call` (not `tool_call_update`, which would list the same call twice) whose `Locations[].Path` is an absolute image path, `Source` = its tool name; and a `user_message_chunk` whose text names one, `Source: "upload"` — the `saveImages` path typed into the agent's prompt. Both carry the update's `ID` as `Anchor`, so Chat places the thumbnail at the row that produced it. A claude image block (`[image]`) has no path and lists nothing. A timestamp is `0` only when the file it falls back to cannot be stat'ed: a manifest row whose `ts` is missing or unparseable (aeye's own `-0700` layout and RFC 3339 are both tried) falls back to its numeric `mtime` field and then to the manifest file's own mtime (`media/manifest.go` `manifestTS`), and a transcript row with no usable ts falls back to the transcript file's own mtime (`media/transcript.go` `transcriptMTime`), so an entry is never placed before everything by a zero.
- **Allowed roots.** A path is listed only if it resolves to a regular file under one of: the images dir, `/tmp/houston-*` (`saveImages`' literal `/tmp`, and the base name must start `houston-`, so the temp root is not the whole of `/tmp`), `<status-dir>/attachments` (`saveLaunchImages`' dispatcher launches), or the run's worktree. Containment is `filepath.EvalSymlinks` on both sides then `filepath.Rel`, so a symlink that leaves a root is refused even when the manifest lists it, and macOS's `/tmp → /private/tmp` does not split an upload from its root. Listed ⇒ servable: `Resolve` rebuilds the same list, so an id that is not listed for this run is a 404 and no client-supplied path ever reaches the filesystem.
- **Variants** (a diagram's four files; a plain image lists only `dark`, its own path):

  | variant | file |
  |---|---|
  | `dark` | the row's `path` (the `-dark.png`) |
  | `dark.svg` | the row's `vector` (the `-dark.svg`) |
  | `light` | `path` with `-dark.` rewritten to `-light.` |
  | `light.svg` | `vector` with `-dark.` rewritten to `-light.` |

  A variant the entry does not list (a diagram whose light pair is missing) is a 404, never a silent fallback to another file. The entry lists no URL: the client composes `/api/runs/${run.id}/media/${entry.id}/${variant}` from the run id it already holds, so a peer run's thumbnails (the shell's `peer-NAME.<id>`) are fetched back through that peer.
- **Routes** (`server/media_api.go`; both modes, behind the `/api/` auth gate, both `peerOr`-forwarded to the peer that hosts the pane): `GET /api/runs/{id}/media` → `{"media":[Entry…]}`, oldest first, capped to the newest 200; `GET /api/runs/{id}/media/{mediaId}/{variant}` → one listed file. A run with no `Session` has no transcript, so the listing is 404 `no chat` (the same contract as chat). Ladder: 503 no registry · 404 `no such run` · 404 `no chat`; file: 404 a variant that is none of the four or an id `Resolve` does not find, 404 unreadable, 413 over 16 MiB. A gallery of N thumbnails is served from one listing: `media.Cache` (a short TTL, at most 32 runs, LRU) is keyed on the inputs' derived signature — ids, session, worktree, roots, and the manifest and transcript files' `(path,size,mtime)` — so one transcript parse serves N file requests and an appended manifest line misses.
- **Headers.** `Content-Type` from the image extension allowlist (`png`, `jpg`, `jpeg`, `gif`, `webp`, `bmp`, `svg`), `X-Content-Type-Options: nosniff`; `Cache-Control: private, max-age=31536000, immutable` under the images dir's `diagrams/` (content-addressed renders) and `private, max-age=60` otherwise. An SVG also gets `Content-Disposition: inline` and `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; font-src data:; img-src data:; sandbox` (`relayMediaSVGCSP` on the peer relay): script stays impossible (`script-src` falls back to `default-src 'none'`, and the empty `sandbox` withholds `allow-scripts`), while a d2 render's labels keep rendering — it embeds its own inline `<style>` and an `@font-face { src: url(data:font/woff;base64,…) }`, and a bare `default-src 'none'` would drop both. Across a peer hop the file keeps this `Cache-Control` and, for an SVG, this CSP (`docs/reference/federation.md` "Forwarding").
- **UI.** `useRunMedia(run)` (`ui/src/fleet/useRunMedia.ts`) fetches the listing once per run. ChatTab places a `MediaStrip` of `MediaThumb`s after the row carrying an entry's `Anchor` (`mediaForItem`, `ui/src/fleet/mediaModel.ts`; `ChatMedia.tsx` holds `MediaStrip`/`MediaThumb`) and one trailing strip after the optimistic bubbles and before the working rows (`trailingMedia`, the same module), so an entry newer than every item still shows. `MediaTab` is the gallery: newest-first tiles with the diagram or file name and its `Source` (`d2`, `Read`, `upload`, a tool name), empty and error states. A thumbnail or tile opens `MediaLightbox`: pinch/pan clamped to 1×–6×, double-tap to 2.5×, swipe left/right to navigate, swipe-down (not zoomed) or `Esc` to close, and a share/download button. The theme picks the raster (`pickVariant`, dark default, `useThemeLight` observes `<html>`'s `class`); a diagram at zoom uses its SVG variant (`svgVariant`) when the entry lists one and the raster otherwise.
- **Live updates.** No new stream and no polling: the fleet SSE the client already reads re-emits the run when `runs/registry.go` `runSignature`'s fan-out fields change — `activity.tool`, `activity.message`, `activity.turn` and `state` among them (`runSignature` carries no `updated_at`, so a move of that field alone fans nothing out), and `useRunMedia` refetches on that change, debounced about 1 s. Its `mediaKey` also includes `run.updated_at` at no cost: the client's `Run` object is only ever replaced by an event that already passed the fan-out. Rendering a diagram is a tool call, so `activity.tool` moves and the new entry appears without a reload; a run that reached `done` still refetches when a real event arrives.


### Links in plain-text surfaces

`fleet/LinkifiedText.tsx` turns bare `http(s)://` URLs into `target="_blank" rel="noopener noreferrer"` links in places that are not rendered as markdown: question text and read-only option descriptions (`questionParts.tsx`), user bubbles (`CollapsibleText`, preview and expanded text) and the permission bar's question and detail. Other schemes stay plain text; trailing punctuation and an unbalanced closing `)`/`]` are not part of the URL. Never linkify inside a button (the picker's pick labels and descriptions): a link there is invalid and steals the select tap. The permission bar's detail is therefore a plain block with a separate Show more/Show less button, not a tappable button itself.
