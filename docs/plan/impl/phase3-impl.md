# Phase 3 Implementation Plan: Spoken Replies, Streaming and Daily Use

**PRD Reference:** `../main.md`
**Status:** Ready for Implementation (after Phases 1 and 2)

## Overview

Make replies sound natural and start quickly, then make the server run on its own. Three changes:

1. **Spoken block:** Claude starts each reply with a short spoken version in `<spoken>…</spoken>`, then the full answer. Only the spoken part goes to Kokoro; the full answer shows on screen.
2. **Streaming:** the server reads `claude -p --output-format stream-json`, cuts the spoken block into sentences as they arrive, and makes audio for the first sentence while the rest is still coming. The PWA gets events over Server-Sent Events (SSE) and plays audio segments in order.
3. **Daily use:** launchd keeps the server running after reboots and crashes; old audio is cleaned up; a README covers setup.

The critical path is: **POST /api/turn returns runId at once -> PWA opens GET /api/turns/{id}/events -> `RUN_STARTED` -> `CUSTOM voice.transcript` -> `TEXT_MESSAGE_*` deltas (and `TOOL_CALL_*` while Claude uses tools) -> each finished spoken sentence -> Kokoro segment -> `CUSTOM voice.audio` -> PWA queues and plays -> `RUN_FINISHED` with the full reply**.

## Feature Metadata

**Feature Type:** Enhancement (Latency + Voice Quality) and Operations
**Complexity:** Large
**Primary Systems Affected:** `internal/agent/`, `internal/server/`, `internal/tts/`, `web/app.js`, new `internal/speech/`, new `deploy/`
**Dependencies:**
- Phases 1 and 2 complete
- Phase 1 timings in `../benchmarks/phase1.md`, Phase 2 device notes in `../benchmarks/phase2-device.md`
- Claude Code `--output-format stream-json --verbose --include-partial-messages`
- Go standard library `http.Flusher` for SSE; browser `EventSource`

**Needs Mac mini:** Tasks 7 and 8. **Needs iPhone:** Task 8.

**Change from the plan in `../main.md`:** step 6 said the server returns text and an audio URL together. Starting TTS on the first sentence (also in `../main.md`) needs a stream instead, so Phase 3 adds SSE. The Phase 1 synchronous response stays the default for `POST /api/turn`; streaming is turned on with `?stream=1` (decided 2026-12-11, review P9), so `curl` scripts and the Phase 2 PWA keep working until Task 5 switches the PWA over.

---

## Context References

### Mandatory Reading (MUST read before implementing)

- `../main.md` -- constraints: shorten long answers for speech; TTS on the first sentence
- `phase1-impl.md` -- agent wrapper, sidecar, log line format
- `phase2-impl.md` -- PWA state machine and single `<audio>` element
- `../benchmarks/phase1.md` -- which stage is slowest decides whether Task 6 is needed

### Files to Create

```
voice-server-test/
├── internal/
│   ├── speech/
│   │   ├── spoken.go            # <spoken> block extraction from a stream
│   │   ├── sentences.go         # sentence splitter for streaming text
│   │   └── *_test.go
│   ├── agent/stream.go          # stream-json reader
│   └── server/events.go         # turn registry + SSE handler
├── deploy/
│   └── com.wormholecowboy.voiceserver.plist
└── README.md                    # setup on the mini, phone install, daily use
```

### External Documentation (SHOULD read)

- [Claude Code headless: stream responses](https://code.claude.com/docs/en/headless#stream-responses) -- `stream_event` with `event.delta.type == "text_delta"`, final `result` message
- [MDN Server-sent events](https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events/Using_server-sent_events)
- [launchd.plist man page](https://www.manpagez.com/man/5/launchd.plist/) -- `KeepAlive`, `EnvironmentVariables`, `StandardErrorPath`

---

## Patterns to Follow

**Spoken block contract (appended system prompt):**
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

**Fallback when the run ends with no spoken audio at all:** speak the first two sentences of the cleaned final reply (the Phase 1 cleanup). Log `result.spokenFallback: true` so it shows in the JSONL.

**SSE events use AG-UI shapes (decided 2026-12-11), with no AG-UI SDK.** Each SSE frame is `data: <one JSON event>` followed by a blank line, with no `event:` field, so the type is in the JSON as AG-UI clients expect. Field names and types follow the [AG-UI events reference](https://docs.ag-ui.com/sdk/js/core/events); structs come from `internal/agui/events.go` (Phase 1). `threadId` = repo id, `runId` = turn id, `timestamp` = Unix ms on every event.
```
{"type":"RUN_STARTED","threadId":"ernie","runId":"t_…"}
{"type":"STEP_STARTED","stepName":"stt"}                     # also convert, claude, tts
{"type":"STEP_FINISHED","stepName":"stt"}
{"type":"CUSTOM","name":"voice.transcript","value":{"text":"what changed in the last commit"}}
{"type":"TEXT_MESSAGE_START","messageId":"m_…_0","role":"assistant"}
{"type":"TEXT_MESSAGE_CONTENT","messageId":"m_…_0","delta":"…"}   # display text only, spoken tags removed; delta never empty
{"type":"TEXT_MESSAGE_END","messageId":"m_…_0"}
{"type":"TOOL_CALL_START","toolCallId":"toolu_…","toolCallName":"Read","parentMessageId":"m_…_0"}
{"type":"TOOL_CALL_ARGS","toolCallId":"toolu_…","delta":"{\"file_path\":…"}
{"type":"TOOL_CALL_END","toolCallId":"toolu_…"}
{"type":"TOOL_CALL_RESULT","messageId":"m_…_tr0","toolCallId":"toolu_…","content":"…","role":"tool"}  # content cut to 2 KB
{"type":"CUSTOM","name":"voice.audio","value":{"seq":0,"url":"/audio/t_…_0.wav","text":"…"}}
{"type":"RUN_FINISHED","threadId":"ernie","runId":"t_…","result":{"reply":"…","spoken":"…","ms":{…},"sessionCostUsd":0.03},"usage":[…]}
{"type":"RUN_ERROR","message":"…","code":"claude"}
```
- Each assistant text block Claude writes is its own text message with a new `messageId`. A new message after a tool call replaces the old "reset" event: the PWA shows the newest assistant message as the reply.
- `voice.transcript` and `voice.audio` are `CUSTOM` because AG-UI has no event for a user's speech transcript or an audio clip.
- The last `RUN_FINISHED` or `RUN_ERROR` is also the turn's JSONL line (same shape as Phase 1, plus the fields Task 4 adds).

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
- IMPLEMENT: `type Spoken struct` fed with text chunks via `Write(chunk string)`; it emits two streams: spoken text (between the tags) and display text (everything else).
- IMPLEMENT: handle tags split across chunks (`<spo` + `ken>`).
- IMPLEMENT: if no `<spoken>` appears in the first 40 characters, switch to fallback mode.
- GOTCHA: never pass the literal tags to the screen or to TTS.

**Validation:**
```bash
go test ./internal/speech/ -run Spoken -v 2>&1 | tail -3
# Tests: tag split across chunks; missing block -> fallback; text after </spoken> goes to display only.
```

---

### Task 2: Streaming Sentence Splitter

**ID:** `phase3-task2`
**Complexity:** S
**Blocked By:** []

**Files:**
- CREATE: `internal/speech/sentences.go`, `internal/speech/sentences_test.go`

**Implementation Details:**
- IMPLEMENT: emit a sentence when `.`, `?` or `!` is followed by whitespace, or at end of input.
- IMPLEMENT: do not split on `e.g.`, `i.e.`, `vs.`, decimals (`3.5`), file names (`main.go`), or version numbers (`v1.0`).
- IMPLEMENT: merge a sentence shorter than 20 characters with the next one, so Kokoro is not called for "Sure."

**Validation:**
```bash
go test ./internal/speech/ -run Sentence -v 2>&1 | tail -3
```

---

### Task 3: Claude Stream Reader

**ID:** `phase3-task3`
**Complexity:** M
**Blocked By:** []

**Files:**
- CREATE: `internal/agent/stream.go`, `internal/agent/stream_test.go`
- CREATE: `testdata/claude-stream.jsonl` (recorded or hand-made sample), `testdata/bin/claude-stream` (fake that prints it slowly)

**Implementation Details:**
- IMPLEMENT: `AskStream(ctx, opts, onDelta func(string)) (Result, error)` running `claude -p … --output-format stream-json --verbose --include-partial-messages` with the Phase 1 flags, except that `--append-system-prompt` now carries the spoken-block contract from Patterns (it replaces the Phase 1 prompt for every turn, streaming or not).
- IMPLEMENT: read stdout line by line (`bufio.Scanner` with a 1 MB buffer); call `onDelta` for `type=="stream_event"` with `event.delta.type=="text_delta"` and `parent_tool_use_id == null`.
- IMPLEMENT: map Claude's stream to AG-UI events: a text `content_block_start` -> `TEXT_MESSAGE_START` (new `messageId`), each `text_delta` -> `TEXT_MESSAGE_CONTENT` (after spoken tags are removed; skip empty deltas, AG-UI requires non-empty), `content_block_stop` -> `TEXT_MESSAGE_END`; a `tool_use` `content_block_start` -> `TOOL_CALL_START` (`toolCallId` = Claude's `tool_use` id, `toolCallName` = tool name), `input_json_delta` -> `TOOL_CALL_ARGS`, its `content_block_stop` -> `TOOL_CALL_END`; each `tool_result` block in the following `user` message -> `TOOL_CALL_RESULT`.
- IMPLEMENT: take `session_id`, `result`, `total_cost_usd`, `is_error` from the `type=="result"` line. Use the last `result` line if more than one appears.
- IMPLEMENT: text from turns before a tool call also streams. Each text message gets a fresh `Spoken` parser; spoken sentences from every message go straight to the TTS queue (see Patterns). Only the display text after the last tool call is the final answer shown on screen and logged as `reply`. Start a new parser when a tool call starts; the PWA sees this as `TOOL_CALL_START` followed later by a new `TEXT_MESSAGE_START`. The earliest sign is a `stream_event` whose `event.type` is `content_block_start` with `event.content_block.type == "tool_use"`; the full `assistant` message with the `tool_use` block arrives after it.
- GOTCHA: do not hold spoken sentences back waiting for the last tool call; the stream gives no signal for it until the message ends (review P1). Spoken text without `<spoken>` tags in a pre-tool message is not spoken; only the end-of-run fallback speaks untagged text.

**Validation:**
```bash
go test ./internal/agent/ -run Stream -v 2>&1 | tail -3
# Tests: deltas in order; result fields parsed; subagent text (non-null parent_tool_use_id) ignored;
# AG-UI mapping: START/CONTENT/END pairs share a messageId, tool events share a toolCallId, no empty deltas;
# a <spoken> line before a tool call is sent to TTS at once; untagged pre-tool text is not spoken;
# a run with no <spoken> anywhere uses the fallback on the final reply.
```

---

### Task 4: Async Turns and SSE Endpoint

**ID:** `phase3-task4`
**Complexity:** M
**Blocked By:** [`phase3-task1`, `phase3-task2`, `phase3-task3`]

**Files:**
- CREATE: `internal/server/events.go`
- UPDATE: `internal/server/server.go`, `internal/tts/kokoro.go`

**Implementation Details:**
- IMPLEMENT: `POST /api/turn` without a query string keeps the Phase 1 behaviour (waits, returns the whole reply). `POST /api/turn?stream=1` checks what it can before answering (unknown repo 404, busy repo 409, upload too big 413, no `audio` or `text` 400), then starts the turn in a goroutine and returns `{"runId"}`. Errors after that arrive as a `RUN_ERROR` event.
- IMPLEMENT: an in-memory turn registry keeps each turn's events (buffered, so a client that connects late gets all of them) for 10 minutes after `RUN_FINISHED` or `RUN_ERROR`.
- IMPLEMENT: `GET /api/turns/{id}/events` writes `text/event-stream`, flushes after each event, sends a `: ping` comment every 15 s.
- IMPLEMENT: TTS queue per turn: spoken sentences -> `Speak` -> `audio/<turn>_<seq>.wav` -> `CUSTOM voice.audio` event. The sidecar mutex keeps one synthesis at a time.
- IMPLEMENT: the default (non-stream) request also speaks only the spoken block (or the fallback), as one file, so `curl` and the PWA hear the same thing.
- IMPLEMENT: the JSONL line's `result` gains `spoken`, `segments` (count), `spokenFallback`, `toolCalls` (names only, in order), and `ms.firstAudio` (time from upload received to first segment ready). The streamed events are not written to the log; only the final event is.
- GOTCHA: Tailscale Serve proxies SSE fine, but set `X-Accel-Buffering: no` and `Cache-Control: no-cache` anyway.
- GOTCHA: the server-wide `WriteTimeout` from Phase 1 also caps an SSE stream. In the events handler, use `http.NewResponseController(w).SetWriteDeadline` to push the deadline forward on each write.
- GOTCHA: the per-repo lock is held until `RUN_FINISHED` or `RUN_ERROR`, not until the POST returns.

**Validation:**
```bash
go test ./internal/server/ -v 2>&1 | tail -5
# httptest + fake streaming claude: events arrive in order; late subscriber gets all events;
# the default request still works unchanged; ?stream=1 returns runId at once; firstAudio recorded; every event has type + timestamp and camelCase fields.
```

---

### Task 5: PWA Streaming Playback

**ID:** `phase3-task5`
**Complexity:** M
**Blocked By:** [`phase3-task4`]

**Files:**
- UPDATE: `web/app.js`, `web/api.js`, `web/sw.js` (bump `CACHE_VERSION`)

**Implementation Details:**
- IMPLEMENT: post with `?stream=1`; after upload, open `EventSource('/api/turns/<id>/events')` and handle `onmessage` by `JSON.parse(e.data).type`: show `voice.transcript`, append `TEXT_MESSAGE_CONTENT` deltas to the current message, show a short status line for `TOOL_CALL_START` ("Reading main.go…" from `toolCallName` and args), queue `voice.audio` URLs by `seq`, close on `RUN_FINISHED` or `RUN_ERROR`. Ignore event types it doesn't know.
- IMPLEMENT: play the queue on the shared `<audio>` element: on `ended`, play the next segment; state stays `speaking` until the queue is empty and `RUN_FINISHED` has arrived.
- IMPLEMENT: on a new `TEXT_MESSAGE_START` after a tool call, replace the reply text shown so far with the new message (audio already queued keeps playing).
- IMPLEMENT: Stop button clears the queue.
- IMPLEMENT: if `EventSource` errors before `RUN_FINISHED`, fall back to fetching the turn from `/api/history` once and show it.
- GOTCHA: iOS may pause between segments for a moment; if gaps are noticeable in Task 8, have the server join the last segments into one file instead.

**Validation:**
```bash
node --check web/app.js && grep -q 'EventSource' web/app.js && echo "PASS"
```

---

### Task 6: Warm Whisper (Only If Needed)

**ID:** `phase3-task6`
**Complexity:** S
**Blocked By:** []

**Description:**
Do this task only if `../benchmarks/phase1.md` shows model load is a large part of `stt` (for example `stt` over about 1.5 s on short memos). whisper.cpp's `whisper-server` keeps small.en loaded.

**Implementation Details:**
- IMPLEMENT: config `whisper_mode: "cli" | "server"`; in server mode Go starts `whisper-server -m <model> --host 127.0.0.1 --port 8178` at startup (supervised like the Kokoro sidecar) and posts the wav to its `/inference` endpoint.
- GOTCHA: check the endpoint and form fields with `whisper-server --help` on the mini.

**Validation:**
```bash
go test ./internal/stt/ -v 2>&1 | tail -3
```

---

### Task 7: launchd, Cleanup and README

**ID:** `phase3-task7`
**Complexity:** S
**Blocked By:** [`phase3-task4`]
**Needs Mac mini:** yes

**Files:**
- CREATE: `deploy/com.wormholecowboy.voiceserver.plist`
- CREATE: `README.md`

**Implementation Details:**
- IMPLEMENT: LaunchAgent (runs as Brian, in his login session, so Claude's login is available): `ProgramArguments` = full path to `voiceserver serve -config …`; `KeepAlive` true; `RunAtLoad` true; `WorkingDirectory` = the repo checkout (for `tts/`); `StandardOutPath`/`StandardErrorPath` under `~/.voice-server/`; `EnvironmentVariables.PATH` including `/opt/homebrew/bin`.
- IMPLEMENT: install (on reinstall, run `launchctl bootout gui/$(id -u)/com.wormholecowboy.voiceserver` first, or `bootstrap` fails because it is already loaded):
  ```bash
  cp deploy/com.wormholecowboy.voiceserver.plist ~/Library/LaunchAgents/
  launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist
  launchctl kickstart -k gui/$(id -u)/com.wormholecowboy.voiceserver
  ```
- IMPLEMENT: cleanup: Phase 1 already deletes audio older than 14 days at startup; add the same every 24 h, and clear leftover files in `tmp/` at startup.
- IMPLEMENT: README sections: what it is, mini setup (Phase 1 Task 11), Tailscale Serve, add to home screen, config fields (including `allowed_logins`), `doctor`, logs, permission modes per repo, "New conversation", and "after a reboot, log in once at the mini".
- GOTCHA: launchd does not read shell profiles; every tool path in config should be absolute.
- GOTCHA: the mini must not sleep. System Settings -> Energy -> prevent automatic sleeping when the display is off.
- GOTCHA: a LaunchAgent in `gui/<uid>` starts only once Brian is logged in to the Mac, and the Claude login lives in his login keychain. Decided 2026-12-11 (review P3): keep FileVault on and no automatic login. After a reboot, Brian logs in once at the mini (or over Screen Sharing), and the server starts then. Set the Tailscale app to open at login. The README says this in its daily-use section.

**Validation:**
```bash
plutil -lint deploy/com.wormholecowboy.voiceserver.plist
launchctl print gui/$(id -u)/com.wormholecowboy.voiceserver | grep -q 'state = running' && echo "PASS: running"
# Reboot the mini and log in once; healthz then answers over the ts.net address without starting anything by hand.
```

---

### Task 8: Latency Check on the iPhone

**ID:** `phase3-task8`
**Complexity:** S
**Blocked By:** [`phase3-task5`, `phase3-task7`]
**Needs Mac mini and iPhone:** yes

**Implementation Details:**
- IMPLEMENT: 10 turns from the phone: 5 quick questions, 5 that make Claude read several files. Record `result.ms.firstAudio`, `result.ms.total`, whether the spoken block was used, and how the voice sounded.
- IMPLEMENT: write results to `docs/plan/benchmarks/phase3.md`, next to the Phase 1 numbers.
- Target: on quick questions, first audio within about 1.5 s of Claude's first spoken sentence finishing. Long tool-using turns are bound by Claude's own time.

**Validation:** results file exists and lists 10 turns.

---

## Validation Commands

### Level 1: Build and Syntax
```bash
go build ./... && go vet ./... && gofmt -l . | (! grep .)
for f in web/*.js; do node --check "$f" || echo "FAIL: $f"; done
plutil -lint deploy/*.plist   # macOS only
```

### Level 2: Unit Tests
```bash
go test ./... 2>&1 | tail -15
```

### Level 3: Streaming Smoke Test (Mac mini)
```bash
ID=$(curl -s -F repo=ernie -F text="Say hello in two sentences." "localhost:8080/api/turn?stream=1" | jq -r .runId)
curl -sN localhost:8080/api/turns/$ID/events | head -20
```

### Level 4: iPhone (Task 8)

---

## Phase Validation

- Replies start speaking before the full answer has finished
- Spoken audio is short and natural; the screen shows the full answer
- The server survives a reboot and a crash without manual steps
- Latency results written to `docs/plan/benchmarks/phase3.md`

---

## Confidence Score

**Score: 7/10**

**What would make this 10/10?**
- Gap 1: Claude may not always follow the `<spoken>` contract. **Resolution: fallback is built in and logged; tune the prompt from the logs.**
- Gap 2: tool-using turns stream text that is later superseded. **Resolution: on screen, the newest message replaces the old one; for speech, pre-tool spoken lines are wanted as progress cues (review P1).**

## Escalation Notes

- **SSE replaces "text and audio URL together"** from `../main.md` step 6. Brian should know this before Phase 3 starts; the sync endpoint stays for scripts.
- **If Kokoro sounds slow to start a sentence,** consider a shorter first spoken sentence in the prompt before changing code.
