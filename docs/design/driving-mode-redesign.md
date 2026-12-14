# Driving mode: review and redesign options

Review of houston's driving mode (the full-screen "overlay" you use with the phone in a car), three redesign options, a minimal fix, and a separate review of the regular chat on a phone. Issue #473.

## Summary for the owner

### What is wrong with driving mode today

- **Problem 1, layout.** The reply pane is what gives way: 258 px of 844 at idle, 126 px in the countdown, 98 px after a failed send, 0 px on a short screen. **Reproduced**.
- **Problem 2, Retry and Discard cannot be pressed.** In Chromium the saved-clip row is hidden under the overlay, and a tap there starts a recording. In plain Chat the buttons work. The exact report ("appear but cannot be pressed") is **Not reproduced in Chromium emulation, cause by code analysis**.
- **Problem 3, Talk and "the bottom bar".** Talk takes every tap aimed at the bar: **Reproduced**. Talk visibly sitting behind the bar, or pushed off screen: **Not reproduced in Chromium emulation, cause by code analysis**.
- **Problem 4, no pause.** Narration can only be stopped or replayed. A missing capability, **Reproduced** as a behaviour.
- **No agent activity.** Driving shows "Idle" while the agent thinks or works. **Reproduced** (stubbed state).

### Leading hypothesis for problems 2 and 3 (unverified)

You see the bottom bar and the saved-clip buttons; Chromium paints the overlay over them. The explanation that fits best is a WebKit bug that clips a fixed overlay to a scrolling, z-indexed parent while leaving the clipped part tappable (WebKit bug 160953, https://bugs.webkit.org/show_bug.cgi?id=160953). It could not be tested here. Your phone model and browser are not confirmed.

### The three options

| Option | In one line | Effort |
|---|---|---|
| A, fixed zones | Status band, reply, one action row, big Talk. Buttons only | small to medium |
| B, whole-screen surface | The whole screen is the touch target; colour and sound say the state | medium |
| C, car stereo | Transport bar plus car and headset media keys | medium to large |

All three add pause and resume, a saved-offline Retry and Discard inside the mode (72 px buttons in A, 64 px in C; in B a tap anywhere retries and Discard sits in the 56 px mirrored row), and an "Agent activity" display (working, waiting on workers, reply ready, needs you, offline).

### Minimal fix

Take the overlay out of the scrolling parent (top layer), show the saved clip inside it with 64 px buttons, cap Talk's height. No pause and no activity display. Unverified on the device until you check.

### Recommendation

Minimal fix first, then Option A, then Media Session pause and resume (from C) as a small spike on top of A once checked on your phone. B is the boldest and the riskiest for accidental touches.

### Agent activity

Today the driver gets silence, then a sudden message. Every option shows and sounds the state (working, waiting on workers, reply about to be spoken, your turn). The minimal fix has none; a one-line status ride-along is optional.

### Regular chat: top three problems

1. Leaving driving mode drops you at the top of the thread with no "Latest" button. **Reproduced**.
2. The newest message slides out of view when the timeline shrinks (keyboard, draft growth). **Reproduced**.
3. A permission dialog leaves the thread almost no room on a small screen. **Reproduced**.

### Only you can answer

- Which phone, which browser, installed app or browser tab?
- With driving on, can you see the Fleet / Chat / Media bar at the bottom? (In Chromium it is fully covered.)
- Do you want car or headset keys to pause narration?

Full list at the end.

## How this was tested

- **Base commit:** `cb63580`. Every `path:line` below is valid at that commit.
- **Harness:** a scratch houston built from this branch, on a loopback port, with a private tmux directory, a fake Gemini and a fixture "super" run. The live houston and its tmux server were not touched. Screenshots show fixture data only.
- **Mode:** the harness runs houston in `-mode tmux`. Your houston runs in dispatcher mode. No dispatcher-mode scratch run was made. By code reading, the run-tabs bar is the same `.shell-tabs` element in both modes with 44 px buttons (`ui/src/fleet/fleet.css:324-338`). In dispatcher mode a super run with a crew name also gets a Crew tab (`ui/src/fleet/runTabs.ts:15`): four tabs plus Back instead of three, about 81 px wide instead of 108.7. Height and stacking are the same, so problems 2 and 3 do not depend on the mode.
- **Browser:** headless Chromium through `agent-browser`, mobile shell, at 390×844 (iPhone 14 preset) and 412×915 (Pixel 7 preset), plus an emulated 390×664 and, for the chat review, 375×667, 360×740 and 390×520.
- **Touch:** the tool has no touch-emulation switch, so `maxTouchPoints` is 0. Its `tap` sends real touch pointer events (`pointerdown` with touch, `touchstart`, `touchend`, `click`). The app does not branch on touch capability.
- **Stubs:** transcription answering 503 (page left online), delayed transcription, a long speech clip, a delayed speech fetch, a long reply, a failing `/input`, and a stubbed run state. A stub landing was first proved in plain Chat.
- **Not testable here, and it limits the findings named:** iOS Safari (WebKit cannot launch on this host), a real browser toolbar or dynamic viewport, an installed home-screen app, safe-area insets (`env()` is 0), real fingers, the virtual keyboard, a real agent (nothing answers a send), narration errors, a lost stream, live workers.
- **Raw screenshots** were taken at device scale 3 and resized before committing.

## Findings

Three labels are used, spelled exactly: **Reproduced**; **Not reproduced in Chromium emulation, cause by code analysis**; **Not a defect / works as designed**.

### Device-side cause for problems 2 and 3: leading hypothesis, unverified

In Chromium the overlay fully covers the tab bar and the saved-clip row. You report the opposite: the bar is visible, Talk "sits behind" it, and the Retry/Discard buttons appear but do nothing. The picture you describe means the shell's bottom rows are painted over the overlay while the overlay still takes the touches.

The explanation that fits best:

- `.drive` is `position: fixed; inset: 0; z-index: 30` (`ui/src/fleet/fleet.css:1371`).
- It sits inside `.run-detail`, `position: absolute; z-index: 20` with scrolling (`ui/src/fleet/fleet.css:357`), inside `.shell-body` with `overflow: hidden` (`ui/src/fleet/fleet.css:316`).
- WebKit bug 160953 (open, https://bugs.webkit.org/show_bug.cgi?id=160953): a `position: fixed` child of an ancestor that scrolls and has a z-index is painted clipped to that ancestor. A 2017 comment confirms the clipped, invisible buttons stay clickable. Reports run from Safari 9.1 to 18.6. Root-cause bug 63331 has been open since 2011 (https://bugs.webkit.org/show_bug.cgi?id=63331).
- The sources were read through a summarising fetcher, not raw.

What is not known:

- Your phone model and browser are not confirmed. The hint that it is an iPhone is not confirmed.
- Installed app or browser tab is unknown.
- The hypothesis is unverified: WebKit cannot run on this host.

**One check for you:** with driving on, can you see the Fleet / Chat / Media bar at the bottom? In Chromium it is fully covered. A yes fits the hypothesis. For a deeper check, remote-inspect the phone and set `.run-detail { z-index: auto }`; if the overlay then covers the bar, that is the cause.

The simulation below clips the overlay with injected CSS in Chromium. It shows what a phone with this bug would look like, so you can say "yes, that is what I see" or "no".

![Simulation of a driving overlay clipped to the run detail box, with the tab bar and the saved-clip row visible below it](../images/driving-redesign-simulated-clip-saved.png)

Simulation in Chromium of what a phone that clips the overlay would show; not a capture from a phone and not evidence.

The code defect is the same whichever cause holds and is **Reproduced** in Chromium: the overlay lives inside the run detail and relies on `position: fixed` plus z-index to cover shell rows it does not own, and the saved-clip row lives outside the overlay.

### Problem 2: "Saved offline" Retry and Discard cannot be pressed

**Label: Not reproduced in Chromium emulation, cause by code analysis** for the exact report. The underlying defect (the row is outside the overlay and the overlay takes its taps) is **Reproduced**.

What you reported: the buttons appear but cannot be pressed.

What was measured, page online, only `POST /api/transcribe` answering 503:

| Where the clip was saved | What was measured | Result |
|---|---|---|
| Chat view, from the composer's Talk | Row visible at y 765 to 793; `elementFromPoint` at the button centres returns the buttons | Works. Retry sent a POST 46 ms after the tap (still 503, count stays 1). With 503 off: POST 43 ms after the tap, status 200, row left, draft gained the transcript. Discard dropped the count 1 to 0 within 0.8 s |
| Driving mode, saved from Talk | Row not drawn; `elementFromPoint` at Retry, Discard and all four tab-bar buttons returns `button.drive-talk` | Cannot be pressed: the tap tool refuses ("covered by button.drive-talk"); a finger there starts a recording |
| Saved in Chat, then driving entered | Same as the row above | Same |

![Chat view with a saved dictation row above the tab bar; Retry and Discard are visible](../images/driving-redesign-current-saved-chat.png)

Plain Chat: the saved clip row shows and its buttons work.

| Driving on, saved clip, 390×844 | Driving on, saved clip, 412×915 |
|---|---|
| ![Driving view with a saved clip pending: the row is not visible](../images/driving-redesign-current-saved-driving.png) | ![Driving view at 412 wide with a saved clip pending: the row is not visible](../images/driving-redesign-current-saved-driving-412.png) |

Driving on with a saved clip: the row is not visible and Talk takes the taps.

- **Sizes:** Retry 51.9×28 px, Discard 65.3×28 px (`minHeight: 28`, `ui/src/components/ComposerControls.tsx:62`). The same at 412×915.
- **What driving tells the driver:** nothing. The status stays "Idle", no note, no cue, no vibration.
- **Root cause, mechanism stacking plus focus:**
  - The row is rendered by the shell as a plain non-positioned child (`ui/src/fleet/MobileShell.tsx:149`, `.shell-dictation`, `ui/src/fleet/fleet.css:352`).
  - `.drive` is fixed at z-index 30 (`ui/src/fleet/fleet.css:1371-1372`) inside `.run-detail` at z-index 20 (`ui/src/fleet/fleet.css:357-358`).
  - No ancestor has a transform, filter, contain, will-change or perspective, so in Chromium nothing re-anchors the fixed box. `.drive` is 390×844 at (0, 0) and covers the row and the tab bar.
  - `trapTab` keeps Tab inside `.drive` (`ui/src/fleet/DrivingView.tsx:30`), so the row is also out of the Tab order.
- **One case where the row shows while driving:** a left-edge swipe sets `transform: translateX(...)` on `.run-detail` (`ui/src/hooks/useEdgeSwipeBack.ts:90`). That makes `.run-detail` the containing block of the fixed overlay. Forced by script, `.drive` shrank from 844 to 728 px, the row and tab bar were uncovered and Retry hit-tested to its own button. The transform is cleared after the swipe, so this does not explain a permanently dead button. It shows the overlay is not a robust cover.
- **What differs on a real phone (unverified):** the hypothesis above; the browser bottom toolbar and dynamic viewport (`.shell` is `absolute; inset: 0` in `#root` with `height: 100%`, `ui/src/theme/tokens.css:52-53`, while `.drive` is `fixed; inset: 0`, and the two boxes need not match); installed app versus tab; a real finger on a 28 px button near the screen edge. iOS Safari was not tested.
- **One check for you:** with driving on, is the Fleet / Chat / Media bar visible at the bottom? And with a saved clip pending in plain Chat, does a tap on Retry make the row go away? Say which phone, and whether it is the installed app or a browser tab.

### Problem 3: Talk sits behind the bottom bar and captures focus or pointer

This one is split in two.

**3a. Talk captures the pointer where the bar buttons are. Label: Reproduced.** Covering the tab bar is by design (comment at `ui/src/fleet/fleet.css:1368-1370`). Covering the saved-clip row is not.

![Driving view at idle, 390 by 844: the overlay covers the whole screen](../images/driving-redesign-current-idle.png)

Idle at 390×844. The overlay is 390×844 at the origin.

**3b. Talk visibly behind the bar, or pushed below the fold. Label: Not reproduced in Chromium emulation, cause by code analysis.**

| Check | Result |
|---|---|
| Bar paints or hit-tests over the overlay | No. `elementFromPoint` over the bottom 160 px in 8 px steps returns only `button.drive-talk` (or its glyph and label) and `div.drive` (the 14 px bottom padding) in every state. The tab-bar buttons (y 800 to 844) and the row buttons (y 765 to 793) hit-test to Talk |
| An ancestor re-anchors the fixed box | No. `.chat` and `.run-detail-body` are static; `.run-detail` absolute z 20; `.shell-body` relative with overflow hidden; `.shell` absolute. No transform, contain, filter, backdrop-filter, will-change, perspective or container-type |
| Overflow pushes Talk below the fold | No at 390×844 and 412×915: `.drive` scrollHeight equals clientHeight in every state. Talk is at y 461.9, 368.1 px high, bottom 830 (14 px above innerHeight) |
| Smaller visible height | At an emulated 390×664, `failed` gives scrollHeight 665 against clientHeight 664 and a 0 px reply pane. Talk stays 287 px, bottom 651 |
| Layout viewport taller than the visible area | Cannot be shown: innerHeight, visualViewport.height and clientHeight are all 844 in every capture. By code analysis, `.drive` is `fixed; inset: 0` with 14 px bottom padding (`ui/src/fleet/fleet.css:1371-1375`); where a browser toolbar overlaps the layout viewport, the lowest part of Talk can sit under it |
| Focus | After entering the mode the active element is `button.drive-exit` (`ui/src/fleet/DrivingView.tsx:57`). After a tap on Talk it is `button.drive-talk`. When Talk is disabled (transcribing, countdown, held) it becomes `body` |
| Pointer capture | `pressDown` calls `setPointerCapture` (`ui/src/fleet/useVoiceTalk.tsx:247`) and Talk has `touch-action: none` (`ui/src/fleet/fleet.css:1412`). A touch that starts on Talk stays with Talk until release. Combined with 3a, a finger aimed at the hidden row or tab bar starts a recording |

- **Edge swipe (code analysis only):** Talk and the Stop and Replay buttons start at x = 14 (`ui/src/fleet/fleet.css:1375`), but `EDGE_ZONE_PX` is 24 (`ui/src/hooks/useEdgeSwipeBack.ts:4`). The left 10 px of each is inside the back-swipe zone, so a drift to the right from there could close the run. Not exercised: the tool cannot start a touch at a chosen x.
- **What differs on a real phone:** the hypothesis above, the browser toolbar and dynamic viewport, iOS Safari, installed app versus tab, the home-indicator edge, real fingers.
- **One check for you:** with driving on, press only the lowest 1 cm of Talk. If the label does not change to "Listening", something covers it. And say whether the Fleet / Chat / Media bar is visible while driving is on.

### Problem 1: layout problems found

Eight entries, each with its own label.

#### 1.1 The reply pane is what gives way

**Label: Reproduced.** Reply pane height, from the element measurements:

- 390×844: idle 258 (30% of the screen, with 2839 px of text behind it); loading, speaking and recording 258; countdown and held 126; failed 98.
- 412×915: idle 297, countdown 165, failed 137.
- 390×664 (emulated): idle 159, countdown 27, failed 0.

Cause (flex sizing): `.drive-talk` is `flex: 0 0 auto; min-height: 45%` (`ui/src/fleet/fleet.css:1409`), so 368 px at 844 in every state. The header and the status line are `flex: none` (`ui/src/fleet/fleet.css:1380`, `:1388`); the button rows, the panel and the note have no `flex: none` but cannot shrink below their content's automatic minimum size (`ui/src/fleet/fleet.css:1392`, `:1401`). Only `.drive-reply` (`flex: 1 1 auto; min-height: 0`, `ui/src/fleet/fleet.css:1383-1385`) can shrink. The countdown or failed panel takes about 120 px from it.

| Idle, long reply | Countdown |
|---|---|
| ![Driving view at idle with a long reply scrolling inside a short pane](../images/driving-redesign-current-idle-long-reply.png) | ![Driving view during the send countdown with a small reply pane](../images/driving-redesign-current-countdown.png) |

| Failed send | Failed send, emulated 390×664 |
|---|---|
| ![Driving view after a failed send: the reply pane is 98 px high](../images/driving-redesign-current-failed.png) | ![Driving view after a failed send on a short screen: the reply pane is 0 px](../images/driving-redesign-current-failed-short.png) |

Idle at 412×915:

![Driving view at idle, 412 by 915](../images/driving-redesign-current-idle-412.png)

#### 1.2 "Loading" reads as "Idle" and Stop is disabled

**Label: Reproduced.** After Replay with the speech request held 4 s, the status says "Idle" and "Stop speaking" is disabled. Cause: `driveStatus` maps only phase `playing` to "Speaking" (`ui/src/fleet/driving.ts:60-61`); Stop is disabled unless the phase is `playing` (`ui/src/fleet/DrivingView.tsx:104`); `loading` is a distinct phase (`ui/src/fleet/narration.ts:9`).

![Driving view while a clip loads: status says Idle and Stop speaking is disabled](../images/driving-redesign-current-loading.png)

#### 1.3 Focus is dropped to the page body when Talk disables itself

**Label: Reproduced** (keyboard, switch and screen-reader users; low for a touch driver). The active element is `BODY` during transcribing and countdown. Cause: Talk is `disabled` while `busy` (`ui/src/fleet/DrivingView.tsx:135`).

![Driving view while transcribing: Talk is disabled](../images/driving-redesign-current-transcribing.png)

#### 1.4 The Tab trap cycles only Exit and the reply scroller on a long reply

**Label: Reproduced** (keyboard only; low). Seven Tab presses alternated the reply scroller and Exit; Replay and Talk were never focused. Cause (focus): the reply is a focusable scroller that is not in `FOCUSABLE` (`ui/src/fleet/DrivingView.tsx:25`), so `trapTab` (`ui/src/fleet/DrivingView.tsx:30-43`) treats it as outside the dialog and sends focus to the first item.

#### 1.5 A saved dictation is invisible and unreachable in driving

**Label: Reproduced.** See Problem 2, rows two and three of its table.

#### 1.6 The left 10 px of every full-width button is inside the back-swipe zone

**Label: Not reproduced in Chromium emulation, cause by code analysis.** See the edge swipe note in Problem 3. The back-swipe `touchstart` calls `stopPropagation` (`ui/src/hooks/useEdgeSwipeBack.ts:146`).

#### 1.7 Narration errors are invisible while driving

**Label: Not reproduced in Chromium emulation, cause by code analysis.** The only render of a narration error is the per-message play button (`ui/src/fleet/ChatTab.tsx:128`). `DrivingView` never reads the narration error, so a failed reply gives "Idle" and silence. Not triggered here, because the fake Gemini always answers.

#### 1.8 A plain tap on Talk toggles the recording

**Label: Not a defect / works as designed.** A press shorter than `TAP_MS` (300 ms, `ui/src/fleet/useVoiceTalk.tsx:32`) keeps the toggle. The label still says "Hold to talk", which is a wording gap, not a defect.

### Problem 4: narration can only be stopped, not paused

**Label: Reproduced** as a behaviour (a missing capability), by code reading plus the captures below. The only controls are "Stop speaking" and "Replay last reply".

| Speaking | Recording |
|---|---|
| ![Driving view while speaking: Stop speaking and Replay last reply are the only narration controls](../images/driving-redesign-current-speaking.png) | ![Driving view while recording: label reads Listening, release to send](../images/driving-redesign-current-recording.png) |

What the code does today:

- **Phases:** `idle`, `loading`, `playing`, `error` (`ui/src/fleet/narration.ts:9`). There is no `paused`.
- **Stop:** `clearQueue()` plus `player.stop()` (`ui/src/hooks/useNarration.ts:124-127`). `player.stop` (`ui/src/fleet/narration.ts:63`) aborts the request, calls `audio.pause()`, revokes the URL and resolves the play promise. No position is kept.
- **Replay:** `play(ref)` starts with `this.stop()` (`ui/src/fleet/narration.ts:52-53`), so Replay always restarts from the beginning.
- **Talk press:** calls `narration.interrupt()` (`ui/src/fleet/useVoiceTalk.tsx:231`, `:248`), and `interrupt` is `stop` (`ui/src/hooks/useNarration.ts:154`). The queue is dropped too.
- **`hold`:** stops the pump from advancing (`ui/src/hooks/useNarration.ts:79`). Auto narration waits while the run is working, then 700 ms (`ui/src/hooks/useNarration.ts:8`, `:89`; `WORKING_STATES` at `ui/src/fleet/narration.ts:5`). Driving forces listening (`forced: drivingOn`, `ui/src/fleet/ChatTab.tsx:592`), and leaving the mode stops (`ui/src/hooks/useNarration.ts:131-140`).

What pause needs:

1. A `paused` phase in the narration state (`ui/src/fleet/narration.ts:9`), so the view can show it and offer Resume.
2. `pause()` = `audio.pause()` without ending the run: it keeps `audio.currentTime`, the object URL and the part position held in the closure of `narrate`.
3. The awaited `ended` promise stays pending, so `narrate` does not advance and the pump's `await player.play(...)` (`ui/src/hooks/useNarration.ts:79-80`) holds the queue. `resume()` calls `audio.play()`.
4. `narrate` must check for a pause before it sets the phase to `playing` (`ui/src/fleet/narration.ts:151`) and calls `audio.play()` (`:155`), which it does for each part of a reply. While paused it keeps the phase `paused` and waits there. Otherwise a pause during loading or between parts would be lost.
5. The guard in `prime()` (`ui/src/fleet/narration.ts:46`) must also return for `paused`. Otherwise a later `prime()` call would swap the audio source to the silent clip and destroy the paused clip (Play, the Listen toggle and entering the mode call it today).
6. A product decision for Talk: today it stops. With pause it can pause and offer resume.
7. Leaving the mode, a new epoch or a run change still stop.
8. iOS: whether a paused `<audio>` survives a lock screen or a phone call needs a device check.

### Agent activity today

**Label: Reproduced** (stubbed in the browser; the stub landing was proved in plain Chat first). In driving mode the driver gets no sign that the agent is working.

| Stubbed state | Plain Chat (proof the stub landed) | Driving view |
|---|---|---|
| baseline | "idle", no working row | status "Idle", no note |
| thinking | "thinking", row "working…" | status "Idle", no note |
| running | "running", the strip shows the tool and hint | status "Idle", no note |
| blocked, dialog | "needs you", question shown | status "Idle", note "A question is waiting — exit driving to answer", Talk disabled |
| blocked, turn | "needs you", question hidden | status "Idle", no note, Talk enabled |

| Plain Chat, thinking | Driving, thinking |
|---|---|
| ![Plain Chat with the run thinking: status strip and a working row](../images/driving-redesign-current-activity-thinking-chat.png) | ![Driving view with the run thinking: status still reads Idle](../images/driving-redesign-current-activity-thinking.png) |

| Driving, blocked on a dialog | Driving, blocked on a turn question |
|---|---|
| ![Driving view with a waiting dialog: status Idle, a small note, Talk disabled](../images/driving-redesign-current-activity-blocked-dialog.png) | ![Driving view with a turn question: status Idle, nothing marks the question](../images/driving-redesign-current-activity-blocked-turn.png) |

Auto narration also stays silent while the run works (`ui/src/hooks/useNarration.ts:89`).

Signals the UI already has:

| Signal | Where | Meaning and limits |
|---|---|---|
| `RunState` | `ui/src/api/runs.ts:4` | thinking, running, blocked, compacting, review, done, failed, idle |
| `run.since` | `ui/src/api/runs.ts:156` | when the current state began: the source for an elapsed time |
| `run.activity` tool, hint, turn | `ui/src/api/runs.ts:149`; read at `ui/src/fleet/RunStatusStrip.tsx:83` | the only source for "thinking versus tool use" and the turn; the strip shows the state at `ui/src/fleet/RunStatusStrip.tsx:95` |
| Chat working cues | header removed by `{!drivingOn && header}` (`ui/src/fleet/ChatTab.tsx:792`); `working…` row `ui/src/fleet/ChatTab.tsx:852-857`; provisional tool row `ui/src/fleet/ChatTab.tsx:656-662`, `844-850` | all dropped by the driving overlay |
| `liveIds` | added at `ui/src/hooks/useRunChat.ts:121-125`; cleared at `:64`, `:154`, `:198` | "arrived since the page loaded", not "text arriving now". "Replying" cannot be told from "thinking" with today's signals |
| Narration phase | `ui/src/fleet/narration.ts:9`; `ui/src/fleet/driving.ts:60-61` | driving shows only "Speaking"; loading reads "Idle" |
| Question or needs-you | `question.kind` `ui/src/api/runs.ts:107`; `answerBlocksTalk` `ui/src/fleet/driving.ts:29-33`; `talkBlocked` `ui/src/fleet/ChatTab.tsx:716`; note `ui/src/fleet/DrivingView.tsx:125` | a `turn` question is answered by voice; other kinds block Talk and show the note; `done` and `failed` end the session (`ui/src/fleet/ChatTab.tsx:613`) |
| Crew signals | `crew.live_workers` `ui/src/api/runs.ts:52`; `standby` attention `ui/src/api/runs.ts:125` | a super run usually goes idle right after dispatching, so idle with live workers means a report may come. Driving reads neither (code analysis only) |
| Stream connectivity | `streamConnected` stops at `RunDetail` (`ui/src/fleet/MobileShell.tsx:133`); `useRuns` sets `connected` false on error (`ui/src/hooks/useRuns.ts:75`); the chat stream retries silently after 3 s (`ui/src/hooks/useRunChat.ts:137-143`); a failed reload replaces the whole view, overlay included (`ui/src/fleet/ChatTab.tsx:775-785`) | a lost stream freezes the last state with no marker (not stubbed; code analysis only) |
| A worker that needs you while the super is idle | `crew.attention` (`ui/src/api/runs.ts:51`) | a possible further signal; out of scope here |

### Experience review

For a driver who cannot look at the screen for long.

#### Controls per state (390×844, width × height in px)

| State | Controls | Reply pane height |
|---|---|---|
| idle | Exit 81.8×64, Stop 176×64, Replay 176×64, Talk 362×368 | 258 |
| speaking, loading | same; Stop is enabled only when speaking | 258 |
| recording | same; label "Listening — release to send" | 258 |
| transcribing | same; Talk disabled | 258 |
| countdown | plus Send now 130.3×64, Hold 82.2×64, Cancel 103.4×64; Talk disabled | 126 |
| held | plus Send now 176.5×64, Cancel 149.5×64; Talk disabled | 126 |
| failed | plus Send now 176.5×64, Cancel 149.5×64, error "HTTP 500" | 98 |
| question (dialog) | idle plus the note; Talk disabled | 228 |
| saved clip row (hidden in driving) | Retry 51.9×28, Discard 65.3×28 | not shown |
| Chat view, for contrast | Driving toggle 78.6×44, Talk 46×44, Attach 46×44, tab bar buttons 108.7×44 | not shown |

All driving controls are 64 px high or more. The only small targets are the saved-clip buttons (28 px), which sit outside the overlay.

#### Audio feedback

| Transition | Cue today | Note |
|---|---|---|
| Transcript ready | 880 Hz, 0.08 s (`cueReady`, `ui/src/fleet/useVoiceTalk.tsx:184`) | |
| Sent | 523 Hz, 0.14 s (`cueSent`, `ui/src/fleet/useVoiceTalk.tsx:147`) | |
| Any cue while narration plays | muted (`ui/src/fleet/useVoiceTalk.tsx:114`) | |
| Recording start, cancel, send failure, saved offline, question waiting, narration error, agent working | silent | nothing calls `navigator.vibrate` or Media Session |

#### Observations

| # | Observation | Severity and shot |
|---|---|---|
| 1 | The reply pane shrinks to 98 to 126 px, or 0 px on a short screen, whenever a panel shows | high; `driving-redesign-current-countdown.png`, `driving-redesign-current-failed.png`, `driving-redesign-current-failed-short.png` |
| 2 | No sign that the agent is working or that a reply is coming | high; `driving-redesign-current-activity-thinking.png` |
| 3 | A saved dictation is hidden under the overlay, no cue, and taps aimed at it start a recording | high; `driving-redesign-current-saved-driving.png` |
| 4 | "Idle" while a clip loads; Stop disabled | medium; `driving-redesign-current-loading.png` |
| 5 | Talk says "Hold to talk" but a tap toggles | medium; `driving-redesign-current-recording.png` |
| 6 | Exit is top right (hardest reach) and the only exit; Talk's lower half is easy thumb reach | medium; `driving-redesign-current-idle.png` |
| 7 | Question waiting: status stays "Idle", and only a small note says why Talk is dead | medium; `driving-redesign-current-activity-blocked-dialog.png` |
| 8 | Narration failure and transcription failure are silent or tiny | medium; not stubbed |
| 9 | A Talk press while narration plays stops it and drops the queue | low; `driving-redesign-current-recording.png` |
| 10 | Focus drops to body; the Tab loop skips controls (keyboard only) | low; `driving-redesign-current-transcribing.png` |
| 11 | Reply text is 25 px at 390 wide, readable at a glance; long replies scroll inside a 258 px pane | low; `driving-redesign-current-idle-long-reply.png` |

#### Reading the table by theme

- **Hit targets:** fine inside the overlay (64 px and up), too small for the saved clip (28 px).
- **One-glance state:** weak. "Idle" covers loading, working, waiting on workers and your turn.
- **Thumb reach:** Talk's lower half is easy; Exit at top right is the hardest spot and the only way out.
- **Audio feedback:** two cues only (ready, sent); every cue is muted while narration plays.
- **Errors and offline:** a saved clip, a failed narration and a lost stream tell the driver nothing in the overlay.
- **Narration versus talk:** a Talk press stops narration and drops the queue (`ui/src/fleet/useVoiceTalk.tsx:231`).
- **tmux versus dispatcher mode:** no difference in height or stacking (see "How this was tested").

## Options

### What every option shares

The overlay becomes the only thing on screen and the only thing that takes touches. That fixes problem 2 whichever cause holds (the saved clip moves inside the overlay). It fixes problem 3 if the top layer escapes the clipping on the phone, which needs the device check. The saved-offline clip is shown and acted on inside the mode. Narration gains a Paused phase.

**Shared code change for pause**, needed by every option:

- `NarrationPlayer` gets `pause()` and `resume()`. `audio.pause()` keeps `currentTime`; resume calls `audio.play()` on the same element and part.
- A new `paused` phase, and `prime()`'s guard (`ui/src/fleet/narration.ts:46`) must also cover it, so that no later caller of `prime()` can swap the paused clip for the silent one.
- `narrate` must check a paused flag before it sets the phase to `playing`, keep the phase `paused`, and wait there until resume; only then does it call `audio.play()`. Today it sets the phase to `playing` and calls `play()` for every part of a reply (`ui/src/fleet/narration.ts:151`, `:155`), so a pause that lands while a clip loads, or between two parts of a long reply, would be overwritten and the clip would start anyway. This is what makes the armed pause work.
- A Talk press calls pause instead of `interrupt` (which is stop today).
- "Pause while loading" is an armed pause: the clip loads and waits at its start.
- Pause is sticky against the `hold` gate: `hold` (press, recording, countdown, send) still keeps new replies from starting, and `hold` clearing never resumes a clip the owner paused with a pause control. The one exception is Option B's temporary barge-in pause, which resumes when the hold ends without a send.

**Common transitions** (each option's table carries them; where an option differs, its table says so): loading to playing; loading to Paused (armed); playing and Paused in both directions; loading, playing or Paused to idle on Stop, Exit or epoch change (all three exist today); playing to idle on end, then the next waiting reply; loading or playing to error on a fetch or audio failure; error to loading on Replay; error to idle when dismissed or when the next reply starts.

**Shared Agent activity wiring**, listed by every option: the runs stream's `connected` flag must be plumbed from `RunDetail` into the driving view (it stops at `ui/src/fleet/MobileShell.tsx:133`), debounced because `useRuns` drops it on every reopen (`ui/src/hooks/useRuns.ts:75`). The view must also read the narration error, `run.state`, `run.activity.tool`, `run.since`, `crew.live_workers` and `question.kind`.

**Activity states**, highest precedence first, shared by all options:

1. Offline: runs stream disconnected past the debounce.
2. Session ended: run `done` or `failed`.
3. Needs you, exit to answer: a dialog, picker or crew question blocks Talk.
4. Talk stages: listening, transcribing, countdown, sending, not sent. The owner's own action wins the display.
5. Narration: Speaking, Paused, Reply ready (from the moment the pump picks the reply, the start of `loading`, until the audio starts), or Could not speak (a narration error, shown until it is dismissed or the next reply starts).
6. Question, answer by voice: blocked with `question.kind` `turn`.
7. Working: run in `WORKING_STATES`, with the tool name and the elapsed time.
8. Waiting on workers: run idle with `crew.live_workers` above 0.
9. Your turn: run idle or review, no live workers. A positive state, never a blank "Idle".

**"Replying (text arriving)" is not a state of its own.** There is no reliable signal: `liveIds` only grows within a load, so it cannot mean "arriving now". It is folded into Working. A real signal would need a live, non-commentary assistant item newer than the owner's last send while the run is working; that is an optional refinement. The promise to the driver is kept by "Reply ready": the cue and the display change come when the reply is picked for speaking (after the turn ends plus the 700 ms settle), so narration never starts from silence.

**Sound rules, shared:**

- A "started working" cue once the owner's message is accepted and the run enters a working state.
- A "reply ready" cue at the start of `loading`.
- A distinct "needs you" cue.
- An "offline" cue once per outage.
- Cues are muted during recording. A cue that would fall inside narration is skipped, except "needs you".
- Quiet and short: no cue repeats on its own, except the optional "still working" tick in Option A (every 30 s, off by default) and the optional bed in Option B.

**Caveats:**

- A cue played without a recent user gesture depends on the audio context having been unlocked by an earlier tap. Entering the mode primes it today. On iOS this is "needs a device check".
- Vibration (`navigator.vibrate`): Android Chrome 32 and up, and since Chrome 60 only after a user gesture; not supported on iOS Safari. It is an Android-only extra, never the only channel.
- A worker that needs the owner while the super run is idle (`crew.attention`) is out of scope for all options.

**Platform facts the options lean on** (MDN browser-compat-data and WebKit posts; anything marked "needs a device check" is unconfirmed):

| API | What is known | What stays unverified |
|---|---|---|
| Pause then play on a blob URL | `play()` can reject with `NotAllowedError`; handle it and show a tap-to-resume control. MDN: https://developer.mozilla.org/en-US/docs/Web/API/HTMLMediaElement/play | continuing from `currentTime`, and whether the autoplay right survives a pause or backgrounding on iOS: needs a device check |
| Media Session | Android Chrome 57 and up, iOS Safari 15 and up (compat data). Chrome Android shows a control only if its handler is set. https://developer.mozilla.org/en-US/docs/Web/API/Media_Session_API | headset and car keys firing the handlers, installed home-screen apps: needs a device check |
| Media Session with no audio playing | Chrome's notification is tied to playback, and may need a clip of at least 5 s (an older article). https://developer.chrome.com/blog/media-session | short clips under 5 s, metadata between clips, iOS lock screen and car display: needs a device check |
| Dynamic viewport units | `vh` equals the toolbars-retracted height, so `100vh` can be taller than the visible area. `dvh` follows the toolbars. Chrome 108, Safari 15.4, Firefox 101. https://web.dev/blog/viewport-units | what `fixed; inset: 0` covers on a real phone, and Android Chrome 108 and up: needs a device check |
| Safe-area inset | `env(safe-area-inset-bottom)` is 0 on a rectangular viewport; `viewport-fit=cover` fills the display. https://developer.mozilla.org/en-US/docs/Web/CSS/env | Android with `viewport-fit=cover`, tab and installed app: needs a device check |
| Screen Wake Lock | Android Chrome 84 and up; iOS Safari 16.4 and up in a tab; works in Home Screen apps from iOS 18.4. Released when the page is hidden; re-request on `visibilitychange`. https://developer.mozilla.org/en-US/docs/Web/API/Screen_Wake_Lock_API | nothing beyond versions |
| Vibration | Android Chrome 32 and up, needs a user gesture since Chrome 60; not supported on iOS Safari. https://developer.mozilla.org/en-US/docs/Web/API/Navigator/vibrate | nothing; use sound or visuals on iPhone |
| iOS audio after the microphone | `navigator.audioSession` exists on iOS Safari 16.4 and up. Under `auto`, an active mic makes the type `play-and-record`, which MDN says may route output to the earpiece. https://developer.mozilla.org/en-US/docs/Web/API/AudioSession | whether clips move to the earpiece or get quieter after recording, and whether setting `playback` fixes it: needs a device check |
| Autoplay and unlock | Android Chrome allows sound after a tap on the domain. WebKit assumes any audio needs a user gesture and grants it per element. https://developer.chrome.com/blog/autoplay | whether an earlier tap keeps the element or an `AudioContext` unlocked later on iOS: needs a device check |

For the overlay fixes: `<dialog>` with `showModal()` (top layer, makes the rest inert) is Baseline widely available since March 2022 and works from Safari iOS 15.4 (https://developer.mozilla.org/en-US/docs/Web/API/HTMLDialogElement/showModal). The Chrome Android minimum was not confirmed from the source read.

### Option A: fixed zones, one action row

**In one line:** today's stack, tidied. Three zones that never reflow, and one row of context buttons that changes with the state.

![Option A mock while the agent works: status band reads Working 0:42, Bash, with a Replay button and a Talk button](../images/driving-redesign-option-a-working.png)

Working.

![Option A mock while speaking: green band, Pause and Stop buttons, Talk below](../images/driving-redesign-option-a-speaking.png)

Speaking.

![Option A mock with a saved offline clip: band, Retry and Discard buttons, Talk below](../images/driving-redesign-option-a-saved-offline.png)

Saved offline.


Mocks at 390×844. First: the band reads "Working 0:42 · Bash", row Replay 72 px. Second: band "Speaking", row Pause and Stop at 72 px. Third: band "Saved offline — will send when back online", row Retry and Discard at 72 px.

**Layout:**

- A status band on top: colour, glyph and one or two words (the one-glance state), 56 px high.
- The reply in the middle, the only scrolling zone.
- A bottom dock of fixed height: one action row (at most two 72 px buttons) above a Talk button of fixed height (236 px, about 28% of the screen), all above the safe area.
- Notes, the countdown panel and the saved clip stop stacking above Talk. They take over the action row.
- Exit stays top right, 64 px.

**Controls by state** (action row, by priority):

| State | Action row (72 px each) | Talk |
|---|---|---|
| Failed send | Send again, Cancel | 236 px |
| Countdown or held | Send now, Cancel (Hold becomes a tap on the transcript) | disabled |
| Saved offline | Retry, Discard | 236 px |
| Narration error | Replay, Dismiss | 236 px |
| Reply ready (clip loading) | Pause, Stop | 236 px, pauses narration |
| Speaking | Pause, Stop | 236 px, pauses narration |
| Paused | Resume, Stop | 236 px |
| Idle | Replay | 236 px |

**State model:** one derived drive state with a fixed priority order chooses band and row. Narration phases are idle, loading, playing, paused, error. The queue stays as today.

**Narration pause and resume, state machine:**

| From | Event | To, and what the driver notices |
|---|---|---|
| Idle | a reply is picked for speaking | Loading: band "Reply ready", short cue |
| Loading | audio starts | Playing: band "Speaking", row Pause and Stop |
| Loading | Pause pressed | Paused (armed): the clip loads and waits at its start; band "Paused" |
| Playing | Pause pressed, or Talk pressed | Paused: audio stops mid-sentence, band "Paused", row Resume and Stop |
| Paused | Resume pressed | Playing: audio continues from where it stopped |
| Paused | Talk pressed | stays Paused, recording starts |
| Paused | a reply arrives | stays Paused, band "Paused · 1 new", short cue |
| Paused | message sent | the paused reply is dropped (Replay brings it back from the start); the next waiting reply loads, or Idle if none waits |
| Loading, Playing, Paused | Stop, Exit, or epoch change | Idle: the clip and the queue are cleared |
| Playing | clip ends | Idle, then the next waiting reply |
| Loading, Playing | fetch or audio failure | Error: band "Could not speak", error cue, row Replay and Dismiss |
| Error | Replay | Loading |
| Error | Dismiss, or next reply starts | Idle |

**The 12 interaction answers:**

1. **Talk press while speaking:** pauses the clip.
2. **Talk press while paused:** stays paused and recording starts.
3. **After the message is sent:** the paused reply is dropped (the owner has answered it; Replay brings it back from the start). Replies waiting behind it are kept and are spoken right after the send, while the agent works on the new message. Two changes are needed. First, a new "skip current" call (`player.stop()` without `clearQueue`, so the pump moves on): today's only drop is `stop`, which clears the queue, and queued replies are already marked narrated (`ui/src/hooks/useNarration.ts:93-95`), so they would never be spoken. Second, an explicit pump after the send: today a successful send clears `hold` (`ui/src/fleet/useVoiceTalk.tsx:146`, `:128`), and the effect that pumps only runs when the run is not working (`ui/src/hooks/useNarration.ts:89`), after a 700 ms settle (`ui/src/hooks/useNarration.ts:8`). Without the explicit pump, whether a kept reply is spoken at once or only after the agent's next turn would depend on how fast the new run state arrives.
4. **After a cancelled recording:** stays paused, Resume is shown. No surprise audio.
5. **A reply arriving while paused:** queued, with a short cue. The band reads "Paused · 1 new". Resume finishes the current reply, then the new one.
6. **The auto-narration queue:** held by the pending play promise; order kept.
7. **The `hold` gate:** as the shared rule above.
8. **Exit:** stops and clears, as today.
9. **Pause while loading:** an armed pause.
10. **Narration error:** band "Could not speak" in the error colour, an error cue, row Replay and Dismiss. The "tap play to allow audio" case (`ui/src/fleet/narration.ts:158`) shows as "Tap to turn sound on" on the Replay button.
11. **Failed send:** band "Not sent", error cue, the transcript kept above the row, row Send again and Cancel.
12. **Saved-offline clip:** band "Saved offline", row Retry and Discard at 72 px. Auto-retry when back online, as today.

#### Agent activity

The band carries it: colour, glyph, one or two words, elapsed time. It pulses slowly while working.

| State | Shows; Sounds; Vibrates | Signal |
|---|---|---|
| Offline | Shows: grey band "Offline"; Sounds: one cue per outage; Vibrates: no | runs stream `connected` (plumbed from `RunDetail`); a chat-only stream loss is not covered |
| Session ended | Shows: grey band "Session ended — exit"; Sounds: none; Vibrates: no | run state `done` or `failed` |
| Needs you, exit to answer | Shows: blocked-colour band "Needs you — exit"; Sounds: distinct "needs you" cue, plays even over narration; Vibrates: double pulse where supported | `talkBlocked` from `question.kind` |
| Talk stages | Shows: band "Listening", "Sending", "Not sent"; Sounds: ready and sent cues as today, error cue on failure; Vibrates: no | talk stage |
| Reply ready | Shows: band "Reply ready"; Sounds: short cue at the start of `loading`; Vibrates: one short pulse | narration phase `loading` |
| Speaking | Shows: green band "Speaking", glow; Sounds: the reply; Vibrates: no | narration phase `playing` |
| Paused | Shows: band "Paused" (with "· 1 new" if a reply waits); Sounds: none; Vibrates: no | narration phase `paused` |
| Narration error | Shows: error-colour band "Could not speak"; Sounds: error cue; Vibrates: no | narration error |
| Question, answer by voice | Shows: band "Answer by voice"; Sounds: the "needs you" cue; Vibrates: double pulse where supported | blocked with `question.kind` `turn` |
| Working | Shows: band "Working 0:42 · Bash" with a slow pulse; Sounds: "started working" cue once, optional quiet tick every 30 s, off by default behind a toggle, skipped during narration and recording; Vibrates: no | run state in `WORKING_STATES`, `run.activity.tool`, `run.since` |
| Replying (text arriving) | Shows: merged into Working; Sounds: as Working; Vibrates: no | no reliable signal: `liveIds` only grows within a load |
| Waiting on workers | Shows: band "3 workers running — a report may come"; Sounds: none; Vibrates: no | run idle with `crew.live_workers` above 0 |
| Nothing coming, your turn | Shows: band "Your turn", never a blank "Idle"; Sounds: none; Vibrates: no | run idle or review, no live workers |

**Trade-offs:**

- Smallest change from today; the least to learn.
- The state is still carried by text on a band, so it needs a glance.
- Two buttons in the row are easy to hit, but Pause sits next to Stop (72 px apart does not prevent a mis-tap; accidental Stop is recoverable with Replay).
- Accessibility: all targets are buttons in the Tab order, with the Tab-trap bug to fix.
- Dropping the paused reply on send is a choice; the alternative is to keep it.

**Reuses:** the `useVoiceTalk` mechanics unchanged, `driveStatus` extended, the `useNarration` queue.
**Changes:** `ui/src/fleet/narration.ts` (pause, resume, skip), `ui/src/hooks/useNarration.ts` (skip current), `ui/src/fleet/DrivingView.tsx` and `ui/src/fleet/driving.ts` (layout, band, row), `ui/src/fleet/fleet.css` (the dock), `ui/src/fleet/ChatTab.tsx` and `ui/src/fleet/MobileShell.tsx` (plumbing `connected`, saved clips read from the dictation store inside the view), `ui/src/fleet/voiceCues.ts` (three new cues).

**Effort (estimate):** about 3 to 5 days of focused work, including the Agent activity part (roughly a day of it), with AI help on CSS and tests. Excludes Media Session, any device spike, and a design review of the cues. The human decisions are the drop-on-send rule and whether the 30 s tick exists.

### Option B: whole-screen surface

**In one line:** the whole screen is the touch target and the state is a full-screen colour, a huge glyph and one word. Built for not looking.

![Option B mock while working: full-screen tint, a large glyph, the word Working and 0:42](../images/driving-redesign-option-b-working.png)

Working.

![Option B mock while speaking: green surface, a large play glyph, the word Speaking](../images/driving-redesign-option-b-speaking.png)

Speaking.

![Option B mock in the send countdown: the transcript, Sending in 3, tap to cancel](../images/driving-redesign-option-b-countdown.png)

Countdown.


Mocks at 390×844. First: "Working 0:42", the reply clipped to two lines, hint "Hold anywhere to talk · tap to replay". Second: "Speaking", hint "Tap to pause · hold to talk". Third: the transcript, "Sending in 3", "Tap to cancel · do nothing to send". The row at the bottom edge is 56 px (minimum 48 px).

**Layout:** below a slim header (Exit, 64 px) the whole screen is one touch surface. State is a full-screen colour and one huge glyph plus word. The reply text is secondary (smaller; the driver is not meant to read it). A quiet row at the bottom edge (56 px) mirrors the gestures for screen readers, keyboards and discoverability.

**Controls:**

- Hold anywhere to talk. Slide off to cancel, as today.
- A tap does the one obvious action for the state:

| State | Tap does | Mirrored row (56 px) |
|---|---|---|
| Failed send | send again | Send again, Cancel |
| Countdown | cancel (the safe default for an accidental touch; no touch means send) | Send now, Hold, Cancel |
| Saved offline | retry | Retry, Discard |
| Narration error | replay | Replay, Dismiss |
| Reply ready (clip loading) | pause (armed) | Pause, Stop, Cancel |
| Speaking | pause | Pause, Stop, Cancel |
| Paused | resume | Resume, Stop, Cancel |
| Idle | replay last reply | Replay, Stop, Cancel |

Every state change has an audio cue, so no look is needed.

**State model:** the tap's meaning is modal by state. Narration is a single slot, "newest wins": at most one reply waits, and a newer one replaces it. There are two kinds of pause. A tap pause is sticky. A hold (barge-in) pause is temporary.

**Narration pause and resume, state machine:**

| From | Event | To, and what the driver notices |
|---|---|---|
| Idle | a reply is picked | Loading: brighter sweep, "Reply ready" cue |
| Loading | audio starts | Playing: solid colour, "Speaking" |
| Loading | tap | Paused (armed, sticky) |
| Playing | tap | Paused (sticky): audio stops, "Paused", tap to resume |
| Playing | hold starts | Paused (temporary): audio stops while recording |
| Paused (temporary) | hold ends without a send | Playing: auto-resumes (there is no visible Resume to find) |
| Paused (sticky) | tap | Playing |
| Paused (sticky) | hold | stays Paused, recording starts, the pause keeps its kind |
| Paused | message sent | Idle: the paused reply and any waiting one are dropped |
| Paused | a reply arrives | Paused: the new reply replaces the old one, armed at its start; cue and "New reply — tap to hear". It does not auto-play, because the owner paused |
| Loading, Playing, Paused | Stop, Exit, or epoch change | Idle |
| Playing | clip ends | the waiting reply loads, or Idle if the slot is empty |
| Loading, Playing | fetch or audio failure | Error: full-screen error colour, error cue, "Could not speak — tap to retry" |
| Error | tap | Loading: the reply is fetched again |
| Error | Dismiss in the mirrored row, or the next reply starts | Idle, or Loading for the next reply |

**The 12 interaction answers:**

1. **Talk press while speaking:** pauses (temporary).
2. **Talk press while paused:** stays paused and recording starts. The pause keeps its kind.
3. **After the message is sent:** the paused reply and any waiting one are dropped. The slot is cleared (today's `stop`).
4. **After a cancelled recording:** a temporary pause auto-resumes. A sticky one stays paused.
5. **A reply arriving while paused:** it replaces the paused one, armed at its start, with a cue and "New reply — tap to hear". It does not auto-play, because the owner paused.
6. **The auto-narration queue:** no queue beyond the one waiting slot. While a reply plays, the newest arrival waits and plays next.
7. **The `hold` gate:** as the shared rule, with its one exception: a temporary (barge-in) pause resumes when the hold ends without a send.
8. **Exit:** stops.
9. **Pause while loading:** an armed pause.
10. **Narration error:** full-screen error colour, error cue, "Could not speak — tap to retry".
11. **Failed send:** "Not sent — tap to send again". Hold records a replacement. Cancel is in the mirrored row.
12. **Saved-offline clip:** "Saved offline — tap to retry". Discard is in the mirrored row. Auto-retry when back online, as today.

#### Agent activity

The whole surface is the indicator. Sound does more here, since there is nothing to read.

| State | Shows; Sounds; Vibrates | Signal |
|---|---|---|
| Offline | Shows: grey surface "Offline"; Sounds: one cue per outage; Vibrates: no | runs stream `connected` (plumbed from `RunDetail`); a chat-only loss is not covered |
| Session ended | Shows: grey surface "Session ended"; Sounds: none; Vibrates: no | run state `done` or `failed` |
| Needs you, exit to answer | Shows: blocked-colour surface "Needs you"; Sounds: distinct "needs you" cue, plays over narration; Vibrates: double pulse where supported | `talkBlocked` from `question.kind` |
| Talk stages | Shows: listening, countdown (as in the mock), not-sent colours; Sounds: ready, sent and error cues; Vibrates: no | talk stage |
| Reply ready | Shows: a brighter sweep across the surface; Sounds: short cue; Vibrates: one short pulse | narration phase `loading` |
| Speaking | Shows: solid green, big play glyph; Sounds: the reply; Vibrates: no | narration phase `playing` |
| Paused | Shows: dimmed surface, big pause glyph, "Paused"; Sounds: none; Vibrates: no | narration phase `paused` |
| Narration error | Shows: error-colour surface "Could not speak"; Sounds: error cue; Vibrates: no | narration error |
| Question, answer by voice | Shows: surface in the blocked colour, "Answer by voice"; Sounds: the "needs you" cue; Vibrates: double pulse where supported | blocked with `question.kind` `turn` |
| Working | Shows: slow full-screen "breathing" tint, glyph and elapsed time, no tool text on the surface; Sounds: "started working" cue, plus an optional soft looping "working" bed at very low volume that stops the moment the reply is ready, with an off switch (some drivers will hate it); Vibrates: no | run state in `WORKING_STATES`, `run.since`. The tool name is merged into Working: nothing to read |
| Replying (text arriving) | Shows: merged into Working; Sounds: as Working; Vibrates: no | no reliable signal: `liveIds` only grows within a load |
| Waiting on workers | Shows: calmer static tint, "3 workers"; Sounds: none; Vibrates: no | run idle with `crew.live_workers` above 0 |
| Nothing coming, your turn | Shows: neutral dark surface, "Your turn"; Sounds: none; Vibrates: no | run idle or review, no live workers |

**Trade-offs:**

- Accidental touches on a propped phone: any touch can start a recording or change a state.
- Mode errors: a tap changes meaning with the state, and the countdown tap cancels.
- Discoverability: gestures need the mirrored row to be learned.
- More audio design, and the looping bed can annoy.
- Unheard replies can be replaced (newest wins).
- Accessibility: the mirrored row keeps screen readers and keyboards working, but its 56 px buttons are below the 64 px used elsewhere.
- The best option if the driver truly does not look.

**Reuses:** the `useVoiceTalk` press machine (moved to the surface).
**Changes:** `ui/src/fleet/narration.ts` (pause, resume), a slot policy in `ui/src/hooks/useNarration.ts`, a new surface component replacing `ui/src/fleet/DrivingView.tsx`, `ui/src/fleet/fleet.css`, the `connected` plumbing, a larger cue set in `ui/src/fleet/voiceCues.ts`.

**Effort (estimate):** about 4 to 7 days, including the Agent activity part (a day or two of it, because of the cue set), with AI help on the CSS and state tests. Excludes a real-car test of the gestures and the sound design. The human decisions are how aggressive the bed should be and whether newest-wins is acceptable.

### Option C: car stereo

**In one line:** a player-style transport bar, and the phone's play/pause (and next and previous) keys from a car or headset drive narration.

| Working | Speaking |
|---|---|
| ![Option C mock while working: a card reading Garage is working, a transport bar with Replay, Play and Next, a large Tap to talk button](../images/driving-redesign-option-c-working.png) | ![Option C mock while speaking: card Speaking reply 1 of 2, Pause highlighted, 1 waiting, a note that car and headset keys work](../images/driving-redesign-option-c-speaking.png) |

Mocks at 390×844. First: the card "Garage is working… 0:42" (72 px), transport Replay, Play, Next (72 px each), "0 waiting", Talk 220 px "Tap to talk · tap again to send". Second: the card "Speaking · reply 1 of 2", Pause highlighted, "1 waiting", the line "Car and headset play/pause buttons work too". Saved-offline and send-failure are not mocked; they would appear as a banner row above the transport with two 64 px buttons.

**Layout:** reply on top; a now-playing card; a transport bar (Replay, Pause or Resume, Next, 72 px each) with a "2 waiting" count; and Talk below as a tap-to-start, tap-to-stop toggle labelled as such (220 px). The tap path exists today (under 300 ms, `TAP_MS`) and holding still works.

**Controls:** buttons plus the Media Session API. Steering-wheel, headset and lock-screen play and pause (and previous and next, where the car sends them) drive narration pause and resume, replay and skip. Metadata shows the run name. Talk cannot be started from hardware keys.

**State model:** an explicit narration queue (now playing plus waiting) with transport semantics. Nothing is dropped except by Next, Stop or Exit. This is the difference from A, whose row is derived by priority and which drops the paused reply on send.

**Narration pause and resume, state machine:**

| From | Event | To, and what the driver notices |
|---|---|---|
| Idle | a reply is picked | Loading: card "Reply ready", cue |
| Loading | audio starts | Playing: card "Speaking · reply 1 of 2" |
| Loading | Pause pressed (button or media key) | Paused (armed) |
| Playing | Pause (button or media key) | Paused: audio stops, the play key resumes |
| Paused | Play (button or media key) | Playing: continues from the same spot |
| Paused | Talk pressed | stays Paused, recording starts |
| Paused | message sent, or recording cancelled | stays Paused and unheard at the head of the queue |
| Paused | a reply arrives | joins the queue, the count goes up, a cue plays |
| Playing or Paused | Next | skips the current reply (the same "skip current" call as A), the next one loads |
| Playing or Paused | Replay | restarts the current reply |
| Loading, Playing, Paused | Stop, Exit, or epoch change | Idle: queue cleared |
| Loading, Playing | fetch or audio failure | Error: the card shows "Could not speak"; Replay retries, Next skips; error cue; Media Session playback state cleared |
| Playing | clip ends | next item in the queue, or Idle |
| Error | Replay | Loading: the reply is fetched again |
| Error | Next, or the next reply starts | the next item loads, or Idle |

**The 12 interaction answers:**

1. **Talk press while speaking:** pauses.
2. **Talk press while paused:** stays paused and recording starts.
3. **After the message is sent:** the reply stays paused and unheard at the head of the queue. Resume is Play on the transport or the car's play key.
4. **After a cancelled recording:** same as 3.
5. **A reply arriving while paused:** joins the queue, the count goes up, a cue plays.
6. **The auto-narration queue:** explicit. Next skips the current reply (the same "skip current" call as A). Replay restarts it.
7. **The `hold` gate:** as the shared rule. The queue does not advance during `hold`.
8. **Exit:** stops and clears.
9. **Pause while loading:** an armed pause.
10. **Narration error:** the transport shows "Could not speak" on the item; Replay retries, Next skips; error cue; Media Session playback state cleared.
11. **Failed send:** a banner "Not sent" with Send again and Cancel (64 px each).
12. **Saved-offline clip:** a banner "Saved offline" with Retry and Discard (64 px each).

#### Agent activity

Activity is presented as the player's state.

| State | Shows; Sounds; Vibrates | Signal |
|---|---|---|
| Offline | Shows: banner "Offline" above the transport; Sounds: one cue per outage; Vibrates: no | runs stream `connected` (plumbed from `RunDetail`); a chat-only loss is not covered |
| Session ended | Shows: card "Session ended — exit", transport disabled; Sounds: none; Vibrates: no | run state `done` or `failed` |
| Needs you, exit to answer | Shows: card "Needs you — exit"; Sounds: distinct "needs you" cue, plays over narration; Vibrates: double pulse where supported; Media Session metadata says the same | `talkBlocked` from `question.kind` |
| Talk stages | Shows: the Talk button label changes (listening, sending), banner on failure; Sounds: ready, sent and error cues; Vibrates: no | talk stage |
| Reply ready | Shows: card "Reply ready", then "Speaking · reply 1 of 2"; Sounds: short cue at the start of `loading`; Vibrates: one short pulse | narration phase `loading` |
| Speaking | Shows: highlighted Pause, card "Speaking"; Sounds: the reply; Vibrates: no; Media Session metadata "Speaking" | narration phase `playing` |
| Paused | Shows: card "Paused", Play highlighted, "N waiting"; Sounds: none; Vibrates: no | narration phase `paused` |
| Narration error | Shows: card "Could not speak" with Replay and Next; Sounds: error cue; Vibrates: no | narration error |
| Question, answer by voice | Shows: card "Answer by voice"; Sounds: the "needs you" cue; Vibrates: double pulse where supported | blocked with `question.kind` `turn` |
| Working | Shows: a pending card "Garage is working…" with a spinner and elapsed time ahead of the queue; Sounds: "started working" cue once, no tick; Vibrates: no; Media Session metadata could carry "Working…" (doubtful with no audio playing: needs a device check) | run state in `WORKING_STATES`, `run.since` |
| Replying (text arriving) | Shows: merged into Working; Sounds: as Working; Vibrates: no | no reliable signal: `liveIds` only grows within a load |
| Waiting on workers | Shows: a quieter pending card "3 workers running"; Sounds: none; Vibrates: no | run idle with `crew.live_workers` above 0 |
| Nothing coming, your turn | Shows: empty queue, card "Your turn"; Sounds: none; Vibrates: no | run idle or review, no live workers |

**Trade-offs:**

- Media Session behaviour for a page playing short blob clips in an installed app is the big unknown. It needs a device check on the owner's phone and car (see the platform table).
- It is the only route that needs no touch at all.
- Most new code and state.
- Tap-to-start Talk is a different gesture model from today's hold.
- Accessibility: standard transport buttons, 72 px.

**Reuses:** `useVoiceTalk` unchanged.
**Changes:** `ui/src/fleet/narration.ts` (pause, resume, skip), queue state exposed from `ui/src/hooks/useNarration.ts`, a Media Session binding, the transport UI in `ui/src/fleet/DrivingView.tsx`, `ui/src/fleet/fleet.css`, the `connected` plumbing.

**Effort (estimate):** about 5 to 9 days, including the Agent activity part (about a day) and a device spike for media keys. Excludes a car test with a real head unit. The human decisions are whether to pay for the spike first and what to do if the lock-screen controls do not appear for short clips.

## Minimal fix now

Only what follows from the diagnosed causes of problems 2 and 3. Change 2 fixes problem 2 whichever cause holds. Change 1 fixes problem 3 if the top layer escapes the clipping on the phone; that needs the device check.

![Mock of the minimal fix: saved offline box with Retry and Discard at 64 px, Talk capped at 264 px](../images/driving-redesign-minimal-fix-saved-offline.png)

Mock of the minimal fix at 390×844: the overlay with a "Saved offline — will send when back online" box, Retry and Discard at 64 px, and Talk capped at 264 px high.

**Three changes:**

1. **Take the overlay out of the run detail's scroll container.** Render it in the top layer (`<dialog>` plus `showModal()`, which also makes the shell inert) or portal it to `body`. No ancestor then has overflow plus z-index, and the shell bars neither paint nor take touches. A second design was considered: lift the mode to `MobileShell` so the shell does not render its bars at all. It is bigger, because the driving state lives in `ChatTab`. A `<dialog>` brings browser default styles (fit-content size, auto margin, a border, padding, and for a modal dialog a maximum width and height a little under 100%) that the overlay's rules do not reset. Its CSS must set `width: 100%; height: 100%; max-width: none; max-height: none; margin: 0; border: 0`. The overlay's own safe-area padding (`ui/src/fleet/fleet.css:1375`) must stay: zero the dialog's padding only if the dialog wraps the overlay instead of being it. Files: `ui/src/fleet/DrivingView.tsx`, `ui/src/fleet/ChatTab.tsx`, `ui/src/fleet/fleet.css`.
   - Addresses: problem 2 (a tap can no longer be taken by a hidden layer) and problem 3 (nothing paints over Talk).
2. **Show the saved clip inside the overlay** with Retry and Discard at 64 px and a "Saved offline" status. Files: `ui/src/fleet/DrivingView.tsx`, `ui/src/components/ComposerControls.tsx` (the saved-clip row's size), `ui/src/fleet/MobileShell.tsx`.
   - Addresses: problem 2 (the buttons exist, are big and are reachable).
3. **Cap Talk's height** (a fixed dock instead of `min-height: 45%`), give the reply a floor, and size the overlay with `100dvh`. Files: `ui/src/fleet/fleet.css`.
   - Addresses: problem 3 (Talk pushed down or under a toolbar) and problem 1 (the reply pane squeeze).

**Rides along cheaply** (each is one file):

- A "Loading" status with Stop enabled (`ui/src/fleet/driving.ts:60-61`, `ui/src/fleet/DrivingView.tsx:104`).
- Re-pin the chat on leaving driving (regular chat problem 1 below).
- Show `run.state` in the status line ("Working"). This is the optional one-line ride-along for activity, not an activity display. It costs under half a day on its own.
- Keep buttons out of the 24 px back-swipe zone, or switch the edge swipe off while driving.

**Unverified until checked on your phone:** whether the top-layer overlay really removes the clipped paint on your device. Problems 2 and 3 on the phone are the leading hypothesis, not a reproduction. The `dvh` sizing and the 264 px cap are also unconfirmed on a real toolbar.

**What it does not do:**

- No pause and no resume (problem 4 stays).
- No agent activity indication: working, waiting on workers and your turn all still read "Idle" apart from the optional status line.
- No new cues, no layout redesign.

**Effort (estimate):** about half a day to a day and a half, including the ride-along list. Excludes the device check, which only you can do.

## Recommendation

**Minimal fix first, then Option A, then a Media Session spike on top of A.**

- The minimal fix is small and aims at the part that breaks the mode. It fixes problem 2 whichever cause holds, and problem 3 if the top layer escapes the clipping (device check).
- A delivers pause, resume and the activity display with the least new concept. It keeps today's controls and the hold-to-talk gesture.
- C's media keys are the only route that needs no touch, but they depend on Media Session behaviour that could not be verified. Treat it as a spike on top of A, after a device check.
- B is the boldest. It is also the riskiest for accidental touches on a propped phone.

**What would change this:**

- If your answer to "is the bar visible while driving?" is no, your phone behaves like Chromium: the saved clip is hidden under the overlay (Problem 2, **Reproduced**) and the minimal fix still applies. Then say where you saw the Retry and Discard buttons, because "appear but cannot be pressed" stays unexplained.
- If car or headset keys are a must, C moves up.
- If you rarely look at the screen at all, B moves up.

**The decision you have to make:** the minimal fix now, and which of A, B or C after it.

## Regular chat on a phone: problems found

A second review: the Chat tab outside driving mode on the mobile shell, at 390×844 and 412×915, ranked by impact.

**Limits:**

- There is no real agent behind the fixture run: input is stubbed to 204 and nothing answers, so a send never reconciles with a transcript.
- There was no virtual keyboard, no iOS Safari and no real touch scrolling. A viewport of 390×520 changes the layout viewport only; it shows the layout mechanism of the keyboard case, not the real keyboard height.
- Behaviour that exists only because of the harness is not listed as a finding.
- Skipped, already in flight: voice-message text direction (#475) and hiding the `[voice…]` marker in bubbles.
- "d" below is `scrollHeight - scrollTop - clientHeight` of the timeline; 0 means at the bottom.

### 1. Leaving driving mode drops you at the top of the thread, with no "Latest" button

What happens: after Driving, then Exit, the Chat tab shows the oldest loaded messages (`scrollTop` 0), 1613 px above the newest, and the "Latest" pill does not appear.

Impact: high. Driving is the mode for phones in a car; the first screen after Exit is the wrong end of the thread, and the pill that would fix it is suppressed.

Label: **Reproduced**.

| 390×844 | 412×915 |
|---|---|
| ![Chat after exiting driving mode, showing the oldest messages](../images/driving-redesign-chat-after-driving-exit.png) | ![Chat after exiting driving mode at 412 wide, showing the oldest messages](../images/driving-redesign-chat-after-driving-exit-412.png) |

Evidence: steps are open the run (fresh load: d 0, `scrollTop` 1613), tap the Driving toggle, tap Exit. Measured 300 ms, 1.3 s and 3.3 s later at 390×844: d 1613, `scrollTop` 0, scrollHeight 2066, no `.chat-latest`. At 412×915: d 1475, `scrollTop` 0, no `.chat-latest`. A page reload and a Fleet-to-run navigation both pin correctly (d 0 in three repeats), so only the driving round trip is affected.

Root cause: `ui/src/fleet/ChatTab.tsx:794` renders `DrivingView` instead of the timeline, so `.chat-timeline` (`ui/src/fleet/ChatTab.tsx:801`) is unmounted and mounted again with `scrollTop` 0. The pin runs only when a `stickDeps` value changes (`ui/src/hooks/useStickyScroll.ts:57-62`, deps at `ui/src/fleet/ChatTab.tsx:665`) and none changes on the round trip. `stuck` is only recomputed in `onScroll` (`ui/src/hooks/useStickyScroll.ts:32-36`), which a mount does not fire, so it stays `true` and the `!stuck` guard at `ui/src/fleet/ChatTab.tsx:860` hides the pill.

Proposed fix: make the pin also run when the timeline element mounts (key the sticky layout effect on the mounted element or on `drivingOn`, and reset `stuck` to true there), so Exit lands on the newest message.

### 2. The newest message slides out of view when the timeline loses height, and the pill does not always appear

What happens: anything that shrinks the timeline while the user is at the bottom (a shorter viewport, a growing draft, the "Already typed in the terminal" box) leaves `scrollTop` unchanged, so the last message or two end up below the fold.

Impact: high. It hits the main loop (read the agent, then reply) every time the keyboard opens; the visible answer being replied to is the part that is cut.

Label: **Reproduced** (layout mechanism by viewport resize and by composer growth; the size of the jump with the real keyboard needs a phone).

| Viewport 390×520 | Six-line draft |
|---|---|
| ![Chat at a 520 px high viewport: the last message is cut in half](../images/driving-redesign-chat-viewport-520.png) | ![Chat with a six-line draft: the composer has grown and the timeline shrunk](../images/driving-redesign-chat-composer-grown.png) |

![Chat with the Already typed in the terminal box open above the composer](../images/driving-redesign-chat-pending-input.png)

Evidence: at 390×844, d 0. Viewport to 390×520: timeline 453 px to 129 px, d 324, `scrollTop` unchanged at 1613, no `.chat-latest` (the last message is cut in half). A six-line draft at 390×844, starting from a state where the composer was already 137 px high (timeline 429 px, `scrollTop` 1637, d 0): composer 137 to 211 px, timeline 429 to 355 px, `scrollTop` 1637 to 1615, d 96 (2066 − 1615 − 355). The pill did appear this time, because `scrollTop` moved and a scroll event fired. The move fits `autoGrow`, which sets the field's height to `auto` before measuring it (`ui/src/components/composerHooks.ts:49-53`): the timeline briefly grows and clamps `scrollTop`; that step was not observed directly. Focusing the field with `/pending-input` stubbed to return text: `.chat-pending-input` 97 px, composer 113 to 218, timeline 453 to 348, d 105, no `.chat-latest`.

Root cause: only a change in `[items, provisional, reconciled.bubbles, strips, revealVersion]` re-pins (`ui/src/fleet/ChatTab.tsx:665`, `ui/src/hooks/useStickyScroll.ts:57-62`). The timeline has `overflow-anchor: none` (`ui/src/fleet/fleet.css:873`), so the browser does not compensate. A change of the timeline's own height (the keyboard inset in `ui/src/fleet/MobileShell.tsx:100-101`; `autoGrow` in `ui/src/components/composerHooks.ts:49-53`; the pending-input box at `ui/src/fleet/ChatTab.tsx:507`) fires no dep and no scroll event, and `stuck` stays true (`ui/src/hooks/useStickyScroll.ts:32-36`), so no pill.

Proposed fix: observe the timeline's own size (ResizeObserver or the same hook) and, while stuck, re-pin to the bottom after every height change; recompute `stuck` after that change as well.

### 3. A permission dialog or question leaves the timeline almost no room on a small or short screen

What happens: with a blocked run the stack above the timeline is status strip, Driving row, question banner and permission bar, so the thread shrinks to 116 px at 390×844 and 187 px at 412×915. On a short screen it goes to 0 and the answer choices sit in a 69 px scrolling window.

Impact: high on small phones (the owner has to act exactly then and the thread that explains the request is gone); medium at 844.

Label: **Reproduced** (stubbed blocked dialog state and a stubbed `/prompt` with three choices; the real keyboard or Safari toolbar heights need a phone).

![Chat with a permission dialog at 390 by 844: the thread is 116 px high](../images/driving-redesign-chat-blocked-dialog.png)

390×844.

![Chat with a permission dialog at 412 by 915: the thread is 187 px high](../images/driving-redesign-chat-blocked-dialog-412.png)

412×915.

![Chat with a permission dialog at 390 by 520: no thread left, choices in a small scrolling window](../images/driving-redesign-chat-blocked-dialog-520.png)

390×520.


Evidence: 390×844: `.chat-timeline` 116 px, banner 42 px, `.permission-bar` 279 px (y 251). 412×915: timeline 187 px. 375×667 (small phone, no keyboard): timeline 0 px, bar 216 px of 277 scrollHeight. 390×520: timeline 0 px, `.permission-bar` clientHeight 69 of scrollHeight 277 with `overflow-y: auto`, first choice at y 379 behind the composer (`elementFromPoint` at its centre returns `composer-btn`).

Root cause: everything above the timeline is `flex: none` or shrinks only to its own cap, and the timeline gives way first (`ui/src/fleet/fleet.css:872-873`, `min-height: 0`). `.run-detail-question` is `flex: none` (`ui/src/fleet/fleet.css:445`). `.permission-bar` is `flex: 0 1 auto` with `max-height: 50dvh` and a scroller (`ui/src/fleet/fleet.css:1245-1246`, children `flex: none` at `:1251`). The status strip and the 52 px Driving row (`ui/src/fleet/ChatTab.tsx:742-758`) stay on top.

Proposed fix: when a permission bar or question is showing, collapse the status strip and the Driving row (or move the bar into the bottom stack above the composer with a guaranteed minimum for its choices), and cap the stack so the timeline keeps a floor of about 120 px.

### 4. A permission dialog shows the same question text twice

What happens: the bordered banner and the "needs you" permission bar under it both print the dialog question.

Impact: medium. It costs 42 px of the budget in finding 3 exactly when the owner must act, and a third "needs you" label sits in the status strip.

Label: **Reproduced** (the stubbed `run.question.text` and `/prompt` question were worded the same; a real dialog may word them differently, which would make it less redundant but not less tall).

Evidence: `driving-redesign-chat-blocked-dialog.png` (shown under finding 3). `.run-detail-question` text "Fixture question: continue with the plan?" (y 201, h 42) and `.permission-bar-question` with the same text (y 282); both visible at once.

Root cause: `RunQuestion` renders unless the kind is `turn` (`ui/src/fleet/ChatTab.tsx:761`) and `PermissionBar` follows (`ui/src/fleet/ChatTab.tsx:763`). `answeredHere` only hides the "Reply in Terminal" button, not the banner.

Proposed fix: hide the banner text whenever `promptShown` is true (the permission bar already carries the question and the choices).

### 5. After a failed send and a successful retry from the composer, a stale "Not sent" bubble stays beside the real one

What happens: a failed send keeps the draft and shows a red error line plus a dashed "Not sent: HTTP 500" bubble with Resend and Dismiss. Tapping Send again works and adds the live bubble, but the failed bubble stays until Dismiss, so the same text appears twice.

Impact: medium. It reads as "sent twice". With a real agent the live one confirms and the failed one is never claimed.

Label: **Reproduced** (the duplicate display); the "never goes away" part with a real agent is by code in `reconcileOptimistic` (the fixture cannot reconcile).

| After the failed send | After the retry |
|---|---|
| ![Chat after a failed send: error line, draft kept, dashed Not sent bubble with Resend and Dismiss](../images/driving-redesign-chat-failed-send.png) | ![Chat after the retry succeeded: the live bubble and the stale Not sent bubble with the same text](../images/driving-redesign-chat-failed-then-retry.png) |

Evidence: with the send stub failing, type "ping one" and tap Send: error line "HTTP 500", draft kept, bubble `chat-optimistic failed` with Resend 65.3×24 and Dismiss 67.5×24. Clear the stub and tap Send: bubbles are `pending "check"`, `pending "ping one"`, `failed "ping one"` (the failed one is also sorted after the live one).

Root cause: `handleSend` marks the entry failed and returns the error (`ui/src/fleet/ChatTab.tsx:674-678`). `Composer.attempt` keeps the draft (`ui/src/fleet/ChatTab.tsx:410-415`), so a retry via Send creates a new entry. Confirmation lets the live one claim the transcript chunk first and the failed one last (`ui/src/fleet/chatModel.ts:367-368`), so the failed one is never confirmed.

Proposed fix: when a composer send succeeds with the same text as a failed entry, drop that failed entry (or confirm it with the live one) in `handleSend`.

### 6. A pending or "not confirmed" message has no wording while pending and no way out afterwards

What happens: right after Send the bubble is only dimmed (no "Sending..."). After 30 s it says "not confirmed" and offers nothing: no Resend, no Dismiss.

Impact: medium. A bubble that cannot be cleared makes the thread look broken, and inputs the agent never echoes verbatim (slash commands, rewritten text) end up here.

Label: **Reproduced** for the state and the missing controls. Which real inputs never reconcile needs a real agent: the fixture never answers, so the stuck state itself is a harness artifact.

![Chat with a not confirmed bubble that has no buttons](../images/driving-redesign-chat-unconfirmed.png)

Evidence: about 40 s after sending "check": class `chat-optimistic unconfirmed`, flag `not confirmed`, the bubble holds 0 buttons. The pending bubble before that has no flag and no role.

Root cause: Resend and Dismiss render only for `failed` and `undelivered` (`ui/src/fleet/ChatTab.tsx:314`). `pending` and `unconfirmed` get none. The flag span is `role="status"` only once flagged (`ui/src/fleet/ChatTab.tsx:320`).

Proposed fix: show Dismiss (and Resend) on `unconfirmed` bubbles and add a short "Sending..." flag to `pending` ones.

### 7. A message sent while scrolled up lands below the fold and the view does not move

What happens: scroll up to check something, type a reply, tap Send. The bubble is appended off-screen and the only sign is the existing "Latest" pill.

Impact: medium. Chat apps scroll to your own message; here the user sees nothing happen.

Label: **Reproduced**.

![Chat after sending while scrolled up: the view did not move](../images/driving-redesign-chat-send-while-scrolled-up.png)

Evidence: the view is identical to the scrolled-up state before the send. Scrolled up 600 px (d 600, pill shown), typed "check", tapped Send: `scrollTop` unchanged at 1013, d 647, bubble `top` 1262 against timeline bottom 654 (below the fold).

Root cause: `handleSend` appends to `pending` and never scrolls (`ui/src/fleet/ChatTab.tsx:674-676`). The pin runs only while `stuckRef.current` is true (`ui/src/hooks/useStickyScroll.ts:59`).

Proposed fix: call `scrollToLatest` from `handleSend` so the owner's own message is always shown.

### 8. "Show earlier" gives no feedback and a failed fetch is silent

What happens: tapping "Show earlier" changes nothing visible while the request runs and nothing says so when it fails. The button stays as it was.

Impact: low to medium. Long agent threads are the norm and a slow network is the usual case on a phone.

Label: **Reproduced** (request delayed 3 s, then failed with 500, by a page stub).

![Chat after a failed Show earlier request: the button is unchanged and no error is shown](../images/driving-redesign-chat-show-earlier-failed.png)

Evidence: with `/chat` stubbed to `more: true` and the `before=` request delayed 3 s then answered 500, sampled at 0.2 s, 1.5 s, 2.5 s and 3.5 s after the tap: button text "Show earlier", `disabled` false, no `aria-busy`, no error text. `.chat-latest` is now present (the tap unsticks).

Root cause: `handleShowEarlier` has no loading state (`ui/src/fleet/ChatTab.tsx:669-672`). `loadEarlier` swallows every error but `ChatUnavailable` (`ui/src/hooks/useRunChat.ts:205-207`).

Proposed fix: add a `loadingEarlier` flag in `useRunChat` (disable the button and show "Loading...") and an inline "Couldn't load earlier messages, retry" note on failure.

### 9. The Send button is cut off at 360 px on the super run

What happens: on a 360 px phone the action row (Attach, `/`, Esc, Listen, Talk, Send) is wider than the composer card and Send runs off the right edge of the screen.

Impact: medium on 360 px phones for the super run only (its Listen and Talk buttons cause it). It fits at 390 and 412.

Label: **Reproduced** (the fixture super run reports claude with narration on).

![Composer at 360 px wide: the Send button is cut off at the screen edge](../images/driving-redesign-chat-composer-360.png)

Evidence: at 360×740 `.composer-actions` scrollWidth 346 against clientWidth 316. Send spans 305.1 to 368.3 against composer right 346 and viewport 360. At 390: row 346/346, Send right 368.3 (inside). At 412: 368/368.

Root cause: every `.composer-btn` is `flex: none` (`ui/src/components/composer.css:17`) and the row does not wrap (`ui/src/components/composer.css:14`). The row is built at `ui/src/fleet/ChatTab.tsx:544-554`.

Proposed fix: below about 380 px, drop the `Esc` label to an icon, wrap the row, or let the buttons shrink (`flex: 0 1 auto` with a smaller minimum width). The spacer cannot help: it is already `flex: 1` (`ui/src/components/composer.css:15`) and is 0 px wide when the row overflows.

### 10. Expanded tool rows with long MCP tool names push the title and status off-screen

What happens: collapsed tool rows wrap long names fine, but in an expanded row a name like `mcp__plugin_claude-artifacts__publish_version` pushes the call title and the "completed" status past the edge, where they are cut ("com").

Impact: low to medium. MCP-heavy sessions are common; the information lost is small but it looks broken.

Label: **Reproduced** (tool names substituted in the `/chat` response by a page stub; real MCP names are this long).

![Expanded tool row with a long MCP tool name: the title is not visible and the status reads com](../images/driving-redesign-chat-long-tool-names-expanded.png)

Evidence: collapsed rows are fine (scrollWidth 306/306, right edge 322 inside 376). Expanded `.chat-tool-call-row`: scrollWidth 393 against clientWidth 300, name right edge 325 against row right 322. The title "soak tests" is not visible and the status shows "com".

Root cause: `.chat-tool-name` is `flex: none` (`ui/src/fleet/fleet.css:1016`) in a row with `display: flex` and no wrap (`ui/src/fleet/fleet.css:1011-1012`), inside a timeline with `overflow-x: hidden` (`ui/src/fleet/fleet.css:873`), so the overflow is clipped.

Proposed fix: let `.chat-tool-name` shrink with an ellipsis (`min-width: 0; overflow: hidden; text-overflow: ellipsis`) and keep the status at its own width.

### 11. Several recovery and tap controls in chat are far under the 44 px target

What happens: the "1 monitor · 1 shell" toggle is 19 px high, Resend and Dismiss 24 px, expanded tool-call rows 26 px, and the saved-clip row buttons Retry 51.9×28 and Discard 65.3×28 sit 6 px above the tab bar.

Impact: medium. Dismiss, Retry and Discard are the recovery controls, and a slightly low tap on Retry or Discard lands on Back or the Chat tab.

Label: **Reproduced**.

| Saved clip row | Expanded tool rows |
|---|---|
| ![Chat with the saved clip row 6 px above the tab bar](../images/driving-redesign-chat-saved-clip.png) | ![Chat with expanded tool rows 26 px high](../images/driving-redesign-chat-tools-expanded.png) |

Evidence: a scan over the run detail for anything under 44 in either axis found `run-status-bg-toggle` 362×19, `chat-optimistic-btn` 65.3×24 and 67.5×24, and `chat-tool-call-row` 223×26. The Resend and Dismiss buttons are in `driving-redesign-chat-failed-send.png` (finding 5). Saved-clip row (390×844, y 728, height 71): Retry 51.9×28, Discard 65.3×28; `elementFromPoint` 10 px below Retry returns `run-tabs-back` and below Discard the active tab, with 6 px of gap to the tab bar. At 390×520 the row is 71 px and the timeline 58 px. All other chat buttons measured (composer buttons, Play, tool toggles, Latest, Show earlier, permission choices) are 44 px or more.

Root cause: `.chat-optimistic-btn` (`ui/src/fleet/fleet.css:901`, 12 px font, small padding), `.chat-tool-call-row` (`ui/src/fleet/fleet.css:1011`, `padding: 5px 8px`), `.run-status-bg-toggle` (`ui/src/fleet/fleet.css:1236`, `padding: 2px 0`), and the shell dictation buttons use `minHeight: 28` (`ui/src/components/ComposerControls.tsx:62`).

Proposed fix: give these controls `min-height: var(--tap)` (or a padded hit area) and keep the saved-clip row at least one tap height away from the tab bar.

### 12. The "working..." row can be added below the pin and stay out of view

What happens: when a run flips to thinking or running with no new transcript item, the `working...` row is added under the pinned position and is clipped. Nothing visible says the agent is busy until the first chunk arrives.

Impact: medium. A silent "did it hear me?" gap after every send; the cause is cheap to fix.

Label: **Not reproduced in Chromium emulation, cause by code analysis**.

Evidence: could not be isolated in the browser. The only way to flip the stubbed state after load is a stream reopen, which also reloads the chat and re-pins (d stayed 0 and the row was at y 639 to 654, visible). The row adds 23 px (15 px line plus 8 px gap, scrollHeight 2066 to 2089), under the 24 px stick slop, so no pill appears either.

Root cause: the row renders on `run.state` (`ui/src/fleet/ChatTab.tsx:852-857`), but `run.state` is not in `stickDeps` (`ui/src/fleet/ChatTab.tsx:665`) and the timeline does not re-pin on its own growth.

Proposed fix: include `run.state` (or the `working` flag) in the stick deps, or use the same size observer as finding 2.

Owner check on a phone: on a real run, send a message and watch whether `working...` shows under your bubble while the agent is thinking, without scrolling.

### Checked and fine

- Content that changes height after the pin (lazy markdown): d stayed 0 at 0.1 s, 0.5 s and 1.5 s after three hash navigations and a reload. The chunk was cached after the first load, so a cold first load was not isolated. Thumbnails and a last-row tool expand were not testable (the fixture has no media). The mechanism is the same as finding 2.
- Collapsed tool rows with long names wrap inside `.chat-tools` (scrollWidth 306/306 and 271/271). Only the expanded row overflows (finding 10).
- Esc has no confirmation: the gap to its neighbours is 8 px (Esc 53.2×44). Esc is the stop-the-agent key and deliberately skips the in-flight gate (comment at `ui/src/fleet/ChatTab.tsx:381-383`); the code has no confirmation step, and none was judged missing without a real thumb to test mis-taps.
- Nothing announces new messages: no `aria-live` or `role="log"` in `ui/src/fleet/ChatTab.tsx`. Confirmed by code, low impact, left out for space. A one-line fix is `role="log"` on `.chat-timeline`.
- Focus after Send: `document.activeElement` is the Send button right after the tap and 0.5 s later, not the textarea. Whether the keyboard closes is device-dependent, so it is not listed.
- Tap sizes of the composer, Play, tool toggle, Latest, Show earlier and permission-choice buttons: all 44 px or more.

### Limits of the chat review

No real keyboard, no iOS Safari, no real touch scrolling, and no real agent. Ordinary fixture runs show "No live terminal for this run" with a disabled composer, because the harness forces a terminal for the super run only, so composer checks were done on the super run only. That also made the plain dictation mic over a typed draft untestable. A send never reconciles in the harness, so "not confirmed" bubbles that linger exist only because nothing answers; only the missing controls (finding 6) and the failed-bubble duplicate (finding 5) are real. The pending-input box, blocked dialog, 520 px and 360 px shots are layout emulation only. Not checked: a lost chat stream replacing the loaded history (the stream instance is not reachable from the page), and an image send (needs the real photo picker).

## Open questions for the owner

1. Which phone and browser do you use, and is it the installed home-screen app or a browser tab?
2. With driving on, can you see the Fleet / Chat / Media bar at the bottom? (yes or no)
3. With a saved clip in plain Chat, does tapping Retry make the row go away? (yes or no)
4. Minimal fix now, then Option A: agreed, or do you prefer B or C first?
5. Do you want car or headset keys to pause narration (Option C's Media Session)? Which car or headset?
6. After you send a message, should a paused reply be dropped (Option A) or kept (Option C)?
7. Do you want a quiet "still working" tick every 30 s, or a soft looping bed (Option B)? Or neither?
8. Should the minimal fix also show "Working" in the status line (under half a day)?
