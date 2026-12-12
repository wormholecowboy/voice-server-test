# Phase 2 plan review

2026-12-12 · two review rounds in one agent over `docs/plan/impl/phase2-impl.md`, against the Phase 1 code (`cmd/voiceserver`, `internal/*`, `testdata/`, `scripts/`), `../main.md`, `../impl/phase1-impl.md`, `../impl/phase3-impl.md` and `impl-review.md` (P1-P9 not reopened).

Checked by running: Go 1.22 `ServeMux` with `GET /` next to the Phase 1 routes (no conflicts; `/index.html` redirects to `/`; unknown paths 404), `mime.TypeByExtension(".webmanifest")` (empty, so the file server sends `text/plain`), and `node --check` on an ES module (passes on Node 22).

## Fixed

### Round 1

- Phase 1 as built: the 422 row listed `transcript`, which is empty (and left out) before whisper runs. Removed.
- Files to Create: `api.js` said "four endpoints"; there are more now. Reworded.
- Feature Metadata: added `tools/mkicon/` and `scripts/phase1-timing.sh` to the systems touched.
- Task 1: `Cache-Control: no-cache` keyed on `index.html` would miss it, since it is served at `/`. Now matches `/` and `/sw.js`.
- Task 1: `style.css` lacked `-webkit-user-select` (iOS needs the prefix) and `touch-action:none` (without it a small move scrolls and sends `pointercancel`, ending the recording). Added both.
- Task 2: "network-first for everything" meant the worker would hold the 15-minute `POST /api/turn`, `<audio>` range requests and Phase 3's `EventSource`. The worker now handles `GET` only and never calls `respondWith` for `/api/` or `/audio/`; GOTCHA says why.
- Task 2: Go has no MIME type for `.webmanifest`. Added `mime.AddExtensionType` and a header check in the validation.
- Task 3: the validation ran `-run Info` but no task wrote the test. Added `TestInfo` to Files and said to compute the timeout in one place.
- Task 3: no wording for the Task 7 403. Added.
- Task 3: a saved repo pick may no longer exist. Falls back to the first repo.
- Task 4: a release before `getUserMedia` resolves (the normal case on the first press, with the permission prompt) left an open mic. Now stops the tracks and goes back to idle.
- Task 4: `pointerup` and `lostpointercapture` both fire on release. Stop runs once.
- Task 5: the audio unlock ran on the first press (`pointerdown`), which is not a user gesture on touch screens. Moved to `pointerup`.
- Task 5: no handling when `play()` rejects or the audio fails (the fake audio always does), so the UI could stay in `speaking`. Added "(audio failed)" and back to idle.
- Task 5: the injection check (`! grep 'innerHTML *= *reply'`) proved little. Now bans `innerHTML`, `outerHTML`, `insertAdjacentHTML` and `document.write` in `web/*.js`.
- Task 6: Blocked By lacked Task 5 (shared `<audio>`, the turn flow it appends to). Added; also skip unknown event types and use `textContent`.
- Task 7: `scripts/phase1-timing.sh` was changed in a GOTCHA but missing from Files. Added.
- Task 7: `"allowed_logins": [""]` would let in every request without the header. A missing or empty header is now always refused; only the exact `/healthz` path is open; restart after setting the list.
- Task 7 and Level 3: local `curl` (Phase 3's smoke test too) and a desktop browser on `localhost` get 403 once the list is set. Noted.
- Task 7: the spoof check sent a not-allowed login from a non-Brian device, which gives 403 whether or not Serve strips the header. Rewritten as two checks with clear expected results.
- Task 8: no check for "New conversation". Added.

### Round 2

- Task 4 (round 1 edit): "the permission prompt takes the touch" was stated as fact. Softened to "can take".
- Task 5 (round 1 edit): the `pointerup` unlock missed that the first press may end in `pointercancel`. Now retried on each `pointerup` until it works.
- Task 5: the silent-switch GOTCHA was wrong (the switch mutes Web Audio, not `<audio>`; the unlock is about autoplay). Rewritten.
- Task 5 and Task 3: added pointers to P11 and P10.
- Task 6: "Audio expired if the file 404s": an `<audio>` element cannot see the status. Now keyed on its `error` event.
- Task 6: "last 50 turns" with reset lines counting toward `n`. Now "50 history lines".
- Task 6: `TestNewSession` lacked the 503-after-`Stop` case. Added.
- Task 7: Phase 3's SSE handler needs `http.Flusher` and `ResponseController`. The login and `Cache-Control` middleware must not wrap the `ResponseWriter`. Added.
- Phase 1 as built: `n` above 500 is capped, not refused. Stated.
- Task 8: added a long turn (over a minute) and a screen lock mid-turn.
- Status line: links this review.

## Added after the review

- 2026-12-12, on Brian's ask: screen wake lock in Task 5. It is held from `recording` until the app is back to `idle` or `error`, and requested again on `visibilitychange` to visible while a turn is pending. It works in a home-screen app from iOS 18.4 (Safari 18.4 release notes, WebKit bug 254545). It goes with P10's history check and does not replace it, since iOS still suspends a hidden app. Task 8 gained two checks.

## Resolved concerns

All five resolved 2026-12-12 on Brian's "Take all five" (the suggested option for each). Written into `../impl/phase2-impl.md`.

- **P10 (medium):** took (a). Task 3: after a network error or timeout once the upload is in, or a return to the app with a turn pending, check `/api/history` every 5 s until a line newer than the press shows up, up to `turnTimeoutMs`. Task 8 checks it with a screen lock mid-turn.
- **P11 (low):** took (a). Task 3: `sendTurn` uses `XMLHttpRequest`; `upload.onload` moves the UI to `thinking`; `xhr.timeout` replaces the `AbortController`. Task 5 and Task 8 updated.
- **P12 (low):** took (a). Every `node --check` runs only when `node` is on `PATH` and prints SKIP otherwise.
- **P13 (low):** took (a). Task 7: `doctor` gets a WARN line kind and warns on an empty list; `serve` logs a warning at startup.
- **P14 (low):** took (a). Task 2: shell fetches fall back to the cached copy after 3 s and refresh the cache in the background. Task 8 checks it with the mini off.

## Concerns as raised


- **P10 (medium):** a long turn can lose its answer on the phone. The POST waits minutes with no bytes; iOS may drop it, or the phone locks and the app is suspended. The plan reloads history once, but a turn still running is not there yet and the repo answers 409 until it ends, with nothing telling Brian when. Options: (a) after a network error, a timeout or a return to the app (`visibilitychange` to visible) with a turn pending, poll `/api/history` every 5 s until a line newer than the press appears (up to `turnTimeoutMs`); (b) leave it and let Brian pull history by hand; (c) bring Phase 3's turn registry (`?stream=1`, events by `runId`) forward. **Suggested: (a)**, small and client-only; Phase 3 replaces it.
- **P11 (low):** `fetch` gives no "upload finished" signal, so `sending` -> `thinking` "after upload completes" cannot be done as written. Options: (a) use `XMLHttpRequest` for `sendTurn` only (`upload.onload` -> `thinking`, `xhr.timeout` in place of `AbortController`); (b) drop `sending` and show "Thinking…" from release; (c) keep `fetch` and switch after a fixed delay. **Suggested: (a)**: once the upload is in, the turn runs to the end even if the phone drops, so "Sent" is useful to know (with P10).
- **P12 (low):** the `node --check` validations need Node, and `scripts/setup-mac.sh` does not install it ("no npm" does not mean Node is there). Options: (a) skip the check when `node` is missing (`command -v node >/dev/null && …`) and rely on the browser console; (b) list Node as a dev-only tool (`brew install node`); (c) drop the syntax checks. **Suggested: (a).**
- **P13 (low):** with `allowed_logins` empty there is no check, so forgetting it after `tailscale serve` lets every tailnet device drive edits. Options: (a) `doctor` prints WARN and `serve` logs a warning at startup when the list is empty; (b) `serve` refuses to start with an empty list unless a flag says so; (c) leave it to the Task 7 steps. **Suggested: (a).**
- **P14 (low):** network-first in the service worker waits for the network before falling back to the cache. With Tailscale on but the mini off or asleep, the connect can hang for a long time and the app shows a blank screen instead of "Can't reach the mini". Options: (a) give the shell fetch a short timeout (about 3 s), then serve the cached shell; (b) cache-first for the shell with a background refresh (stale-while-revalidate, which needs care with `CACHE_VERSION`); (c) leave it. **Suggested: (a).**
