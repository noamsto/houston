# Plan: the super crew as one continuous conversation (#422)

Spec: `SPEC.md` (accepted at the spec-critic revision cap; its last blocking finding — `chatStart`
reading the process-wide `s.chat` instead of the run's source — is folded in as step 5 and recorded
as an escalation in the PR body).

Orchestration consult: not run. Survey trips = none: one new seam (a composite `chatSource`) inside
`server/`, one accessor in `hub/chat.go`, one display rule in `chatModel.ts`; no shared interface
outside the chat path changes and no cross-package contract moves beyond the five methods the chat
routes already call.

## File list

| file | purpose |
| --- | --- |
| `server/chat_chain.go` | new: scan the live transcript's directory, classify each file's first user turn against the handoff prompt for a crew id, cache older files by size/mtime (negatives included), a file's head only from a positive classification, and the live file by hub epoch || `server/chat_thread.go` | new: the composite `chatSource` — segments, global seq, markers, hidden flag, id namespacing, epoch, paging/since/tool |
| `server/runs_chat.go` | `chatRun` returns the run's source; `chatStart` takes it; page/stream/tool use it; comment on the epoch check |
| `server/speech.go` | speech folds over the run's source (thread for a super run) |
| `hub/chat.go` | one accessor: a hub session's transcript path |
| `hub/chat_test.go` | the accessor's own test (path, unknown session, empty path) |
| `server/chat_chain_test.go` | new: classification, count cache, crew-id boundary, pi shape |
| `server/chat_thread_test.go` | new: seq axis, markers, hidden, epoch, page/since/tool, degradation |
| `server/runs_chat_test.go` | `fakeChat` gains `ChatPath`; thread endpoint tests (page, stream, tool, cursorless) |
| `server/speech_test.go` | narration of an older-segment message |
| `ui/src/api/chat.ts` | `ChatMeta.hidden` typed field |
| `ui/src/fleet/chatModel.ts` | `session-start` divider label + divider time, skip `_meta.hidden` |
| `ui/src/fleet/chatModel.test.ts` | unit cases for the label, the time and the skip |
| `ui/src/fleet/ChatTab.test.tsx` | one appended rendered test: earlier session via "Show earlier" |
| `ui/src/fleet/ChatTab.tsx` | **not touched** (it renders `DividerItem.text` as it stands) |
| `docs/reference/chat.md` | document the thread, the chain source, the divider, the residuals |
| `REVIEW_NOTES.md` | worker-local ledger (never committed) |
| `docs/superpowers/plans/2026-12-11-super-chat-thread.md`, `docs/diagrams/*` | the plan doc and the two rendered diagrams |

Nothing outside this list. `ui/src/fleet/ChatTab.tsx`, `crewfeed/`, `speech/`, `crewview/`,
`runs/`, and `ui/src/fleet/ChatTab.tsx`'s neighbours (`chatMarkdown*`, the block CSS) are not
touched: #445/#446/#447 own them.

## Steps

- [ ] **Step 1: chain classification** — write `server/chat_chain_test.go` first, with these cases
  that fail against a missing function: (a) a temp dir holding two claude-shaped JSONL files whose
  first user turn is `Handoff: you are a fresh dispatcher session for crew 1-2, replacing …` and one
  whose first turn is something else → `scanChain` returns the two matched, in start-time order,
  with their update counts; (b) a file whose first turn names crew `1-20` is *not* matched for crew
  `1-2`; (c) a file whose first turn is the prompt but is newer than the live file is excluded from
  the older list **and** returned as the live classification, so the live file itself is always
  classified; (d) a pi-shaped file (`{"type":"session"}`,
  `{"type":"message","message":{"role":"user",…}}`) is matched with its count and start; (e) a
  live file whose only records are non-user bookkeeping lines → `live.crew == ""`, then append the
  handoff line and re-scan → matched (proves the live file's negative is not latched); (f) a chain file
  with a garbage line → skipped, `err == nil`, the other files still classified; (g) a missing
  directory → empty older list, zero live, `err == nil`; (h) the same file reachable twice → deduped
  once; and (i) an older segment whose first-user-turn time cannot be parsed (`startTS == 0`) sorts
  **last**, after every timed segment, never first; (j) a neighbour session whose head names another
  crew is answered from the head cache, so its version entry is unchanged after it grows a turn
  with the same first line (no re-decode); (k) a file whose first line is rewritten is re-classified
  both ways (no stale match, no stale non-match); (l) an older transcript whose head is bookkeeping
  gets no head entry but a version-keyed negative, is re-decoded when it grows, and becomes a
  segment once its prompt lands (the same for pi's `session` header). Then write
  `server/chat_chain.go`: `scanChain(dir, agent, crewID, livePath) (older
  []segment, live inviteInfo, err error)` where `live` carries `{path, firstID, startTS, crew}` for
  the live file even when it does not match (its start time and first-turn identity still place the
  marker and hide the prompt). **Three caches, one mutex, package-level** in
  `server/chat_chain.go` (no `*Server` field, so no `server/server.go` edit): `older → (size,
  mtime) → {count, startTS, firstID, crew}` for **older** files only, which also holds the negative
  "no first user turn yet", so that file is decoded once per version and re-decoded as soon as it
  grows — never latched; a `head → first-line hash → {crew, startTS, firstID}` entry written
  **only** from a positive classification and answering only a file whose head names another crew,
  so a growing neighbour session with a stable first line is not re-decoded; and a `live → (path,
  hub epoch) → {firstID, startTS, crew}` entry that is never re-read while the key holds (a live
  transcript grows on every append, so a size/mtime key would re-decode it per poll), whose
  negative lives in no cache at all and is recomputed per request until it turns positive; each
  test case uses its own `t.TempDir()` so entries cannot collide. `chat.For(agent) == nil`, a
  missing dir, or a file that fails to parse degrades (nil reader / skipped file), never a panic.
  Prove: `nix develop -c go test ./server -run TestScanChain -v` → 12 PASS; `go vet ./server`.

- [ ] **Step 2: the transcript-path seam** — add `TestChatPathAccessor` to `hub/chat_test.go` first
  (an existing hub in that file's style: a known session's path is returned, an unknown session is
  `ErrNoChat`, and a session with an empty `transcriptPath` is an error rather than `("", nil)`);
  then `(*Hub) ChatPath` in `hub/chat.go` reading `h.sessions[sid].transcriptPath` under `h.mu`. In
  `server/runs_chat_test.go`, give `fakeChat` a settable `ChatPath`, and add the method to
  `server/runs_chat.go`'s `chatSource` interface. Prove: `nix develop -c go build ./... &&
  nix develop -c go test ./hub -run TestChatPathAccessor -v && nix develop -c go test ./server -run
  TestRunChat -v` → PASS; `git diff --stat hub/chat.go` shows the accessor only.

- [ ] **Step 3: the thread, its seq axis and its epoch** (implement: escalated — subtle concurrency:
  a mutex-guarded chain cache plus seq/epoch consistency that every chat route depends on) — write
  `server/chat_thread_test.go` first: the temp dir holds **both** files (older `s-old` with 3
  updates; the live file, which is also the fake hub's `s-live` source, each first turn the handoff
  prompt), and the fake hub carries the 4 updates whose ids the live file's reader produces. A
  built thread answers `ChatPage(0, 50)` with 8 updates in order — `s-old` 1..3, marker at 4
  (`_meta.origin == "session-start"`, `ts` = the live/old file's start, `id ==
  "session-start:<key>"`), `s-live` 5..8 — each `id` namespaced and each `seq` global, `total ==
  8`; **the first user turn of both segments** (`s-old` 1 and the live segment's first update)
  carries `_meta.hidden == "handoff"`; `ChatPage(before=5, limit=2)` returns the marker and
  `s-old` 3; `ChatSince(epoch, 0)` returns the marker plus the live segment only; `ChatSince(epoch,
  4)` is ok, `ChatSince(otherEpoch, 4)` is not ok, `ChatSince(epoch, 3)` is not ok; a **trimmed live
  ring** (a fake hub seeded with 600 updates then `dropOldest(101)`, so the ring holds 501..600)
  answers `ChatSince(epoch, 0)` with ok and marker 4 followed by the ring's held range 501..600,
  contiguous; a live session with **zero** updates answers the newest page as the marker plus the
  previous segment's tail; `ChatEpoch` is stable across a live append and changes when the chain
  gains a segment; `ChatTool` finds a tool call that lives only in the old file. Then write `server/chat_thread.go` implementing the spec's
  steps 2–8: `segment`, `prefix`, `total`, `marker`, `decorate` (id prefix, seq rewrite, `_meta`
  copy before `hidden`), `page` walking segments backwards, `since`, `epoch`, `subscribe`, `tool`,
  the live segment composed from step 1's live classification + the hub's `total`, and the
  post-build epoch re-check that falls back to the newest page. Prove: `nix develop -c go test
  ./server -run TestChatThread -v` → PASS; `nix develop -c go test -race ./server -run
  TestChatThread` → PASS.

- [ ] **Step 4: wire the routes** — in `server/runs_chat_test.go`, add the endpoint cases first.
  The fixture is composed from three deltas **on one key** (`%42`, so all three share the run id
  `pane-42` — `composeLocked` composes per key, and a `claude/s1`-keyed hooks delta would be a
  different run with `Session == ""`): a tmux-source delta (`termDelta`'s `%42` shape, `Tmux:
  &runs.TmuxRef{PaneID: "%42"}` on the live pane), a crew-source delta (`Crew:
  &runs.CrewRef{Name: "c-1", Super: true}`, `runs_super_test.go`'s style) and a hooks delta
  (`Session` = the fake hub's session) — see `runs_super_test.go`'s `superDeltas` and
  `runs_terminal_test.go`'s `termDelta`. The temp dir holds the live transcript **and** one older
  matching transcript. Widen `newChatStreamServer` (`server/runs_chat_test.go:465`) from `*fakeChat`
  to `chatSource` so the stream cases compile. Cases:
  `GET /chat` 200 with 8 updates, marker between, `more: false`; `GET /chat?before=5&limit=50`
  returns the older segment and `more: false`; `GET /chat/stream` with **no cursor** → the first
  event is `<thread epoch>.8` (the catch-up batch's last seq, marker 4 plus live 5..8 in one
  `updates` payload), never `reset`, and no event ever ends at `.4`;
  `GET /chat/stream?after=<epoch>.4` → the live updates only; a **trimmed live ring** variant of the
  cursorless case (`newFakeChat(600)` + `dropOldest(101)` before the server starts) → the first frame
  is `id: <thread epoch>.600` and `frameSeqs` starts at the marker 4, i.e. never `reset`; the
  untrimmed case asserts the whole frame's seq set with `frameSeqs(t, …)` (`4, 8`), not just the
  `id`; `GET /chat/tool/<old call id>` →
  200 with the old call's output; **the composed run still names the live pane**
  (`Tmux.PaneID == "%42"`, `Caps.Terminal`) and the chat page came from the thread, i.e. the
  composer's target is untouched; a super run with only its own transcript → exactly today's page
  (`more`, seqs, epoch of the hub session) and stream; a super run with no hub session → 404
  `no chat`. Then change `server/runs_chat.go`: `chatRun` returns `(runs.Run, chatSource, bool)`
  and resolves the thread via `scanChain` when `run.Crew != nil && run.Crew.Super &&
  run.Crew.Name != "" && run.Session != ""` (nil thread → `s.chat`); `chatStart(src chatSource,
  sessionID string)`; the four handlers pass `src, run.Session`; the 2 s stream check keeps the
  `run.Session` test and re-resolves the run's source every tick, comparing **that source's** epoch
  with the cursor's and resetting on a mismatch or an error (which covers a new session, a thread
  appearing when the handoff prompt lands, a thread going away, and a chain move — no separate
  chain-moved probe). The tick pays for that resolution, and the source decides the cost: a *super*
  run pays one `os.ReadDir` of the live session's transcript directory, one `stat` and a
  canonical-path resolution per `*.jsonl` in it, a first-line hash for every file the version cache
  does not answer, and (once a thread builds) one hub page for the live segment's count — every
  tick, even while the plain hub is what answers, because the scan is what decides; a non-super run
  pays a mode check and nothing else; `server/speech.go`'s `chatRun` call site is updated in
  this step so the package still compiles (its two `s.chat.ChatPage` reads move in step 5). Emit the
  degradation line here: on a super run whose chain degrades to the plain hub for a real reason (one
  segment, no chat reader for the run's agent, a scan that failed, or a live transcript that cannot
  be read at all), one **`Info`** line per run id
  per process (`super chat chain`, `run`, `crew`, `segments`, `matched`, `err` — the empty string
  when there is no error — counts only, no transcript text), `segments`/`matched` describing the
  chain the scan found (older + 1 and the older count when the directory could be listed, 0/0 when
  the scan could not run at all), pinned by
  a slog-capture test via `captureServerLogs` (`server/pane_ws_partial_input_test.go`) asserting
  the line appears once and holds no prompt text; the same assertion covers the broken-file (f) and
  missing-dir (g) shapes as well as the one-segment run, while the transient window in which the
  live transcript has no first user turn yet is **not logged at all**, whatever older segments the
  chain already holds (not a degradation — the next request builds the thread — and it spends none
  of the once-per-run guard). Prove:
  `nix develop -c go test ./server -run 'TestRunChat|TestScanChain' -v` →
  PASS (old and new cases); `nix develop -c go build ./...`.

- [ ] **Step 5: narration over the thread** — widen `newSpeechServer`/`newSpeechServerTimeout` in
  `server/speech_test.go` from `*fakeChat` to `chatSource` first, and add: the same three-layer
  two-transcript server, request `seq` = the first chunk of an assistant message in the older
  segment with the *thread* epoch → 200 `audio/wav` and the fake upstream was asked for exactly that
  message's text; a later chunk of that message → 404; a stale epoch → 409 `chat restarted`. Then
  change `server/speech.go`'s two `ChatPage` reads to use the run's resolved source. Prove:
  `nix develop -c go test ./server -run 'Speech' -v` → PASS; `nix develop -c go test ./speech` →
  PASS (the fold and the speakable text are untouched).

- [ ] **Step 6: the UI model** — in `ui/src/fleet/chatModel.test.ts` first: a `session-start`
  user chunk renders as a divider whose **text** matches `/^new session · \d\d:\d\d$/` (a
  TZ-independent assertion, since the formatter reads the local clock like `CrewFeedList.tsx`'s
  `clock()`), and a `user_message_chunk` with `_meta.hidden` renders nothing while the following
  assistant text still renders. Then `ui/src/api/chat.ts` gains `hidden?: string`; `chatModel.ts` gains the
  `session-start` label, the time folded into `DividerItem.text` (the untouched `ChatTab.tsx`
  `Divider` renders `item.text` only, so no `ts` field is added), the `HH:MM` formatter (local,
  duplicated from `CrewFeedList.tsx`'s private `clock()` until #445/#446 land a shared helper) and
  the hidden skip in `buildItems`. Prove: `cd ui && npx vitest run src/fleet/chatModel.test.ts` →
  PASS; `npx tsc -b` → clean.

- [ ] **Step 7: the rendered thread test** — append one test to `ui/src/fleet/ChatTab.test.tsx`
  beside the existing "Show earlier loads the previous page" case: page = the live session's two
  messages with the `session-start` marker as the oldest update, `earlier` = the previous session's
  message; assert the earlier message is absent until "Show earlier" is clicked, then the DOM order
  is earlier message → `new session` marker → live message; and a hidden handoff chunk in the page
  renders no bubble. Prove: `cd ui && npx vitest run src/fleet/ChatTab.test.tsx -t 'earlier session'`
  → PASS; the whole file still passes.

- [ ] **Step 8: docs, ledger and artifacts** — add a "The super crew's thread" bullet block to
  `docs/reference/chat.md` under "Chat": the chain source (transcript-dir scan on the handoff
  prompt's fixed opening + crew id, why the bus rows and the handoff file cannot supply it), the
  global seq axis and what it means for `epoch`/`after`, the `session-start` divider and the hidden
  handoff turn, degradation and its `Info` line, and the residuals (initial launch session, cwd
  change, per-restart count cost, pane move → new run id, past question cards read-only). Copy
  `PLAN.md` to `docs/superpowers/plans/2026-12-11-super-chat-thread.md` and render
  `docs/diagrams/2026-12-11-feat-422-show-the-super-crew-as-one-continuous-co-{issue,plan}.{d2,svg}`
  plus the `-dark.svg` of each (`d2 --theme 0 …`, `d2 --theme 200 …`). Keep `REVIEW_NOTES.md` at the
  worktree root **uncommitted**, holding the ledger plus the consumer map with a disposition for
  `ui/src/components/quickCommands.ts` `suggestedCommand` and `ui/src/fleet/RunDetail.tsx`'s
  `buildItems` preview and its `question` filter (a hidden update is simply absent from the items, a
  `session-start` divider is not a command or a question, and a past `AskUserQuestion` arrives with
  status completed so it renders read-only; an in-flight one would also fail closed, since `/answer`
  stays pinned to the live session). Prove: every claim in the doc's new bullets re-checked with
  `grep -n` against the code; `d2 validate` on each source.
- [ ] **Step 9: the gate** — run every CI command from the task's `## Acceptance`:
  `nix develop -c just build`, `go vet ./...`, `go test ./...`, `go test -race ./...`,
  `golangci-lint run`, `nilaway -include-pkgs=github.com/noamsto/houston ./...`,
  `cd ui && npx eslint .`, `cd ui && npx tsc -b`, `cd ui && npm test`, `just mod-check`, and
  `gofmt -l .` (empty). Expected: all green. Then run the `/deslop` skill over the branch (per
  `WORKER_SHIP`, before the push) and fix only what it finds.

## Acceptance mapping

| task `## Acceptance` item | settled by |
| --- | --- |
| Go test: super run with ≥2 engine-session transcripts including one from a different pane; chat returns all in order; composer/send target the current pane | step 4's endpoint cases (older transcript on disk, live in the fake hub; the run's `tmux`/`caps` untouched and asserted) |
| UI test: earlier-session message rendered and reachable by scrollback, with the boundary marker | step 7 (rendered ChatTab, "Show earlier"), step 6's unit cases |
| Handoff prompt turns hidden, with a test | step 3 (`_meta.hidden`), step 6 (skip renders nothing), step 7 (no bubble) |
| Narration can read an earlier message (item 2) | step 5 |
| CI commands pass, gofmt clean | step 9 |
