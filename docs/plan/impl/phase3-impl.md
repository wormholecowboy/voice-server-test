# Phase 3 Implementation Plan: Spoken Replies, Streaming and Daily Use

**PRD Reference:** `../main.md`
**Status:** Built 2026-12-12 and tested with fake tools only: Tasks 1 to 5 in full, Task 7's files and code (`deploy/` plist template and `deploy/launchd.sh`, the daily audio cleanup, the doctor tool-path WARN, `README.md`). Task 6 (warm whisper) not built, as planned: only if Task 8 shows it is needed. Brian's: Task 7's install and reboot check on the mini and Task 8 on the iPhone, with the steps and result tables in `../benchmarks/phase3-device.md` (which also records a real claude stream to check the parser). Plan matched 2026-12-12 to the Phase 1 and Phase 2 code as built, then reviewed twice the same day: `../reviews/phase3-review.md`. P15-P20 resolved 2026-12-12 on Brian's "Take all six" (suggested options), written into the tasks below.

## Overview

Make replies sound natural and start quickly, then make the server run on its own. Three changes:

1. **Spoken block:** Claude starts each reply with a short spoken version in `<spoken>…</spoken>`, then the full answer. Only the spoken part goes to Kokoro; the full answer shows on screen.
2. **Streaming:** the server reads `claude -p --output-format stream-json`, cuts the spoken block into sentences as they arrive, and makes audio for the first sentence while the rest is still coming. The PWA gets events over Server-Sent Events (SSE) and plays audio segments in order.
3. **Daily use:** launchd keeps the server running after reboots and crashes; old audio is cleaned up while it runs; a README covers setup.

The critical path is: **`POST /api/turn?stream=1` returns `{"runId"}` once the upload is in -> PWA opens `GET /api/turns/{runId}/events` -> `RUN_STARTED` -> `STEP_*` -> `CUSTOM voice.transcript` -> `TEXT_MESSAGE_*` deltas (and `TOOL_CALL_*` while Claude uses tools) -> each finished spoken sentence -> Kokoro segment -> `CUSTOM voice.audio` -> PWA queues and plays -> `RUN_FINISHED` with the turn's result**.

## Feature Metadata

**Feature Type:** Enhancement (Latency + Voice Quality) and Operations
**Complexity:** Large
**Primary Systems Affected:** `internal/run/` (streaming runner), `internal/agent/`, `internal/agui/`, `internal/server/`, `internal/doctor/`, `cmd/voiceserver/`, `web/app.js`, `web/api.js`, `web/sw.js`, `web/index.html`, `tools/webtest/`, `testdata/bin/claude`, new `internal/speech/`, new `deploy/`, new `README.md`
**Dependencies:**
- Phases 1 and 2 built (they are; see "Phase 1 and 2 as built" below)
- Phase 1 timings in `../benchmarks/phase1.md` and Phase 2 device notes in `../benchmarks/phase2-device.md`. Neither has been run yet; Task 6 waits on the first
- Claude Code `--output-format stream-json --verbose --include-partial-messages`, version 2.1.290 or later (a cut stream always ends with `message_stop` from then on); `doctor`'s `MinClaudeVersion` moves from 2.1.259 to 2.1.290 in Task 3
- Go standard library `http.Flusher` and `http.NewResponseController` for SSE; browser `EventSource`

**Needs Mac mini:** Tasks 6 (only if needed), 7 and 8. **Needs iPhone:** Task 8.

**Change from the plan in `../main.md`:** step 6 said the server returns text and an audio URL together. Starting TTS on the first sentence (also in `../main.md`) needs a stream instead, so Phase 3 adds SSE. The synchronous response stays the default for `POST /api/turn`; streaming is turned on with `?stream=1` (decided 2026-12-11, review P9), so `curl` scripts (`scripts/phase1-timing.sh`) and the Phase 2 PWA keep working until Task 5 switches the PWA over.

---

## Context References

### Mandatory Reading (MUST read before implementing)

- `../main.md` -- constraints: shorten long answers for speech; TTS on the first sentence
- `phase1-impl.md` -- agent wrapper, sidecar, log line format
- `phase2-impl.md` -- PWA state machine, single `<audio>` element, catch-up by `clientId`, wake lock
- `internal/server/server.go`, `internal/server/web.go` -- `Handler`, `handleTurn`, `runTurn`, `TurnBudget`, `writeTimeout`, `Stop`, the middleware
- `internal/agent/claude.go`, `internal/run/run.go` -- how claude is called today
- `internal/agui/events.go` -- the event struct the stream and the log share
- `web/app.js`, `web/api.js`, `tools/webtest/` -- the app and its fake-page test
- `../benchmarks/phase1.md` -- which stage is slowest decides whether Task 6 is needed

### Phase 1 and 2 as built (what Phase 3 changes)

**Routes** (`Server.Handler`, `internal/server/server.go`): `GET /` (static app), `GET /api/info`, `POST /api/repos/{id}/new-session`, `GET /healthz`, `GET /api/repos`, `POST /api/turn`, `GET /api/history`, `GET /audio/{name}`. The mux is wrapped as `sameSite(loginCheck(s.cfg.AllowedLogins, mux))` (`internal/server/web.go`):
- `sameSite` refuses only non-GET/HEAD requests whose `Sec-Fetch-Site` is not `same-origin`/`none`, or whose `Origin` does not match `Host` or `X-Forwarded-Host` (403 `{"error":"cross-site request refused"}`). A `GET` SSE endpoint passes it; `POST /api/turn?stream=1` from the app is same-origin and passes; `curl` sends neither header and passes.
- `loginCheck` (when `allowed_logins` has a non-blank entry) needs a `Tailscale-User-Login` header in the list on every request except `GET`/`HEAD /healthz`; otherwise 403 `{"error":"not allowed"}`. Local `curl` must add `-H "Tailscale-User-Login: <login>"`.
- Neither middleware wraps the `ResponseWriter`, so handlers keep `http.Flusher` and `http.NewResponseController`.
- The static handler answers unmatched paths under `/api/` and `/audio/` with a JSON 404, so a new `/api/...` route must be registered on the mux.

**`handleTurn`:** wraps the body in `http.MaxBytesReader`; `readTurnForm` streams the multipart form (`repo`, `text`, `clientId`, `audio` saved to `tmp/upload-*`) and the handler `defer`s `os.Remove(in.audioPath)`. Errors: 400 (not multipart, no repo, no audio or text, both, bad `clientId`), 413 (too large), 404 unknown repo, then `s.locks[repo.ID].TryLock()` or 409 `{"error":"still working on the last message for this repo","stage":""}`, then 503 if `Stop` has run. Then `runTurn(s.turns, repo, in)` runs synchronously and the lock is released by a `defer` when the handler returns. `POST /api/repos/{id}/new-session` takes the same lock (409 while a turn runs).

**`runTurn`:** `turnlog.NewTurnID()` gives `t_<UTC yyyymmddThhmmss>_<4 hex>`. Stages: `audio.ToWav16k` (convert), `audio.MaxVolumeDB` + `CheckLoudness` (loudness), `stt.Transcribe` (stt; `stage.ErrNoSpeech` gives `NoSpeechReply` with note `no speech`), `turnlog.LastSession` + `agent.Ask` with `cfg.EffectiveClaude(repo)` (claude), `s.tts.Speak(ctx, tts.SpeechText(res.Reply), audio/<runId>.wav)` (tts; a failure keeps the turn, `audioUrl` `""`, note `no audio: …`). Exactly one `turnlog.Append` per turn:
- `RUN_FINISHED` with `threadId`, `runId`, `usage` (one `TokenUsage` object) and `result` = `TurnResult{sessionId, transcript, reply, audio, ms, sessionCostUsd, note, maxVolumeDb?, clientId?}`
- `RUN_ERROR` with `message`, `code` (the stage) and `metadata` = `ErrorMetadata{threadId, runId, transcript, ms, maxVolumeDb?, clientId?}` (AG-UI's `RUN_ERROR` has no `threadId`/`runId` of its own)
- `ms` is `agui.Timings{convert, loudness, stt, claude, tts, total}`; stages that did not run are absent.
- When `Stop` cancels `s.turns`, the error becomes `server shutting down (…)`, the status 503, and the line is still written.

**`agent.Ask`** (`internal/agent/claude.go`): `Args(o)` is `-p --output-format json --permission-prompts none [--resume S] [--permission-mode M] [--allowedTools T] --append-system-prompt SystemPrompt`; the prompt goes on **stdin**, never as an argument (code review C1). It runs `run.Cmd` with `Timeout` = `claude.timeout_seconds` and `WaitDelay` = `agent.WaitDelay` (10 s): on timeout or cancel, claude gets SIGINT, then SIGKILL after 10 s. `LastJSONLine` picks the last `{…}` line. `is_error` or a non-`success` subtype is an error `claude: <result>`; a session that cannot be resumed (`sessionGone`) is retried once without `--resume` and gets note `new session`. `SystemPrompt` is a constant whose comment says Phase 3 replaces it.

**`run.Cmd`** buffers all of stdout and returns it when the tool exits. There is no line-by-line runner yet.

**Timeouts:** `TurnBudget(timeout_seconds)` = 2 x `audio.ConvertTimeout` (30 s) + `stt.Timeout` (60 s) + 2 x (claude timeout + 10 s) + 2 x `tts.DefaultRequestTimeout` (60 s) + `tts.DefaultReadyTimeout` (60 s) = 920 s at the default 300 s. `writeTimeout()` = that + 30 s = 950 s, used for the server's `WriteTimeout` and for `/api/info` `turnTimeoutMs`. `HTTPServer` also sets `ReadHeaderTimeout` 10 s, `ReadTimeout` 2 min, `IdleTimeout` 2 min.

**Shutdown:** `cmd/voiceserver/main.go` on SIGINT/SIGTERM calls `srv.Stop()` (cancels every turn's context, so claude gets SIGINT and each turn logs `RUN_ERROR`), then `hs.Shutdown` with a 30 s limit, which waits only for running HTTP handlers.

**Files:** `server.Prepare(dataDir)` runs once at startup: creates `logs/`, `audio/`, `tmp/`, empties `tmp/`, and deletes `audio/*.wav` older than `AudioMaxAge` (14 days) with `CleanOldAudio`. `/audio/{name}` accepts `^t_[0-9A-Za-z_]+\.wav$` (so `t_…_0.wav` segment names fit) and sends `Cache-Control: private, max-age=86400`.

**`turnlog`:** one file per repo, `logs/<repo>.jsonl`. `Recent` returns `RUN_FINISHED`, `RUN_ERROR` and this repo's `voice.sessionReset` lines, newest first. `read` skips any line that does not unmarshal into `agui.Event`, so changing a field's JSON type would make old lines disappear (and `LastSession` would lose the session).

**`agui.Event`:** one flat struct. Constants exist for `RUN_STARTED`, `RUN_FINISHED`, `RUN_ERROR`, `TEXT_MESSAGE_START/CONTENT/END`, `TOOL_CALL_START/ARGS/END`, `CUSTOM`, and the custom name `voice.sessionReset`. There is no `STEP_STARTED`/`STEP_FINISHED`, no `TOOL_CALL_RESULT`, and no `stepName` or `content` field. `Delta` has `omitempty`. `Usage` is one object, while AG-UI's `RunFinished.usage` is a list.

**`tts.Sidecar`:** one Kokoro process; `Speak(ctx, text, outPath) (seconds, error)` holds a mutex, so one synthesis at a time across all repos; a crash restarts it once. `tts.SpeechText` turns Markdown into speakable text and caps it at `MaxSpeechChars` (1200).

**`config`:** decoded with `DisallowUnknownFields`, so a new key needs a field in `raw`, a line in `config.example.json` and a test (`TestExampleConfigLoads` loads the example).

**`doctor`:** PASS/WARN/FAIL lines; `MinClaudeVersion` is `2.1.259` (the first with `--permission-prompts none`); WARN does not count as a failure (used for empty `allowed_logins`).

**PWA (`web/app.js`):**
- States `idle`, `recording`, `sending`, `thinking`, `speaking`, `error`, all through `setState`, which also calls `syncWakeLock` (lock held in every state but `idle` and `error`).
- `pending` is the turn being waited on: `{repo, clientId, pressedAt, uploaded, done, lost, prev}`. `sendRecording` keeps an unfinished earlier turn as `prev`; a 409 on the new send goes back to it (code review C3). `finishTurn` returns whether the turn may show its answer (it is `pending` and `micBusy()` is false; otherwise the answer goes to history only).
- `sendTurn` (`web/api.js`) uses `XMLHttpRequest`: `upload.onload` calls `onUploaded` (`sending` -> `thinking`), the form carries `clientId`, `timeoutMs` = `turnTimeoutMs` + 30 s.
- Catch-up (review P10, code review C2): after a network error once uploaded, or on `visibilitychange` to visible with a turn pending, `startCatchUp` polls `getHistory(repo, 10)` every 5 s for a line whose `result.clientId` or `metadata.clientId` matches, until `turnTimeoutMs` after `pressedAt`.
- Playback: one `<audio id="player">`; `unlockAudio` plays a silent WAV data URL on the first `pointerup`; `playAudio(url, {kind: 'reply'|'history', label?})` sets `playing`; `ended`/`error` -> `clipEnded` (back to `idle` only from `speaking`); `stopAudio` on the Stop button and on every `pointerdown`; `syncStop` shows Stop while a clip plays (code review C4).
- Rows are built with `createElement`/`textContent`; no HTML from the server is parsed.

**`web/sw.js`:** handles `GET` only and never calls `respondWith` for `/api/`, `/audio/` or `/healthz`, so `EventSource` and audio go straight to the network. Version rule (code review C9): `CACHE_VERSION` (`'v2'`), the `?v=2` entries in `SHELL`, the `?v=2` on `style.css` and `app.js` in `index.html`, and the `./api.js?v=2` import in `app.js` move together; `web/embed_test.go` (`TestVersionsMatch`) fails if they differ. A new JS module would also need `web/embed.go`, `SHELL`, a versioned import and a line in the test.

**`tools/webtest/`:** `harness.mjs` fakes the DOM, `MediaRecorder`, `XMLHttpRequest` and `fetch` (`/api/info`, `/api/repos`, `/api/history`, new-session); `run.mjs` drives `web/app.js` through 10 flows. It has no `EventSource`.

**`testdata/bin/claude`:** a shell fake driven by `FAKE_CLAUDE_*` env vars (`MODE`, `SLEEP`, `ARGS_FILE`, `RESULT`, `SESSION`, `HOOK_LINE`, `VERSION`); it reads stdin and prints one `json` result line. It knows nothing about `stream-json`. Server tests point `cfg.Tools.Claude` at it.

### Files to Create or Update

```
voice-server-test/
├── internal/
│   ├── speech/
│   │   ├── spoken.go            # <spoken> block extraction from a stream
│   │   ├── sentences.go         # sentence splitter for streaming text
│   │   └── *_test.go
│   ├── run/run.go               # UPDATE: line-by-line runner (Stream)
│   ├── agent/
│   │   ├── claude.go            # UPDATE: SystemPrompt = spoken contract; shared args
│   │   └── stream.go            # stream-json reader (AskStream) + stream_test.go
│   ├── agui/events.go           # UPDATE: STEP_*, TOOL_CALL_RESULT, stepName, content, voice.* names, result fields
│   └── server/
│       ├── server.go            # UPDATE: ?stream=1, runTurn shared by both modes
│       └── events.go            # turn registry + SSE handler + events_test.go
├── internal/doctor/doctor.go     # UPDATE: MinClaudeVersion 2.1.290; WARN on bare tool paths
├── internal/config/, internal/stt/   # UPDATE only if Task 6 is done
├── cmd/voiceserver/main.go      # UPDATE: wait for async turns on shutdown; daily cleanup
├── testdata/
│   ├── bin/claude               # UPDATE: stream-json mode
│   ├── bin/fake_tts.sh          # UPDATE (P18): write a valid 24 kHz mono 16-bit WAV
│   └── claude-stream-*.jsonl    # hand-made streams (recorded ones later, on the mini)
├── web/app.js, api.js, sw.js, index.html   # UPDATE (version v3)
├── tools/webtest/harness.mjs, run.mjs      # UPDATE: fake EventSource, stream flows
├── deploy/
│   └── com.wormholecowboy.voiceserver.plist
└── README.md                    # setup on the mini, phone install, daily use
```

### External Documentation (SHOULD read)

- [Claude Code headless: stream responses](https://code.claude.com/docs/en/headless#stream-responses) -- `stream_event` with `event.delta.type == "text_delta"`, the `result` message, `system/init`, `system/api_retry`
- [Agent SDK: stream responses in real time](https://code.claude.com/docs/en/agent-sdk/streaming-output) -- the order of events and complete messages
- [AG-UI events](https://docs.ag-ui.com/sdk/js/core/events)
- [MDN Server-sent events](https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events/Using_server-sent_events)
- [launchd.plist man page](https://www.manpagez.com/man/5/launchd.plist/) -- `KeepAlive`, `EnvironmentVariables`, `StandardErrorPath`

---

## Patterns to Follow

**Spoken block contract (appended system prompt; becomes `agent.SystemPrompt`):**
```
You are being spoken to by voice from a phone. The prompt is a speech transcript and may
contain misheard words; if a file name or command is unclear, ask.
Start every reply with <spoken>…</spoken>: one to three short sentences that a person would
say out loud, under 60 words, no code, no file paths spelled character by character, no lists.
After </spoken>, give the full answer as normal. If the full answer is short, it may repeat
the spoken text.
Before you use tools, you may say one short line in <spoken>…</spoken> about what you are
about to do (for example "Let me check the config files."). Never put anything else you
would not want read aloud in a spoken block.
```

**Speak spoken sentences as soon as they arrive (decided 2026-12-11, review P1).** Every `<spoken>` sentence in any assistant text message goes to TTS the moment it is complete, including a short line before a tool call. That line plays as a progress cue ("Let me check the files"), and the final answer's spoken block plays after it. Nothing waits for the end of the reply.

**Fallback when the final answer has no spoken block:** speak the first two sentences of `tts.SpeechText(reply)` (the Phase 1 cleanup) once Claude has finished. This also covers a turn whose only spoken line was a pre-tool cue ("Let me check the files."), so the answer itself is never left unspoken. Log `result.spokenFallback: true` so it shows in the JSONL.

**What `claude -p --output-format stream-json --verbose --include-partial-messages` prints** (checked 2026-12-12 against the headless and Agent SDK streaming docs; not run against a real claude here):
- One JSON object per line. Always pass `--verbose`: the docs always pair it with `stream-json`, and Claude Code has refused `stream-json` with `-p` without it; `--include-partial-messages` adds the `stream_event` lines. Other lines: `system` (`subtype` `init` first, with `session_id`; also `api_retry` and permission denials), complete `assistant` and `user` messages, and `result`. Ignore any type not listed here.
- `{"type":"stream_event","event":{…},"parent_tool_use_id":null,"session_id":"…"}` wraps a raw API streaming event. Per API message: `message_start`; then per content block `content_block_start` (`index`, `content_block.type` `text`, `tool_use` with `id` and `name`, or `thinking`), `content_block_delta` (`index`, `delta.type` `text_delta` with `text`, `input_json_delta` with `partial_json`, or `thinking_delta`), `content_block_stop` (`index`); then `message_delta` and `message_stop`. Blocks are matched by `index`, which restarts at 0 in each API message.
- The complete `assistant` message for a block arrives **before** that block's `content_block_stop`, with the same text the deltas carried. Take text from the deltas only; use the `assistant` block's text only for a block that got no deltas at all (a fallback to a non-streaming request sends whole blocks).
- `parent_tool_use_id` on `stream_event` is always null: subagent deltas are not forwarded. Subagent `assistant` and `user` messages do come through, with a non-null `parent_tool_use_id`; skip them, so a subagent's tool calls never show as Brian's turn.
- A cut stream (interrupt, dropped connection) still ends the message with `message_stop` (Claude Code 2.1.290 or later), but `content_block_stop` can be missing for an open `tool_use` block. Close every open text message and tool call at `message_stop`.
- Tool results come in the next `user` message as `tool_result` blocks (`tool_use_id`, `content` as a string or a list of blocks, `is_error`).
- Find `result` lines by `type`: a task notification can follow a result and start another turn, so the last one wins (as `LastJSONLine` does today). Claude Code can also stay open after its result while background work it started runs, up to 10 minutes. Decided (P20 a): the turn ends when the process exits, as in Phase 1; the answer's text and audio still stream at once. Revisit if the logs show long tails.
- SIGINT ends the turn cleanly; SIGTERM leaves the turn unfinished and records no result (exit 143). `run` already sends SIGINT. Whether a SIGINT-ended run still prints a `result` line is not documented; treat a missing one like a timeout today.

**SSE events use AG-UI shapes (decided 2026-12-11), with no AG-UI SDK.** Each SSE frame is `id: <n>` then `data: <one JSON event>` then a blank line, with no `event:` field, so the type is in the JSON as AG-UI clients expect. `n` counts the turn's events from 0; it is what the browser sends back as `Last-Event-ID` when it reconnects, and it is not part of the JSON. Field names and types follow the [AG-UI events reference](https://docs.ag-ui.com/sdk/js/core/events); structs come from `internal/agui/events.go`. `threadId` = repo id, `runId` = turn id (`t_…`), `timestamp` = Unix ms on every event.
```
{"type":"RUN_STARTED","threadId":"ernie","runId":"t_…"}
{"type":"STEP_STARTED","stepName":"convert"}                 # also loudness, stt, claude, tts (the ms keys)
{"type":"STEP_FINISHED","stepName":"convert"}
{"type":"CUSTOM","name":"voice.transcript","value":{"text":"what changed in the last commit"}}
{"type":"TEXT_MESSAGE_START","messageId":"t_…_m0","role":"assistant"}
{"type":"TEXT_MESSAGE_CONTENT","messageId":"t_…_m0","delta":"…"}   # display text only, spoken tags removed; delta never empty
{"type":"TEXT_MESSAGE_END","messageId":"t_…_m0"}
{"type":"TOOL_CALL_START","toolCallId":"toolu_…","toolCallName":"Read","parentMessageId":"t_…_m0"}
{"type":"TOOL_CALL_ARGS","toolCallId":"toolu_…","delta":"{\"file_path\":…"}
{"type":"TOOL_CALL_END","toolCallId":"toolu_…"}
{"type":"TOOL_CALL_RESULT","messageId":"t_…_tr0","toolCallId":"toolu_…","content":"…","role":"tool"}  # content cut to 2 KB
{"type":"CUSTOM","name":"voice.audio","value":{"seq":0,"url":"/audio/t_…_0.wav","text":"…"}}
{"type":"CUSTOM","name":"voice.caughtUp","value":{"lastId":7}}  # once per connect, no id: line (code review C2)
{"type":"RUN_FINISHED","threadId":"ernie","runId":"t_…","result":{"sessionId":"…","transcript":"…","reply":"…","audio":"…","ms":{…},"sessionCostUsd":0.03,"note":"","clientId":"…","spoken":"…","segments":2,"spokenFallback":false,"toolCalls":["Read"]},"usage":{…}}
{"type":"RUN_ERROR","message":"…","code":"claude","metadata":{"threadId":"ernie","runId":"t_…","transcript":"…","ms":{…},"clientId":"…"}}
```
- Each assistant text block Claude writes is its own text message with a new `messageId`. A new message after a tool call replaces the old "reset" event: the PWA shows the newest assistant message as the reply.
- `voice.transcript` and `voice.audio` are `CUSTOM` because AG-UI has no event for a user's speech transcript or an audio clip.
- `voice.caughtUp` (decided 2026-12-13, code review C2 b) is written once on each connect to the events endpoint, after the events already in the turn's buffer from the resume point on, so the app knows the replay after a reconnect is over. `lastId` is the id of the last event written before it (-1 for none). It has no `id:` line, so it takes no event id and leaves the browser's `Last-Event-ID` alone; it is not stored in the turn's buffer or written to the log. When the backlog already holds `RUN_FINISHED` or `RUN_ERROR`, it is not sent, so the last event stays last.
- The last `RUN_FINISHED` or `RUN_ERROR` is also the turn's JSONL line: the same struct as Phase 1, plus the fields Task 4 adds. `usage` becomes a list as AG-UI has it (P15 a); old lines with one object still load.
- `TOOL_CALL_ARGS` deltas stop after 2 KB per tool call (a `Write` call streams the whole file as arguments); `TOOL_CALL_END` is still sent. The PWA needs only the start (`file_path`, `pattern`, `command`).
- Never set `Access-Control-Allow-Origin`: another web site can open the stream (a `GET` passes `sameSite`), but without CORS it cannot read it.

**Audio segments (`voice.audio`) are numbered and played strictly in `seq` order.** A late segment waits for the earlier one.

---

## Tasks

### Task 1: Spoken Block Extraction

**ID:** `phase3-task1`
**Complexity:** S
**Blocked By:** []

**Files:**
- CREATE: `internal/speech/spoken.go`, `internal/speech/spoken_test.go`

**Implementation Details:**
- IMPLEMENT: `type Spoken struct`, one per text message. `Write(chunk string) (spoken, display string)` returns the parts of the chunk that are now known to be spoken or display text; `Close() (spoken, display string)` returns what is still held back at the end of the message.
- IMPLEMENT: one spoken block per message, and only at its start: `<spoken>` counts only if it comes first, after leading whitespace, within the first 40 characters. If it does not, the parser switches to display-only for the rest of the message, so a literal `<spoken>` later in an answer (Brian asking about this very parser, or a code block) is shown, not spoken.
- IMPLEMENT: handle tags split across chunks (`<spo` + `ken>`, `</spok` + `en>`): hold back a tail that could still be the start of the tag it is waiting for (at most `len("</spoken>")-1` bytes), and release it as soon as it cannot.
- IMPLEMENT: a message that ends without `</spoken>` closes the block at `Close`.
- IMPLEMENT: a `Split(text string) (spoken, display string)` helper for whole replies (the synchronous path in Task 4 uses it on `result`); it is `Write(text)` plus `Close()`.
- GOTCHA: never pass the literal tags to the screen or to TTS.

**Validation:**
```bash
go test ./internal/speech/ -run Spoken -v 2>&1 | tail -3
# Tests: tag split across chunks at every byte; missing block -> display only; text after </spoken> goes to display only;
# <spoken> after 40 characters or a second block is display; unclosed block closed by Close; Split equals Write+Close.
```

---

### Task 2: Streaming Sentence Splitter

**ID:** `phase3-task2`
**Complexity:** S
**Blocked By:** []

**Files:**
- CREATE: `internal/speech/sentences.go`, `internal/speech/sentences_test.go`

**Implementation Details:**
- IMPLEMENT: `type Splitter struct`; `Write(s string) []string` returns the sentences that are complete so far, `Flush() []string` returns the rest (called at `</spoken>` and at the end of the message).
- IMPLEMENT: emit a sentence when `.`, `?` or `!` (optionally followed by a closing quote or bracket) is followed by whitespace, at a line break, or at `Flush`. A sentence end needs the whitespace to have arrived, so a trailing `.` in a chunk is held until the next chunk or `Flush`.
- IMPLEMENT: do not split on `e.g.`, `i.e.`, `vs.`, `etc.`, `Mr.`, `Dr.`. A `.` followed directly by a non-space character never ends a sentence, which covers decimals (`3.5`), file names (`main.go`), version numbers (`v1.0`) and host names.
- IMPLEMENT: merge a sentence shorter than 20 characters with the next one, so Kokoro is not called for "Sure." `Flush` emits a short one anyway.

**Validation:**
```bash
go test ./internal/speech/ -run Sentence -v 2>&1 | tail -3
# Tests: each rule above; the same text fed whole and fed one byte at a time gives the same sentences.
```

---

### Task 3: Claude Stream Reader

**ID:** `phase3-task3`
**Complexity:** M
**Blocked By:** [`phase3-task1`, `phase3-task2`]

**Files:**
- UPDATE: `internal/run/run.go`, `internal/run/run_test.go` -- `Stream(ctx, Opts, onLine func([]byte)) error`: like `CmdOutput` (same SIGINT on cancel, `WaitDelay`, `Timeout`, `*run.Error` with the stderr tail and `TimedOut`), but stdout is read line by line and each line is handed to `onLine` as it arrives
- UPDATE: `internal/agent/claude.go` -- `SystemPrompt` becomes the spoken contract from Patterns (for every turn, streaming or not); `Args` and a new `StreamArgs` share one builder; `StreamArgs` swaps `--output-format json` for `--output-format stream-json --verbose --include-partial-messages` and keeps every other flag (`--permission-prompts none`, `--resume`, `--permission-mode`, `--allowedTools`, `--append-system-prompt`)
- CREATE: `internal/agent/stream.go`, `internal/agent/stream_test.go`
- UPDATE: `internal/agui/events.go` -- constants `STEP_STARTED`, `STEP_FINISHED`, `TOOL_CALL_RESULT`; fields `StepName` (`stepName`) and `Content` (`content`); custom names `voice.transcript` and `voice.audio`
- UPDATE: `internal/doctor/doctor.go`, `doctor_test.go` -- `MinClaudeVersion`
- UPDATE: `testdata/bin/claude` -- when `stream-json` is among the args, print the lines of `$FAKE_CLAUDE_STREAM_FILE` one by one with `$FAKE_CLAUDE_STREAM_DELAY` seconds between them (default 0.05) instead of the one `json` line; the existing `FAKE_CLAUDE_*` modes keep working, and the server tests can use one fake for both modes
- CREATE: `testdata/claude-stream-text.jsonl` (spoken block then answer, no tools) and `testdata/claude-stream-tool.jsonl` (a spoken line, a `Read` tool call, its result, then the answer), hand-made from the documented shapes; replace them with streams recorded on the mini when it is set up (scrub paths and session ids)

**Implementation Details:**
- IMPLEMENT: `AskStream(ctx, o Opts, runID string, emit func(agui.Event), speak func(sentence string)) (StreamResult, error)` running `claude` with `StreamArgs(o)`, the prompt on stdin, `Timeout` and `WaitDelay` as in `Ask`. `StreamResult` is `Result` plus `Spoken string`, `SpokenFallback bool`, `ToolCalls []string`.
- IMPLEMENT: `run.Stream` reads stdout with a `bufio.Reader`, not a `bufio.Scanner`: a `Read` of a large file comes back as one `user` line with the whole `tool_result`, and a `Write` as one `assistant` line with the whole file, so a line can pass 1 MB. A `Scanner` would stop the read at its limit and the turn would hang or fail. Hand over lines up to 16 MB; skip a longer one with a log line and keep reading.
- IMPLEMENT: `onLine` and `emit` must never block on a slow phone: claude writes into a pipe, and a full pipe stalls Claude itself. `emit` only appends to the turn's buffer (Task 4).
- IMPLEMENT: text comes from `type=="stream_event"` lines with `event.delta.type=="text_delta"`. Skip `assistant` and `user` lines whose `parent_tool_use_id` is not null (subagents). Skip `thinking` blocks and any block type other than `text` and `tool_use`.
- IMPLEMENT: map Claude's stream to AG-UI events, tracking open blocks by `index` within each API message: a text `content_block_start` -> `TEXT_MESSAGE_START` (new `messageId` `<runID>_m<n>`), each `text_delta` -> `TEXT_MESSAGE_CONTENT` (after spoken tags are removed; skip empty deltas, AG-UI requires non-empty), `content_block_stop` -> `TEXT_MESSAGE_END`; a `tool_use` `content_block_start` -> `TOOL_CALL_START` (`toolCallId` = Claude's `tool_use` id, `toolCallName` = tool name, `parentMessageId` = the text message before it in the same API message, if any), `input_json_delta` -> `TOOL_CALL_ARGS` (first 2 KB per call only, see Patterns), its `content_block_stop` -> `TOOL_CALL_END`; at `message_stop`, end any message or tool call still open; each `tool_result` block in the following `user` message -> `TOOL_CALL_RESULT` (`messageId` `<runID>_tr<n>`, `content` the text of the result, joined if it is a list of blocks, cut to 2 KB).
- IMPLEMENT: a text block that got no `text_delta` at all but whose `assistant` message has text (a non-streaming fallback) is sent as one `TEXT_MESSAGE_CONTENT` from that text; otherwise the `assistant` copy is ignored, since it arrives before `content_block_stop` and would double the text.
- IMPLEMENT: take `session_id`, `result`, `total_cost_usd`, `usage`, `is_error` and `subtype` from the `type=="result"` line, with the same error rules as `Ask` (`is_error` or a non-`success` subtype is `claude: <result>`; a failed run with an `is_error` result reports that text). Use the last `result` line if more than one appears. This replaces `LastJSONLine` for this path.
- IMPLEMENT: per text message, the `Spoken` parser's spoken output goes through a `Splitter` (Task 2), and each sentence it returns goes to `speak` at once; `Flush` it when the block closes and when the message ends.
- IMPLEMENT: the final answer is `speech.Split(result)`: its display part is `Reply` (no tags), its spoken part goes into `Spoken` with the spoken text of the earlier messages. If the last text message had no spoken block, call `speak` with the fallback (first two sentences of `tts.SpeechText(Reply)`, cut with the `Splitter`) and set `SpokenFallback` (see Patterns).
- IMPLEMENT: keep `Ask`'s session retry: if the run fails with `sessionGone` and `--resume` was given, run once more without it and set note `new session`. Retry only if nothing has been emitted yet (a lost session fails at startup, before any text).
- IMPLEMENT: `doctor.MinClaudeVersion` becomes `2.1.290` (cut streams end with `message_stop` from that version); update `TestOldClaudeFails` and the fake's default version stays above it (2.1.300).
- IMPLEMENT: text from turns before a tool call also streams. Each text message gets a fresh `Spoken` parser; spoken sentences from every message go straight to `speak` (see Patterns). Only the display text after the last tool call is the final answer shown on screen and logged as `reply`. Start a new parser when a tool call starts; the PWA sees this as `TOOL_CALL_START` followed later by a new `TEXT_MESSAGE_START`. The earliest sign is a `stream_event` whose `event.type` is `content_block_start` with `event.content_block.type == "tool_use"`; the full `assistant` message with the `tool_use` block arrives after it.
- IMPLEMENT: `usage` (P15 a): `agui.Event.Usage` becomes a `TokenUsageList` (`[]TokenUsage`) with a custom `UnmarshalJSON` that accepts both a list and the old single object (turned into a one-item list), and marshals as a list, in the log and on the stream. A log line written before the change must still load: `turnlog.read` skips a line that does not unmarshal, and `LastSession` would then lose the session. Test: a Phase 1 line with `"usage":{...}` loads in `Recent` and `LastSession`; a new line has `"usage":[...]`. Update the PWA nowhere: it does not read `usage`.
- GOTCHA: do not hold spoken sentences back waiting for the last tool call; the stream gives no signal for it until the message ends (review P1). Spoken text without `<spoken>` tags in a pre-tool message is not spoken; only the end-of-run fallback speaks untagged text.

**Validation:**
```bash
go test ./internal/run/ ./internal/agent/ -v 2>&1 | tail -5
# run: Stream hands lines over as they come; a 2 MB line arrives whole; timeout and SIGINT behave like Cmd.
# agent: deltas in order; result fields parsed; subagent assistant/user lines (non-null parent_tool_use_id) ignored;
# AG-UI mapping: START/CONTENT/END pairs share a messageId, tool events share a toolCallId, no empty deltas;
# the assistant copy of a block does not double its text; a block with no deltas is sent from the assistant copy;
# a stream cut after a tool_use start still ends with TOOL_CALL_END; TOOL_CALL_ARGS stops at 2 KB;
# a <spoken> line before a tool call is sent to TTS at once; untagged pre-tool text is not spoken;
# a run with no <spoken> anywhere uses the fallback on the final reply, and so does a run whose only spoken line came before a tool call;
# Reply has no tags; resume retry; prompt on stdin.
go test ./internal/doctor/ -run OldClaude -v 2>&1 | tail -3   # 2.1.289 fails, 2.1.290 passes
```

---

### Task 4: Async Turns and SSE Endpoint

**ID:** `phase3-task4`
**Complexity:** M
**Blocked By:** [`phase3-task1`, `phase3-task2`, `phase3-task3`]

**Files:**
- CREATE: `internal/server/events.go`, `internal/server/events_test.go`
- UPDATE: `internal/server/server.go`, `internal/server/server_test.go`, `internal/agui/events.go` (`TurnResult` and `Timings` fields below)
- UPDATE: `cmd/voiceserver/main.go` -- wait for async turns on shutdown

**Implementation Details:**
- IMPLEMENT: `POST /api/turn` without a query string keeps the Phase 1 behaviour (waits, returns the whole reply). `POST /api/turn?stream=1` (only the value `1`; anything else is the sync path) makes the same checks before answering, in the same order (400/413 form errors, 404 unknown repo, 409 busy repo with the same body, 503 after `Stop`), then starts the turn in a goroutine and returns `202 {"runId":"t_…"}`. The handler makes the `runId` with `turnlog.NewTurnID()`, registers the turn in the registry, then answers, so a `GET` for its events that comes straight after never gets 404. Errors after that arrive as a `RUN_ERROR` event.
- IMPLEMENT: one pipeline for both modes: `runTurn(ctx, repo, in, runID, emit func(agui.Event))`, where `in.stream` picks `agent.AskStream` (stream) or `agent.Ask` (sync) for the claude stage. The sync handler passes an `emit` that does nothing; the stream handler passes the registry's `publish`. `fail` publishes the `RUN_ERROR` it logs, and the success path publishes the `RUN_FINISHED` it logs, so the stream's last event and the log line are the same event, `timestamp` included (set it once, before both).
- IMPLEMENT: hand-over to the goroutine. Today the handler `defer`s both `os.Remove(in.audioPath)` and `lock.Unlock()`; on the stream path the goroutine must own both (remove the upload after `convert`, unlock after the last event), or the upload is deleted before ffmpeg reads it. `sync.Mutex` may be unlocked by another goroutine.
- IMPLEMENT: a `sync.WaitGroup` for running turns and `Server.Wait(ctx) error`. `main.go` calls `srv.Stop()`, then `srv.Wait` (up to 30 s), then `hs.Shutdown`: `Shutdown` waits only for HTTP handlers, so without `Wait` the process could exit before a stream turn has logged its `RUN_ERROR` and before claude has had its SIGINT grace.
- IMPLEMENT: an in-memory turn registry keyed by `runId` keeps each turn's events (buffered, so a client that connects late gets all of them) for 10 minutes after `RUN_FINISHED` or `RUN_ERROR`, then drops them. `publish` sets `timestamp`, assigns the event id `n`, appends, and wakes subscribers without waiting on them. A `runId` already in the registry gets a new one (`NewTurnID` has 4 random hex digits per second).
- IMPLEMENT: `GET /api/turns/{id}/events` (registered on the mux in `Handler`, so it gets the login check; `sameSite` lets a `GET` through):
  - `id` must match `^t_[0-9A-Za-z_]+$` and be in the registry, else 404 JSON (expired or unknown).
  - Start after the event id in the `Last-Event-ID` header (the browser's own reconnect) or in `?after=<n>` (a new `EventSource` cannot set that header). When both are there, the larger wins: a stream opened with `?after=5` that the browser reconnects sends `Last-Event-ID: 12` on the same URL. If the turn has ended and that id is its last event or later, answer `204`: a browser stops reconnecting on 204.
  - Headers `Content-Type: text/event-stream`, `Cache-Control: no-cache`, `X-Accel-Buffering: no`; write `retry: 2000` first; then each event as `id: <n>` + `data: <json>`; a `: ping` comment every 15 s; `Flush` after each write.
  - Once the backlog is written and the turn is still running, write one `voice.caughtUp` with no `id:` line (code review C2 b), then go on with live events.
  - Return after writing `RUN_FINISHED` or `RUN_ERROR`, on a write error, or when the request context ends.
- IMPLEMENT: events in order: `RUN_STARTED`; `STEP_STARTED`/`STEP_FINISHED` around each stage, named like the `ms` keys (`convert`, `loudness`, `stt`, `claude`, `tts`); `voice.transcript` once the transcript is known (at once for a text turn); then Task 3's text and tool events and `voice.audio` as segments are ready; `RUN_FINISHED` or `RUN_ERROR` last. A silent memo skips Claude: one text message with `NoSpeechReply` and one segment.
- IMPLEMENT: TTS queue per turn, batched while Kokoro is busy (P19 b): the first spoken sentence is a clip of its own; after that, each time Kokoro is free the queue takes every sentence that is already complete as one clip. No sentence waits for one that has not arrived, so P1 holds. One goroutine takes the batches in order -> `s.tts.Speak(s.turns, tts.SpeechText(batch), …)` -> `audio/<runId>_<seq>.wav` -> `CUSTOM voice.audio` `{seq, url, text}`. The sidecar mutex keeps one synthesis at a time (across repos too). After Claude ends, wait for the queue to drain before `RUN_FINISHED`. A failed segment logs, sets note `no audio: …` and stops speaking the rest of that turn; the text goes on. `ms.tts` is the sum of synthesis times; in stream mode it overlaps `ms.claude`, and `ms.total` stays wall-clock.
- IMPLEMENT: history replay for a stream turn: `result.audio` must name one file, since history rows play `/audio/<result.audio>`. Decided (P18 a): at the end of the turn, join the segment WAVs (Kokoro writes 24 kHz mono 16-bit, so the data chunks concatenate under one new header) into `audio/<runId>.wav` with the standard library, set `result.audio` to it, and delete the segment files when the turn leaves the registry (10 minutes), so audio is not stored twice. A segment with a different format fails the join. The fake sidecar (`testdata/bin/fake_tts.sh`) must write a valid WAV header instead of `RIFF-fake-tts`, or the join fails in every test; and a failed join must not fail the turn (fall back to the first segment and a note).
- IMPLEMENT: the default (non-stream) request keeps `agent.Ask` and also speaks only the spoken block (or the fallback), as one file `audio/<runId>.wav`, so `curl` and the PWA hear the same thing. Its `reply` is the display part (`speech.Split`), so the Phase 2 PWA and history never show the tags.
- IMPLEMENT: the JSONL line's `result` (`agui.TurnResult`) gains `spoken`, `segments` (count), `spokenFallback`, `toolCalls` (names only, in order), and `ms.firstAudio` (`agui.Timings.FirstAudio`, from upload received to first segment ready; absent on the sync path). The streamed events are not written to the log; only the final event is, through the same `turnlog.Append`.
- GOTCHA: Tailscale Serve proxies with Go's `httputil.ReverseProxy`, which flushes a `text/event-stream` response at once (checked 2026-12-12 with a `ReverseProxy` in front of a test SSE server: each event arrived as written; Serve itself was not tested). `X-Accel-Buffering: no` and `Cache-Control: no-cache` cost nothing.
- GOTCHA: the server-wide `WriteTimeout` (950 s at the defaults) also caps an SSE stream. In the events handler, call `http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))` before every write, pings included. Checked 2026-12-12: with a 1 s `WriteTimeout` and no extension the stream broke after about 1 s; with the extension it ran to the end.
- GOTCHA: the per-repo lock is held until `RUN_FINISHED` or `RUN_ERROR`, not until the POST returns, so a second turn and `new-session` still get 409 meanwhile.
- GOTCHA: the turn runs on `s.turns`, never on the request's context, as in Phase 1: it runs to the end even if the phone goes away, and only `Stop` cancels it (then `RUN_ERROR` "server shutting down", on the stream and in the log).
- GOTCHA: a stream turn is not in `/api/history` until it ends, as today; the app's catch-up by `clientId` keeps working for it.

**Validation:**
```bash
go test -race ./internal/server/ -v 2>&1 | tail -5
# httptest + fake streaming claude (FAKE_CLAUDE_STREAM_FILE): events arrive in order with ids 0..n; late subscriber gets all events;
# Last-Event-ID and ?after= resume after that id; after the last event -> 204; unknown or expired id -> 404;
# voice.caughtUp once per connect after the backlog, with no id, not in the log, ids unchanged across resume;
# the default request still works unchanged and its reply has no tags; ?stream=1 returns 202 + runId while claude still sleeps;
# the upload is still there for convert; 409 for a second turn and for new-session while a stream turn runs;
# Stop during a stream turn -> RUN_ERROR on the stream and in the log, and Wait returns; firstAudio recorded;
# every event has type + timestamp and camelCase fields; the log line equals the last event;
# events endpoint needs the login header when allowed_logins is set; a cross-site POST ?stream=1 is 403;
# P19: sentences that arrive while Kokoro is busy go out as one clip; P18: result.audio is <runId>.wav, a valid WAV whose
# length is the sum of the segments, and the segment files are gone after the turn leaves the registry.
```

---

### Task 5: PWA Streaming Playback

**ID:** `phase3-task5`
**Complexity:** M
**Blocked By:** [`phase3-task4`]

**Files:**
- UPDATE: `web/app.js`, `web/api.js`
- UPDATE: `web/sw.js`, `web/index.html` -- version bump to `v3` (`v4` after the Phase 3 code review's C1-C3 fixes) everywhere the rule in "Phase 1 and 2 as built" names (`CACHE_VERSION`, `SHELL`, `index.html`, the `api.js` import); `go test ./web/` checks it. Keep the stream code in `app.js` and `api.js`; a new module would also need `embed.go`, `SHELL` and a line in `embed_test.go`
- UPDATE: `tools/webtest/harness.mjs` -- a fake `EventSource` (`url`, `readyState`, `onmessage`, `onerror`, `close()`, and a test helper to push an event with an id or to fail it as `CONNECTING` or `CLOSED`; an event pushed with no id, such as `voice.caughtUp`, gets the last id seen, as a browser gives it), `fetch` for `/audio/` answering a `blob()`, and `URL.createObjectURL`/`revokeObjectURL`
- UPDATE: `tools/webtest/run.mjs` -- the stream flows in Validation

**Implementation Details:**
- IMPLEMENT: `sendTurn` gets a `stream` option that posts to `/api/turn?stream=1` (the XHR, `clientId` and `onUploaded` stay as they are). When it resolves with `{runId}`, store it on the turn and open the stream with a new `openEvents(runId, after)` in `api.js` (`new EventSource('/api/turns/<runId>/events' + (after >= 0 ? '?after=' + after : ''))`). The turn keeps `runId`, `es`, `lastEventId`, a segment queue, `nextSeq`, `finished` and `muted` next to the Phase 2 fields.
- IMPLEMENT: handle `onmessage` by `JSON.parse(e.data).type`, and keep `e.lastEventId`: show `voice.transcript` with `showTranscript`; append `TEXT_MESSAGE_CONTENT` deltas to the current message (`renderReply`, `textContent` only; render at most once per animation frame, since a reply can be a thousand deltas); show a status line from `TOOL_CALL_START` ("Using Read…") and refine it at `TOOL_CALL_END` from the collected args when they parse (`file_path`, `pattern`), "Reading main.go…"; queue `voice.audio` by `seq`; close the `EventSource` on `RUN_FINISHED` or `RUN_ERROR` (otherwise the browser reconnects when the server ends the stream). Ignore event types it doesn't know.
- IMPLEMENT: `RUN_FINISHED` goes through the same path as a Phase 2 answer: `addLocalRow` with the event (its `result` has the Phase 2 fields) and `finishTurn`; `RUN_ERROR` like `turnFailed`, with `ApiError(message, {stage: code})`. The ownership rules stay: an answer for a turn that is not `pending`, or that lands while `micBusy()`, goes to history only, and so do its segments.
- IMPLEMENT: segments: on `voice.audio`, `fetch` the URL into a `Blob` at once and keep an object URL, so playback does not wait on the network between clips (fall back to the plain URL if the fetch fails). Play strictly in `seq` order on the shared `<audio>` element through `playAudio(objectUrl, {kind: 'reply'})`; on `ended`, play the next one if it is ready; revoke each object URL after it ends. Never Web Audio (the silent switch mutes it; Phase 2 Task 5). The silent-WAV unlock on the first `pointerup` is what lets these later `play()` calls start without a tap.
- IMPLEMENT: state while a stream turn runs: `speaking` while a segment plays; when the queue runs dry before `RUN_FINISHED`, back to `thinking` (status "Still working in <repo>…"), not `idle`. `clipEnded` changes accordingly; `idle` only once the queue is empty and the turn has finished. The wake lock follows the state, so it stays held until then.
- IMPLEMENT: on a new `TEXT_MESSAGE_START` after a tool call, replace the reply text shown so far with the new message (audio already queued keeps playing).
- IMPLEMENT: the Stop button and every `pointerdown` (both call `stopAudio`) clear the queue and set `muted` on the turn, so its later segments are not played; the text keeps updating. A history Play during a stream turn does the same to the reply queue (the turn's state stays, code review C4). A history clip that is still playing when the turn's 202 arrives does not mute it: the newest wins, so the reply's first clip stops that clip and plays (decided 2026-12-13 on Brian's "Take all three", Phase 3 code review C3). One rule: whichever was started last plays.
- IMPLEMENT: a second send during a stream turn: `sendRecording` keeps the running turn as `prev` and must leave its `EventSource` open. If the new send gets 409, the app is back on `prev` with its stream still live.
- IMPLEMENT: stream errors. `EventSource` does not show the HTTP status. On `error` with `readyState === EventSource.CONNECTING` the browser is retrying with `Last-Event-ID`; do nothing. On `CLOSED` (a 404 for an expired turn, a 204, or a refused connect) before `RUN_FINISHED`, fall back to the Phase 2 catch-up (`startCatchUp`, history by `clientId`), which also handles a turn that is still running.
- IMPLEMENT: a lost `202` (a network error after `onUploaded`, so no `runId`) is the Phase 2 case: the turn runs on the mini, `turnFailed` marks it lost and the catch-up finds its line by `clientId`.
- IMPLEMENT: back in front (`visibilitychange` to visible) with a stream turn pending: iOS will likely have dropped the connection while the app was suspended, and it can hand back a socket that is gone but still reads as `OPEN`. So always close its `EventSource`, whatever its `readyState`, and open a new one with `?after=<lastEventId>` (decided 2026-12-13, Phase 3 code review C1 a); ids drop repeats. If that one closes before any event arrives, use the catch-up. What to play of the segments that came in meanwhile (P16 a): hold every clip until the server's `voice.caughtUp` arrives (code review C2 b). Then, if the turn is still running, play the missed segments not yet played, in order, then go on live; if `RUN_FINISHED` or `RUN_ERROR` came in the backlog, show the reply and play nothing (the history row's Play has the joined file). `voice.caughtUp` has no id, so the browser gives it the last event's id: the app handles it before the check for repeats. If it never comes (a server without it), the hold ends 5 s after the new stream opens, with the same rule. The first connect for a new turn holds nothing, so its first clip plays at once.
- IMPLEMENT: a way back to the Phase 2 mode if streaming misbehaves on the phone (P17 a): the app streams by default. Opening it once with `?stream=0` stores `stream=off` in `localStorage`, and `?stream=1` takes it off again; the app reads the setting at start and passes `stream` to `sendTurn` only when it is on. No visible switch.
- GOTCHA: `sw.js` never touches `/api/` or `/audio/`, so the stream and the segment fetches need no service-worker change, only the version bump.
- GOTCHA: iOS may pause between segments for a moment even with prefetched clips; Task 8 measures the gaps.

**Validation:**
```bash
if command -v node >/dev/null; then node --check web/app.js && node --check web/api.js && node tools/webtest/run.mjs; else echo "SKIP: app flows (no node)"; fi
# New flows: a stream turn shows the transcript and text, plays segments in seq order when they arrive out of order,
# goes speaking -> thinking -> speaking -> idle; a new TEXT_MESSAGE_START replaces the text; Stop mutes the rest;
# RUN_ERROR shows the stage text; CLOSED before RUN_FINISHED starts the clientId catch-up; CONNECTING does not;
# return to the app reopens with ?after=<last id>, also when the old stream reads as OPEN or CONNECTING (C1);
# a 409 on a second send keeps the first turn's stream;
# segments of a turn answered while recording are not played; P16: back in front mid-turn holds the missed
# segments until voice.caughtUp, then plays only those not yet played; after the turn finished plays nothing;
# without voice.caughtUp the hold ends 5 s after the stream opens (C2); a history clip playing at the 202 is stopped
# by the reply's first clip, a history Play after the reply started mutes it (C3); P17: ?stream=0 stores off and the next turn uses the
# plain POST, ?stream=1 turns it back on. The 10 Phase 2 flows still pass.
go test ./web/ -v 2>&1 | tail -3   # versions match (v4 since the code review's C1-C3 fixes)
grep -q 'EventSource' web/app.js web/api.js && echo "PASS: stream client"
```

---

### Task 6: Warm Whisper (Only If Needed)

**ID:** `phase3-task6`
**Complexity:** S
**Blocked By:** [Phase 1 Task 12 timings in `../benchmarks/phase1.md`]

**Description:**
Do this task only if `../benchmarks/phase1.md` shows model load is a large part of `stt` (for example `stt` over about 1.5 s on short memos). whisper.cpp's `whisper-server` keeps small.en loaded. The timings have not been run yet.

**Files:**
- UPDATE: `internal/config/config.go`, `config_test.go`, `config.example.json` -- the new keys (the decoder refuses unknown keys)
- UPDATE: `internal/stt/whisper.go`, `whisper_test.go`; `internal/doctor/doctor.go`; `cmd/voiceserver/main.go`

**Implementation Details:**
- IMPLEMENT: config `whisper_mode: "cli" | "server"` (default `cli`) and `tools.whisper_server` (an absolute path, required only in server mode; launchd has no Homebrew `PATH`). In server mode Go starts `whisper-server -m <model> --host 127.0.0.1 --port 8178` at startup (supervised like the Kokoro sidecar: wait for it to answer, restart once if it died) and posts the 16 kHz wav as multipart field `file` with `response_format=text` to `http://127.0.0.1:8178/inference`, within `stt.Timeout`. The result goes through the same `stt.Clean` and `ErrNoSpeech` rules.
- IMPLEMENT: `doctor` checks the `whisper-server` binary runs (`--help`) when the mode is `server`.
- GOTCHA: always pass `--port`: `whisper-server`'s default port is 8080, the same as `voiceserver`'s default `listen`.
- GOTCHA: the endpoint (`/inference`) and the fields `file` and `response_format` are from the whisper.cpp server README (checked 2026-12-12); confirm with `whisper-server --help` on the mini, and that Homebrew's `whisper-cpp` installs `whisper-server` at all.

**Validation:**
```bash
go test ./internal/stt/ ./internal/config/ -v 2>&1 | tail -3
```

---

### Task 7: launchd, Cleanup and README

**ID:** `phase3-task7`
**Complexity:** S
**Blocked By:** [`phase3-task4`]
**Needs Mac mini:** yes

**Files:**
- CREATE: `deploy/com.wormholecowboy.voiceserver.plist` -- a template with `__HOME__` and `__CHECKOUT__` placeholders
- CREATE: `README.md`
- UPDATE: `cmd/voiceserver/main.go` -- daily cleanup
- UPDATE: `internal/doctor/doctor.go`, `doctor_test.go` -- WARN on tool paths that are not absolute

**Implementation Details:**
- IMPLEMENT: LaunchAgent (runs as Brian, in his login session, so Claude's login is available). Keys:
  - `Label` `com.wormholecowboy.voiceserver`
  - `ProgramArguments` = `__CHECKOUT__/voiceserver`, `serve`, `-config`, `__HOME__/.voice-server/config.json`
  - `WorkingDirectory` = `__CHECKOUT__` (the Kokoro sidecar runs `uv run --project tts …` from there, review P8)
  - `RunAtLoad` true; `KeepAlive` true (launchd restarts it at most every `ThrottleInterval`, 10 s by default; `serve` exits 1 when Kokoro does not start, so a broken setup restarts every 10 s and the log shows why)
  - `ProcessType` `Interactive`: with no `ProcessType`, launchd applies light CPU and I/O limits to an agent, which would slow whisper and Kokoro
  - `ExitTimeOut` 75: on `bootout` or logout launchd sends SIGTERM and kills after 20 s by default, but shutdown can take up to 30 s in `Wait` (claude's 10 s SIGINT grace is inside it) plus up to 30 s in `Shutdown`
  - `StandardOutPath` and `StandardErrorPath` = `__HOME__/.voice-server/voiceserver.log` (launchd does not expand `~`; the paths must be absolute)
  - `EnvironmentVariables`: `PATH` = `__HOME__/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin` (`~/.local/bin` is where Claude Code's own installer puts `claude`; claude's tools also need `git` on `PATH`), and `HOME` = `__HOME__` in case launchd leaves it unset (config `~` paths and claude's `~/.claude` need it)
- IMPLEMENT: install (on reinstall, run `launchctl bootout gui/$(id -u)/com.wormholecowboy.voiceserver` first, or `bootstrap` fails because it is already loaded):
  ```bash
  go build -o voiceserver ./cmd/voiceserver
  sed -e "s|__HOME__|$HOME|g" -e "s|__CHECKOUT__|$PWD|g" deploy/com.wormholecowboy.voiceserver.plist \
    > ~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist
  plutil -lint ~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist
  launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist
  ```
  After a rebuild: `launchctl kickstart -k gui/$(id -u)/com.wormholecowboy.voiceserver` (restarts it with the new binary).
- IMPLEMENT: cleanup: `server.Prepare` already empties `tmp/` and deletes audio older than 14 days at startup; add a 24 h ticker in `serve` that runs `server.CleanOldAudio` again, so a server that stays up for weeks still cleans. Do not empty `tmp/` while running (a turn may be using it).
- IMPLEMENT: `doctor` prints `WARN  tool paths: <key> is "<value>", not an absolute path; launchd's PATH may not find it` for each `tools.*` value without a `/`. `scripts/setup-mac.sh` writes the paths it finds, but `claude` stays the bare name `claude` from `config.example.json` if it was not on `PATH` when the script ran.
- IMPLEMENT: README sections: what it is, mini setup (`scripts/setup-mac.sh`, Phase 1 Task 11), `doctor` and `doctor -live`, Tailscale Serve (`../benchmarks/phase2-device.md`), add to home screen, config fields (including `allowed_logins` and the `LOGIN` env var for local scripts), the launchd install above, logs (`tail -f ~/.voice-server/voiceserver.log`; it grows by a few lines per turn and is never rotated; empty it with `: > ~/.voice-server/voiceserver.log` if it ever matters), permission modes per repo, "New conversation", and "after a reboot, log in once at the mini".
- GOTCHA: launchd does not read shell profiles; every tool path in config should be absolute (the doctor WARN above).
- GOTCHA: the mini must not sleep. System Settings -> Energy: prevent automatic sleeping when the display is off, and start up automatically after a power failure.
- GOTCHA: a LaunchAgent in `gui/<uid>` starts only once Brian is logged in to the Mac, and the Claude login lives in his login keychain. Decided 2026-12-11 (review P3): keep FileVault on and no automatic login. After a reboot, Brian logs in once at the mini (or over Screen Sharing), and the server starts then. Set the Tailscale app to open at login. The README says this in its daily-use section.
- GOTCHA: `tailscale serve --bg` keeps its config across reboots (Phase 2 Task 7); check it after the reboot test.

**Validation:**
```bash
plutil -lint deploy/com.wormholecowboy.voiceserver.plist
launchctl print gui/$(id -u)/com.wormholecowboy.voiceserver | grep -q 'state = running' && echo "PASS: running"
# Crash: kill -9 the voiceserver pid; within about 10 s launchctl print shows it running again with a new pid.
# Stop: launchctl kill SIGTERM gui/$(id -u)/com.wormholecowboy.voiceserver during a turn; the log shows "shutting down" and the turn's RUN_ERROR, and launchd starts the server again (KeepAlive).
# Reboot the mini and log in once; healthz then answers over the ts.net address without starting anything by hand,
# and tailscale serve status still shows the proxy.
go test ./internal/doctor/ -run ToolPaths -v 2>&1 | tail -3   # bare name -> WARN, absolute -> no WARN, Run returns 0
```

---

### Task 8: Latency Check on the iPhone

**ID:** `phase3-task8`
**Complexity:** S
**Blocked By:** [`phase3-task5`, `phase3-task7`]
**Needs Mac mini and iPhone:** yes

**Implementation Details:**
- IMPLEMENT: 10 turns from the phone: 5 quick questions, 5 that make Claude read several files. Record `result.ms.firstAudio`, `result.ms.total`, `result.segments`, whether the spoken block was used (`spokenFallback`), and how the voice sounded.
- IMPLEMENT: per segment, Kokoro's time from the sidecar's log line in `~/.voice-server/voiceserver.log` (`kokoro_server: id=… N chars -> Xs audio in Ys`), so we know Kokoro's speed per sentence on the M1 (not measured anywhere yet).
- IMPLEMENT: checks: the gap between segments is not distracting; a pre-tool line ("Let me check…") plays before the answer; Stop mid-answer stops the rest of that turn's audio; lock the screen during a long stream turn and come back (the app reconnects or catches up, P16); the silent switch on and off; the Phase 2 checklist items for 409, New conversation and the network error still hold. Note the iOS version.
- IMPLEMENT: write results to `docs/plan/benchmarks/phase3.md`, next to the Phase 1 numbers.
- Target: on quick questions, first audio within about 1.5 s of Claude's first spoken sentence finishing. Long tool-using turns are bound by Claude's own time.

**Validation:** results file exists and lists 10 turns and the checks.

---

## Validation Commands

### Level 1: Build and Syntax
```bash
go build ./... && go vet ./... && test -z "$(gofmt -l .)"
if command -v node >/dev/null; then for f in web/*.js; do node --check "$f" || echo "FAIL: $f"; done; node tools/webtest/run.mjs; else echo "SKIP: JS (no node)"; fi
plutil -lint deploy/*.plist   # macOS only
```

### Level 2: Unit Tests
```bash
go test -race ./... 2>&1 | tail -15   # the registry and the TTS queue are concurrent
go test -race -tags integration -count=1 ./internal/integration/   # the real binary as a process: routes, SSE, SIGINT, crash and restart, golden files (README, Integration tests)
```

### Level 3: Streaming Smoke Test
Anywhere, with the fake tools (port 8089, no `allowed_logins`):
```bash
go build -o voiceserver ./cmd/voiceserver
FAKE_CLAUDE_STREAM_FILE=$PWD/testdata/claude-stream-tool.jsonl ./voiceserver serve -config testdata/config.fake.json & PID=$!
until curl -sf localhost:8089/healthz >/dev/null; do sleep 1; done
ID=$(curl -s --form-string repo=ernie --form-string text="Say hello in two sentences." "localhost:8089/api/turn?stream=1" | jq -r .runId)
curl -sN --max-time 30 localhost:8089/api/turns/$ID/events | sed -n 's/^data: //p' | jq -r '.type' | uniq -c
# expect RUN_STARTED ... TOOL_CALL_START ... CUSTOM ... RUN_FINISHED, and the stream ends by itself
# one of the CUSTOM events is voice.caughtUp, right after the events already out when curl connected
kill -INT $PID; rm -rf testdata/.data
```
On the Mac mini, with the real config (port 8080). Add `-H "Tailscale-User-Login: $LOGIN"` to both calls once `allowed_logins` is set (Phase 2 Task 7):
```bash
ID=$(curl -s --form-string repo=ernie --form-string text="Say hello in two sentences." "localhost:8080/api/turn?stream=1" | jq -r .runId)
curl -sN --max-time 120 localhost:8080/api/turns/$ID/events
```

### Level 4: iPhone (Task 8)

---

## Phase Validation

- Replies start speaking before the full answer has finished
- Spoken audio is short and natural; the screen shows the full answer
- The server survives a reboot and a crash without manual steps
- A screen lock mid-turn loses neither the text nor the answer
- Latency results written to `docs/plan/benchmarks/phase3.md`

---

## Confidence Score

**Score: 7/10**

**What would make this 10/10?**
- Gap 1: Claude may not always follow the `<spoken>` contract. **Resolution: fallback is built in and logged; tune the prompt from the logs.**
- Gap 2: tool-using turns stream text that is later superseded. **Resolution: on screen, the newest message replaces the old one; for speech, pre-tool spoken lines are wanted as progress cues (review P1).**
- Gap 3: the stream-json shapes come from the docs, not from a run (no claude here). **Resolution: record real streams on the mini into `testdata/` (Task 3) before trusting the mapping; the reader ignores types it does not know.**
- Gap 4: how iOS treats an `EventSource` and queued audio when a home-screen app is suspended mid-turn is not known. **Resolution: reconnect with `?after=`, else the Phase 2 catch-up by `clientId`; Task 8 tests a screen lock mid-turn.**

## Escalation Notes

- **SSE replaces "text and audio URL together"** from `../main.md` step 6. Brian should know this before Phase 3 starts; the sync endpoint stays for scripts.
- **If Kokoro sounds slow to start a sentence,** consider a shorter first spoken sentence in the prompt before changing code.
- **If the gaps between segments are distracting** (Task 8), first check that the batching in Task 4 (P19 b) is working before anything bigger, such as Web Audio, which the silent switch mutes.
- **If a long tool-using turn plays its pre-tool cue and then nothing for a minute,** that is expected; the status line shows the tool. Tune the prompt if Brian wants fewer or more cues.
