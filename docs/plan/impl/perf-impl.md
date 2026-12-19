# Performance Implementation Plan: Faster Hold-to-Talk and Replies

**PRD Reference:** `../main.md`
**Source:** performance review of 2026-12-19 (findings F1-F12, below). Brian: "Make a plan to fix all 12 findings."
**Status:** Plan only, nothing built. Not reviewed yet. Brian approves before any code.
**Base:** Phases 1-3 and the integration tests, as on branch `claude/project-thread-8hik2r` (commit `22a5af5`).

## Overview

Make the app feel fast from the moment Brian holds the button to the moment he hears the first words. The work goes in five stages:

| Stage | Tasks | What it fixes | Needs |
|---|---|---|---|
| A. Measure | 1, 2 | No client timings exist; server timings miss Claude's start-up | iPhone + mini for the baseline run |
| B. Hold to talk, app open, playback | 3-7, 16 | F1, F2, F3, F10, F9 | iPhone for every check |
| C. Transcript | 8, 9 | F4, F5 | mini |
| D. Claude and the first spoken words | 10-13 | F6 (small fixes), F7, F8, F12 | mini, iPhone for the listen check |
| E. Larger changes, gated on Stage A numbers | 14, 15 | F6 (long-running claude), F11 | mini + iPhone |
| F. After run | 17 | Proves the whole plan | iPhone + mini |

Order reason: measure first, so every later task has a before and after number. Stage B is all in `web/` and is where Brian feels the delay most. Task 16 (gapless clips) is numbered last because it waits on Task 4's iPhone result, but it belongs to Stage B. Stages C and D are server changes that each save a known stage time. Stage E changes the architecture or adds server state, so it is built only if the numbers show the need.

**Critical path for felt latency:** press -> mic live -> speech -> release -> recorder stop -> upload done -> 202 -> convert -> loudness -> whisper -> claude spawn -> first text -> first spoken sentence -> Kokoro clip -> `voice.audio` -> clip fetch -> clip playing.

## Findings (from the 2026-12-19 review)

✓ = read in the code. ~ = inferred, not measured. No stage has been timed on the mini or iPhone yet.

| ID | Finding | Where | Est. gain |
|---|---|---|---|
| F1 | Mic opens fresh on every press; no visual change until it is live, so first words are lost | `web/app.js:424-492`, `web/style.css:113-127` ✓ | ~300-1000 ms of speech kept |
| F2 | `echoCancellation: true` likely puts iOS audio into call mode (maybe the quiet-earpiece bug) | `web/app.js:446-448` ✓, effect ~ | enables F1 warm mic |
| F3 | Recording stops at once on release; last syllable can be cut | `web/app.js:513-523` ✓ | fewer misheard last words |
| F4 | whisper-cli cold start per turn (model load), default beam search | `internal/stt/whisper.go:26-30` ✓, beam default ~ | ~0.5-2 s per turn |
| F5 | Second ffmpeg run only for loudness | `internal/server/server.go:544-556` ✓ | ~50-150 ms |
| F6 | New `claude -p --resume` per turn; no `--model`; MCP/hooks start each turn | `internal/agent/claude.go:102-115`, `stream.go:155` ✓, cost ~ | ~1-3 s to first token |
| F7 | Kokoro on CPU, no warm-up, whole sentence before the clip | `tts/kokoro_server.py:40-58` ✓ | ~0.3-1 s to first sound |
| F8 | First sentence under 20 characters waits for the next | `internal/speech/sentences.go:7,79` ✓ | ~0.3-0.8 s on short openers |
| F9 | Gap at each clip change: one `audio` element, src swap | `web/app.js:942-979,1081-1093` ✓ | ~100-300 ms per clip change |
| F10 | App open: shell waits up to 3 s for network; info then repos in series; button off until repos | `web/sw.js:174-192`, `web/app.js:136-172,75` ✓ | up to ~3 s on open |
| F11 | Upload starts only after release | `web/api.js:85-107` ✓, cost ~ | ~0-300 ms (only on a relayed path) |
| F12 | Whole JSONL log read and parsed every turn and history load | `internal/turnlog/turnlog.go:80-139` ✓ | small now, grows |

Already fine (✓, no change): the event stream opens while ffmpeg and whisper run; the Kokoro sidecar stays loaded; the first spoken sentence goes to TTS alone; reply text redraws at most once a frame.

## Files to Create or Update

- CREATE: `docs/plan/benchmarks/perf-device.md` (Stage A, F tables), `scripts/stt-bench.sh` (Task 8)
- UPDATE: `web/app.js`, `web/api.js`, `web/sw.js`, `web/style.css`, `web/index.html` (bump `?v=` and `CACHE_VERSION` together, as `sw.js` says; the Go test checks they match)
- UPDATE: `tools/webtest/harness.mjs`, `tools/webtest/run.mjs` (fake mic, fake recorder `start` event, timers, second audio element)
- UPDATE: `internal/agui/events.go` (new `Timings` fields), `internal/agent/{claude,stream}.go`, `internal/server/{server,events}.go`, `internal/audio/{convert,wav}.go`, `internal/stt/whisper.go`, `internal/speech/sentences.go`, `internal/turnlog/turnlog.go`, `internal/config/config.go`, `config.example.json`, `internal/doctor/doctor.go`, `cmd/voiceserver/main.go`, `tts/kokoro_server.py`, `scripts/setup-mac.sh`, `README.md`
- UPDATE tests next to each file, and golden files with `go test -tags integration ./internal/integration/ -run TestGolden -update` where event shapes change

## Patterns to Follow

- Every UI change goes through `setState` (`web/app.js:55`). New states are added to `STATES` and to `style.css`.
- New phone-side behaviour that iOS may break starts behind a URL setting kept in `localStorage`, like `?stream=0/1` (`readStreamSetting`, `web/app.js:174`). It becomes the default only after the iPhone check passes.
- New config keys go in `config.go`'s raw struct; the decoder refuses unknown keys, so `config.example.json` and `config_test.go` change with them.
- Long-running helpers are supervised like the Kokoro sidecar (`internal/tts/kokoro.go`): start at server start, wait for ready, restart once on a crash.
- Keep dependencies minimal (`.mem/long.md` [arch]). No new Go modules, no JS libraries.

---

## Tasks

### Task 1: Timing Marks in the App

**ID:** `perf-task1` · **Complexity:** S · **Fixes:** measurement for all · **Blocked By:** none

**Description:** Record a timestamp (`performance.now()`) at each step of a turn on the phone and show the deltas with `?timing=1`.

**Implementation Details:**
- IMPLEMENT: a `marks` object per press in `web/app.js`: `press` (pointerdown), `micLive` (MediaRecorder `start` event), `release` (pointerup), `recStop` (recorder `stop` event), `uploaded` (`xhr.upload.onload`), `accepted` (202 answer), `firstEvent`, `transcript` (`voice.transcript`), `firstText` (first `TEXT_MESSAGE_CONTENT`), `firstAudioEvent` (first `voice.audio`), `clipReady` (first segment fetched), `firstPlay` (the audio element's `playing` event for seq 0), `done` (RUN_FINISHED).
- IMPLEMENT: with `?timing=1` (kept in `localStorage` like `stream`; `?timing=0` turns it off), show one line under the reply: `mic 420 · upload 90 · stt→text 3100 · first sound 4800 ms`, with the full list in `console.info`. Keep the last 20 turns' marks in `localStorage` key `timings` for copying from Web Inspector.
- IMPLEMENT: deltas only; never compare phone time with mini time.
- GOTCHA: the marks must not change state or ordering. They are writes to one object, nothing else.

**Validation:**
- `node tools/webtest/run.mjs`: a new flow checks that every mark is set in order for a stream turn and that nothing is shown without `?timing=1`.
- iPhone: one turn with `?timing=1` shows the line.

### Task 2: Server Timings for Claude Start-up and Baseline Run

**ID:** `perf-task2` · **Complexity:** S · **Fixes:** measurement for F6, F7 · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT: new `agui.Timings` fields, all ms from the claude spawn: `claudeFirstLine` (first stdout line), `claudeFirstText` (first text delta), `claudeFirstSpoken` (first sentence handed to `q.add`). Also `firstAudioTTS` (time Kokoro took for seq 0). They go into `RUN_FINISHED.result.ms` and the log line, `omitempty`.
- IMPLEMENT: `scripts/phase1-timing.sh` and the `jq` line in `phase3-device.md` print the new fields.
- CREATE: `docs/plan/benchmarks/perf-device.md` with a baseline table (5 turns: 3 short questions, 1 that reads a file, 1 silent) holding the app marks from Task 1 and the server `ms` fields, plus `tailscale ping <iphone>` (direct or DERP, and ms).
- BRIAN: run the baseline on the mini and iPhone before Stage B lands, and paste the numbers.

**Validation:**
- `go test ./internal/agent/ ./internal/server/ -race` with a fake claude that sleeps before its first line: `claudeFirstLine` is at least the sleep.
- Golden files refreshed; `node tools/webtest/run.mjs` passes.

### Task 3: Instant Press Feedback (F1 fix A)

**ID:** `perf-task3` · **Complexity:** S · **Blocked By:** Task 1

**Implementation Details:**
- IMPLEMENT: new state `starting`, set synchronously in `pointerdown` before `getUserMedia`. Status "Opening mic…", button in an amber "wait" look (`body[data-state="starting"] #talk`).
- IMPLEMENT: switch to `recording` (red, "Recording… talk now") on the MediaRecorder `start` event, not right after `recorder.start()`.
- IMPLEMENT: `settle()` and every early return in `pointerdown` leave `starting` as today's code leaves the press.
- GOTCHA: `micBusy()` must count `starting` too, so an answer that lands during it goes to history only (review C3 rule).

**Validation:**
- Web test: press shows `starting` at once; `recording` only after the fake recorder fires `start`; release during `starting` closes the mic and settles as today.
- iPhone: `?timing=1` shows `micLive - press`; Brian checks that the button changes at once.

### Task 4: Echo Cancellation Off and Audio Session Experiment (F2)

**ID:** `perf-task4` · **Complexity:** S · **Blocked By:** Task 1

**Implementation Details:**
- IMPLEMENT: setting `?ec=0/1` (default `1`, today's behaviour). With `ec=0`, `getUserMedia({audio: {echoCancellation: false, noiseSuppression: false, autoGainControl: false}})`.
- IMPLEMENT: where `navigator.audioSession` exists (Safari 16.4+ ~), set `type = 'play-and-record'` before `getUserMedia` and `type = 'playback'` after `closeMic`, behind `?session=1`.
- IMPLEMENT: a test switch `?keepmic=1` that does not close the mic after recording, only for the iPhone check below.

**Validation (iPhone only):**
- With `keepmic=1` and each of `ec=1`, `ec=0`, `ec=0&session=1`: does the reply play on the loudspeaker at normal volume? Record the result in `perf-device.md`.
- With `ec=0`: say the same 5 test phrases as with `ec=1`; compare transcripts (whisper quality without noise suppression).
- Decision for Brian after the check: which setting becomes the default. If any setting plays loud with the mic open, Task 5 can keep the mic warm with less risk.

### Task 5: Warm Mic While Idle (F1 fix B)

**ID:** `perf-task5` · **Complexity:** M · **Blocked By:** Task 4 result

**Implementation Details:**
- IMPLEMENT: setting `?warmmic=1` (default off until the iPhone check passes). When the app is idle, visible and nothing plays, open the mic once and keep the stream. A press then makes a `MediaRecorder` on the open stream at once.
- IMPLEMENT: close the warm stream before every `playAudio` (reply and history), when the app is hidden, and after 2 minutes idle. Open it again when a clip ends and the app is idle.
- IMPLEMENT: if the warm stream ends by itself (track `ended`, iOS took the mic), drop it and fall back to today's open-on-press.
- GOTCHA: the iOS mic indicator shows while the mic is warm. Brian decides if that is acceptable.
- GOTCHA: keep review P2's rule (mic closed while a reply plays). The warm mic never overlaps playback.

**Validation:**
- Web tests: warm stream opens on idle; closes before play; reopens after `ended`; press uses it without a `getUserMedia` call; hidden closes it.
- iPhone: `micLive - press` under ~100 ms ~; reply still loud on the loudspeaker; 10 turns in a row with no quiet playback.

### Task 6: Short Tail After Release (F3)

**ID:** `perf-task6` · **Complexity:** S · **Blocked By:** Task 3

**Implementation Details:**
- IMPLEMENT: `RELEASE_TAIL_MS = 200`. On `pointerup`, show "Sending…" at once, keep recording for the tail, then `recorder.stop()`. `pointercancel`, `lostpointercapture`, hidden and the 120 s limit stop at once as today.
- IMPLEMENT: `MIN_RECORDING_MS` counts from `micLive` to release, not including the tail.
- GOTCHA: a new press during the tail is refused (the button is busy), as a press during `sending` is today.

**Validation:**
- Web test with fake timers: stop happens 200 ms after release; cancel stops at once.
- iPhone: say 5 phrases that end in a file name ("open the config dot json"); compare the last word with and without the tail.

### Task 7: Fast App Open (F10)

**ID:** `perf-task7` · **Complexity:** S · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT (`web/sw.js`): stale-while-revalidate for the shell. Answer from the cache at once when a copy exists; fetch in the background and update the cache for the next open. First launch still waits for the network.
- IMPLEMENT (`web/app.js`): keep the repo list in `localStorage` key `repos`. On start, draw the picker and enable the button from it at once; then fetch `/api/info` and `/api/repos` together (`Promise.all`) and update the picker if the list changed.
- IMPLEMENT: history loads after the picker is drawn, as today.
- GOTCHA: a stale shell can now run for one launch after a deploy. The `?v=` version keys keep app.js and api.js matched, so that is safe. Note it in README.
- GOTCHA: a press before `/api/repos` answers sends the saved repo; an unknown repo gets 404 and the normal error text.

**Validation:**
- Web tests: start with a saved repo list enables the button before any fetch resolves; info and repos are fetched in parallel; a changed list redraws the picker.
- iPhone: time from tap on the icon to "Hold to talk" with the mini reachable and with Tailscale off (Task 1 adds an `appReady` mark from page load).

### Task 8: Warm Whisper and Faster Decoding (F4)

**ID:** `perf-task8` · **Complexity:** M · **Blocked By:** Task 2 baseline

**Description:** Build Phase 3 Task 6 (warm whisper, `../impl/phase3-impl.md`) as written, plus decoding options.

**Implementation Details:**
- IMPLEMENT: Phase 3 Task 6 in full: `whisper_mode: "cli" | "server"`, `tools.whisper_server`, supervised `whisper-server` on `127.0.0.1:8178`, `/inference` with `response_format=text`, same `stt.Clean` and `ErrNoSpeech` rules, doctor check.
- IMPLEMENT: config `stt.beam_size` (default: whisper's own) and `stt.threads` (default: whisper's own), passed as `-bs` and `-t` to both whisper-cli and whisper-server.
- IMPLEMENT: config `debug.keep_wavs` (default false) keeps each turn's 16 kHz wav in `data/debug/` for the bench below.
- CREATE: `scripts/stt-bench.sh`: runs every kept wav through whisper-cli with model x beam variants (`small.en` f16 / q8_0 / q5_1, `-bs 5` / `-bs 1`, `-fa` if supported) and prints ms and the transcript per variant.
- UPDATE: `scripts/setup-mac.sh` can download the quantized small.en models.

**Validation:**
- `go test ./internal/stt/ ./internal/config/ ./internal/doctor/ -race`; a fake whisper-server in `testdata/bin` answers `/inference`.
- Mini: `stt` ms from Task 2 baseline vs server mode; `stt-bench.sh` on 10 kept memos. Brian picks the model and beam size from the table (accuracy vs ms).

### Task 9: Loudness Without a Second ffmpeg (F5)

**ID:** `perf-task9` · **Complexity:** S · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT: `audio.PeakDB(wav string) (float64, error)` reads the 16 kHz PCM file with `ReadWAV` and returns `20*log10(max|s|/32768)`, `-200` for all zeros or no samples (same rules as `ParseMaxVolume`).
- UPDATE: `runTurn` calls `PeakDB` in the `loudness` step instead of `MaxVolumeDB`. Keep `MaxVolumeDB` for doctor, or remove it if nothing else uses it.

**Validation:**
- Unit tests with made wavs: full scale -> 0.0, half -> -6.02, a single sample at 1000 -> -30.3, zeros -> -200, no data chunk -> -200.
- Mini: `loudness` ms drops to a few ms; `maxVolumeDb` in the log within ~0.1 dB of the old value for the same memo ~.

### Task 10: Claude Start-up Options (F6 small fixes)

**ID:** `perf-task10` · **Complexity:** S · **Blocked By:** Task 2 baseline

**Implementation Details:**
- IMPLEMENT: config `claude.model` (global, overridable per repo like `permission_mode`; `""` = Claude Code's default) -> `--model <name>`.
- IMPLEMENT: config `claude.strict_mcp` (bool, default false, per repo) -> `--strict-mcp-config` with no `--mcp-config`, so voice turns start no MCP servers.
- GOTCHA: confirm both flags with `claude --help` on the mini before use; `doctor -live` runs one turn with them.

**Validation:**
- `go test ./internal/agent/ ./internal/config/`: args include the flags only when set.
- Mini: `claudeFirstLine` and `claudeFirstText` from Task 2 with and without each option, 3 turns each. Brian picks the voice model (speed vs answer quality).

### Task 11: Faster First Kokoro Clip (F7)

**ID:** `perf-task11` · **Complexity:** S · **Blocked By:** Task 2 baseline

**Implementation Details:**
- IMPLEMENT (`tts/kokoro_server.py`): one warm-up `kokoro.create("Ready.")` before `{"ready": true}`, not written to disk.
- IMPLEMENT: config `kokoro.model` already picks the file; `setup-mac.sh` can fetch the int8 model. Config `kokoro.provider` (`""` or `coreml`) passed to the sidecar, which sets the ONNX provider if `kokoro_onnx` supports it (~; check its docs on the mini).
- IMPLEMENT (`internal/server/events.go`, `ttsQueue`): for seq 0 only, when the first sentence is over 80 characters, cut it at the first `, ` after 25 characters; the rest joins the queue as the next text.

**Validation:**
- `go test ./internal/server/ -race`: the long first sentence becomes two clips; later sentences are not cut.
- Mini: `firstAudioTTS` and the sidecar's own log line (`chars -> s audio in s`) for f32 / int8 / CoreML; Brian listens to the same 3 sentences in each and picks.

### Task 12: Short First Sentence Goes Alone (F8)

**ID:** `perf-task12` · **Complexity:** S · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT: `speech.Splitter` gets `MinFirst int` (0 = use `MinSentence`). The stream parser sets `MinFirst = 6`, so "Sure thing." is the first clip; later sentences keep the 20-character join.

**Validation:**
- `go test ./internal/speech/ ./internal/agent/`: "Sure thing. Let me look at the server code." gives two sentences; "OK." alone still joins (under 6).

### Task 13: Read Only the Log Tail (F12)

**ID:** `perf-task13` · **Complexity:** S · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT: `turnlog.LastSession` and `Recent` read the file backwards in 64 KB blocks and stop once they have their answer (the newest session or reset, or n history lines). Lines that do not parse are skipped as today.
- IMPLEMENT: keep `read` for tests and for logs under 256 KB, where the whole read is cheaper.

**Validation:**
- Unit tests: the same answers as today's code on 0, 1 and 5,000-line logs, a log with a partial last line, a reset after the last session, and a 3 MB single line.
- A benchmark test (`go test -bench LastSession`) on a 10 MB log shows the tail read time.

### Task 14: Long-running Claude per Repo (F6, larger fix, gated)

**ID:** `perf-task14` · **Complexity:** L · **Blocked By:** Tasks 2 and 10 numbers, Brian's go-ahead

**Gate:** build only if `claudeFirstLine` is still over ~1 s on the mini after Task 10. It changes the [arch] decision "`claude -p --resume` per turn".

**Implementation Details:**
- IMPLEMENT: per repo, one `claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages` process (plus today's flags), started on the first turn and kept. Each turn writes one user message line on stdin and reads until the `result` line; the same stream parser handles it.
- IMPLEMENT: the process ends after 10 minutes idle, on "New conversation", on a timeout (SIGINT, as today), and at server stop. The next turn starts a new process with `--resume <last session>`, so nothing is lost.
- IMPLEMENT: if the process dies mid-turn, the turn fails as today (RUN_ERROR, stage `claude`) and the next turn starts fresh.
- GOTCHA: check the stream-json input format and multi-turn behaviour with `scripts/record-claude.sh` on the mini first; record a two-turn stream into `testdata/`.
- GOTCHA: memory: each idle process holds Node (~150-300 MB ~) per repo.

**Validation:**
- Unit and integration tests with a fake claude that serves two turns on one process.
- Mini: `claudeFirstLine` on turn 2 vs Task 2 baseline; `--resume` still works after idle shutdown.

### Task 15: Upload While Recording (F11, gated)

**ID:** `perf-task15` · **Complexity:** M · **Blocked By:** Task 2 numbers, Brian's go-ahead

**Gate:** build only if `uploaded - recStop` median is over ~200 ms on the iPhone, or `tailscale ping` shows a relayed (DERP) path that cannot be made direct.

**Implementation Details:**
- IMPLEMENT: `MediaRecorder.start(500)`; each chunk is sent at once to `POST /api/uploads/{clientId}/{n}` (server appends to `tmp/upload-<clientId>`); on stop, the last chunk and `POST /api/turn` with `clientId` and `chunks=N` and no audio part. The server checks it has chunks 0..N-1, then runs the turn as today.
- IMPLEMENT: chunk files expire after 5 minutes; same login check, cross-site guard and size limit as `/api/turn`.
- GOTCHA: Safari's MP4 chunks only make a valid file joined in order; never convert a single chunk.

**Validation:**
- Server tests: chunks out of order, a missing chunk (400), too large (413), expiry; integration test joins chunks and gets the same transcript as a single upload.
- iPhone: `uploaded - recStop` before and after.

### Task 16: Gapless Clip Playback (F9)

**ID:** `perf-task16` · **Complexity:** M · **Blocked By:** Task 4 result

**Implementation Details:**
- IMPLEMENT: a second audio element. While clip N plays on one, clip N+1 loads on the other (`src` set, `load()`); on `ended`, play the other at once. Both are unlocked in the same `pointerup` gesture.
- IMPLEMENT: behind `?gapless=1` until the iPhone check passes. History clips keep the single element.
- GOTCHA: Stop, mute and the review C3/C4 rules apply to both elements.
- FALLBACK (only if gaps stay over ~80 ms): Web Audio with decoded buffers scheduled back to back. On iOS that needs `navigator.audioSession.type = 'playback'`, or the ring/silent switch mutes it ~.

**Validation:**
- Web tests: the next clip loads during the current one; Stop halts both; a muted turn plays nothing.
- iPhone: record the phone's speaker with the Mac's Voice Memos and measure the gap at each clip change, before and after.

### Task 17: After Run

**ID:** `perf-task17` · **Complexity:** S · **Blocked By:** every built task

**Implementation Details:**
- BRIAN: repeat the Task 2 baseline turns with the chosen settings and fill the "after" table in `perf-device.md`.
- UPDATE: `.mem/long.md` with the settings that became defaults.

## Validation Commands

### Level 1: Build and Syntax
```bash
go vet ./... && go build ./...
node --check web/*.js
npx eslint web/*.js   # as in earlier reviews; no config file in the repo
```

### Level 2: Unit and Web Tests
```bash
go test -race ./...
node tools/webtest/run.mjs
```

### Level 3: Integration
```bash
go test -tags integration -race ./internal/integration/
```

### Level 4: Mac mini and iPhone
Steps and tables in `../benchmarks/perf-device.md`.

## Phase Validation

The plan worked when the "after" table shows, for the same 5 turns:
- `micLive - press` under ~150 ms (warm mic) or the button changes at once with no lost first word (fix A only).
- `stt` down by the model-load share found in Task 8.
- `firstPlay - release` lower than the baseline by the sum of the stage savings.
- No new quiet-playback cases in 10 turns in a row.

## Open Decisions for Brian

- Whether to build the gated tasks (14, 15) always, or only if the numbers call for them (the plan says: only if needed).
- After Task 4: which mic settings become the default.
- After Tasks 8, 10, 11: which whisper model and beam size, which Claude model for voice, which Kokoro model.
- After Task 5: whether the mic indicator while idle is acceptable.

## Confidence Score

7/10. The web and server changes are small and well covered by tests. The iOS audio behaviour (Tasks 4, 5, 16) and the Claude stream-json input (Task 14) can only be proven on the devices.
