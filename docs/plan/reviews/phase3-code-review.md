# Phase 3 code review

**Reviewed:** 2026-12-12, commit c7a5899 (diff from cb993ea) on `claude/project-thread-8hik2r`. Three rounds in one agent, on Brian's "Code review when done". 16 findings fixed (round 1: 9, round 2: 6, round 3: 1), 3 judgment calls left open as C1-C3. Nothing here could be checked on the mini, in a browser or on the iPhone; the web fixes were checked with `tools/webtest` only.

Not repeated here, since the build report already raised them: P17's `?stream=0` may not reach the home-screen app's storage; a too-short tap mutes the running turn's audio; a spoken-only pre-tool line shows as text; a failed join keeps only the first clip; `launchd.sh install` refuses if doctor fails; `scripts/record-claude.sh` is an extra file.

**Status:** fixes are in the working tree, not committed. C1-C3 are open for Brian.

## Fixed

### Round 1

- `internal/server/events.go`: a `Last-Event-ID` or `?after=` of 9223372036854775807 overflowed `after+1` and panicked the handler (negative slice index). Ids of 2^30 or more are now ignored. Test: `TestStreamResumeAnd204`.
- `internal/server/server.go`: a stream turn that failed after spoken sentences were queued still sent every queued sentence to Kokoro before `RUN_ERROR`, although the app mutes on `RUN_ERROR` and Kokoro is shared by all repos. The queue now drops what has not started (`ttsQueue.drop`). Test: `TestStreamFailedTurnDropsQueuedSentences`.
- `cmd/voiceserver/main.go`: `Wait` and `Shutdown` shared one 30 s limit, so a slow `Wait` left `Shutdown` no time; the plist's `ExitTimeOut` 75 assumed 30 s each. Each now gets its own 30 s.
- `web/app.js`: back in front while the browser was already reconnecting by itself (`CONNECTING`), the app did not hold playback, so the missed clips of a turn that finished meanwhile all played (P16 says play nothing). It now holds in that case too. Web flow added.
- `web/app.js`: the P16 hold's 250 ms quiet timer started when the stream was reopened, so a reconnect slower than 250 ms ended the hold before the missed events arrived. The wait now starts at the stream's `open` event. Web flow added.
- `web/app.js`: every event re-armed the hold, so live text deltas could keep it held to the end of the turn and then mute it. The hold now ends at most 1.5 s after the first event (`REPLAY_MAX_MS`). Web flow added.
- `web/app.js`: a too-short tap, a discarded recording or a mic error during a stream turn left the cleared view blank until the next text delta. `settle` now redraws the turn's transcript and text. Web flow added.
- `web/app.js`: when the `clientId` catch-up found a stream turn's answer, it did not close the stream or end the clip queue: the state went to idle (and, at the start of the catch-up, to thinking) while a clip still played, a queued clip played after that, and blob URLs were left. Catch-up now ends a stream turn through `streamFinished`/`streamFailed`, with the old play rule (the joined file only if nothing played and the app was not away). Web flow added.
- `internal/server/events_test.go`: `TestStreamTurnEvents` checked the clip's position with a condition that could never fail. It now checks that clips sit inside the `tts` step, which ends just before `RUN_FINISHED`.

### Round 2

- `internal/agent/stream.go`: a `message_start` while blocks of the previous message were still open (a message cut without `message_stop`, such as an API retry) dropped them: no `TEXT_MESSAGE_END`/`TOOL_CALL_END` and their unflushed spoken text never spoken. `message_start` now closes open blocks first. Test: `TestStreamMessageStartClosesOpenBlocks`.
- `web/app.js`: a history Play tapped before the 202 arrived left the turn's first clip waiting when the history clip ended, until the next clip or the end of the turn. A freed player now also tries the stream turn's queue. Web flow added.
- `web/app.js`: the `away` flag was never cleared, so after a normal return a later catch-up muted clips still queued. It is cleared once the hold ends and the stream is live again. Web flow added.
- `internal/server/server.go`: the repo lock was released after the last event (stream) or after the response was written (sync), so a client that sent again at once could get 409, and `TestStreamAnswersAtOnceAndHoldsTheLock` could flake. The lock is now released right after the log line, before the last event or the response. Checks added to two tests.
- `web/app.js`: switching repo during a stream turn cleared the transcript, and the turn's text kept coming into the new repo's view with no "In <repo>." label (code review C5). The change handler now redraws the stream turn labelled. Web flow added.
- `deploy/launchd.sh`: `restart` before `install` failed inside `launchctl kickstart` with a bare launchctl error. It now says to run `install` first.

### Round 3

- `internal/server/events_test.go`: `TestStreamAudioTurnKeepsUploadForConvert` checked that `tmp/` was empty right after the last event, but the converted wav is removed when the turn's goroutine returns, just after that event. The test now waits up to 2 s instead of racing it.

## Open concerns (C1-C3)

- **C1 (medium): a dead stream that still reads as open after iOS resumes the app.** On return the app reopens only when the `EventSource` is `CLOSED` (and now holds when it is `CONNECTING`). If iOS hands back a socket that is gone but still `OPEN`, the app waits until the browser notices, which can be minutes; the server's `: ping` comments are invisible to page code, so the app cannot tell. Options: (a) on every return to the front with a stream turn pending, close the old `EventSource` and open a new one with `?after=<lastEventId>` (one extra request; ids drop duplicates and the hold covers the burst); (b) reopen only if no event arrived in the last N seconds; (c) keep as it is. **Suggested: (a).**
- **C2 (low): how the app knows the replay burst is over (P16).** It now uses timers: 250 ms with no event, at most 1.5 s after the first event. A very slow network could stretch a burst past 1.5 s, and then a turn that finished while away could still play its missed clips. Options: (a) keep the timers; (b) after writing the backlog on each connect, the server sends one `CUSTOM voice.caughtUp` event with no `id:` (not stored, not in the log), and the app holds until it arrives; (c) compare event timestamps with the phone's clock (mixes the phone's and the mini's clocks, which the Phase 2 code review's C2 removed). **Suggested: (b).**
- **C3 (low): a history Play tapped before the stream turn's 202.** As built (and after the round 2 fix) the reply's clips wait for the history clip and then play. A history Play after the 202 mutes the rest of the turn (plan Task 5), so the two cases differ. Options: (a) keep: the reply plays after the history clip; (b) mute the turn when its 202 arrives while a history clip plays, as a later history Play would. **Suggested: (b)**, for one rule.

## Checks after the fixes

After each round and at the end: `gofmt -l .` (empty), `go vet ./...`, `go test -count=1 -race ./...`, `node --check web/*.js`, `node tools/webtest/run.mjs` (31 flows: the 23 from the build plus 8 new, each new one failing on the code before its fix) and eslint on `web/*.js` all pass; `bash -n deploy/launchd.sh` passes. The new Go tests were each checked to fail without their fix, except the lock checks, which guard the order but cannot force the old race. `app.js` changed without a version bump: `v3` has not reached the phone yet; if it has, bump to `v4` in the six places before installing. Not run: the mini (launchd, Kokoro, real claude streams), Tailscale Serve, iOS Safari.
