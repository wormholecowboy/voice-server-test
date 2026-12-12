# Phase 3 plan review

2026-12-12 · a match pass and two review rounds in one agent over `docs/plan/impl/phase3-impl.md`.

Read: the whole Phase 3 plan; the code as built (`cmd/voiceserver`, `internal/{agent,agui,audio,config,doctor,run,server,stage,stt,tts,turnlog}`, `web/` (`app.js`, `api.js`, `sw.js`, `index.html`, `embed.go`, `embed_test.go`), `tools/webtest/`, `testdata/` (fake tools, `config.fake.json`), `scripts/setup-mac.sh`, `scripts/phase1-timing.sh`, `tts/kokoro_server.py`); `../main.md`, `../impl/phase1-impl.md`, `../impl/phase2-impl.md`, `impl-review.md`, `phase2-review.md`, `phase1-code-review.md`, `phase2-code-review.md`, the benchmark templates and `.mem/long.md`. Brian's decisions (small.en, Kokoro, no local LLM, no LiveKit, AG-UI shapes without the SDK, P1-P14, C1-C10, `acceptEdits`) were not reopened.

Checked against: Claude Code headless docs (code.claude.com/docs/en/headless, "Stream responses", subagent messages, `api_retry`, `system/init`, SIGTERM, `--permission-prompts`), the Agent SDK streaming page (code.claude.com/docs/en/agent-sdk/streaming-output: message flow, cut-off streams), the AG-UI events reference (docs.ag-ui.com/sdk/js/core/events) and the whisper.cpp server README.

Checked by running:
- `go test ./...` and `node tools/webtest/run.mjs` on the code as it is (all pass; 10 web flows).
- A throwaway Go program in `/tmp`: an SSE handler behind `httputil.ReverseProxy` (what Tailscale Serve uses). Events arrived through the proxy as they were written (400 ms apart). With `WriteTimeout` 1 s and no `SetWriteDeadline`, the stream broke after 3 events (`i/o timeout`); with the deadline pushed forward before each write it ran to the end. `ReadTimeout` 1 s did not cancel a long `GET` stream.

## Match pass (plan brought in line with the code)

37 changes. The plan was written before Phases 1 and 2 were built; these were wrong or missing names, shapes and behaviour:

- Status line added; Feature Metadata lists the real packages touched (`run`, `agui`, `doctor`, `cmd/voiceserver`, `web/*`, `tools/webtest`, `testdata/bin/claude`) and drops `internal/tts/kokoro.go` (the sidecar already serializes requests). The benchmarks are noted as not run yet; Task 6 needs the mini too.
- New section "Phase 1 and 2 as built": routes, `sameSite(loginCheck(...))` order and what each lets through (a `GET` SSE passes `sameSite`, POSTs need same-origin, local `curl` needs the login header), `handleTurn` checks and the 409 body, `runTurn` stages and the two log line shapes (`TurnResult`, `ErrorMetadata`), how `agent.Ask` calls claude (prompt on stdin, `--permission-prompts none`, `LastJSONLine`, the session retry, SIGINT with a 10 s `WaitDelay`), `run.Cmd` buffering all of stdout, `TurnBudget`/`writeTimeout` (920 s / 950 s) and `/api/info`, shutdown with `Stop`, `Prepare` and `CleanOldAudio`, `turnlog.Recent` with reset lines, the `agui.Event` fields that do not exist yet, `tts.Sidecar`, `DisallowUnknownFields` in config, doctor's WARN and `MinClaudeVersion`, the PWA's states, `pending`/`prev`, catch-up by `clientId`, wake lock, silent-WAV unlock, `playing`/`syncStop`/`clipEnded`, `sw.js` never handling `/api/` and `/audio/`, the `?v=` version rule checked by `web/embed_test.go`, `tools/webtest`, and the fake claude.
- File tree: `run.go`, `claude.go`, `agui/events.go`, `cmd/voiceserver/main.go`, web files and `tools/webtest` added; the separate `testdata/bin/claude-stream` fake became a stream mode of the existing `testdata/bin/claude` (server tests use one `cfg.Tools.Claude`); hand-made `testdata/claude-stream-*.jsonl`.
- External docs: the Agent SDK streaming page and AG-UI added.
- Patterns: the fallback uses `tts.SpeechText`; the event example uses real ids (`t_…_m0`), step names from the `ms` keys (with `loudness`), the real `RUN_FINISHED` result fields and the real `RUN_ERROR` shape with `metadata`; `usage` is one object in the code, a list in AG-UI.
- Task 3: blocked by Tasks 1 and 2 (it uses both); a new `run.Stream` since `run.Cmd` cannot stream; `SystemPrompt` in `claude.go` is the one replaced; `StreamArgs` keeps every Phase 1 flag and stdin; the `agui` constants and fields to add; `AskStream` signature with `runID`, `emit` and `speak`; result parsing with `Ask`'s error rules in place of `LastJSONLine`; the session retry kept.
- Task 4: the check order and statuses as built (400/413/404/409/503); the events route registered on the mux (the static handler 404s unknown `/api/` paths) behind the login check; TTS through `s.tts.Speak(s.turns, tts.SpeechText(...))`; the sync path keeps `agent.Ask` and returns the display text so the Phase 2 PWA never shows tags; `TurnResult`/`Timings` names; `WriteTimeout` is 950 s; turns run on `s.turns`.
- Task 5: uses the real functions (`sendTurn` XHR option, `showTranscript`, `renderReply`, `addLocalRow`, `finishTurn`, `turnFailed`, `playAudio`); the error fallback is the existing `startCatchUp` by `clientId`, not "fetch history once"; the `v3` bump in all six places; the fake-page test extended; validation runs `tools/webtest` and `go test ./web/`.
- Task 6: blocked by the Phase 1 timings; config files listed (unknown keys are refused); `stt.Clean` reused.
- Task 7: `Prepare` already empties `tmp/` and deletes old audio at startup, so only a 24 h ticker is new; `ProgramArguments` order; why `WorkingDirectory` matters; README points to `setup-mac.sh`, `doctor -live`, `phase2-device.md` and the `LOGIN` env var; `serve --bg` checked after reboot.
- Levels: `gofmt` check that works, the Node checks skip without Node (P12) and run `tools/webtest`, the smoke test uses `--form-string` and the login header.

## Fixed

### Round 1

1. Patterns: new block on what `stream-json` prints, from the docs: the complete `assistant` message for a block arrives before that block's `content_block_stop` (so text must come from deltas only, or it doubles); `stream_event` deltas are never from subagents, but subagent `assistant`/`user` messages are, with a non-null `parent_tool_use_id`; a cut stream ends with `message_stop` but may lack `content_block_stop` for a tool call; a non-streaming fallback sends whole blocks with no deltas; several `result` lines are possible; claude can stay open after its result for background work (P20); SIGTERM records no result.
2. Dependencies and Task 3: Claude Code 2.1.290 or later (cut streams always end with `message_stop` from then); `doctor.MinClaudeVersion` moves from 2.1.259.
3. SSE frames carry `id: <n>`, so a reconnect can resume with `Last-Event-ID`.
4. `TOOL_CALL_ARGS` capped at 2 KB per call (a `Write` streams the whole file as arguments).
5. No CORS header on the stream: another site can open it but not read it.
6. Task 1: one spoken block per message and only at its start, so a literal `<spoken>` later in an answer (this repo's own code) is shown, not spoken; hold back a partial tag; an unclosed block closes at `Close`; `Split` = `Write` + `Close`; tests at every split point.
7. Task 2: an API (`Write`/`Flush`); line breaks end sentences; a trailing `.` waits for the next chunk; a `.` before a non-space never ends a sentence (decimals, file names, versions, hosts); `Flush` emits a short tail; whole-text and byte-by-byte must agree.
8. Task 3: `run.Stream` uses `bufio.Reader`, not a 1 MB `Scanner`: a `Read` or `Write` of a large file is one stdout line over 1 MB, which would stop the reader.
9. Task 3: `onLine`/`emit` never block, since a full stdout pipe stalls claude.
10. Task 3: skip subagent lines, `thinking` and other block types; track blocks by `index`; close open messages and tool calls at `message_stop`; `tool_result` content can be a list.
11. Task 3: a block with no deltas is sent from its `assistant` copy; otherwise the copy is ignored.
12. Task 3: `Reply` comes from `speech.Split(result)`, the fallback is decided inside `AskStream`.
13. Task 3: the session retry only if nothing was emitted yet.
14. Task 3: the `usage` mismatch raised as P15, with the trap that a changed field type makes old log lines unreadable and loses the session.
15. Task 4: only `?stream=1` streams; the answer is `202 {"runId"}`; the handler makes the id.
16. Task 4: one `runTurn` with an `emit` for both modes, so the stream's last event and the log line are one event.
17. Task 4: the handler `defer`s the upload's removal and the unlock; on the stream path the goroutine must own both, or the upload is deleted before ffmpeg reads it.
18. Task 4: a `WaitGroup` and `Server.Wait`; `main.go` waits for stream turns after `Stop`, because `Shutdown` only waits for HTTP handlers.
19. Task 4: registry details (`publish` never waits on subscribers; a duplicate `runId` gets a new one).
20. Task 4: the events endpoint: id pattern, 404 for unknown or expired, `Last-Event-ID` and `?after=` (a new `EventSource` cannot set the header), 204 after the end (stops browser reconnects), `retry:`, when it returns.
21. Task 4: event order, step events, the silent-memo case.
22. Task 4: the TTS queue drains before `RUN_FINISHED`; a failed segment stops the rest of that turn's audio with a note; `ms.tts` overlaps `ms.claude`.
23. Task 4: history replay needs one file per turn; raised as P18.
24. Task 4: `firstAudio` is absent on the sync path.
25. Task 4: the Serve and `WriteTimeout` gotchas now say what was checked (see above) and that the deadline is pushed before every write, pings included.
26. Task 4: validation lists the new cases and runs with `-race`.
27. Task 5: `openEvents(runId, after)` in `api.js`; the turn's new fields.
28. Task 5: render text at most once per animation frame; tool status refined at `TOOL_CALL_END`.
29. Task 5: close the `EventSource` on the last event, or the browser reconnects when the server ends the stream.
30. Task 5: fetch each segment into a `Blob` when it is announced, so clips do not wait on the network; still one `<audio>` element, never Web Audio (silent switch), the unlock reused.
31. Task 5: state goes `speaking` -> `thinking` (not `idle`) when the queue runs dry mid-turn; `clipEnded` changes; the wake lock follows.
32. Task 5: Stop, every `pointerdown` and a history Play mute the rest of the turn's audio.
33. Task 5: a second send keeps `prev`'s stream open, so a 409 lands back on a live stream.
34. Task 5: `EventSource` hides the HTTP status: `CONNECTING` is the browser retrying, `CLOSED` falls back to the `clientId` catch-up.
35. Task 5: on return to the app, reopen with `?after=`; what to play of missed segments raised as P16; a way back to Phase 2 mode raised as P17.
36. Task 5: the fake `EventSource`, `/audio/` fetch and object URLs in the harness, and the new flows.
37. Task 6: `tools.whisper_server` as an absolute path, supervision, `file`/`response_format` on `/inference` (from the README), a doctor check, and always `--port` (`whisper-server` defaults to 8080, the same as `voiceserver`).
38. Task 7: plist keys spelled out: absolute paths (launchd does not expand `~`), `ProcessType Interactive` (agents get CPU and I/O limits otherwise), `ExitTimeOut` above the 20 s default, `KeepAlive` and its 10 s throttle, `PATH` with `~/.local/bin` (Claude Code's installer) and `HOME`.
39. Task 7: install by filling a template with `sed`; `kickstart -k` after a rebuild.
40. Task 7: never empty `tmp/` while running.
41. Task 7: doctor WARN for a bare tool name (the example config's `claude` stays bare if `setup-mac.sh` did not find it).
42. Task 7: the log file is never rotated (a few lines per turn); start after a power failure; crash, SIGTERM and reboot checks.
43. Task 8: Kokoro's per-sentence time from the sidecar's log line, segment gaps, the pre-tool cue, Stop mid-answer, a screen lock mid-turn, the iOS version.
44. Level 2 runs `-race`; Level 3 has a fake-tools variant that runs anywhere.
45. Confidence: gaps for the unrun stream shapes and for iOS suspension.

### Round 2

1. Patterns and Task 3: the fallback rule was "no spoken audio at all", so a turn whose only spoken line was a pre-tool cue ("Let me check the files.") would never speak its answer. The fallback now applies whenever the last message has no spoken block.
2. Task 3: no task said where the sentence splitter sits. Spoken output goes through one `Splitter` per message, flushed when the block closes and when the message ends.
3. Task 4: `runTurn` did not say how it picks `Ask` or `AskStream`; `in.stream` does, and the sync `emit` does nothing.
4. Task 4: the 202 could reach the phone before the turn was in the registry, so a fast `GET` got 404 and the app fell back to polling. Register first, then answer.
5. Task 4: a browser reconnecting a stream opened with `?after=5` sends both `?after=5` and `Last-Event-ID: 12`; the larger wins.
6. Task 4: 204 only once the turn has ended; before that the handler waits for new events.
7. Task 4: the stream event and the log line share one `timestamp`.
8. Task 4: the clip size question (one clip per sentence or batched) raised as P19.
9. Task 4: joining segment WAVs (P18 a) would fail in every test, since the fake sidecar writes `RIFF-fake-tts`; the fake must write a real header, and a failed join must not fail the turn.
10. Task 5: a lost 202 has no `runId`; it is the Phase 2 lost-turn case, handled by the `clientId` catch-up.
11. Task 7: `ExitTimeOut` 60 was too short for `Wait` (30 s) plus `Shutdown` (30 s); now 75. The SIGTERM check notes that `KeepAlive` starts it again.
12. Patterns: "SIGINT still prints a result" is not in the docs; softened. "`--verbose` is needed" is from memory, not the docs; reworded.
13. Level 3: the `jq` step read `data: {...}` lines, which are not JSON; now strips the prefix with `sed`.
14. Phase Validation: a screen lock mid-turn loses nothing. Escalation: what to try first if segment gaps are distracting, and that a long silence after a pre-tool cue is expected.
15. File tree: `internal/doctor`, `internal/config`/`internal/stt` (Task 6 only) and `fake_tts.sh` (P18) added.
16. Status line: links this review.

## Resolved questions (P15-P20)

All six resolved 2026-12-12 on Brian's "Take all six": the suggested option for each, written into `../impl/phase3-impl.md` (Tasks 3, 4 and 5, with tests in their Validation blocks).

- **P15 (medium): `usage` in `RUN_FINISHED`.** AG-UI's `RunFinished.usage` is a list of `TokenUsage`; the code (`agui.Event.Usage`) writes one object, in the log since Phase 1, and Phase 3 sends the same event over SSE. Changing the field type naively makes every old log line fail to unmarshal; `turnlog.read` skips such lines, so history and `LastSession` (and `--resume`) would lose them. Options: (a) make `Usage` a `[]TokenUsage` with a custom `UnmarshalJSON` that also accepts the old single object, plus a test that a Phase 1 line still loads; (b) keep the object in both the log and the stream (one documented difference from AG-UI); (c) a list on the stream only, the object in the log. **Suggested: (a)**, small, and it makes the shapes match Brian's AG-UI decision. **Decided: (a).**
- **P16 (medium): what the app plays after it comes back to a stream turn.** iOS suspends a home-screen app when the screen locks; on return the app reconnects with `?after=` and gets the events it missed, including `voice.audio` segments. Options: (a) if the turn is still running, play the missed segments not yet played, in order, then go on live; if it has finished, show the reply and play nothing (the history row's Play has it); (b) always play everything missed, even long after; (c) never play missed audio, only new segments. **Suggested: (a).** **Decided: (a).**
- **P17 (low): a way back to the Phase 2 (non-stream) mode in the app.** If streaming misbehaves on the phone (Serve, iOS, `EventSource`), Brian has no switch without a rebuild. Options: (a) stream by default; opening the app once with `?stream=0` stores "off" in `localStorage` (`?stream=1` turns it back on); (b) always stream; (c) a visible toggle in the UI. **Suggested: (a)**, a few lines, no UI. **Decided: (a).**
- **P18 (medium): one audio file for a stream turn's history row.** History rows and the Phase 2 code play `/audio/<result.audio>`, one file, but a stream turn makes one file per segment. Options: (a) at the end of the turn, join the segment WAVs (same format: Kokoro writes 24 kHz mono 16-bit) into `audio/<runId>.wav` in Go with the standard library, set `result.audio` to it, and delete the segment files when the turn leaves the registry (10 minutes) so audio is not stored twice; (b) synthesize the whole spoken text again after the turn (simple, but Kokoro is busy for seconds and the voice may differ); (c) `result.audio` = the first segment only. **Suggested: (a)**; the fake sidecar must then write a valid WAV. **Decided: (a).**
- **P19 (low): one clip per sentence, or batched while Kokoro is busy.** Many short clips mean more gaps on iOS. Options: (a) one clip per sentence as written; (b) the first sentence alone, then each later clip takes every sentence that is complete when Kokoro becomes free (no sentence waits for a sentence that has not arrived, so P1 holds; a sentence can wait for its batch-mate's synthesis, while the clip before it is still playing). **Suggested: (b)**, then check gaps in Task 8. **Decided: (b).**
- **P20 (low): background work after Claude's answer.** `claude -p` can stay open after its `result` line while background subagents or commands it started finish, up to 10 minutes by default. Until it exits, the turn holds the repo's lock, the app stays in "Still working", and `RUN_FINISHED` waits. With `acceptEdits` most background commands are refused, so this should be rare. Options: (a) end the turn when the process exits, as Phase 1 does (the answer's text and audio still stream at once); (b) end the turn at the first main-thread `result` line and send claude SIGINT; (c) (a), plus set `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS` to about 60000 in claude's environment. **Suggested: (a)**; revisit if the logs show long tails. **Decided: (a).**

## Not verified

- The stream-json shapes were checked against the docs only. No real `claude` here; Task 3 says to record real streams on the mini.
- Whether a SIGINT-ended `claude -p` run prints a `result` line, and whether `-p` with `stream-json` still refuses to run without `--verbose` (both from memory, not the docs).
- Tailscale Serve itself: only Go's `httputil.ReverseProxy`, which Serve is built on, was tested for SSE flushing.
- iOS Safari: `EventSource` behaviour when a home-screen app is suspended and resumed, playing many short `blob:` clips in a row on one `<audio>` element, and the gaps between them. No browser or iPhone here; Task 8 covers them.
- Kokoro's time per sentence on the M1 (Phase 1 timings have not been run).
- `launchd` defaults quoted from the man page and Apple's docs from memory: `ExitTimeOut` 20 s, `ThrottleInterval` 10 s, the resource limits without `ProcessType`, and whether a `gui/<uid>` agent gets `HOME` set (the plist sets it anyway).
- Whether Homebrew's `whisper-cpp` installs `whisper-server`; Task 6 says to check.
