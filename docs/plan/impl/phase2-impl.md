# Phase 2 Implementation Plan: iPhone PWA and Tailscale Serve

**PRD Reference:** `../main.md`
**Status:** Tasks 1-6 and the code for Task 7 built 2026-12-12 (Go tests pass; no browser in the build container, so the desktop browser check is Brian's). Task 7 Serve steps and Task 8 are Brian's: `../benchmarks/phase2-device.md`. Plan: Updated 2026-12-12 to match the Phase 1 code as built (commit 73a684c). Reviewed 2026-12-12: `../reviews/phase2-review.md`. P10-P14 resolved 2026-12-12 on Brian's "Take all five" (suggested options). Screen wake lock added 2026-12-12 on Brian's ask (Task 5). Code review C1-C10 fixed 2026-12-12 on "Take all ten": `../reviews/phase2-code-review.md`.

## Overview

Put a home-screen app on the iPhone that talks to the Phase 1 server. The Go server serves the PWA itself (embedded files), and Tailscale Serve puts the mini on HTTPS inside the tailnet so Safari allows the mic.

The critical path is: **tap the home-screen icon -> pick a repo -> hold the talk button -> MediaRecorder records MP4/AAC -> release -> upload to POST /api/turn -> show transcript and reply -> play reply audio -> history updates**.

Still whole-reply-at-once. Streaming comes in Phase 3.

## Feature Metadata

**Feature Type:** New Capability (Frontend + Network)
**Complexity:** Medium
**Primary Systems Affected:** `web/` (new), `tools/mkicon/` (new), `internal/server/` (update), `internal/turnlog/` (small update), `scripts/phase1-timing.sh` (login header)
**Dependencies:**
- Phase 1 built: `POST /api/turn`, `GET /api/repos`, `GET /api/history`, `GET /audio/{name}`, `GET /healthz` (see "Phase 1 as built" below)
- Tailscale on the mini and the iPhone, same tailnet, MagicDNS and HTTPS certificates turned on in the tailnet admin console
- iPhone Safari (iOS 17 or later assumed). The screen wake lock (Task 5) only works in a home-screen app from iOS 18.4; on older versions the app still works and the screen may dim and lock as usual
- No JS framework, no bundler, no npm. Plain HTML, CSS and ES modules

**Needs Mac mini:** Task 7 (Tailscale Serve). **Needs iPhone:** Task 8 (real-device test). Tasks 1 to 6 can be built anywhere and checked in a desktop browser against `localhost`.

**Node is optional** (review P12). The `node --check` syntax checks run only when `node` is on `PATH` and print `SKIP` otherwise; `scripts/setup-mac.sh` does not install Node, and the desktop browser console (Level 3) catches the same syntax errors.

---

## Context References

### Mandatory Reading (MUST read before implementing)

- `../main.md` -- pipeline steps 1, 2 and 7; the "app must stay open while recording" constraint
- `phase1-impl.md` -- endpoint shapes and the 409 busy rule
- `internal/server/server.go` -- the handlers the PWA talks to; `New`, `Handler`, `Stop`, `TurnBudget`
- `internal/agui/events.go` -- the history line shapes the PWA reads
- `../benchmarks/phase1.md` -- real stage timings once Brian has run them on the mini; until then the "thinking" wording does not depend on them

### Phase 1 as built (what the PWA talks to)

All JSON is camelCase. The server listens on `127.0.0.1` only (config rejects other hosts); the default port is 8080, and `testdata/config.fake.json` uses **8089**.

| Endpoint | Success | Notes |
|---|---|---|
| `GET /healthz` | `{"ok":true}` | |
| `GET /api/repos` | `[{"id":"ernie"}]` | never local paths |
| `POST /api/turn` (multipart `repo` + `audio`, or `repo` + `text`) | `200 {"runId","transcript","reply","audioUrl","ms":{convert,loudness,stt,claude,tts,total},"note"?,"maxVolumeDb"?}` | `ms` stages that did not run are absent; `note` is absent when empty; `maxVolumeDb` (added 2026-12-26) is the memo's loudest point, absent for a text turn |
| `GET /api/history?repo=<id>&n=50` | AG-UI events, **newest first**, `n` 1..500 (larger values are capped at 500; below 1 or not a number is 400) | `RUN_FINISHED` and `RUN_ERROR` only today; Task 6 adds the reset line |
| `GET /audio/{name}` | `audio/wav` (Kokoro, 24 kHz) | `name` must match `^t_[0-9A-Za-z_]+\.wav$`; files older than 14 days are deleted at startup, so old history audio can 404 |

Turn outcomes the PWA must handle:

| Case | Status | Body |
|---|---|---|
| Normal turn | 200 | as above, `audioUrl` set |
| Silent memo (loudness check or whisper heard nothing) | 200 | `reply` "I didn't catch that. Try again?", `note` "no speech", audio set |
| Kokoro failed after Claude answered | 200 | `audioUrl` is `""`, `note` starts "no audio: " (show the reply as text; the session is kept) |
| Log write failed | 200 | `note` contains "not saved to history" |
| Missing repo/audio, not multipart, audio and text together | 400 | `{"error","stage":"upload"}` |
| Unknown repo | 404 | `{"error","stage":"upload"}` |
| Upload over `max_upload_mb` (default 25) | 413 | `{"error","stage":"upload"}` |
| Repo busy | 409 | `{"error":"still working on the last message for this repo","stage":""}` |
| ffmpeg could not read the audio | 422 | `{"error","stage":"convert","runId"}` (no `transcript`: whisper has not run yet) |
| whisper or loudness failed | 500 | `stage` `stt` or `convert` |
| Claude failed (lapsed login, timeout) | 502 | `stage` `claude`, `transcript` set when known |
| Server shutting down | 503 | `error` starts "server shutting down" |

Errors that reach a turn carry `runId` and, when known, `transcript`; error messages do not repeat the stage name.

Timing: a turn can take up to `server.TurnBudget(claude.timeout_seconds)` (920 s at the default 300 s; claude can run twice when `--resume` is retried). The server's `WriteTimeout` is that plus 30 s (950 s). The phone must wait at least that long before giving up.

### Files to Create

```
voice-server-test/
├── web/
│   ├── embed.go                 # //go:embed of the static files
│   ├── index.html
│   ├── style.css
│   ├── app.js                   # state machine, recording, upload, playback
│   ├── api.js                   # fetch wrappers for the API endpoints
│   ├── manifest.webmanifest
│   ├── sw.js                    # caches the app shell only
│   └── icons/
│       ├── icon-180.png         # apple-touch-icon
│       ├── icon-192.png
│       └── icon-512.png
└── tools/mkicon/main.go         # makes the PNG icons with image/png (no deps)
```

### External Documentation (SHOULD read)

- [MDN MediaRecorder](https://developer.mozilla.org/en-US/docs/Web/API/MediaRecorder) -- `isTypeSupported`, `dataavailable`, `stop`
- [Tailscale Serve](https://tailscale.com/kb/1312/serve) -- `tailscale serve --bg`, HTTPS on `*.ts.net`
- [Tailscale HTTPS certificates](https://tailscale.com/kb/1153/enabling-https) -- turning on certificates in the admin console
- [MDN Screen Wake Lock API](https://developer.mozilla.org/en-US/docs/Web/API/Screen_Wake_Lock_API) -- `navigator.wakeLock.request('screen')`, the `release` event, re-requesting on `visibilitychange`
- [Safari 18.4 release notes](https://developer.apple.com/documentation/safari-release-notes/safari-18_4-release-notes) -- "Fixed Wake Lock API for Home Screen Web Apps" (WebKit bug 254545)
- [WebKit: web apps on the home screen](https://webkit.org/blog/13878/web-push-for-web-apps-on-ios-and-ipados/) -- manifest and standalone behaviour on iOS

---

## Patterns to Follow

**One explicit UI state machine:**
```javascript
// app.js -- every UI change goes through setState
const STATES = ['idle', 'recording', 'sending', 'thinking', 'speaking', 'error'];
function setState(next, detail = {}) {
  state = next;
  document.body.dataset.state = next;   // CSS shows/hides by [data-state]
  render(detail);
}
```

**Record format picked by feature check, never by user agent:**
```javascript
const TYPES = ['audio/mp4', 'audio/webm;codecs=opus', 'audio/webm'];
const mimeType = TYPES.find(t => MediaRecorder.isTypeSupported(t)) ?? '';
```

**Server errors are shown as written, with the stage:** `"Transcribe failed: <error>"`. No silent retries.

**No secrets or local paths in the client.** The PWA only knows repo ids.

---

## Tasks

### Task 1: Static Files Served by Go

**ID:** `phase2-task1`
**Complexity:** S
**Blocked By:** []

**Description:**
Embed `web/` in the binary and serve it at `/`.

**Files:**
- CREATE: `web/embed.go` -- `package web`, `var Files embed.FS` with `//go:embed index.html style.css` for now; `internal/server` imports `github.com/wormholecowboy/voice-server-test/web`. Go refuses to build when an embed pattern matches no file, so each later task adds its own files to this line (Task 2: `manifest.webmanifest sw.js icons/*`; Task 3: `app.js api.js`)
- UPDATE: `internal/server/server.go` -- in `Handler`, add `mux.Handle("GET /", ...)` serving the embedded FS with `http.FileServerFS`; `sw.js` and `index.html` sent with `Cache-Control: no-cache` (index.html is served at `/`; the file server redirects `/index.html` to `/`, so match on `/` and `/sw.js`). The more specific `/api/...`, `/audio/...` and `/healthz` patterns still win in Go 1.22 routing, and an unknown path gets the file server's 404, not `index.html`
- UPDATE: `internal/server/server_test.go` -- `GET /` returns `index.html`; `GET /nope` is 404; `GET /api/repos` still JSON
- CREATE: `web/index.html` -- repo picker, big talk button, status line, reply area, history list, stop-audio button; `<link rel="manifest">`, `<link rel="apple-touch-icon" href="icons/icon-180.png">`, `<meta name="apple-mobile-web-app-capable" content="yes">`, viewport with `viewport-fit=cover`
- CREATE: `web/style.css` -- large touch targets (talk button at least 120 px), dark theme, `env(safe-area-inset-*)` padding, `-webkit-user-select:none` (iOS Safari needs the prefix), `user-select:none`, `-webkit-touch-callout:none` and `touch-action:none` on the talk button (without `touch-action:none`, a small finger move starts a scroll and the browser sends `pointercancel`, which would end the recording)

**Validation:**
```bash
go build -o voiceserver ./cmd/voiceserver
./voiceserver serve -config testdata/config.fake.json & PID=$!   # fake config listens on 8089
until curl -sf localhost:8089/healthz >/dev/null; do sleep 1; done
curl -s localhost:8089/ | grep -q 'apple-touch-icon' && echo "PASS: index served"
curl -s -o /dev/null -w '%{http_code}\n' localhost:8089/nope | grep -q 404 && echo "PASS: unknown path 404"
kill -INT $PID; rm -rf testdata/.data   # the sw.js Cache-Control check is in Task 2, once sw.js exists
go test ./internal/server/ -run Static -v 2>&1 | tail -3
```

---

### Task 2: Manifest, Service Worker and Icons

**ID:** `phase2-task2`
**Complexity:** S
**Blocked By:** [`phase2-task1`]

**Files:**
- CREATE: `web/manifest.webmanifest` -- `name` "Voice to Repos", `short_name` "Repos", `display` "standalone", `start_url` "/", dark `background_color`/`theme_color`, icons 192 and 512
- CREATE: `web/sw.js` -- cache the shell files on install; network-first for the shell with a 3 s timeout (review P14, see Implementation Details); handle only `GET`, and do not call `respondWith` at all for `/api/` or `/audio/`, so those go straight to the network (see GOTCHAs)
- CREATE: `tools/mkicon/main.go` -- draws a simple mic glyph on a solid background with `image/draw`, writes the three PNGs
- UPDATE: `web/embed.go` -- add `manifest.webmanifest sw.js icons/*` to the embed line
- UPDATE: `internal/server/server.go` -- `mime.AddExtensionType(".webmanifest", "application/manifest+json")` once (in `init` or `New`); Go's built-in type table has no `.webmanifest`, so the file server would send `text/plain`

**Implementation Details:**
- IMPLEMENT: shell fetches race the network against a 3 s timer (review P14). If the network answers first with a good response, update the cache and return it. If the timer fires first, or the fetch fails, return the cached copy, and let the network fetch finish in the background to refresh the cache. With no cached copy (first launch), wait for the network. This keeps the screen from staying blank when Tailscale is on but the mini is off or asleep; the app then shows "Can't reach the mini" from its first `/api/info` or `/api/repos` call (Task 3).
- GOTCHA: iOS uses `apple-touch-icon`, not the manifest icons, for the home screen.
- GOTCHA: `tools/mkicon` writes into `web/icons/`; commit the PNGs so `go build` works without running it. `.gitignore` has no rule for `*.png`.
- GOTCHA: bump a `CACHE_VERSION` constant in `sw.js` on every change, or the phone keeps the old shell.
- GOTCHA: why the worker leaves `/api/` and `/audio/` alone: the Cache API cannot store a `POST`; a turn can take 15 minutes and a browser may stop a worker that holds one fetch that long; Safari's `<audio>` sends `Range` requests; and Phase 3's `EventSource` stream is under `/api/` too.

**Validation:**
```bash
go run ./tools/mkicon && file web/icons/icon-180.png | grep -q '180 x 180' && echo "PASS: icon"
python3 -c "import json;json.load(open('web/manifest.webmanifest'))" && echo "PASS: manifest JSON"
go build -o voiceserver ./cmd/voiceserver
./voiceserver serve -config testdata/config.fake.json & PID=$!
until curl -sf localhost:8089/healthz >/dev/null; do sleep 1; done
curl -sI localhost:8089/sw.js | grep -qi 'no-cache' && echo "PASS: sw not cached"
curl -sI localhost:8089/manifest.webmanifest | grep -qi 'application/manifest+json' && echo "PASS: manifest type"
grep -q '3000' web/sw.js && echo "PASS: shell fetch timeout"
kill -INT $PID; rm -rf testdata/.data
```

---

### Task 3: API Client and Repo Picker

**ID:** `phase2-task3`
**Complexity:** S
**Blocked By:** [`phase2-task1`, `phase2-task2`]

**Files:**
- CREATE: `web/api.js` -- `getInfo()`, `getRepos()`, `sendTurn(repo, blob, mimeType, {onUploaded})`, `getHistory(repo, n)`, `newSession(repo)`; each throws an `Error` carrying `status`, `stage`, `runId` and `transcript` from the server body (a non-JSON body, such as a Tailscale or proxy error page, gives `stage` `network` and the status text)
- UPDATE: `internal/server/server.go` -- `GET /api/info` returns `{"turnTimeoutMs": <WriteTimeout in ms>}`, so the PWA's wait matches the server and never needs a hand-kept constant. Compute it in one place that `HTTPServer` also uses
- UPDATE: `internal/server/server_test.go` -- `TestInfo`: `turnTimeoutMs` equals `HTTPServer().WriteTimeout` in ms
- CREATE: `web/app.js` -- the state machine from Patterns; register `sw.js`; load repos on start; remember the last pick in `localStorage` (fall back to the first repo if the saved one is no longer in the list); reload history when the pick changes
- UPDATE: `web/embed.go` -- add `app.js api.js` to the embed line

**Implementation Details:**
- IMPLEMENT: `sendTurn` posts `FormData` with `repo` and `audio` (file name `turn.m4a` or `turn.webm` by type; the server ignores the name and lets ffmpeg probe the content) and never `text` as well, since the server rejects both together. `sendTurn` uses `XMLHttpRequest`, not `fetch` (review P11), because only XHR says when the upload has finished: `xhr.upload.onload` calls `onUploaded()`, which moves the UI from `sending` to `thinking`. Set `xhr.timeout` = `turnTimeoutMs` from `/api/info` plus 30 s (fallback 980 s if `/api/info` failed); `ontimeout` and `onerror` reject with `stage` `network` (timeout: status text "timed out"), and `onload` parses the body like the `fetch` wrappers. The other calls stay on `fetch` with an `AbortController`. Wrap the XHR in a Promise so `app.js` uses it like the others.
- IMPLEMENT: on 409, show "Still working on the last one" and stay idle.
- IMPLEMENT: error wording by stage: `upload` "Couldn't send", `convert` "Couldn't read the recording", `stt` "Transcribe failed", `claude` "Claude failed", `network` "Can't reach the mini (is Tailscale on?)", then the server's `error` text. 503 shows "The server is restarting". 403 (the Task 7 login check, body `{"error":"not allowed"}` with no `stage`) shows "This Tailscale login is not allowed". If the body has `transcript`, show it as "You: …" so Brian sees what was heard.
- IMPLEMENT: a 200 with `audioUrl` `""` shows the reply with "(no audio)" and goes back to `idle`; a `note` that contains "not saved to history" shows a small warning line.
- GOTCHA: the turn keeps running on the server even if the phone gives up or loses the network (Phase 1 runs turns to the end). A turn still running is not in history yet, and the repo answers 409 until it ends.
- IMPLEMENT: catch up on a lost turn (review P10). Keep `pending = {repo, pressedAt}` from the moment a recording is sent until its answer is shown. Start a history check when `sendTurn` fails with `stage` `network` (an error or a timeout) after `onUploaded` fired, or when the app comes back (`visibilitychange` to visible) with `pending` set and no answer yet. The check calls `getHistory(repo, 5)` every 5 s and stops when a line newer than `pressedAt` appears (show it as that turn's answer: a `RUN_FINISHED` with its reply, or a `RUN_ERROR` as an error), when `turnTimeoutMs` has passed since `pressedAt` (show "No answer yet. Check history later"), or when Brian presses the talk button again. Only one check runs at a time. While it runs, the status line reads "Waiting for the answer in <repo>…" and the state stays `thinking`, so the wake lock (Task 5) stays held. Compare times with a few seconds' slack, since `pressedAt` is the phone's clock and `timestamp` is the mini's. If the upload never finished (`onUploaded` did not fire), the turn never started: show "Couldn't send" and do not check. If a late `onload` from the original request arrives while a check runs, use it and stop the check. Phase 3's turn registry replaces this.
- GOTCHA: `/api/history` returns newest first; the list shows newest at the bottom, so reverse it.

**Validation:**
```bash
if command -v node >/dev/null; then node --check web/api.js && node --check web/app.js && echo "PASS: syntax"; else echo "SKIP: syntax (no node)"; fi
go test ./internal/server/ -run Info -v 2>&1 | tail -3   # turnTimeoutMs equals WriteTimeout
grep -q 'upload.onload' web/api.js && echo "PASS: upload-finished signal"
```

---

### Task 4: Push-to-Talk Recording

**ID:** `phase2-task4`
**Complexity:** M
**Blocked By:** [`phase2-task3`]

**Description:**
Hold to record, release to send. Close the mic after each recording (decided 2026-12-11, review P2): while a mic stream is open, iOS can send playback to the earpiece at low volume (WebKit bug 218012).

**Files:**
- UPDATE: `web/app.js`

**Implementation Details:**
- IMPLEMENT: on each `pointerdown`, `getUserMedia({audio:{echoCancellation:true,noiseSuppression:true}})`. When the recorder stops, call `track.stop()` on every track and drop the stream, before any reply audio plays.
- IMPLEMENT: show `recording` only once `getUserMedia` has resolved and `start()` has run, so the first words are not lost while the mic opens. A short vibration or tone is not needed; the button colour change is enough.
- IMPLEMENT: if the button is released (or `pointercancel` arrives) before `getUserMedia` resolves, stop the new stream's tracks as soon as it arrives and go back to `idle` without recording. The first press shows the permission prompt, which can take the touch (`pointercancel`), so expect this path the first time.
- IMPLEMENT: `pointerup` and `lostpointercapture` both fire on release; stop the recorder only once (check `recorder.state` or the UI state).
- IMPLEMENT: `pointerdown` -> new `MediaRecorder(stream, {mimeType})`, `start()`, `setState('recording')`, show elapsed seconds; `pointerup`/`pointercancel`/`lostpointercapture` -> `stop()` (with pointer capture on, `pointerleave` does not fire until release); on `stop`, build the `Blob` and send.
- IMPLEMENT: ignore recordings shorter than 0.4 s ("Hold to talk").
- IMPLEMENT: cap recordings at 120 s; stop and send automatically. (120 s of AAC is a few MB, well under `max_upload_mb`.)
- IMPLEMENT: `setPointerCapture` on the button so a small finger slide does not end the recording.
- IMPLEMENT: on `visibilitychange` to hidden while recording, stop and discard, and show "Recording stops if the app is closed".
- GOTCHA: iOS Safari needs `getUserMedia` from a user gesture; the first press does that.
- GOTCHA: some iOS versions ask for mic permission again on each launch of a home-screen app. Note what this phone does in Task 8; nothing to fix in code.
- GOTCHA: call `preventDefault()` on `touchstart` of the button so iOS does not start a text selection or zoom.

**Validation:**
```bash
if command -v node >/dev/null; then node --check web/app.js && echo "PASS: syntax"; else echo "SKIP: syntax (no node)"; fi
grep -q 'isTypeSupported' web/app.js && echo "PASS: type check by feature"
grep -q 'setPointerCapture' web/app.js && echo "PASS: pointer capture"
```

---

### Task 5: Reply Display and Playback

**ID:** `phase2-task5`
**Complexity:** S
**Blocked By:** [`phase2-task4`]

**Files:**
- UPDATE: `web/app.js`, `web/index.html`, `web/style.css`

**Implementation Details:**
- IMPLEMENT: states: `sending` ("Sending…"), `thinking` ("Thinking in <repo>…", from `onUploaded`, Task 3), `speaking` (audio plays), back to `idle` on `ended`.
- IMPLEMENT: show the transcript ("You: …") above the reply so a misheard word is visible at once.
- IMPLEMENT: render the reply as plain text with code blocks kept (`<pre>`), no HTML from the server: build elements with `createElement` and set `textContent`; no `innerHTML` anywhere in `web/*.js` (reply, transcript, error text and history all come from the server or Claude).
- IMPLEMENT: one shared `<audio>` element. In the talk button's `pointerup` handler, until the unlock has worked once, call `audio.play()` on a silent data URL and pause it, so later plays are allowed without a new gesture. Use `pointerup`, not `pointerdown`: on a touch screen the HTML spec counts `pointerup`/`touchend` as the user gesture, not `pointerdown`. The first press may end in `pointercancel` (permission prompt, Task 4) with no `pointerup`; the next press then does the unlock.
- IMPLEMENT: a Stop button that pauses audio and returns to `idle`.
- IMPLEMENT: if `play()` rejects or the `<audio>` element fires `error`, show "(audio failed)" next to the reply and go back to `idle`, so the UI never stays in `speaking`. (With the fake tools the audio is always a placeholder that fails to play.)
- GOTCHA: on iOS the ring/silent switch mutes Web Audio but not an `<audio>` element, so play replies through the `<audio>` element, never Web Audio. The unlock above is about autoplay, not the switch. Check both switch positions in Task 8.
- IMPLEMENT: screen wake lock (Brian, 2026-12-12), so the screen does not dim and lock during a long turn. Hold it from `recording` through `sending`, `thinking` and `speaking`, and release it when the state goes back to `idle` or `error`. Do this in `setState`, in one place: `wantLock = state not in {idle, error}`; if `wantLock` and no lock is held, call `navigator.wakeLock.request('screen')` and keep the sentinel; if not `wantLock`, call `sentinel.release()` and drop it. Clear the sentinel in its `release` event, because iOS releases it by itself whenever the app is hidden.
- IMPLEMENT: on `visibilitychange` to visible, if `wantLock` is still true (a turn is still pending; Task 3's history check also starts then), request the lock again. Recording is discarded when the app is hidden (Task 4), so a return never resumes `recording`.
- IMPLEMENT: feature-check `'wakeLock' in navigator`, and catch a rejected `request()` (the page must be visible, and the browser may refuse it): log it to the console and go on with no lock. Never show an error for it.
- GOTCHA: the lock only keeps the screen on while the app is in front. It does not stop iOS from suspending the app when Brian switches away or presses the side button, so it lowers the chance of losing an answer but does not replace Task 3's history check (review P10).
- GOTCHA: in a home-screen app the lock only works from iOS 18.4 (WebKit bug 254545, fixed in Safari 18.4). Before that, `request()` can succeed and still not keep the screen on. Nothing to work around; Task 8 notes the iOS version.

**Validation:**
```bash
grep -q 'textContent' web/app.js && ! grep -nE 'innerHTML|outerHTML|insertAdjacentHTML|document\.write' web/*.js && echo "PASS: no HTML injection"
grep -q "wakeLock.request('screen')" web/app.js && grep -q 'visibilitychange' web/app.js && echo "PASS: wake lock held and re-requested"
```

---

### Task 6: History View

**ID:** `phase2-task6`
**Complexity:** S
**Blocked By:** [`phase2-task3`, `phase2-task5`]

**Files:**
- UPDATE: `web/app.js`, `web/index.html`, `web/style.css`

**Implementation Details:**
- IMPLEMENT: history lines are AG-UI events (Phase 1 Task 6, `internal/agui/events.go`). For `RUN_FINISHED`, read `timestamp`, `result.transcript`, `result.reply`, `result.audio`, `result.note`; list the last 50 history lines (`n=50`; reset lines count) for the picked repo (newest at the bottom, scrolled to the end), each with time, transcript, first two lines of the reply; tap to expand and replay `/audio/<result.audio>`. `result.audio` is `""` when Kokoro failed; hide the play control then. Show "Audio expired" when the `<audio>` element fires `error` on a replay (it cannot see the 404 itself; the file is deleted after 14 days).
- IMPLEMENT: `RUN_ERROR` lines keep their details in `metadata` (`metadata.runId`, `metadata.transcript`, `metadata.ms`); show `code` (the stage), `metadata.transcript` if any, and `message` in a muted red line.
- IMPLEMENT: after each turn, add it to the list without refetching. Replay uses the shared `<audio>` element from Task 5, and the list adds to the turn flow from Tasks 4 and 5, so this task follows Task 5.
- IMPLEMENT: skip event types the list does not know, and build every row with `textContent` (no `innerHTML`, as in Task 5).
- IMPLEMENT: a "New conversation" button for the picked repo (review P5). It calls `POST /api/repos/{id}/new-session`, which calls `turnlog.ResetSession` (already built) and returns `204`; unknown repo -> `404`; busy repo -> `409`, using the same per-repo `TryLock` as turns, held while the line is written; after `Stop` -> `503`. The next turn starts a fresh Claude session.
- IMPLEMENT: the history divider needs the reset line in `/api/history`. `turnlog.Recent` skips it today. Change `Recent` to also return `CUSTOM` events named `voice.sessionReset` for that repo (they count toward `n`), and update `TestSessionReset` in `internal/turnlog/turnlog_test.go`, which asserts they are left out. The PWA shows a "New conversation" divider for each.
- IMPLEMENT: ask "Start a new conversation for <repo>?" with `confirm()` first, since it can't be undone from the app.

**Files (added for the button):**
- UPDATE: `internal/server/server.go` -- `POST /api/repos/{id}/new-session`
- UPDATE: `internal/server/server_test.go` -- `TestNewSession`: 204 and a reset line; next turn has no `--resume` (the fake claude records its args in `FAKE_CLAUDE_ARGS_FILE`); unknown repo 404; busy repo 409; after `Stop` 503
- UPDATE: `internal/turnlog/turnlog.go`, `turnlog_test.go` -- `Recent` returns reset lines

**Validation:**
```bash
if command -v node >/dev/null; then node --check web/app.js && echo "PASS: syntax"; else echo "SKIP: syntax (no node)"; fi
go test ./internal/server/ -run NewSession -v 2>&1 | tail -3   # reset line written; next turn has no --resume
go test ./internal/turnlog/ -v 2>&1 | tail -3                   # Recent includes reset lines
```

---

### Task 7: Tailscale Serve on the Mini

**ID:** `phase2-task7`
**Complexity:** S
**Blocked By:** [`phase2-task1`]
**Needs Mac mini:** yes (and the Tailscale admin console)

**Description:**
Give the mini an HTTPS address inside the tailnet that proxies to `127.0.0.1:8080`, and let only Brian's Tailscale login in (review P4), because Claude can edit files.

**Files:**
- UPDATE: `internal/server/server.go` -- login check middleware wrapping the mux in `Handler`
- UPDATE: `internal/server/server_test.go` -- `TestLogin*`
- UPDATE: `scripts/phase1-timing.sh` -- send the login header (see GOTCHA)
- No config change: `allowed_logins` is already parsed into `Config.AllowedLogins` (Phase 1, empty = no check). Add a test in `internal/config/config_test.go` that a list loads.
- UPDATE: `internal/doctor/doctor.go`, `doctor_test.go` -- a `WARN` line kind that does not count as a failure; an `allowed_logins` check prints `WARN  allowed logins: empty, so any device on the tailnet can use the server` when the list has no non-blank entry and `PASS  allowed logins: <n> login(s)` otherwise (review P13). `TestAllowedLogins` checks both and that `Run` returns 0 for the WARN case
- UPDATE: `cmd/voiceserver/main.go` -- at `serve` startup, when the list is empty, log `allowed_logins is empty: every device on the tailnet can use this server` once

**Implementation Details:**
- IMPLEMENT: an empty `allowed_logins` still starts the server with no check (local use and the fake config need that), but `doctor` warns and `serve` logs it (review P13).
- IMPLEMENT: when `allowed_logins` is not empty, every request except `GET /healthz` must carry a `Tailscale-User-Login` header that is in the list; otherwise `403 {"error":"not allowed"}`. Tailscale Serve adds this header for requests from tailnet users. Set `allowed_logins` (and restart `voiceserver` so it loads) before running `tailscale serve`.
- IMPLEMENT: a missing or empty header is always refused, even if the list holds an empty string by mistake (otherwise `"allowed_logins": [""]` would let every request without the header in). Exempt `GET`/`HEAD` on the exact path `/healthz` only, not a prefix.
- IMPLEMENT: local `curl` on the mini sends the header by hand (`-H "Tailscale-User-Login: <login>"`). Serve proxies from `127.0.0.1`, so the server cannot tell Serve's requests from local ones by address; anything running on the mini as any user can set the header. That is accepted: the mini is Brian's own machine.
- IMPLEMENT: compare logins case-insensitively after trimming spaces; log a refused login once per login name, not per request.
- IMPLEMENT: the middleware only reads the request and calls the next handler; it does not wrap the `ResponseWriter`. Phase 3's SSE handler needs `http.Flusher` and `http.NewResponseController(w).SetWriteDeadline`, which a plain wrapper without `Unwrap` would hide. The same goes for the Task 1 `Cache-Control` wrapper.
- GOTCHA: `scripts/phase1-timing.sh` calls the API without the header. Once `allowed_logins` is set, it gets 403; add `-H "Tailscale-User-Login: $LOGIN"` to its curl calls when `LOGIN` is set (env var), as part of this task. The same goes for any other local `curl`, such as Phase 3's Level 3 streaming smoke test, and for a desktop browser on `localhost` (it cannot add the header; use the fake config, which has no `allowed_logins`).
- GOTCHA: Serve adds no identity headers for requests from tagged devices, so those get `403`. That is intended.
- GOTCHA: check that Serve replaces a client-sent `Tailscale-User-Login` header instead of passing it through (Tailscale's docs say it removes such headers). Test it from another tailnet device with a fake header, in the validation below.
- IMPLEMENT:
  ```bash
  # Admin console: turn on MagicDNS and HTTPS Certificates for the tailnet (one time)
  tailscale serve --bg http://127.0.0.1:8080     # the port in config "listen"
  tailscale serve status        # shows https://<mini-name>.<tailnet>.ts.net
  curl -s https://<mini-name>.<tailnet>.ts.net/healthz
  ```
- GOTCHA: use `serve`, never `funnel`. Funnel would put it on the public internet.
- GOTCHA: `--bg` keeps the config across reboots; check after a restart in Phase 3 Task 7.
- GOTCHA: the first HTTPS request can take a few seconds while the certificate is issued.
- GOTCHA: with the Tailscale Mac app, the `tailscale` command may not be on `PATH`. Turn on the CLI in the app's settings, or call `/Applications/Tailscale.app/Contents/MacOS/Tailscale`.

**Validation:**
```bash
tailscale serve status | grep -q '127.0.0.1:8080' && echo "PASS: serve configured"
tailscale serve status | grep -qi 'funnel on' && echo "FAIL: funnel is on" || echo "PASS: funnel off"
./voiceserver doctor 2>&1 | grep -q 'PASS  allowed logins' && echo "PASS: login list set"   # on the mini, after setting allowed_logins
go test ./internal/doctor/ -run AllowedLogins -v 2>&1 | tail -3   # WARN when empty, PASS when set
go test ./internal/server/ -run Login -v 2>&1 | tail -3   # missing header 403; empty header 403 (also with "" in the list); wrong login 403; allowed login 200, any case; healthz open
# Spoof check 1, from another device logged in as Brian (a laptop; not the mini): send a login that is NOT allowed.
curl -s -o /dev/null -w '%{http_code}\n' -H 'Tailscale-User-Login: someone@else' https://<mini-name>.<tailnet>.ts.net/api/repos
# expect 200: Serve replaced the made-up header with Brian's login. 403 means the client's header got through.
# Spoof check 2, only if there is a tagged device or a second tailnet user: send Brian's login from there.
curl -s -o /dev/null -w '%{http_code}\n' -H 'Tailscale-User-Login: <brian-login>' https://<mini-name>.<tailnet>.ts.net/api/repos
# expect 403: Serve dropped the header. 200 means anyone on the tailnet can pass as Brian.
```

---

### Task 8: Real-Device Test on the iPhone

**ID:** `phase2-task8`
**Complexity:** S
**Blocked By:** [`phase2-task5`, `phase2-task6`, `phase2-task7`]
**Needs iPhone:** yes

**Implementation Details:**
- IMPLEMENT: with Tailscale on, open the `ts.net` address in Safari, Share -> Add to Home Screen, open from the icon.
- IMPLEMENT: run the checklist below and write results to `docs/plan/benchmarks/phase2-device.md` (iOS version, which decides whether the wake lock works, what worked, any quirks, time from release to first sound for 5 turns).

**Validation (manual checklist):**
- Opens full screen from the home-screen icon (no Safari bar)
- First hold asks for the mic; note whether Safari asks again on each recording, and on each launch (the mic now closes after every recording, review P2)
- Time from press to the `recording` state, so we know how much speech the mic opening can cut off
- Hold, speak, release: transcript appears and is correct
- Reply audio plays with the silent switch on and off
- Reply audio comes from the loudspeaker at normal volume, not quietly from the earpiece (iOS can route output to the earpiece while a mic stream is open)
- Stop button stops audio
- Picking another repo shows that repo's history
- Two quick turns in a row: the second waits or shows "Still working"
- "New conversation": the divider shows, and the next answer does not remember the earlier turns
- A turn that takes over a minute (ask Claude to read several files) still comes back; then lock the screen with the side button during one: on return the app shows "Waiting for the answer" and then the answer (review P10)
- Status goes from "Sending…" to "Thinking…" once the upload is in (review P11)
- With the mini asleep or `voiceserver` stopped, the app opens from the icon within a few seconds and shows "Can't reach the mini" (review P14)
- Switching to another app while recording stops the recording with the message
- During a turn that takes longer than the phone's Auto-Lock time (Settings -> Display & Brightness), the screen stays on; once the reply has played and the app is idle, the screen dims and locks as usual
- Switch to another app during a long turn and come back: the screen stays on again for the rest of the turn
- With Tailscale off on the phone, the app shows a clear network error

---

## Validation Commands

### Level 1: Build and Syntax
```bash
go build ./... && go vet ./...
if command -v node >/dev/null; then for f in web/*.js; do node --check "$f" || echo "FAIL: $f"; done; else echo "SKIP: JS syntax (no node; check the browser console in Level 3)"; fi
if command -v node >/dev/null; then node tools/webtest/run.mjs; else echo "SKIP: app flows (no node)"; fi
```

### Level 2: Unit Tests
```bash
go test ./... 2>&1 | tail -10   # includes server tests for /, /api/info, new-session and the login check
```

### Level 3: Desktop Browser Smoke Test
```bash
echo "1. ./voiceserver serve (real config on the mini, or -config testdata/config.fake.json anywhere)"
echo "2. Open http://localhost:8080 (fake config: http://localhost:8089) in desktop Chrome or Safari (localhost counts as secure for the mic)."
echo "   Once allowed_logins is set in the real config, localhost gets 403 (no login header): use the fake config, or the ts.net address."
echo "3. Hold the button, speak, release; reply shows and plays (with the fake tools the reply is canned and the audio file is a placeholder that will not play)"
```

### Level 4: iPhone (Task 8 checklist)

---

## Phase Validation

- PWA installs on the iPhone home screen and opens full screen
- A full voice turn works from the phone over Tailscale HTTPS
- History shows per repo and survives app restarts
- Device results written to `docs/plan/benchmarks/phase2-device.md`

---

## Confidence Score

**Score: 8/10**

**What would make this 10/10?**
- Gap 1: iOS home-screen apps have changed mic and audio behaviour between releases. **Resolution: Task 8 records what this phone does; workarounds go in only if a real problem shows up.**

## Escalation Notes

- **If Safari asks for the mic on every recording** now that the mic closes each time (review P2), the next option is to keep it open and switch `navigator.audioSession.type` to `play-and-record` while recording and `playback` after. Decide from the Task 8 results.
- **If mic permission re-asks on every launch is annoying,** Brian can choose to use the page in a Safari tab instead of from the home screen; both work with the same server.
- **Access control:** the tailnet plus the `allowed_logins` check (Task 7, review P4). No separate password or token in the app.
