# Phase 2 code review

**Reviewed:** 2026-12-12, commit ef3b2b3 (diff from a04700d). Three rounds in one agent, on Brian's "Run 3 code reviews". 16 findings: 3 fixed, 13 merged into C1-C10 below. None of the findings could be checked in a browser here.

**Status:** all resolved. C1-C10 fixed with the suggested option on Brian's "Take all ten" (2026-12-12). Nothing is open.

## Fixed

- `web/sw.js`: a fast 5xx (Tailscale Serve's 502 when `voiceserver` is stopped) won the race against the 3 s timer and was shown as the page. Shell requests now treat a 5xx like no network and show the saved copy.
- `web/app.js` `playAudio`: when one clip replaced another before it started, the old `play()` rejection marked the new clip as failed and dropped the app to idle. The rejection now counts only for its own clip.
- `web/app.js` talk button: release and press again while the mic was still opening left the first mic stream open. A press counter now closes a mic that opens for an older press.

## Resolved concerns (C1-C10)

Each was fixed with its suggested option on "Take all ten". What was done is under each item's **Done:** line.

- **C1 (high):** cross-site requests. Any web page open in Safari on the phone can send a plain form POST to `/api/turn` (repo + text) or `/new-session`; Serve adds Brian's login, so the turn runs and Claude can edit files. Options: (a) for non-GET/HEAD requests, refuse when `Sec-Fetch-Site` is present and not `same-origin`/`none`, or when `Origin` is present and does not match the host (curl sends neither, so scripts keep working); (b) require a custom header that the app and scripts send; (c) accept it. **Suggested: (a).**
  **Done:** `sameSite` middleware in `internal/server/web.go` refuses any non-GET/HEAD request with 403 when `Sec-Fetch-Site` is present and not `same-origin`/`none`, or when `Origin` is present and its host is not the request's `Host` or `X-Forwarded-Host` (`null` counts as cross-site). curl sends neither header, so scripts work. Test: `TestCrossSiteRefused`. Task 7 step 8 checks it through Serve.
- **C2 (medium):** catch-up matches the answer by time, which mixes the phone's and the mini's clocks, misses the answer if history reloads mid-wait, and can take another turn's line when a 409/503 after upload writes none. Options: (a) the app sends a `clientId` form field, the server writes it into the RUN_FINISHED/RUN_ERROR line, and catch-up matches on it; (b) keep the time match and save the cutoff in the turn at send time. **Suggested: (a).**
  **Done:** The app sends a `clientId` form field (a random UUID); the server checks it (1-64 letters, digits, `-`, `_`) and writes it into the RUN_FINISHED `result` and RUN_ERROR `metadata`. Catch-up now matches on it, with no time cutoff. Test: `TestClientIDLogged`, plus the fake-page test.
- **C3 (medium):** any press of the talk button during a turn drops the turn being waited on, so a short tap or a 409 loses the first reply's display and playback. Options: (a) disable the button while sending or thinking; (b) replace the waited-on turn only when a new recording is actually sent, and keep the old one if that send gets 409. **Suggested: (b).**
  **Done:** A press no longer drops the turn being waited on. It is replaced only when a new recording is sent; if that send gets 409, the app goes back to waiting on the first turn (and restarts its catch-up if its request was lost). A short tap, a discarded recording or a mic error goes back to "Thinking…". An answer that lands while recording goes to history and does not play.
- **C4 (medium):** tapping Play on a history row during a turn switches to speaking, then idle; "Thinking…" disappears and the wake lock drops mid-turn. Options: (a) disable history Play while a turn is pending; (b) play without changing the turn's state. **Suggested: (b).**
  **Done:** A history clip played during a turn keeps the turn's state and wake lock; the Stop button follows the clip, not the state.
- **C5 (medium):** switching repo while a turn is pending shows and plays repo A's answer in repo B's view. Options: (a) skip the display and leave it to A's history; (b) show it labelled with A's repo name. **Suggested: (b).**
  **Done:** An answer from a repo other than the one picked now shows as "In <repo>. You: …".
- **C6 (low):** a history load still in flight when a turn's row is added replaces the list, so the new row disappears until the next reload. Options: (a) re-append rows added meanwhile; (b) reload after each turn; (c) ignore a history response that started before the last added row. **Suggested: (c).**
  **Done:** A history load that started before a row was added by the app is thrown away and loaded again.
- **C7 (low):** a 403 at launch shows raw JSON in place of the saved app, so "This Tailscale login is not allowed" never shows. Options: (a) fall back to the saved app on any non-ok answer; (b) on 5xx and 403 only. **Suggested: (b).**
  **Done:** `sw.js` shows the saved app on a 403 as well as a 5xx, so the app's own "This Tailscale login is not allowed" shows.
- **C8 (low):** the catch-all `GET /` answers `GET /api/turn` with a 404 (was 405) and lists folders (`/icons/`). Options: (a) serve the static files on exact paths only; (b) keep `GET /` but refuse paths under `/api/` and `/audio/` and folder paths other than `/`. **Suggested: (b).**
  **Done:** The file server answers paths under `/api/` and `/audio/`, and folder paths other than `/`, with a JSON 404. Test: `TestStaticRefusesAPIAndFolders`.
- **C9 (low):** after an update, a slow network can mix a fresh `app.js` with a cached `api.js`, and the app may not start until the next launch. Options: (a) cache-first per `CACHE_VERSION`; (b) version query strings on the module imports and `SHELL`; (c) accept it. **Suggested: (b).**
  **Done:** `style.css`, `app.js` and `api.js` load with `?v=2`; `SHELL` uses the same URLs; `CACHE_VERSION` is `v2`; the cache key keeps the query. A Go test (`web/embed_test.go`) fails if the versions differ.
- **C10 (low):** the set of refused logins kept for the log never shrinks; a local process can grow it. Options: (a) cap it, then stop logging new ones; (b) rate-limit the log line. **Suggested: (a).**
  **Done:** The refused-login set is capped at 100; logins after that are not logged. Test: `TestRefusedLoginLogCapped`.


## Checks after the fixes

`go test -race ./...`, `go vet`, `gofmt`, `node --check` and eslint on `web/*.js` pass. `node tools/webtest/run.mjs` drives `web/app.js` against a fake page (10 flows: a plain turn, C2, C3, C4, C5, C6). The service worker was checked in node with fake caches (versioned keys, 403 and 502 fallback). A curl run against the fake config passed (static 404s, cross-site 403, clientId in history). Nothing has run in a real browser.
