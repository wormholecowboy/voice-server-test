# Phase 2 Implementation Plan: iPhone PWA and Tailscale Serve

**PRD Reference:** `../main.md`
**Status:** Ready for Implementation (after Phase 1)

## Overview

Put a home-screen app on the iPhone that talks to the Phase 1 server. The Go server serves the PWA itself (embedded files), and Tailscale Serve puts the mini on HTTPS inside the tailnet so Safari allows the mic.

The critical path is: **tap the home-screen icon -> pick a repo -> hold the talk button -> MediaRecorder records MP4/AAC -> release -> upload to POST /api/turn -> show transcript and reply -> play reply audio -> history updates**.

Still whole-reply-at-once. Streaming comes in Phase 3.

## Feature Metadata

**Feature Type:** New Capability (Frontend + Network)
**Complexity:** Medium
**Primary Systems Affected:** `web/` (new), `internal/server/` (update), `cmd/voiceserver/` (update)
**Dependencies:**
- Phase 1 complete: `POST /api/turn`, `GET /api/repos`, `GET /api/history`, `GET /audio/{name}`
- Tailscale on the mini and the iPhone, same tailnet, MagicDNS and HTTPS certificates turned on in the tailnet admin console
- iPhone Safari (iOS 17 or later assumed)
- No JS framework, no bundler, no npm. Plain HTML, CSS and ES modules

**Needs Mac mini:** Task 7 (Tailscale Serve). **Needs iPhone:** Task 8 (real-device test). Tasks 1 to 6 can be built anywhere and checked in a desktop browser against `localhost`.

---

## Context References

### Mandatory Reading (MUST read before implementing)

- `../main.md` -- pipeline steps 1, 2 and 7; the "app must stay open while recording" constraint
- `phase1-impl.md` -- endpoint shapes, error shape `{"error","stage"}`, 409 busy rule
- `../benchmarks/phase1.md` -- real stage timings, to set the "thinking" state wording

### Files to Create

```
voice-server-test/
├── web/
│   ├── embed.go                 # //go:embed of the static files
│   ├── index.html
│   ├── style.css
│   ├── app.js                   # state machine, recording, upload, playback
│   ├── api.js                   # fetch wrappers for the four endpoints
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
- CREATE: `web/embed.go` -- `//go:embed index.html style.css` for now. Go refuses to build when an embed pattern matches no file, so each later task adds its own files to this line (Task 2: `manifest.webmanifest sw.js icons/*`; Task 3: `app.js api.js`)
- UPDATE: `internal/server/server.go` -- `GET /` serves the embedded FS; `sw.js` sent with `Cache-Control: no-cache`
- CREATE: `web/index.html` -- repo picker, big talk button, status line, reply area, history list, stop-audio button; `<link rel="manifest">`, `<link rel="apple-touch-icon" href="icons/icon-180.png">`, `<meta name="apple-mobile-web-app-capable" content="yes">`, viewport with `viewport-fit=cover`
- CREATE: `web/style.css` -- large touch targets (talk button at least 120 px), dark theme, `env(safe-area-inset-*)` padding, `user-select:none` and `-webkit-touch-callout:none` on the talk button

**Validation:**
```bash
go build -o voiceserver ./cmd/voiceserver
./voiceserver serve -config testdata/config.fake.json & PID=$!
until curl -sf localhost:8080/healthz >/dev/null; do sleep 1; done
curl -s localhost:8080/ | grep -q 'apple-touch-icon' && echo "PASS: index served"
kill $PID   # the sw.js Cache-Control check is in Task 2, once sw.js exists
```

---

### Task 2: Manifest, Service Worker and Icons

**ID:** `phase2-task2`
**Complexity:** S
**Blocked By:** [`phase2-task1`]

**Files:**
- CREATE: `web/manifest.webmanifest` -- `name` "Voice to Repos", `short_name` "Repos", `display` "standalone", `start_url` "/", dark `background_color`/`theme_color`, icons 192 and 512
- CREATE: `web/sw.js` -- cache the shell files on install; network-first for everything; never cache `/api/` or `/audio/`
- CREATE: `tools/mkicon/main.go` -- draws a simple mic glyph on a solid background with `image/draw`, writes the three PNGs
- UPDATE: `web/embed.go` -- add `manifest.webmanifest sw.js icons/*` to the embed line

**Implementation Details:**
- GOTCHA: iOS uses `apple-touch-icon`, not the manifest icons, for the home screen.
- GOTCHA: bump a `CACHE_VERSION` constant in `sw.js` on every change, or the phone keeps the old shell.

**Validation:**
```bash
go run ./tools/mkicon && file web/icons/icon-180.png | grep -q '180 x 180' && echo "PASS: icon"
python3 -c "import json;json.load(open('web/manifest.webmanifest'))" && echo "PASS: manifest JSON"
go build -o voiceserver ./cmd/voiceserver
./voiceserver serve -config testdata/config.fake.json & PID=$!
until curl -sf localhost:8080/healthz >/dev/null; do sleep 1; done
curl -sI localhost:8080/sw.js | grep -qi 'no-cache' && echo "PASS: sw not cached"
kill $PID
```

---

### Task 3: API Client and Repo Picker

**ID:** `phase2-task3`
**Complexity:** S
**Blocked By:** [`phase2-task1`, `phase2-task2`]

**Files:**
- CREATE: `web/api.js` -- `getRepos()`, `sendTurn(repo, blob, mimeType)`, `getHistory(repo, n)`; each throws `Error` with `stage` from the server body
- CREATE: `web/app.js` -- the state machine from Patterns; register `sw.js`; load repos on start; remember the last pick in `localStorage`; reload history when the pick changes
- UPDATE: `web/embed.go` -- add `app.js api.js` to the embed line

**Implementation Details:**
- IMPLEMENT: `sendTurn` posts `FormData` with `repo` and `audio` (file name `turn.m4a` or `turn.webm` by type) and a client timeout via `AbortController` a little longer than the server's `WriteTimeout` (default `claude.timeout_seconds + 60` = 360 s). The PWA cannot read config, so set it as a constant in `api.js` (for example 390 s) and keep it in step with config.
- IMPLEMENT: on 409, show "Still working on the last one" and stay idle.

**Validation:**
```bash
node --check web/api.js && node --check web/app.js && echo "PASS: syntax"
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
- IMPLEMENT: `pointerdown` -> new `MediaRecorder(stream, {mimeType})`, `start()`, `setState('recording')`, show elapsed seconds; `pointerup`/`pointercancel`/`lostpointercapture` -> `stop()` (with pointer capture on, `pointerleave` does not fire until release); on `stop`, build the `Blob` and send.
- IMPLEMENT: ignore recordings shorter than 0.4 s ("Hold to talk").
- IMPLEMENT: cap recordings at 120 s; stop and send automatically.
- IMPLEMENT: `setPointerCapture` on the button so a small finger slide does not end the recording.
- IMPLEMENT: on `visibilitychange` to hidden while recording, stop and discard, and show "Recording stops if the app is closed".
- GOTCHA: iOS Safari needs `getUserMedia` from a user gesture; the first press does that.
- GOTCHA: some iOS versions ask for mic permission again on each launch of a home-screen app. Note what this phone does in Task 8; nothing to fix in code.
- GOTCHA: call `preventDefault()` on `touchstart` of the button so iOS does not start a text selection or zoom.

**Validation:**
```bash
node --check web/app.js && echo "PASS: syntax"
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
- IMPLEMENT: states: `sending` ("Sending…"), `thinking` ("Thinking in <repo>…", after upload completes), `speaking` (audio plays), back to `idle` on `ended`.
- IMPLEMENT: show the transcript ("You: …") above the reply so a misheard word is visible at once.
- IMPLEMENT: render the reply as plain text with code blocks kept (`<pre>`), no HTML from the server (`textContent` only).
- IMPLEMENT: one shared `<audio>` element. On the first press of the talk button, call `audio.play()` on a silent data URL and pause it, so later plays are allowed without a new gesture.
- IMPLEMENT: a Stop button that pauses audio and returns to `idle`.
- GOTCHA: iOS mutes audio when the ring/silent switch is on unless the page plays through a media element that started from a gesture; the unlock above covers this. Check in Task 8.

**Validation:**
```bash
grep -q 'textContent' web/app.js && ! grep -q 'innerHTML *= *reply' web/app.js && echo "PASS: no HTML injection"
```

---

### Task 6: History View

**ID:** `phase2-task6`
**Complexity:** S
**Blocked By:** [`phase2-task3`]

**Files:**
- UPDATE: `web/app.js`, `web/index.html`, `web/style.css`

**Implementation Details:**
- IMPLEMENT: history lines are AG-UI events (Phase 1 Task 6). For `RUN_FINISHED`, read `timestamp`, `result.transcript`, `result.reply`, `result.audio`; list the last 50 turns for the picked repo (newest at the bottom, scrolled to the end), each with time, transcript, first two lines of the reply; tap to expand and replay its audio.
- IMPLEMENT: `RUN_ERROR` lines show `code` (the stage) and `message` in a muted red line.
- IMPLEMENT: after each turn, add it to the list without refetching.
- IMPLEMENT: a "New conversation" button for the picked repo (review P5). It calls `POST /api/repos/{id}/new-session`, which appends the `voice.sessionReset` line (Phase 1 Task 6) and returns `204`; busy repo -> `409`. The history list shows a divider at that point, and the next turn starts a fresh Claude session.
- IMPLEMENT: ask "Start a new conversation for <repo>?" with `confirm()` first, since it can't be undone from the app.

**Files (added for the button):**
- UPDATE: `internal/server/server.go` -- `POST /api/repos/{id}/new-session`

**Validation:**
```bash
node --check web/app.js && echo "PASS: syntax"
go test ./internal/server/ -run NewSession -v 2>&1 | tail -3   # reset line written; next turn has no --resume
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
- UPDATE: `internal/server/server.go` -- login check middleware
- UPDATE: `internal/config/config.go` -- `allowed_logins` (list of Tailscale login names, for example `brian@example.com`)

**Implementation Details:**
- IMPLEMENT: when `allowed_logins` is not empty, every request except `GET /healthz` must carry a `Tailscale-User-Login` header that is in the list; otherwise `403 {"error":"not allowed"}`. Tailscale Serve adds this header for requests from tailnet users. Set `allowed_logins` before running `tailscale serve`.
- IMPLEMENT: local `curl` on the mini sends the header by hand (`-H "Tailscale-User-Login: <login>"`); local access is trusted anyway.
- GOTCHA: Serve adds no identity headers for requests from tagged devices, so those get `403`. That is intended.
- GOTCHA: check that Serve replaces a client-sent `Tailscale-User-Login` header instead of passing it through (Tailscale's docs say it removes such headers). Test it from another tailnet device with a fake header, in the validation below.
- IMPLEMENT:
  ```bash
  # Admin console: turn on MagicDNS and HTTPS Certificates for the tailnet (one time)
  tailscale serve --bg http://127.0.0.1:8080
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
go test ./internal/server/ -run Login -v 2>&1 | tail -3   # missing header 403; wrong login 403; allowed login 200; healthz open
# From another tailnet device (not the mini), with a made-up header:
curl -s -o /dev/null -w '%{http_code}\n' -H 'Tailscale-User-Login: someone@else' https://<mini-name>.<tailnet>.ts.net/api/repos
# expect 200 only if that device is logged in as Brian (Serve replaced the header); otherwise 403
```

---

### Task 8: Real-Device Test on the iPhone

**ID:** `phase2-task8`
**Complexity:** S
**Blocked By:** [`phase2-task5`, `phase2-task6`, `phase2-task7`]
**Needs iPhone:** yes

**Implementation Details:**
- IMPLEMENT: with Tailscale on, open the `ts.net` address in Safari, Share -> Add to Home Screen, open from the icon.
- IMPLEMENT: run the checklist below and write results to `docs/plan/benchmarks/phase2-device.md` (iOS version, what worked, any quirks, time from release to first sound for 5 turns).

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
- Switching to another app while recording stops the recording with the message
- With Tailscale off on the phone, the app shows a clear network error

---

## Validation Commands

### Level 1: Build and Syntax
```bash
go build ./... && go vet ./...
for f in web/*.js; do node --check "$f" || echo "FAIL: $f"; done
```

### Level 2: Unit Tests
```bash
go test ./... 2>&1 | tail -10   # includes server test that / serves index.html
```

### Level 3: Desktop Browser Smoke Test
```bash
echo "1. ./voiceserver serve (real config on the mini, or fake config anywhere)"
echo "2. Open http://localhost:8080 in desktop Chrome or Safari (localhost counts as secure for the mic)"
echo "3. Hold the button, speak, release; reply shows and plays"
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
