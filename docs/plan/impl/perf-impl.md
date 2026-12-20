# Performance Implementation Plan: Faster Hold-to-Talk and Replies

**PRD Reference:** `../main.md`
**Source:** performance review of 2026-12-19 (findings F1-F12, below). Brian: "Make a plan to fix all 12 findings."
**Status:** Reviewed twice on 2026-12-19 (`../reviews/perf-plan-review.md`, R1-R32): obvious fixes written in; judgment calls J1-J6 decided by Brian on 2026-12-19 ("Take all six", the suggested defaults) and written into the tasks. Tasks 1 and 2 built 2026-12-19 on Brian's "Build the timing marks" (tested with fakes only), code reviewed 2026-12-19 (`../reviews/perf-timing-code-review.md`); Task 11's first-clip cut (with J2) built 2026-12-20 on Brian's "Start that fix" (`speech.CutFirst`, breaks `, ; : – — -`; build addition: no cut unless the rest is at least 15 bytes; lengths in bytes of the raw text; tested with fakes, code reviewed 2026-12-20 in `../reviews/perf-firstcut-code-review.md`); its warm-up and provider parts are not built. The iPhone and Tailscale steps are parked (Brian, 2026-12-20: desktop first). The rest waits on his go-ahead.
**Base:** Phases 1-3 and the integration tests, as on branch `claude/project-thread-8hik2r` (commit `22a5af5`).

## Overview

Make the app feel fast from the moment Brian holds the button to the moment he hears the first words. The work goes in six stages:

| Stage | Tasks | What it fixes | Needs |
|---|---|---|---|
| A. Measure | 1, 2 | No client timings exist; server timings miss Claude's start-up | iPhone + mini for the baseline run |
| B. Hold to talk, app open, playback | 3-7, 16 | F1, F2, F3, F10, F9 | iPhone for every check |
| C. Transcript | 8, 9 | F4, F5 | mini |
| D. Claude, first spoken words, log | 10-13 | F6 (small fixes), F7, F8, F12 | mini, iPhone for the listen check |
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

- CREATE: `scripts/stt-bench.sh` (Task 8), `testdata/bin/whisper-server` (fake, Task 8)
- UPDATE: `docs/plan/benchmarks/perf-device.md` (written with this plan; filled in by Brian)
- UPDATE: `web/app.js`, `web/api.js`, `web/sw.js`, `web/style.css`, `web/index.html` (timing line `<p id="timing">`, second audio element; bump `?v=` and `CACHE_VERSION` together, as `sw.js` says; the Go test checks they match)
- UPDATE: `tools/webtest/harness.mjs`, `tools/webtest/run.mjs`: fake recorder `start` event; `lostpointercapture` after every `pointerup` (as browsers do); fake `setTimeout`/`clearTimeout` driven by `advance()`, and `record()` advances past `RELEASE_TAIL_MS`; `play()` fires `playing`; a second audio element
- UPDATE: `internal/agui/events.go` (new `Timings` fields), `internal/agent/{claude,stream}.go`, `internal/server/{server,events}.go`, `internal/audio/{convert,wav}.go`, `internal/stt/whisper.go`, `internal/speech/sentences.go`, `internal/turnlog/turnlog.go`, `internal/config/config.go`, `config.example.json`, `internal/doctor/doctor.go`, `cmd/voiceserver/main.go`, `tts/kokoro_server.py`, `internal/tts/kokoro.go` and `kokoro_test.go` (provider arg), `testdata/bin/ffmpeg` (Task 9), `scripts/setup-mac.sh`, `scripts/phase1-timing.sh`, `README.md`
- UPDATE tests next to each file, and golden files with `go test -count=1 -tags integration ./internal/integration/ -run TestGolden -update` where event shapes change

## Patterns to Follow

- Every UI change goes through `setState` (`web/app.js:55`). New states are added to `STATES` and to `style.css`.
- New phone-side behaviour that iOS may break starts behind a URL setting kept in `localStorage`, like `?stream=0/1` (`readStreamSetting`, `web/app.js:174`). It becomes the default only after the iPhone check passes.
- New config keys go in `config.go`'s raw struct; the decoder refuses unknown keys, so `config.example.json` and `config_test.go` change with them.
- Every `agui.Timings` value for a stage that ran is stored as `max(ms, 1)`, as `firstAudio` is today, because `omitempty` drops a 0 ("did not run") and the goldens would flip between runs.
- Long-running helpers are supervised like the Kokoro sidecar (`internal/tts/kokoro.go`): start at server start, wait for ready, restart once on a crash.
- Keep dependencies minimal (`.mem/long.md` [arch]). No new Go modules, no JS libraries.

---

## Tasks

### Task 1: Timing Marks in the App

**ID:** `perf-task1` · **Complexity:** S · **Fixes:** measurement for all · **Blocked By:** none

**Description:** Record a timestamp (`performance.now()`) at each step of a turn on the phone and show the deltas with `?timing=1`.

**Implementation Details:**
- IMPLEMENT: a `marks` object per press in `web/app.js`: `press` (pointerdown), `micLive` (MediaRecorder `start` event), `release` (pointerup), `recStop` (recorder `stop` event), `uploaded` (`xhr.upload.onload`), `accepted` (202 answer), `firstEvent`, `transcript` (`voice.transcript`), `firstText` (first `TEXT_MESSAGE_CONTENT`), `firstAudioEvent` (first `voice.audio`), `clipReady` (first segment fetched), `firstPlay` (the audio element's `playing` event for seq 0), `done` (RUN_FINISHED). Plus `appReady` once per page load (button enabled), counted from `performance.timeOrigin`.
- IMPLEMENT: with `?timing=1` (kept in `localStorage` like `stream`; `?timing=0` turns it off), show one line in a new `<p id="timing">` under the reply (not `#note`, which `showReply` and `audioFailed` rewrite): `mic 420 · upload 90 · stt→text 3100 · first sound 4800 ms`, with the full list in `console.info`. Keep the last 20 turns' marks in `localStorage` key `timings` for copying from Web Inspector.
- IMPLEMENT: deltas only; never compare phone time with mini time.
- NOTE what each mark leaves out: `micLive` is the recorder's `start` event, not proof that sound flows (iOS may give silence first); `appReady` starts at page load, not the icon tap.
- GOTCHA: the marks must not change state or ordering. They are writes to one object, nothing else.

**Validation:**
- `node tools/webtest/run.mjs`: a new flow checks that every mark is set in order for a stream turn and that nothing is shown without `?timing=1`.
- iPhone: one turn with `?timing=1` shows the line.

### Task 2: Server Timings for Claude Start-up and Baseline Run

**ID:** `perf-task2` · **Complexity:** S · **Fixes:** measurement for F6, F7 · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT: new `agui.Timings` fields, stream turns only (the plain path buffers stdout), all ms from the spawn of the claude run that gave the result (after a `--resume` retry, from the second spawn): `claudeFirstLine` (first line that parses as stream-json `type: system`, so a hook or warning line does not count), `claudeFirstText` (first text delta), `claudeFirstSpoken` (first sentence handed to `q.add`). Also `firstAudioTTS`: Kokoro's time for seq 0, timed inside `Speak` after it holds the sidecar, so a wait behind another repo's clip is not counted. They go into `RUN_FINISHED.result.ms` and the log line, `omitempty`, each stored as `max(ms, 1)`.
- IMPLEMENT: `scripts/phase1-timing.sh` gets a `?stream=1` run that prints the new fields; the `jq` line in `phase3-device.md` prints them too.
- UPDATE: `docs/plan/benchmarks/perf-device.md` (already written) holds a baseline table (5 turns: 3 short questions, 1 that reads a file, 1 silent) holding the app marks from Task 1 and the server `ms` fields, plus `tailscale ping <iphone>` (direct or DERP, and ms).
- BRIAN: run the baseline on the mini and iPhone before Stage B lands, and paste the numbers.

**Validation:**
- `go test ./internal/agent/ ./internal/server/ -race` with a fake claude that sleeps before its first line: `claudeFirstLine` is at least the sleep, and a `FAKE_CLAUDE_HOOK_LINE` before it does not count; a lost-session retry is timed from the second spawn.
- Golden files refreshed; `node tools/webtest/run.mjs` passes.

### Task 3: Instant Press Feedback (F1 fix A)

**ID:** `perf-task3` · **Complexity:** S · **Blocked By:** Task 1

**Implementation Details:**
- IMPLEMENT: new state `starting`, set synchronously in `pointerdown` before `getUserMedia`. Status "Opening mic…", button in an amber "wait" look (`body[data-state="starting"] #talk`).
- IMPLEMENT: switch to `recording` (red, "Recording… talk now") on the MediaRecorder `start` event, not right after `recorder.start()`. The handler acts only if `recorder === r && pressing && press === pressSeq`, so a late `start` never sets `recording` over a release or a settle.
- IMPLEMENT: if no `start` event comes within 500 ms of `recorder.start()`, switch to `recording` anyway and set `micLive` then (marked as a fallback in the timing line).
- IMPLEMENT: on a release during `starting`, settle after 2 s even if `getUserMedia` has not answered (a permission prompt left up, an iOS stall), so `micBusy()` does not stay true; the late stream is closed by the existing `pressing`/`pressSeq` checks.
- IMPLEMENT: `settle()` and every early return in `pointerdown` leave `starting` as today's code leaves the press.
- GOTCHA: `micBusy()` must count `starting` too, so an answer that lands during it goes to history only (review C3 rule).

**Validation:**
- Web test: press shows `starting` at once; `recording` only after the fake recorder fires `start`; a late `start` after release changes nothing; no `start` gives `recording` after 500 ms; release during `starting` closes the mic and settles; a `getUserMedia` that never answers settles 2 s after release.
- iPhone: `?timing=1` shows `micLive - press`; Brian checks that the button changes at once.

### Task 4: Echo Cancellation Off and Audio Session Experiment (F2)

**ID:** `perf-task4` · **Complexity:** S · **Blocked By:** Task 1

**Implementation Details:**
- IMPLEMENT: setting `?ec=0/1` (default `1`, today's behaviour). With `ec=0`, `getUserMedia({audio: {echoCancellation: false, noiseSuppression: false, autoGainControl: false}})`.
- IMPLEMENT: one helper `setSession(kind)`: where `navigator.audioSession` exists (Safari 16.4+ ~), it sets `type = 'play-and-record'` before every `getUserMedia` and `type = 'playback'` after every mic close, behind `?session=1`. Tasks 5 and 16 use the same helper, so no path leaves the session at `playback` before a `getUserMedia`.
- IMPLEMENT: a test switch `?keepmic=1` that does not close the mic after recording, only for the iPhone check below. It is read from the URL only, never saved in `localStorage`, and shows "Test: mic kept open" in the status line, because it breaks review P2.

**Validation (iPhone only):**
- With `keepmic=1` and each of `ec=1`, `ec=0`, `ec=0&session=1`: does the reply play on the loudspeaker at normal volume? Record the result in `perf-device.md`.
- With `ec=0`: say the same 5 test phrases as with `ec=1`; compare transcripts (whisper quality without noise suppression) and `maxVolumeDb` (with auto-gain off, quiet speech may fall under the -40 dB gate and get "no speech").
- Decision for Brian after the check: which setting becomes the default. If any setting plays loud with the mic open, Task 5 can keep the mic warm with less risk.

### Task 5: Warm Mic While Idle (F1 fix B)

**ID:** `perf-task5` · **Complexity:** M · **Blocked By:** Task 3, Task 4 result

**Implementation Details:**
- IMPLEMENT: setting `?warmmic=1` (default off until the iPhone check passes). When the app is idle, visible and nothing plays, open the mic once and keep the stream. A press then makes a `MediaRecorder` on the open stream at once.
- IMPLEMENT: close the warm stream before every `playAudio` (reply and history), when the app is hidden, and after 2 minutes idle. Open it again when a clip ends and the app is idle.
- IMPLEMENT: one `warmPromise` for the warm `getUserMedia`. A press while it is out awaits it instead of calling `getUserMedia` again. When it resolves, close the stream at once unless the app is idle, visible and nothing plays; a `playAudio` while it is out marks it to be closed on arrival. This keeps P2 in the windows where the warm open is still in flight.
- IMPLEMENT: if the warm stream ends or goes quiet by itself (track `ended`, `mute`, or `readyState !== 'live'`: iOS took the mic for a call or Siri), drop it and fall back to today's open-on-press.
- IMPLEMENT: the mic is warmed only after the first successful press in this page session, so the app never shows a mic prompt with no press (J3).
- IMPLEMENT: on a history Play from idle, close the warm mic, wait for its tracks to end plus about 150 ms, then play, so iOS is back on the loudspeaker (J4).
- GOTCHA: the iOS mic indicator shows while the mic is warm. Brian decides if that is acceptable.
- GOTCHA: keep review P2's rule (mic closed while a reply plays). The warm mic never overlaps playback.

**Validation:**
- Web tests: warm stream opens on idle; closes before play; reopens after `ended`; press uses it without a `getUserMedia` call; hidden closes it; a press and a history Play while the warm open is out each leave no open mic during playback; a `mute` drops it; no warm open before the first press; a history Play waits for the close plus 150 ms.
- iPhone: `micLive - press` under ~100 ms ~; reply still loud on the loudspeaker; history Play from idle also loud; 10 turns in a row with no quiet playback.

### Task 6: Short Tail After Release (F3)

**ID:** `perf-task6` · **Complexity:** S · **Blocked By:** Task 3

**Implementation Details:**
- IMPLEMENT: `RELEASE_TAIL_MS = 200`. On `pointerup`, show "Sending…" at once, keep recording for the tail, then `recorder.stop()`. Hidden and the 120 s limit stop at once as today.
- IMPLEMENT: browsers fire `lostpointercapture` right after every `pointerup` when capture was set (`pointerdown` calls `setPointerCapture`). After `pointerup` starts the tail, ignore `lostpointercapture` and `pointercancel` for that press; they stop at once only while the press is still held.
- IMPLEMENT: clear the tail timer on every stop, and the timer stops only its own recorder (`if (recorder === r)`), so an old timer never stops a new press's recording.
- IMPLEMENT: `MIN_RECORDING_MS` counts from `micLive` to release, not including the tail.
- GOTCHA: a new press during the tail is refused because `recorder` is not null yet (`pointerdown` refuses while `pressing || recorder`).

**Validation:**
- Web test with fake timers: stop happens 200 ms after release even though `lostpointercapture` follows `pointerup`; a cancel while held stops at once; hidden during the tail stops at once and a new press then is not stopped by the old timer. Every existing flow still passes with `record()` advancing past the tail.
- iPhone: say 5 phrases that end in a file name ("open the config dot json"); compare the last word with and without the tail.

### Task 7: Fast App Open (F10)

**ID:** `perf-task7` · **Complexity:** S · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT (`web/sw.js`): stale-while-revalidate for the shell. Answer from the cache at once when a copy exists; fetch in the background and update the cache for the next open. First launch still waits for the network.
- IMPLEMENT (`web/app.js`): keep the repo list in `localStorage` key `repos`. On start, draw the picker and enable the button from it at once; then fetch `/api/info` and `/api/repos` at the same time but handled separately (an info failure keeps the fallback wait, as today). On the repos answer, redraw the picker only if the list changed, keep the current selection, and call `setState` only when the state is idle or error and `!micBusy()`, so it never overwrites `recording`, `sending` or `thinking`. A repos failure with a cached list keeps the list and shows a status line only; with no cached list it shows today's error and Retry.
- IMPLEMENT: history loads after the picker is drawn, as today.
- GOTCHA: a stale shell can now run for one launch after a deploy. The `?v=` version keys keep app.js and api.js matched, but the old app then talks to the new server. So server API changes stay backward compatible for one app version, and the app reloads itself on the service worker's `controllerchange` when it is idle (state idle, nothing playing, `!micBusy()`) (J6). Note it in README.
- GOTCHA: a press before `/api/repos` answers sends the saved repo; an unknown repo gets 404 and the normal error text.

**Validation:**
- Web tests: start with a saved repo list enables the button before any fetch resolves; info and repos are fetched in parallel; a changed list redraws the picker and keeps the selection; a repos answer during `recording` does not change the state; a repos failure keeps the cached list; an info failure alone changes nothing; a `controllerchange` reloads only when idle, and waits during a turn.
- iPhone: time from tap on the icon to "Hold to talk" with the mini reachable and with Tailscale off (Task 1's `appReady` mark, from page load).

### Task 8: Warm Whisper and Faster Decoding (F4)

**ID:** `perf-task8` · **Complexity:** M · **Blocked By:** Task 2 baseline

**Description:** Build Phase 3 Task 6 (warm whisper, `../impl/phase3-impl.md`) as written, plus decoding options.

**Implementation Details:**
- IMPLEMENT: Phase 3 Task 6 in full: `whisper_mode: "cli" | "server"`, `tools.whisper_server`, supervised `whisper-server` on `127.0.0.1:8178`, `/inference` with `response_format=text`, same `stt.Clean` and `ErrNoSpeech` rules, doctor check.
- IMPLEMENT: top-level config `whisper_beam_size` and `whisper_threads` (default: whisper's own), beside `whisper_model` and `whisper_mode`, passed as `-bs` and `-t` to both whisper-cli and whisper-server (J1).
- IMPLEMENT: `tools.whisper_server` is optional unless `whisper_mode` is `server` (the tools loop in `config.go` today makes every tool required, so it needs its own check).
- IMPLEMENT: config `debug.keep_wavs` (default false) keeps each turn's 16 kHz wav in `data/debug/` for the bench below. The daily audio cleanup also deletes `data/debug/` files older than 7 days (J1).
- IMPLEMENT: if whisper-server is down after its one restart, or its restart failed, that turn uses whisper-cli and adds a note (`whisper-server down, used whisper-cli`), so speech-to-text keeps working (J5).
- CREATE: `scripts/stt-bench.sh`: runs every kept wav through whisper-cli with model x beam variants (`small.en` f16 / q8_0 / q5_1, `-bs 5` / `-bs 1`, `-fa` if supported) and prints ms and the transcript per variant.
- UPDATE: `scripts/setup-mac.sh` can download the quantized small.en models.

**Validation:**
- `go test ./internal/stt/ ./internal/config/ ./internal/doctor/ -race`; a fake whisper-server in `testdata/bin` answers `/inference`; with it stopped, a turn falls back to the fake whisper-cli and logs the note.
- Mini: `stt` ms from Task 2 baseline vs server mode; `stt-bench.sh` on 10 kept memos. Brian picks the model and beam size from the table (accuracy vs ms).

### Task 9: Loudness Without a Second ffmpeg (F5)

**ID:** `perf-task9` · **Complexity:** S · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT: `audio.PeakDB(wav string) (float64, error)` reads the 16 kHz PCM file with `ReadWAV` and returns `20*log10(max|s|/32768)`, `-200` for all zeros or an empty data chunk. A missing data chunk (`ReadWAV` errors) or a fmt chunk that is not 16-bit PCM is an error.
- UPDATE: `runTurn` calls `PeakDB` in the `loudness` step instead of `MaxVolumeDB`. Only `runTurn` uses `MaxVolumeDB`, so remove it; keep `ParseMaxVolume` only if a test still needs it.
- UPDATE: `testdata/bin/ffmpeg` writes the 13 bytes `RIFF-fake-wav` today, so `ReadWAV` would fail every fake-tool turn. Conversion must write a valid 16 kHz mono s16 wav (as `fake_tts.sh` does) whose peak follows `FAKE_FFMPEG_MAX_VOLUME`. Update the tests that use it (`server_test.go`, `events_test.go`, `integration/server_test.go`, which asserts `maxVolumeDb == -12.3`) and refresh the goldens.

**Validation:**
- Unit tests with made wavs: full scale -> 0.0, half -> -6.02, a single sample at 1000 -> -30.3, zeros -> -200, empty data chunk -> -200, missing data chunk -> error, 8-bit or float wav -> error.
- `go test -race ./...` and the integration tests pass with the new fake ffmpeg.
- Mini: `loudness` ms drops to a few ms; `maxVolumeDb` in the log within ~0.1 dB of the old value for the same memo ~.

### Task 10: Claude Start-up Options (F6 small fixes)

**ID:** `perf-task10` · **Complexity:** S · **Blocked By:** Task 2 baseline

**Implementation Details:**
- IMPLEMENT: config `claude.model` (global, overridable per repo like `permission_mode`; `""` = Claude Code's default) -> `--model <name>`.
- IMPLEMENT: config `claude.strict_mcp` (bool, default false, per repo) -> `--strict-mcp-config` with no `--mcp-config`, so voice turns start no MCP servers.
- UPDATE: `doctor`'s `liveCheck` builds its own claude args today; it adds the effective `model` and `strict_mcp` flags for `repos[0]`.
- NOTE: hooks are not changed; their cost shows inside `claudeFirstLine`.
- GOTCHA: confirm both flags with `claude --help` on the mini before use.

**Validation:**
- `go test ./internal/agent/ ./internal/config/`: args include the flags only when set.
- Mini: `claudeFirstLine` and `claudeFirstText` from Task 2 with and without each option, 3 turns each. Brian picks the voice model (speed vs answer quality).

### Task 11: Faster First Kokoro Clip (F7)

**ID:** `perf-task11` · **Complexity:** S · **Blocked By:** Task 2 baseline

**Implementation Details:**
- IMPLEMENT (`tts/kokoro_server.py`): one warm-up `kokoro.create("Ready.")` before `{"ready": true}`, not written to disk.
- IMPLEMENT: config `kokoro.model` already picks the file; `setup-mac.sh` can fetch the int8 model. Config `kokoro.provider` (`""` or `coreml`) passed to the sidecar, which sets the ONNX provider if `kokoro_onnx` supports it (~; check its docs on the mini).
- IMPLEMENT (`internal/tts/kokoro.go`): pass `--provider` to the sidecar when set.
- IMPLEMENT (`internal/server/events.go`, `ttsQueue`): for seq 0 only, when the first sentence is over 80 characters, cut it at the first `, ` after 25 characters; the rest goes to the front of `pending` and is spoken alone as seq 1; batching of later sentences starts at seq 2, so the rest is ready when the short clip ends (J2).

**Validation:**
- `go test ./internal/server/ -race`: the long first sentence becomes two clips (seq 0 and seq 1, the rest alone); later sentences are not cut and are batched from seq 2.
- Mini: `firstAudioTTS` and the sidecar's own log line (`chars -> s audio in s`) for f32 / int8 / CoreML; Brian listens to the same 3 sentences in each and picks. He also listens for a gap or a falling tone at the comma cut.

### Task 12: Short First Sentence Goes Alone (F8)

**ID:** `perf-task12` · **Complexity:** S · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT: `speech.Splitter` gets `MinFirst int` (0 = use `MinSentence`). Each text block has its own `Splitter` (`internal/agent/stream.go:126`), so the parser sets `MinFirst = 6` only until its first `say()` of the turn. "Sure thing." is then the first clip; every later sentence, also after a tool call, keeps the 20-character join.

**Validation:**
- `go test ./internal/speech/ ./internal/agent/`: "Sure thing. Let me look at the server code." gives two sentences; "OK." alone still joins (under 6); a short sentence in the second text block (after a tool call) still joins.

### Task 13: Read Only the Log Tail (F12)

**ID:** `perf-task13` · **Complexity:** S · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT: `turnlog.LastSession` and `Recent` read the file backwards in 64 KB blocks and stop once they have their answer (the newest session or reset, or n history lines). Lines that do not parse are skipped as today. A line over `maxLine` (4 MB) is skipped (today it stops the scan, so the backwards read cannot match that case; this is the new rule).
- IMPLEMENT: keep `read` for logs under 256 KB, where the whole read is cheaper. The threshold is a package variable, so tests can force both paths.

**Validation:**
- Unit tests, run with the threshold at 0 and at its default: the same answers as today's code on 0, 1 and 5,000-line logs, a log with a partial last line, a reset after the last session, and a 3 MB single line; a 5 MB line is skipped.
- A benchmark (`go test -run '^$' -bench LastSession ./internal/turnlog/`) on a 10 MB log shows the tail read time.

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
- IMPLEMENT: chunk files expire after 5 minutes; same login check and cross-site guard as `/api/turn`. `max_upload_mb` caps all chunks of one `clientId` together, and `clientId` and `n` are checked with the existing patterns before any path is built.
- GOTCHA: Safari's MP4 chunks only make a valid file joined in order; never convert a single chunk.

**Validation:**
- Server tests: chunks out of order, a missing chunk (400), too large (413), expiry; integration test joins chunks and gets the same transcript as a single upload.
- iPhone: `uploaded - recStop` before and after.

### Task 16: Gapless Clip Playback (F9)

**ID:** `perf-task16` · **Complexity:** M · **Blocked By:** Task 4 result

**Implementation Details:**
- IMPLEMENT: a second audio element. While clip N plays on one, clip N+1 loads on the other (`src` set, `load()`); on `ended`, play the other at once. Both are unlocked in the `pointerup` gesture: the second `play()` starts only after the first one's promise settles, so iOS does not abort the first ~.
- IMPLEMENT: each element remembers its own clip; its `ended` and `error` handlers act only if that clip is `playing`. A preload error marks only that segment to play from the server URL; it never calls `audioFailed()` on the clip that is playing.
- IMPLEMENT: behind `?gapless=1` until the iPhone check passes. History clips keep the single element.
- GOTCHA: Stop, mute and the review C3/C4 rules apply to both elements.
- FALLBACK (only if gaps stay over ~80 ms): Web Audio with decoded buffers scheduled back to back. On iOS that needs `navigator.audioSession.type = 'playback'` (through Task 4's `setSession` helper), or the ring/silent switch mutes it ~.

**Validation:**
- Web tests: the next clip loads during the current one; Stop halts both; a muted turn plays nothing; a preload error on the idle element leaves the playing clip alone.
- iPhone: record the phone's speaker with the Mac's Voice Memos and measure the gap at each clip change, before and after.

### Task 17: After Run

**ID:** `perf-task17` · **Complexity:** S · **Blocked By:** every built task

**Implementation Details:**
- BRIAN: repeat the Task 2 baseline turns with the chosen settings and fill the "after" table in `perf-device.md`.
- UPDATE: `.mem/long.md` with the settings that became defaults.

## Validation Commands

### Level 1: Build and Syntax
```bash
gofmt -l .                     # prints nothing
go vet ./... && go vet -tags integration ./... && go build ./...
node --check web/*.js tools/webtest/*.mjs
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
- `firstPlay - (release + RELEASE_TAIL_MS)` lower than the baseline. The stage savings do not simply add up (some overlap), so compare the measured total, not a sum.
- No new quiet-playback cases in 10 turns in a row.

## Open Decisions for Brian

Judgment calls from the plan review (`../reviews/perf-plan-review.md`), all decided 2026-12-19 by Brian ("Take all six", the suggested defaults) and written into Tasks 5, 7, 8 and 11:

- **J1:** top-level `whisper_beam_size` and `whisper_threads`; debug wavs deleted after 7 days.
- **J2:** the rest of a cut first sentence is spoken alone as seq 1; batching from seq 2.
- **J3:** the warm mic opens only after the first successful press.
- **J4:** history Play from idle: close the mic, wait for the tracks to end plus ~150 ms, then play.
- **J5:** whisper-server down: that turn uses whisper-cli, with a note.
- **J6:** server stays backward compatible for one app version; the app reloads on `controllerchange` when idle.

Decisions after the device runs:

- Whether to build the gated tasks (14, 15) always, or only if the numbers call for them (the plan says: only if needed).
- After Task 4: which mic settings become the default.
- After Tasks 8, 10, 11: which whisper model and beam size, which Claude model for voice, which Kokoro model.
- After Task 5: whether the mic indicator while idle is acceptable.

## Confidence Score

7/10. The web and server changes are small and well covered by tests. The iOS audio behaviour (Tasks 4, 5, 16) and the Claude stream-json input (Task 14) can only be proven on the devices.
