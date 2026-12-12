# Phase 2 code review

**Reviewed:** 2026-12-12, commit ef3b2b3 (diff from a04700d). Three rounds in one agent, on Brian's "Run 3 code reviews". 16 findings: 3 fixed, 13 merged into C1-C10 below. None of the findings could be checked in a browser here.

## Fixed

- `web/sw.js`: a fast 5xx (Tailscale Serve's 502 when `voiceserver` is stopped) won the race against the 3 s timer and was shown as the page. Shell requests now treat a 5xx like no network and show the saved copy.
- `web/app.js` `playAudio`: when one clip replaced another before it started, the old `play()` rejection marked the new clip as failed and dropped the app to idle. The rejection now counts only for its own clip.
- `web/app.js` talk button: release and press again while the mic was still opening left the first mic stream open. A press counter now closes a mic that opens for an older press.

## Open concerns

- **C1 (high):** cross-site requests. Any web page open in Safari on the phone can send a plain form POST to `/api/turn` (repo + text) or `/new-session`; Serve adds Brian's login, so the turn runs and Claude can edit files. Options: (a) for non-GET/HEAD requests, refuse when `Sec-Fetch-Site` is present and not `same-origin`/`none`, or when `Origin` is present and does not match the host (curl sends neither, so scripts keep working); (b) require a custom header that the app and scripts send; (c) accept it. **Suggested: (a).**
- **C2 (medium):** catch-up matches the answer by time, which mixes the phone's and the mini's clocks, misses the answer if history reloads mid-wait, and can take another turn's line when a 409/503 after upload writes none. Options: (a) the app sends a `clientId` form field, the server writes it into the RUN_FINISHED/RUN_ERROR line, and catch-up matches on it; (b) keep the time match and save the cutoff in the turn at send time. **Suggested: (a).**
- **C3 (medium):** any press of the talk button during a turn drops the turn being waited on, so a short tap or a 409 loses the first reply's display and playback. Options: (a) disable the button while sending or thinking; (b) replace the waited-on turn only when a new recording is actually sent, and keep the old one if that send gets 409. **Suggested: (b).**
- **C4 (medium):** tapping Play on a history row during a turn switches to speaking, then idle; "Thinking…" disappears and the wake lock drops mid-turn. Options: (a) disable history Play while a turn is pending; (b) play without changing the turn's state. **Suggested: (b).**
- **C5 (medium):** switching repo while a turn is pending shows and plays repo A's answer in repo B's view. Options: (a) skip the display and leave it to A's history; (b) show it labelled with A's repo name. **Suggested: (b).**
- **C6 (low):** a history load still in flight when a turn's row is added replaces the list, so the new row disappears until the next reload. Options: (a) re-append rows added meanwhile; (b) reload after each turn; (c) ignore a history response that started before the last added row. **Suggested: (c).**
- **C7 (low):** a 403 at launch shows raw JSON in place of the saved app, so "This Tailscale login is not allowed" never shows. Options: (a) fall back to the saved app on any non-ok answer; (b) on 5xx and 403 only. **Suggested: (b).**
- **C8 (low):** the catch-all `GET /` answers `GET /api/turn` with a 404 (was 405) and lists folders (`/icons/`). Options: (a) serve the static files on exact paths only; (b) keep `GET /` but refuse paths under `/api/` and `/audio/` and folder paths other than `/`. **Suggested: (b).**
- **C9 (low):** after an update, a slow network can mix a fresh `app.js` with a cached `api.js`, and the app may not start until the next launch. Options: (a) cache-first per `CACHE_VERSION`; (b) version query strings on the module imports and `SHELL`; (c) accept it. **Suggested: (b).**
- **C10 (low):** the set of refused logins kept for the log never shrinks; a local process can grow it. Options: (a) cap it, then stop logging new ones; (b) rate-limit the log line. **Suggested: (a).**
