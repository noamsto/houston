# Phone app and notifications

Read when changing the PWA install (manifest, service worker, icons), Web Push (subscriptions,
VAPID keys, payload, endpoint validation), the notifier's push triggers in `server/notify.go`, the
owner-input stamps, presence suppression, the icon badge (`ui/src/fleet/useAppBadge.ts`) or the SPA
cache headers.

houston installs as a home-screen web app (manifest, icons, apple meta tags, a service worker
with no `fetch` handler) and, once the owner enables notifications from a tap, it can push a
notification while the app is closed. The assets live in `ui/public/` (`manifest.webmanifest`,
`sw.js`, `icons/`); the transport and storage in the Go package `push/`; the routes and the
trigger logic in `server/` (`push_api.go`, `presence.go`, `notify.go`).

## Installing on iOS

- **Safari → Share → Add to Home Screen.** A home-screen icon is the only iOS install path, and
  the app then opens standalone (no Safari chrome, `display: "standalone"` in the manifest).
- **iOS 16.4+ is required for Web Push.** iOS denies notifications to a plain Safari tab and to a
  home-screen app on an older iOS; only a home-screen web app on 16.4 or later gets a
  `PushManager` at all. The icon opens the manifest's `start_url` (`/#/fleet`) as its own
  standalone window, so Back/Forward and the hash routes behave as they do in the browser.
- **A secure context is required.** Service workers, `PushManager` and installability all need
  https or loopback. A houston reached at `http://<lan-ip>:9090` gets no install option and no
  push; add a name with `-hostname` and front it with a reverse proxy that serves it over https,
  or reach it through an SSH tunnel to `127.0.0.1`, which is a secure context. The control says
  so when `window.isSecureContext` is false.

## Enabling notifications

The control sits in the mobile Fleet header (`ui/src/fleet/NotificationsControl.tsx`); the console
shell has its own list and no such control, because a desktop page that is not installed has no
badge and no push to give. It is a state machine:

| State | What the owner sees | What happens |
|---|---|---|
| not a secure context | an explanation that push needs https or loopback | nothing else is offered |
| installed? no | "Add to Home Screen, then enable notifications" | — |
| installed, permission `default` | an "Enable notifications" button | `Notification.requestPermission()` runs **inside the tap handler**, then `pushManager.subscribe({userVisibleOnly: true, applicationServerKey})` and a `POST /api/push/subscribe` |
| granted | "Notifications on", the two event checkboxes, an "off" action | the checkboxes show the `events` pair the subscribe route echoed (the store's answer; `localStorage`, `houston-push-events:<endpoint>`, mirrors it and is written on every toggle); a toggle re-POSTs the same endpoint with its full `events` pair and persists the echoed pair; "off" sends `DELETE` and returns to the hint. When neither the echo nor the device copy gives a pair, the control shows "Notifications are on", a hint and "off" — never a ticked box it cannot verify |
| denied | "Notifications are off in Settings" (iOS: Settings → Notifications → houston) | iOS does not re-prompt, so only the OS settings can undo it |

- **The tap is not optional on iOS.** A permission request outside a user gesture is refused, and
  `userVisibleOnly: true` is required or `pushManager.subscribe` rejects.
- **Every app open re-POSTs an existing subscription.** When permission is already `granted` and
  `pushManager.getSubscription()` returns one, the control re-POSTs it **with the `events` pair it
  remembers in `localStorage`** for that endpoint: that local copy is the only one that survives a
  prune (below), so a heal must carry it. When nothing usable is remembered the POST **omits
  `events`**, which is the only way to say "keep what you hold": a known endpoint keeps the flags
  the server already stored and a new one takes the store's both-on default, so opening the app
  never re-arms a trigger the owner switched off. The heal then renders and remembers the pair the
  `200` echoes back — the server's stored flags — rather than the flags it sent, so a device that
  lost its `localStorage` learns the stored pair. With neither an echo nor a remembered pair the
  pair is unknown, and the control renders no checkboxes rather than a guess (a ticked box over a
  guess would serialise it back to the store on the first tap). The route is idempotent on
  `endpoint`, so this heals an entry the server pruned without duplicating it.
- **A failed subscribe is visible.** If `pushManager.subscribe` resolves but the `POST` fails, the
  control shows the error rather than "Notifications on" — a subscription the server never stored
  would be silence.
- **No API, no control.** A browser without `serviceWorker`/`PushManager`/`Notification` renders
  nothing.

## What sends a push

Two edge-triggered triggers, both evaluated by the notifier goroutine in `server/notify.go`
against the run registry (subscribed before the first snapshot, so the first observation of a run
is an armed baseline and a restart cannot replay an episode that was already in progress):

**The startup window always opens.** `server.go` starts the notifier before the run sources feed
the registry, so even a non-empty priming snapshot races them (the hook, tmux and crew sources
report after it). The window lasts `armTicksMax` = 15 ticks (30 s at the default tick), longer than
the crew source's worst case first scan (5 s per repo dir plus 10 s per bus) — a budget, not a
proof: no observation the notifier can make shows that every source has reported, so there is no
earlier, honest close. Inside it exactly one thing is disarmed: a run's **first** observation is
baseline, never an edge, so a run blocked before houston started is recorded instead of pushed,
and a stamp it carries is not spent. A run the window already knows is observed normally, so its
blocked edge fires inside the window too. Every tick replays a fresh snapshot while the window is
open (Dirty alone would miss a source that has not reported yet), and that replay prunes nothing:
a run can be broadcast before it is listed in the composed snapshot, and pruning would delete the
baseline just recorded. After the bound an edge fires normally, and a run first seen blocked fires
as today — the absent→blocked edge is (b)'s, for a worker that asks before its first scan.

- **(a) A run you messaged finished its turn.** The handlers that carry the owner's own input
  stamp the run: `POST /api/runs/{id}/input` for a `type` of `text` or `image` (never `key` — an
  Esc, a Ctrl+C or an empty Enter is not a message to answer), `POST /api/runs/{id}/answer` on a
  successful step/choice/submit, and `POST /api/runs/{id}/reply` (dispatcher mode). The push fires
  once on the edge from a working state (`thinking`/`running`/`compacting`) to a settled one
  (`idle`/`done`/`failed`/`review`) after that stamp, and the stamp is cleared there. A stamp is
  also dropped when the run settles without ever working, and after 15 minutes, so an old stamp
  cannot fire on a later unasked turn. A `blocked` settle does not fire (a): (b) owns it. Raw terminal
  keystrokes over the pane WebSocket and crew actions are not stamped, so they never fire (a).
- **(b) A run needs you.** The edge into `blocked` from anything else, including from the run
  being absent — a run the window already knows fires it inside the startup window, while a run
  first seen inside the window records a baseline and does not. Two blocked episodes fire twice; a re-broadcast of the
  same still-blocked run fires once. Needs-you ⟺ `blocked` (`fleet-runs.md` "Needs-you"), so every permission dialog is an
  episode: three workers each raising one means three pushes. The `tag` collapses them in the
  notification centre, not in delivery — the needs-you toggle is the answer for volume.

Both are toggleable per subscription (`events: {reply, needsYou}`, both default on) through the
two checkboxes in the control, which shows the pair the store echoes (falling back to the copy
remembered in `localStorage`, `houston-push-events:<endpoint>`, and nothing at all when neither
exists) and persists each POST as it goes. A local run only
(`Run.Host == ""`): a peer run is mirrored state whose push belongs to the host that owns it, and
`/input`, `/answer` and `/reply` on a peer id are forwarded, so nothing stamps here and nothing
pushes for it.

**Suppressed while any houston client is visible.** Each page load mints an opaque id
(`crypto.randomUUID()`) and posts `POST /api/presence` `{visible: true, id}` every 20 s while
`document.visibilityState === 'visible'`, and `{visible: false, id}` on the tab going hidden and on
`pagehide`. The server keeps `id → last visible at` in process memory (never persisted, never
logged) and counts a client as visible while the stamp is under 60 s old; the window only covers a
frozen tab, so an explicit `false` ends suppression immediately. Deliberate consequence: a
desktop console left open at the desk also suppresses the phone's pushes. The heartbeats are
started from `ui/src/main.tsx` (`startPresence()`), alongside service-worker registration.

**Payload.** `{"title", "body", "tag", "url"}`, body clamped to 120 runes (never mid-rune).

| Trigger | title | body | tag | url |
|---|---|---|---|---|
| (a) | `"<super name> replied"` when the run carries `crew.super`, else the run's short title | the run's activity text, clipped to 120 runes; empty → a fixed sentence | `houston-run:<id>:reply` | `/#/fleet/<id>/chat` |
| (b) | `"<run title> needs you"` | the question/attention text, clipped to 120 runes; a block with no question text → `"waiting on you"` | `houston-run:<id>:needs` | `/#/fleet/<id>/chat` |

Tapping a notification focuses any open app window and posts it `{type: 'houston-navigate', url}`;
`ui/src/fleet/swNavigate.ts` routes it in place (`openRun`, no reload). Only with no window open
does `sw.js`'s `notificationclick` call `openWindow`. The body is the run's own activity/question text, unredacted: a
secret that appears in that text is sent to the push service, so the payload is a teaser for the
content, not a sanitized copy of it.

## The icon badge

`useAppBadge(runs, now)` is mounted in `ui/src/fleet/Shell.tsx` and calls
`navigator.setAppBadge(<fresh needs-you count>)` on every rerender, and `clearAppBadge()` at 0. The
count is the same `needsYou` predicate as the header badge (`ui/src/fleet/staleness.ts`), so it is
freshness-gated (≤ 1 h) and there is no second source of truth. Opening the app therefore clears
the badge by working the queue, not by opening it: blocked runs keep counting, which is the honest
number.

- **Set while houston is open only.** A closed web app cannot set or clear its own badge — iOS has
  no background badge API for web apps. The icon keeps whatever count it last got until the app is
  opened again.
- **The icon can disagree with the pushes.** A peer's blocked run that is not stale counts in the
  badge but never pushes from this host; the pushes are for local runs only.
- **A browser without the Badging API is untouched.** The hook guards on `'setAppBadge' in
  navigator` and swallows a rejected call.

## No background audio while the app is closed

iOS does not allow background audio for web apps, so narration cannot continue when the app is
closed or backgrounded. This is a hard platform limit, not a missing feature: on iOS playback and
the live stream pause when the screen locks or the tab is backgrounded (`chat.md` "Known limits"),
so hands-free reading needs the page in the foreground. The existing speak-a-message feature
(`chat.md` "Narration and talk") is where reading aloud stops.

## Server side

All four routes are behind the same token gate as the rest of `/api/`, exist in both modes (push
does not depend on the crew layer), and are never forwarded to a peer.

| Route | Body | Result |
|---|---|---|
| `GET /api/push/vapid` | — | `{"publicKey": "<base64url>"}` |
| `POST /api/push/subscribe` | `{"endpoint", "keys": {"p256dh", "auth"}, "events"?}` | `200` with `{"events": {"reply", "needsYou"}}` echoed — the flags the store holds for that endpoint; a known endpoint is updated in place (keys and `events`), never duplicated; an invalid one is `400` with the reason |
| `DELETE /api/push/subscribe` | `{"endpoint"}` | `204`, idempotent |
| `POST /api/presence` | `{"visible": bool, "id": "<opaque page id>"}` | `204` |

**VAPID keys.** One ES256 pair, generated on first use with `webpush.GenerateVAPIDKeys()` and
stored in `<status-dir>/vapid.json` (`0600`, temp file + rename). The private half is never logged,
never in a payload and never served; only `GET /api/push/vapid` exposes the public key, and only
behind the token gate. houston loads the pair before any source starts, so a corrupt or empty
`vapid.json` **fails startup** rather than silently regenerating — a new pair invalidates every
live subscription, and the owner must re-enable on each device. Restoring the file restores the
subscriptions.

**Subscriptions** live in `<status-dir>/push-subscriptions.json` (`0600`, atomic write):
`{"endpoint", "keys": {"p256dh", "auth"}, "events": {"reply", "needsYou"}, "created_at"}`, one
entry per endpoint, **cap 32** (a 33rd new endpoint is `400`; houston never evicts a live device to
make room). One mutex owns every read-modify-write — subscribe, unsubscribe, the prune below and
the cap check — so an atomic rename cannot lose a concurrent update. Subscribe is idempotent on
`endpoint`. A **missing** `events` object means both triggers on for a new endpoint, and on a known
endpoint it keeps the flags already stored — the nothing-remembered fallback of the mount-time heal.
A **present** `events` object fills the defaults for every field it omits and the fields it carries
win. Whatever the store ended up holding for that endpoint is what the subscribe response echoes
(`{"events": {"reply", "needsYou"}}`) — and it is `Add`'s return value, read in the same critical
section that wrote the row, so a concurrent prune or subscribe cannot make the echo describe a row
that no longer exists. The client therefore reads the stored pair instead of guessing it.

**A lost VAPID key file is not a clean restart.** A corrupt or empty `vapid.json` fails startup (above),
but a *missing* one is regenerated, and when subscriptions are already on disk one `slog.Warn` fires to
say so. Those subscriptions still carry the old `applicationServerKey`, so their pushes fail with a
non-404/410 error, the subscriptions are kept (see "Failed pushes"), and the phone silently stops
receiving — only the owner re-enabling notifications on each device fixes it.

**Sending** uses `webpush-go` (`Options{Subscriber, TTL: 300, VAPIDPublicKey, VAPIDPrivateKey,
HTTPClient}`), one POST per subscription whose `events` enables that trigger, each under the
server's `ctx` with a 5 s timeout, and a client that refuses every redirect. No `Topic` header:
RFC 8030 caps it at 32 base64url characters and a rejected `Topic` would land in the failure path
and prune a healthy device; the payload `tag` already collapses repeats in the notification centre.

**Endpoint validation (SSRF).** A subscription is accepted only if `endpoint` is an absolute
`https` URL, no userinfo, port empty or 443, host ≤ 253 bytes, URL ≤ 2048 bytes; the host is, or
ends with `.` +, `push.apple.com`, `fcm.googleapis.com`, `android.googleapis.com`,
`push.services.mozilla.com` or `notify.windows.com`; `p256dh` is 65 base64url bytes and `auth` 16.
houston never resolves the host itself and never follows a redirect, so a refused subscription
stores nothing — there is no path by which a browser, or a hostile page, points houston's POST at a
LAN address. `-no-auth` makes the routes reachable without a token as it does for every route;
validation still stands.

**Failed pushes.** A `404` or `410` from the push service means the subscription is gone, so it is
deleted. Every other error is logged with the status only — never the endpoint, which is a
capability URL — and the subscription is kept, so a push-service outage never unsubscribes a
healthy device.

## Residuals

- **The payload body is unredacted.** It is the first 120 runes of the run's own activity or
  question text, so a secret that the agent wrote into that text is sent to the push service
  (Apple/Google/Mozilla). Houston does not redact it and does not detect secrets in it.
- **A rotated subscription is silent.** `sw.js` has no `pushsubscriptionchange` handler, so a
  browser that rotates its endpoint (storage cleared, a reinstall) gets no pushes until the owner
  re-enables. The app-open re-POST covers the *pruned* case, not a rotated one.
- **"Notifications on" can be stale.** The control reads the browser's permission, not the
  server's store, so after a prune the phone still says on. The next app open re-POSTs the
  subscription and heals it; until then, no push.
- **Volume is unexamined by design.** Push volume is one notification per trigger, and
  `needs-you ⟺ blocked` means every permission dialog is an episode.
- **A push that arrives while the app is foregrounded but the owner is elsewhere still fires.**
  Suppression is server-side by presence, and the OS may also show the notification over the
  visible app; the `tag` collapses repeats in the notification centre.
- **No offline caching.** The service worker has no `fetch` handler: no fleet state or API data is
  cached, and the app is the same app offline as any other page (nothing) until it loads.

**Cache headers.** `SPAHandler` sends `Cache-Control: no-cache` for the HTML shell (`index.html`
and every SPA-fallback route), for `manifest.webmanifest` and for `sw.js`, and
`public, max-age=31536000, immutable` for everything under `/assets/` (Vite content-hashes those
names, so a URL's bytes never change); every other file gets no `Cache-Control` at all. The
service worker has no `fetch` handler, so a navigation always reaches the network and a deploy is
picked up on the next open — there is deliberately no offline cache, since stale fleet state is
worse than none.

## Microphone grant on iOS

A home-screen web app on iOS keeps a microphone grant only for the life of one page load, so any
fresh load prompts again. That is why a notification tap routes in place instead of calling
`openWindow`. Nothing else in the code reloads a page: there is no `location` assignment,
`client.navigate` or `controllerchange` handler, and `sw.js`'s `skipWaiting`/`clients.claim` swap the
worker under open pages without reloading them, so a deploy takes effect on the next cold load.

**Limit, not fixable from the page:** a cold start (after iOS killed the app, or the owner closed
and reopened it) prompts once. WebKit bug [327237](https://bugs.webkit.org/show_bug.cgi?id=327237)
(open, filed Oct 2026) reports that Home Screen web apps ask again on every launch with no
persistent option; the persistent "Allow" Safari offers per site does not carry over to the
installed app. No `navigator.permissions` signal was found that changes this, and none of it was
verified on a device.

**Does the hash route re-prompt?** Probably not on current iOS, but unverified.
[215884](https://bugs.webkit.org/show_bug.cgi?id=215884) ("getUserMedia recurring permissions
prompts in standalone when hash changes", filed 2020) reported that any hash change in standalone
mode reset the permission. A WebKit engineer asked reporters to retest on iOS 14.5; a reporter
confirmed the prompt no longer returned on every page (June 2021) but still returned after a
relaunch, and the same engineer said in Feb 2026 that the hash-only navigation "was" the cause,
before the bug was closed as `CONFIGURATION CHANGED` (Oct 2026). The bug names real hash
navigations (an `<a href="#">` click). A comment from Oct 2026 asserts that "hash change or
pushStates" prompt again, but nobody confirmed or refuted it. Houston's `navigateHash` never
performs a real hash navigation: it calls `pushState`/`replaceState` and then dispatches a synthetic
`hashchange` itself. Rewriting the router to avoid any URL change on
a notification tap would touch every route hook (they all read `location.hash`), so it is not done;
the notification tap uses the same `openRun`/`navigateHash` path as an in-app tap.

**The larger trigger is idle time, not navigation.** The same thread (comment 15, Jan 2021)
describes the rule as: while capture is ongoing the prompt does not return for 24 hours; with no
capture ongoing it returns after about a minute of inactivity, "the same behavior as Safari". A
2023 comment is consistent with that in standalone mode ("more than 1 minute apart"). Houston stops
each dictation stream when the clip ends, so a second dictation more than a minute later may
prompt again, with or without a notification tap. That thread is about WKWebView and Safari; it
does not describe Home Screen apps directly.

**Option, not shipped: one live `MediaStream` per page.** Keeping a microphone stream open (tracks
enabled, or `track.enabled = false` while idle) would count as ongoing capture and avoid the idle
re-prompt. The cost is iOS's orange microphone indicator for as long as the stream is held (a muted
track may still keep it lit; unverified), a battery cost, and a stream that must be re-acquired
after the app is backgrounded. That is a privacy-visible change, so it needs the owner's choice and
is not built. Recommendation: keep the current per-clip streams, and check on the iPhone whether
the prompt follows idle time or the notification tap before deciding.

## Verification status

The iOS install and notification steps were not verified on the development host (there is no
WebKit there); they are from Apple's documented behaviour and the code, not from a device. The
browser-side checks ran in Chromium, and the notification control and the badge are covered by
Vitest with the APIs mocked (`NotificationsControl.test.tsx`, `useAppBadge.test.ts`,
`presence.test.ts`, `main.test.ts`). Confirm on the phone before trusting the install path.

## Update notice

`GET /api/build` reports the revision houston runs (`-X .../server.buildRevision`, stamped by `flake.nix` from the flake's `shortRev`; else the Go VCS settings; else `dev`). The Nix build has no commit subject, so `subject` stays empty there. `useBuildNotice` (mounted in `Shell`, so both layouts) remembers the revision the page loaded with and re-checks on every stream reconnect and every five minutes; a different non-`dev` revision shows `UpdateNotice` (Reload and dismiss) once per revision. If any run is in Driving mode and no narration is loading or playing (`isNarrating`), it also plays the `cueUpdated` tone. The route is local only.
