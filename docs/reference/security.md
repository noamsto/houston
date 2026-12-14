# Security

Token gate, Origin and Host allowlists, peer tokens.

Moved verbatim from the root `CLAUDE.md`; section headings are unchanged.

## Security

**Token-gated API.** On first run houston generates a random token into
`<status-dir>/token` (`0600`). Every `/api/` request must present it as the
`houston_token` cookie, an `Authorization: Bearer` header, or a `?token=` query
parameter. The query parameter is accepted **only on a WebSocket upgrade**,
which is the one request a browser can't attach a header to; everywhere else it
would just leak the token into history and proxy logs. Loading the SPA issues
the cookie as an httpOnly `SameSite=Strict` response cookie, so a browser that
has opened the UI once authenticates transparently on every subsequent call.
The cookie is issued **only to connections from a loopback address**, decided
from `r.RemoteAddr` alone (`X-Forwarded-For`, `X-Real-IP` and `Forwarded` are
ignored), because the Host allowlist admits the Tailscale names and so cannot
keep a network client from loading the page. A browser reaches a non-loopback
houston through a local reverse proxy, an SSH tunnel or another houston's Fleet.
A local proxy arrives from loopback, so every client it admits receives the
token: the proxy must authenticate or restrict who can reach it. A non-loopback client still gets the page but no token, so its API calls get
401; peers keep authenticating with `Authorization: Bearer`.

**Origin allowlist.** Requests are checked against same-origin plus, under
`-debug`, the Vite dev server — covering both the HTTP API and the WebSocket
handshake, so a page from another origin is refused even with a valid token.

**Host allowlist.** Origin checking alone cannot stop DNS rebinding: a rebound
attacker controls both `Host` and `Origin`, so they always agree. houston
therefore pins the `Host` header, derived from what the machine knows about
itself — `os.Hostname()`, its Tailscale address (CGNAT `100.64.0.0/10`), the
reverse-DNS name of that address, and loopback literals. It never resolves a
client-supplied name, because under rebinding that resolves to us and would
validate the attacker's own claim. An unrecognised `Host` gets **421** and, more
importantly, is never issued a token. If you reach houston by a name it can't
derive — a reverse proxy, custom DNS — add it with `-hostname` (repeatable).

`-no-auth` disables the **token** only. Origin and Host checking still apply:
turning off authentication shouldn't make the server cross-origin drivable.
It also turns off forwarding to peers (403 `peer actions need auth`, no
forwardable caps), since a forward acts on the peer with the peer's token.

**Transcription egress.** `POST /api/transcribe` forwards a recorded clip plus a vocabulary prompt (crew codenames, project and branch names, task titles; the Gemini backend gets no task titles, see below) to the single endpoint named by `-transcribe-url`: the only extra egress it adds. The client cannot choose the URL, model or prompt; redirects are not followed; `http` is accepted only for loopback hosts. An optional key (`-transcribe-key-file` or `HOUSTON_TRANSCRIBE_KEY`) is sent only as that request's bearer header and is never logged; clips, prompts and transcripts are not logged either. The route is behind the same token, Origin and Host gates as the rest of `/api/`.

**Gemini egress.** With a Gemini key (`-gemini-key-file`, else `HOUSTON_GEMINI_KEY`), houston sends text and audio to the one endpoint named by `-gemini-url` (`https`, or `http` to a loopback host; no credentials in the URL; redirects are not followed). Two things leave the machine, each only on a user action:
- **Narration**: the cleaned text of one assistant message (`speech.Speakable`: code blocks, tables, links, paths and ids reduced to short phrases, clock times spoken as words, at most 5 parts of 600 runes), when someone presses Play or has Listen on. `GET /api/runs/{id}/chat/speech` takes a message reference (`epoch`, `seq`, `part`), never text, so only text already in a transcript houston serves can be sent. Local runs only: a `peer-` run id is 403 and never forwarded.
- **Dictation**: with `-transcribe-url` unset and `-gemini-transcribe-model` non-empty, `POST /api/transcribe` sends the recorded clip plus the vocabulary prompt (see "Transcription egress") to Gemini. `-transcribe-url` wins when set, and Gemini then receives no dictation. The request also carries the operator's thinking level (`-gemini-transcribe-thinking`), never request text. With Gemini the vocabulary carries names only (agent name, codenames, projects, glossary, branches) and no task titles: a title is text an outsider can influence, and Gemini follows instructions in its prompt.

Every request carries `"store": false`. The key is read once at startup (file at most 4 KiB, trimmed, no whitespace or control characters) and removed from the environment before any child process starts. It is sent only as the `x-goog-api-key` header, is redacted from upstream error text before that text is capped, is never logged and never reaches the browser; load errors do not carry it. Upstream calls time out after 60 s, and the browser never names the URL, model, voice or prompt. Neither text, clips nor transcripts are logged.

Synthesized clips are cached at `<status-dir>/speech-cache/` (directory `0700`, files `0600`), one WAV per part named by a hash of model, voice, style and part text, bounded to 64 MiB (oldest by mtime evicted). The cache holds spoken agent replies at rest. The narration GET bills upstream and writes that cache on a miss, which a GET normally does not. It is idempotent per content hash (a repeat is served from disk, and concurrent identical requests share one upstream call), and like every GET it relies on the `SameSite=Strict` cookie plus the Origin and Host gates rather than a request-body check. It sits behind the same token gate as the rest of `/api/`.

`/api/debug/pprof/` (`net/http/pprof`) is registered only under `-debug`, and
sits behind the same token and Host gates as the rest of `/api/`.

**Peer tokens.** A peer's token (`-peer`/`-peer-token-file`, see "Federation (peers)") is sent only as an `Authorization: Bearer` header to that peer's own URL: the source's client uses no proxy and follows no redirect (forwarded requests and the terminal WebSocket use the same transport, dial, token and cleartext-hop check, and a forwarded request is built from scratch, so the browser's cookie, `Authorization`, `Origin` and `?token=` are never sent to a peer), a bad token file shows up as a health class, and the token is never logged or returned by `/api/hosts`. Plain `http` to a peer is refused at startup by the URL rule (loopback or tailnet names and addresses only) and again at dial time unless the connection is loopback or has tailnet addresses on both ends (class `insecure`, before any byte is written), so a name that resolves to a public address never gets the token in cleartext. An IPv4 tailnet hop also needs the local address on a Tailscale interface (`tailscale*`, or `utun*` on macOS), since `100.64.0.0/10` is also carrier-grade NAT space, so a `100.x` uplink address with tailscaled down is refused. Residual: on macOS another VPN's `utun` interface holding a `100.64/10` address still passes; use `https` to rule that out. The peer's own token, Origin and Host gates apply to the dial as to any client.

This model is the primary defense; the following are additional layers:
1. Default bind: `127.0.0.1:9090` (localhost only)
2. Browser access through a local reverse proxy that restricts its clients (Tailscale Serve admits the whole tailnet)
3. Or SSH tunnel: `ssh -L 9090:localhost:9090 host`

## Crew actions

`POST /api/runs/{id}/crew/action` (dispatcher mode, 404 in tmux mode) lets the UI run a verb crew itself offered for an attention item (`runs/crewview.go`, `server/runs_crewaction.go`, `crewview/action.go`). It runs a command, so each rule below closes a specific hole:

- **No client argv.** The body is `{item, text?, confirm?, pr?}`: an item id, never a command (`pr` is required with `confirm` on a merge). The server looks the id up in its own current view for that run's bus (`ownedItem`: same crew, and the run's branch for a worker or a branchless item for a dispatcher), so a client cannot name another crew's or worker's item. The wire (`crew.attention`) carries `action.{verb,label,command,needs_input,pr}` for display; the argv never leaves the server.
- **Allowlist by exact shape** (`crewview.Check`). Only `peek` (runs `where`), `nudge`, `reply` and `merge`, each with the exact argv after `crew` that houston derives from the item (`--crew` matching the item's crew, the item's branch or worker, `reply`'s last word the `<text>` placeholder, `merge <pr> --crew <crew>`). A producer's argv that differs, a verb outside the list, an origin other than `local` or `remote_worker`, or an `argv[0]` whose base name is not `crew` is 403 `not executable`, so a compromised or newer crew cannot make houston run an arbitrary command.
- **houston runs its own `crew`.** `argv[0]` is never executed; `server/crew_exec.go` runs the binary resolved once at startup (`resolveCrew`: the tmux server's PATH ahead of houston's own, `mode.Find`) with `argv[1:]`, directly (no shell), with cwd the git root the view was started in. The same binary serves the view stream and `/reply`.
- **Environment stripped.** The view stream (`crewview` `strippedEnv`) and the action (`strippedCrewEnv`, `server/crew_exec.go`) run without `CREW_BIN`, `CREW_ID`, `CREW_WORKER_ID`, `TMUX_PANE` and `DISPATCH_SPEC`: `crew dash` folds `CREW_BIN` into every argv it prints, so an inherited value would put another program in `argv[0]`, and the others would make crew act as houston's own pane or worker. The action then sets `CREW_ID` to the item's crew.
- **Merge needs confirmation, bound to the PR.** The request carries `pr`. `merge` without `"confirm": true` is 428 `{"confirm": "Squash-merge PR #N?", "pr": N}` and runs nothing; a confirm with a missing or stale `pr` is 409 with the same JSON naming the current PR, and nothing runs, so a confirmation for one PR cannot merge another. `crewview.Check` requires the item's PR to be > 0. The UI asks inline. It is the only irreversible verb.
- **Reply text** is required for `reply` (empty or over 8 KiB, `crewview.MaxReplyText`, is 400) and replaces the placeholder as one argv element; it is the only client-supplied content, and a `--` precedes it so a leading dash is not a flag. Body over the size cap is 413.
- **Timeouts**: 15 s, 120 s for `merge` (it waits on `gh` and the remote); a timeout is 504. The action runs under `context.WithoutCancel(r.Context())` plus that timeout, so a dropped client never kills a merge half-way. `runCrew` puts crew in its own process group and, on timeout, SIGTERMs the group (a `gh` left running would finish the merge unobserved), then waits the 2 s `WaitDelay` for pipes held by a grandchild.
- **Never forwarded to a peer.** The route is `localOnlyRun`: a `peer-` run id gets 403 `peer actions are not available`, and the peer source's `sanitise` (`peer/source.go`) drops `action` (and with it `action.command`) from every mirrored run's attention items; only a non-executable item's top-level `command` survives, so a mirrored run never offers a button.
- **Logging.** One line per attempt with run id, item kind, verb and status; never the text, argv, item message or command output, which carry task content.

**Owner-authority boundary (super agent, #419).** The owner's words to the super agent reach it only as keystrokes into its pane, through the pane routes: `POST /api/runs/{id}/input`, `/answer` (both via `runPane`, with the point-of-use server check) and the terminal WebSocket; no route writes the bus on its behalf. `POST /api/runs/{id}/reply` refuses any `role: dispatcher` run (400 `run is a dispatcher`) before running anything. No allowlisted crew-action shape addresses the dispatcher: the only shape carrying owner text is `reply`, whose target is always `worker:<branch>`, and `shape` refuses a `nudge` whose worker contains `:` (a role-qualified target such as `dispatcher:<crew>`). A Super pin or label comes only from the crew layer's pid-verified discovery, never from a tmux option alone: `@crew_role=super` is a hint that makes a pane a discovery candidate, and any same-user process can set it, so on its own it pins nothing; it does label the pane `role: dispatcher`, and the pid check still gates every pin and join. Worker-addressed writes for super-crew workers (`reply`, `nudge`, `merge`) behave exactly as for any crew, with the same server-side argv, allowlist and merge confirmation. The super discovery adds only read-only crew execs (`crew crews`, `crew dash --view overview|events --crew`); the Super run's Restart and Close are refused (409 `the super agent is managed on its host`), and so are a pane tagged `@crew_role=super` (`super_pane`) while its discovery fails and it shows as an ordinary dispatcher. The tag only ever refuses or labels a pane a dispatcher (it never pins), so forging it can relabel a pane `role: dispatcher` and lock its own Restart, Close and Reply. The super bus joins its crew only to the pid-verified pane, and pins only that crew.

**Chat thread of a super crew (display-only, #422).** A super run's Chat thread is composed by
scanning the live session's transcript directory for `*.jsonl` files whose first user turn opens
with the launcher's handoff prompt naming that crew id (`server/chat_chain.go`), so any same-user
process that can write into that directory — an agent with a shell, typically — can add a file that
renders as content in the owner's chat thread. It is display-only: nothing in it can trigger an
action, authorization, dispatch or merge, and `/answer` still reads its tool call from the live
session's own transcript (`s.chat.ChatTool`, never the thread), then types into the live pane.
