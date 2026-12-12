# Phase 1 Implementation Plan: Voice Turn Pipeline (Server Only)

**PRD Reference:** `../main.md`
**Status:** Tasks 1-10 built 2026-12-12 (tests pass with fake tools). Tasks 11-12 wait on the Mac mini: `scripts/setup-mac.sh`, `scripts/phase1-timing.sh`.

## Overview

Build the Go server that turns one recorded voice memo into one spoken reply from Claude, inside a chosen repo. No phone and no PWA yet. Everything is driven with `curl` on the Mac mini, so each stage can be tested and timed alone before the iPhone is involved.

The critical path is: **POST audio + repo id -> save upload -> ffmpeg to 16 kHz mono wav -> whisper.cpp small.en -> `claude -p` in the repo folder (resume that repo's session) -> Kokoro sidecar makes reply audio -> append one JSONL line (an AG-UI-shaped `RUN_FINISHED` event) -> return `{runId, transcript, reply, audioUrl}`**.

Phase 1 returns the whole reply at once. Streaming and first-sentence TTS come in Phase 3. The PWA and Tailscale Serve come in Phase 2.

## Feature Metadata

**Feature Type:** New Capability (Backend Pipeline)
**Complexity:** Medium
**Primary Systems Affected:** all new: `cmd/`, `internal/`, `tts/`
**Dependencies:**
- No prior phases required (this is Phase 1)
- Go 1.22+ (uses `net/http` method patterns such as `"POST /api/turn"`)
- ffmpeg, whisper.cpp (`whisper-cli`), uv (to run the Kokoro sidecar), Claude Code CLI logged in with Brian's subscription
- Models: `ggml-small.en.bin` (about 470 MB), `kokoro-v1.0.onnx` + `voices-v1.0.bin` (about 350 MB together)
- Python 3.10 to 3.13 for kokoro-onnx (uv fetches one if needed)

**Needs Mac mini:** Tasks 11 and 12 (installs, model downloads, real end-to-end run and timing). Tasks 1 to 10 can be built and unit-tested anywhere with fake tools.

---

## Context References

### Mandatory Reading (MUST read before implementing)

- `../main.md` (full file)
  - Why: Goal, decisions (no local LLM, no LiveKit/WebRTC, PWA, one Go binary + CLI tools, JSONL, small.en, Kokoro), pipeline steps, constraints.
- `../../.mem/long.md`
  - Why: Same decisions in short form, plus the perf note (STT and TTS native, about 3 GB total).

### Files to Create

```
voice-server-test/
├── go.mod                          # module github.com/wormholecowboy/voice-server-test, no third-party deps
├── .gitignore
├── config.example.json             # documented example config
├── cmd/voiceserver/main.go         # flags, "serve" and "doctor" subcommands
├── internal/
│   ├── agui/events.go              # AG-UI event structs (RUN_STARTED, RUN_FINISHED, RUN_ERROR, TEXT_MESSAGE_*, TOOL_CALL_*, CUSTOM)
│   ├── config/config.go            # load + validate config.json, ~ expansion
│   ├── config/config_test.go
│   ├── run/run.go                  # exec helper: timeout, stdout/stderr capture
│   ├── audio/convert.go            # ffmpeg -> 16 kHz mono wav
│   ├── stt/whisper.go              # whisper-cli wrapper
│   ├── agent/claude.go             # claude -p wrapper, JSON result parsing
│   ├── turnlog/turnlog.go          # per-repo JSONL append/read
│   ├── tts/kokoro.go               # client + supervisor for the Python sidecar
│   ├── doctor/doctor.go            # setup checks for the "doctor" subcommand
│   ├── server/server.go            # HTTP handlers, per-repo lock
│   └── */..._test.go               # unit tests, using fake tools
├── tts/
│   ├── pyproject.toml              # kokoro-onnx, soundfile; requires-python >=3.10,<3.14
│   └── kokoro_server.py            # long-running sidecar, JSON lines on stdin/stdout
└── testdata/
    ├── bin/                        # fake ffmpeg, whisper-cli, claude, python sidecar (shell scripts)
    ├── config.fake.json            # points every tool at testdata/bin/*; used by doctor and serve smoke tests
    └── sample.m4a                  # optional tiny clip; the fake ffmpeg ignores content, so tests can upload any bytes
```

Runtime data (not in the repo), default `~/.voice-server/`:

```
~/.voice-server/
├── config.json
├── logs/<repo-id>.jsonl            # one line per turn
├── audio/<turn-id>.wav             # reply audio served at /audio/<turn-id>.wav
└── tmp/                            # uploads and converted wav, deleted after each turn
```

### External Documentation (SHOULD read)

- [Claude Code headless mode](https://code.claude.com/docs/en/headless)
  - Why: `-p`, `--output-format json` (fields `result`, `session_id`, `total_cost_usd`), `--resume <session_id>`, `--permission-mode`, `--allowedTools`, `--permission-prompts none`, `--append-system-prompt`.
- [whisper.cpp README](https://github.com/ggml-org/whisper.cpp)
  - Why: `whisper-cli` flags, model download script, Metal on Apple Silicon.
- [kokoro-onnx on PyPI](https://pypi.org/project/kokoro-onnx/) and its `examples/save.py`
  - Why: model file names (`kokoro-v1.0.onnx`, `voices-v1.0.bin`), the `Kokoro(...).create(...)` call.
- [Kokoro voices list](https://huggingface.co/hexgrad/Kokoro-82M/blob/main/VOICES.md)
  - Why: voice ids (for example `af_heart`).

---

## Patterns to Follow

> Greenfield project. These patterns set the conventions for all later phases.

**Every external tool goes through `internal/run`, with its path from config:**
```go
// run.Cmd runs a tool with a timeout. The error includes the last 2 KB of stderr,
// so a failure names what broke. No shell; arguments are passed as a slice.
out, err := run.Cmd(ctx, run.Opts{
    Path:    cfg.Tools.Whisper,
    Args:    []string{"-m", cfg.WhisperModel, "-f", wavPath, "-l", "en", "-nt", "-np"},
    Dir:     "",               // working directory, used for claude
    Timeout: 60 * time.Second,
})
```

**Fake tools make the whole pipeline testable without models:**
```bash
# testdata/bin/claude  (chmod +x) -- prints a canned JSON result
#!/bin/sh
echo '{"type":"result","subtype":"success","result":"Fake reply.","session_id":"sess-fake-1","total_cost_usd":0}'
```
Tests set `cfg.Tools.*` to `testdata/bin/*`. CI and cloud sessions never need ffmpeg, whisper, Kokoro or a Claude login.

**Errors name the stage. No silent fallbacks:**
```go
type StageError struct {
    Stage string // "upload" | "convert" | "stt" | "claude" | "tts" | "log"
    Err   error
}
// HTTP response on failure: 4xx/5xx with {"error": "...", "stage": "stt"}
// The failed turn is still logged with "error" set.
```

**Stage timings are always recorded** (milliseconds per stage, in the JSONL line). Phase 3 tuning depends on them.

**Naming:** Go standard (`camelCase`, exported `PascalCase`), package names one lowercase word, files `snake_case.go` only when needed. JSON on the wire and in the log uses camelCase field names, to match AG-UI (decided 2026-12-11). `config.json` keeps its snake_case keys.

**AG-UI event shapes, no AG-UI dependency (decided 2026-12-11):** the turn log (this phase) and the Phase 3 stream use event names and fields from the [AG-UI spec](https://docs.ag-ui.com/concepts/events): `type` in SCREAMING_SNAKE_CASE, camelCase fields, `timestamp` in Unix milliseconds. `threadId` is the repo id (one conversation per repo) and `runId` is the turn id. Anything AG-UI has no event for goes in a `CUSTOM` event with `name` prefixed `voice.`. The Go structs live in one file, `internal/agui/events.go`, so Phase 3 reuses them.

**Dependencies:** standard library only in Go. Python only inside `tts/`.

---

## Tasks

### Task 1: Project Scaffolding

**ID:** `phase1-task1`
**Complexity:** S
**Blocked By:** []

**Description:**
Create the Go module, the command entry point with `serve` and `doctor` subcommands (stubs), `.gitignore` and `config.example.json`.

**Files:**
- CREATE: `go.mod` -- `module github.com/wormholecowboy/voice-server-test`, `go 1.22`
- CREATE: `cmd/voiceserver/main.go` -- `voiceserver serve` and `voiceserver doctor`, each with its own flag set that takes `-config` (default `~/.voice-server/config.json`) after the subcommand, e.g. `voiceserver doctor -config x.json`; `-h` prints the subcommands
- CREATE: `.gitignore` -- `/voiceserver`, `*.wav`, `.venv/`, `__pycache__/`, `.DS_Store`, `testdata/.data/`
- CREATE: `config.example.json`

**Implementation Details:**
- IMPLEMENT: `config.example.json`:
  ```json
  {
    "listen": "127.0.0.1:8080",
    "data_dir": "~/.voice-server",
    "repos": [
      { "id": "ernie", "path": "~/code/ernie" }
    ],
    "tools": {
      "ffmpeg": "/opt/homebrew/bin/ffmpeg",
      "whisper": "/opt/homebrew/bin/whisper-cli",
      "claude": "claude",
      "uv": "/opt/homebrew/bin/uv"
    },
    "whisper_model": "~/models/whisper/ggml-small.en.bin",
    "kokoro": {
      "model": "~/models/kokoro/kokoro-v1.0.onnx",
      "voices": "~/models/kokoro/voices-v1.0.bin",
      "voice": "af_heart",
      "speed": 1.0
    },
    "claude": {
      "timeout_seconds": 300,
      "permission_mode": "acceptEdits",
      "allowed_tools": ""
    },
    "max_upload_mb": 25,
    "min_max_volume_db": -40,
    "allowed_logins": []
  }
  ```
- GOTCHA: `listen` stays on `127.0.0.1`. Tailscale Serve (Phase 2) is the only way in from the phone. Never bind `0.0.0.0`.
- GOTCHA: a repo can override `claude.permission_mode` and `claude.allowed_tools` with its own fields of the same names. The default is `acceptEdits` (decided 2026-12-11, see Escalation Notes).

**Validation:**
```bash
go build ./... && echo "PASS: builds" || echo "FAIL: build"
go vet ./... && echo "PASS: vet" || echo "FAIL: vet"
go build -o voiceserver ./cmd/voiceserver   # `go build ./...` alone writes no binary
./voiceserver -h 2>&1 | grep -q serve && echo "PASS: serve listed" || echo "FAIL: no serve"
python3 -c "import json;json.load(open('config.example.json'))" && echo "PASS: example config is JSON"
```

---

### Task 2: Config Loading and Validation

**ID:** `phase1-task2`
**Complexity:** S
**Blocked By:** [`phase1-task1`]

**Description:**
Load `config.json`, expand `~`, apply defaults, and validate. Fail fast with a message that names the field.

**Files:**
- CREATE: `internal/config/config.go`
- CREATE: `internal/config/config_test.go`

**Implementation Details:**
- IMPLEMENT: `type Config struct` mirroring the example; `type Repo struct { ID, Path, PermissionMode, AllowedTools string }`.
- IMPLEMENT: `Load(path string) (*Config, error)`; defaults: `listen` `127.0.0.1:8080`, `data_dir` `~/.voice-server`, `claude.timeout_seconds` 300, `max_upload_mb` 25, `kokoro.voice` `af_heart`, `kokoro.speed` 1.0, `claude.permission_mode` `acceptEdits` (only when the field is absent; an empty string means read-only), `min_max_volume_db` -40, `allowed_logins` empty (no login check; Phase 2 Task 7 fills it).
- IMPLEMENT: `Repo(id string) (Repo, bool)`; `EffectiveClaude(repo) (permissionMode, allowedTools string)` (repo value wins, else global).
- IMPLEMENT: a path value that starts with `./` or `../` (or is `.` or `..`) resolves against the config file's folder, so `testdata/config.fake.json` can point at `./bin/ffmpeg` and the checkout. A bare name such as `claude` is looked up on `PATH`.
- IMPLEMENT: validation: repo ids match `^[a-z0-9][a-z0-9-]*$` and are unique; repo paths are absolute after expansion and resolution. Do not check that files exist here; `doctor` does that.
- GOTCHA: the repo id is used in file names (`logs/<id>.jsonl`). The regex keeps path traversal out.

**Validation:**
```bash
go test ./internal/config/ -run . -v 2>&1 | tail -5
# Tests cover: defaults applied, ~ expanded, duplicate id rejected, bad id ("../x") rejected,
# repo override of permission_mode wins over global; ./ path resolved against the config folder.
```

---

### Task 3: Exec Helper

**ID:** `phase1-task3`
**Complexity:** S
**Blocked By:** [`phase1-task1`]

**Description:**
One function that runs every external tool: context timeout, captured stdout, last 2 KB of stderr in the error, optional working directory and stdin.

**Files:**
- CREATE: `internal/run/run.go`
- CREATE: `internal/run/run_test.go`

**Implementation Details:**
- IMPLEMENT: `Cmd(ctx, Opts) ([]byte, error)` with `exec.CommandContext`, separate stdout/stderr buffers. `Opts.WaitDelay` sets `cmd.WaitDelay`: 2 s by default, 10 s for `claude` (review P7), so Claude has time to end its turn after SIGINT before Go force-kills it.
- IMPLEMENT: on timeout return an error that says `timed out after Ns`.
- GOTCHA: when Go kills `claude` on timeout it sends SIGKILL by default. Set `cmd.Cancel` to send SIGINT first so Claude Code ends the turn cleanly (the headless docs say SIGTERM leaves the turn unfinished; SIGINT ends it).

**Validation:**
```bash
go test ./internal/run/ -v 2>&1 | tail -5
# Tests: success returns stdout; non-zero exit error contains stderr text; timeout error says "timed out";
# a fake that traps SIGINT and exits after 3 s is not killed early when WaitDelay is 10 s.
```

---

### Task 4: Audio Conversion (ffmpeg)

**ID:** `phase1-task4`
**Complexity:** S
**Blocked By:** [`phase1-task3`]

**Description:**
Turn any upload (Safari gives MP4/AAC, other browsers WebM/Opus) into 16 kHz mono 16-bit wav for whisper.cpp.

**Files:**
- CREATE: `internal/audio/convert.go`
- CREATE: `internal/audio/convert_test.go`
- CREATE: `testdata/bin/ffmpeg` (fake: writes a placeholder file to the last argument; the fake whisper-cli never reads it, so no wav fixture is committed)

**Implementation Details:**
- IMPLEMENT: `ToWav16k(ctx, ffmpegPath, in, out string) error` running
  `ffmpeg -nostdin -hide_banner -loglevel error -y -i <in> -ar 16000 -ac 1 -c:a pcm_s16le <out>`
- IMPLEMENT: timeout 30 s.
- IMPLEMENT: `MaxVolumeDB(ctx, ffmpegPath, wav string) (float64, error)` running `ffmpeg -nostdin -hide_banner -i <wav> -af volumedetect -f null -` and reading `max_volume: -NN.N dB` from stderr (review P6). The server calls it after conversion; if the loudest point is below `min_max_volume_db` (config, default `-40`), it treats the memo as no speech (`ErrNoSpeech`) and skips whisper and Claude. whisper can invent words like "Thank you." on near-silence, so this check comes first.
- GOTCHA: do not trust the upload's file extension. ffmpeg probes the content.
- GOTCHA: tune `min_max_volume_db` on the mini in Task 12 with a quiet room, a whisper and normal speech; log `maxVolumeDb` in the turn's `result` so tuning has data.

**Validation:**
```bash
go test ./internal/audio/ -v 2>&1 | tail -3
# Tests: volumedetect stderr parsed (fake ffmpeg prints a sample); below threshold -> ErrNoSpeech.
```

---

### Task 5: Transcription (whisper.cpp small.en)

**ID:** `phase1-task5`
**Complexity:** S
**Blocked By:** [`phase1-task3`]

**Description:**
Run `whisper-cli` on the wav and return clean text.

**Files:**
- CREATE: `internal/stt/whisper.go`
- CREATE: `internal/stt/whisper_test.go`
- CREATE: `testdata/bin/whisper-cli` (fake: prints ` [BLANK_AUDIO]` or a fixed sentence, picked by an env var)

**Implementation Details:**
- IMPLEMENT: `Transcribe(ctx, whisperPath, modelPath, wav string) (string, error)` running
  `whisper-cli -m <model> -f <wav> -l en -nt -np`
- IMPLEMENT: trim, join lines with spaces, remove markers such as `[BLANK_AUDIO]`, `(silence)`, `[MUSIC]`.
- IMPLEMENT: if the result is empty, return `StageError{Stage:"stt", Err: ErrNoSpeech}` so the server answers "I didn't catch that" instead of calling Claude.
- GOTCHA: flag names have changed across whisper.cpp releases (`main` became `whisper-cli`). Confirm with `whisper-cli --help` on the mini during Task 11 and fix here if needed.
- GOTCHA: timeout 60 s. A two-minute memo on small.en with Metal should take a few seconds.

**Validation:**
```bash
go test ./internal/stt/ -v 2>&1 | tail -3
# Tests: normal text trimmed; [BLANK_AUDIO] gives ErrNoSpeech; multi-line output joined.
```

---

### Task 6: Turn Log (JSONL)

**ID:** `phase1-task6`
**Complexity:** S
**Blocked By:** [`phase1-task2`]

**Description:**
Append one JSON line per turn to `logs/<repo-id>.jsonl`, read the last session id, and read recent history. The log is the only store: the session id for `--resume` comes from the last successful line.

**Files:**
- CREATE: `internal/turnlog/turnlog.go`
- CREATE: `internal/turnlog/turnlog_test.go`

**Implementation Details:**
- IMPLEMENT: still one line per turn (as in `../main.md`). Each line is one AG-UI event: `RUN_FINISHED` for a turn that worked, `RUN_ERROR` for one that failed. Turn details go in `result` (or `metadata` for errors, since `RUN_ERROR` has no `threadId`/`runId` fields of its own):
  ```json
  {"type":"RUN_FINISHED","timestamp":1765530902000,"threadId":"ernie","runId":"t_20261212T091502_3fa9",
   "result":{"sessionId":"…","transcript":"what changed in the last commit","reply":"…",
     "audio":"t_20261212T091502_3fa9.wav",
     "ms":{"convert":180,"stt":900,"claude":7400,"tts":1100,"total":9600},
     "sessionCostUsd":0.03,"note":""}}
  {"type":"RUN_ERROR","timestamp":1765531000000,"message":"whisper-cli exited 1: …","code":"stt",
   "metadata":{"threadId":"ernie","runId":"t_20261212T091650_a01c","transcript":"","ms":{"convert":170}}}
  ```
- IMPLEMENT: `code` on `RUN_ERROR` is the stage name (`upload`, `convert`, `stt`, `claude`, `tts`, `log`).
- IMPLEMENT: add `usage` on `RUN_FINISHED` when Claude's JSON result has a `usage` block, mapped to AG-UI `TokenUsage` (`inputTokens`, `outputTokens`, `cachedInputTokens`, `cacheWriteInputTokens`).
- IMPLEMENT: `Append(dataDir, line)` opens with `O_APPEND|O_CREATE|O_WRONLY`, writes one marshalled line plus `\n`, under a package mutex.
- IMPLEMENT: `LastSession(dataDir, repo) string` reads lines from the end and returns `result.sessionId` from the newest `RUN_FINISHED` line (`RUN_ERROR` lines are skipped). It stops and returns "" if it meets a `{"type":"CUSTOM","name":"voice.sessionReset","value":{"threadId":"<repo>"}}` line first, so the next turn starts a new Claude conversation (review P5; the button is Phase 2 Task 6).
- IMPLEMENT: `ResetSession(dataDir, repo)` appends that `voice.sessionReset` line.
- IMPLEMENT: `Recent(dataDir, repo, n) []agui.Event`, newest first. Skip lines that fail to parse or have another `type` (log and continue).
- IMPLEMENT: `NewTurnID()` = `t_` + UTC timestamp + 4 random hex chars.
- GOTCHA: reading a whole file is fine for months of turns; add tail reading only if a log passes a few MB.

**Validation:**
```bash
go test ./internal/turnlog/ -v 2>&1 | tail -3
# Tests: append + recent order; LastSession skips RUN_ERROR lines; corrupt line skipped;
# LastSession returns "" after a voice.sessionReset line, and the next RUN_FINISHED's session after that;
# each line round-trips through the agui structs with the exact field names above.
```

---

### Task 7: Claude Agent Call

**ID:** `phase1-task7`
**Complexity:** M
**Blocked By:** [`phase1-task3`, `phase1-task6`]

**Description:**
Run `claude -p` in the repo folder, resuming that repo's session, and parse the JSON result.

**Files:**
- CREATE: `internal/agent/claude.go`
- CREATE: `internal/agent/claude_test.go`
- CREATE: `testdata/bin/claude` (fake: prints canned JSON; prints `2.1.300 (Claude Code)` for `--version`; echoes received args to a file so tests can check flags)

**Implementation Details:**
- IMPLEMENT: `Ask(ctx, opts) (Result, error)` where `opts` has `ClaudePath, RepoDir, Prompt, SessionID, PermissionMode, AllowedTools, Timeout`.
- IMPLEMENT: args: `-p --output-format json --permission-prompts none`, with the prompt sent on stdin (code review C1, 2026-12-12); add `--resume <id>` when `SessionID != ""`; add `--permission-mode <m>` and `--allowedTools <list>` when set.
- IMPLEMENT: parse `{"result": string, "session_id": string, "total_cost_usd": number, "is_error": bool, "subtype": string}`. Treat `is_error` or a subtype other than `success` as `StageError{Stage:"claude"}`.
- IMPLEMENT: if `--resume` fails because the session is gone (non-zero exit and stderr or result mentions the session), retry once without `--resume` and say so in the reply log (`error` stays empty, add `"note":"new session"`).
- IMPLEMENT: append a short system prompt with `--append-system-prompt`: "You are being spoken to by voice from a phone. The prompt is a speech transcript and may have misheard words; ask if a file name or command is unclear. Keep replies short and plain." (Phase 3 replaces this with the spoken-block prompt.)
- GOTCHA: do not pass `--bare`. Bare mode skips the subscription login and needs an API key. Brian uses his subscription.
- GOTCHA: without `--bare`, `claude -p` runs the repo's own hooks and `.mcp.json` servers without a trust prompt. Only list repos Brian owns.
- GOTCHA: `--permission-prompts none` needs Claude Code v2.1.259 or later. `doctor` checks the version.
- GOTCHA: with `--resume`, `total_cost_usd` is the whole conversation's total so far, not this turn's (headless docs). Log it as `result.sessionCostUsd`; a turn's own cost is the difference from the previous line. On a subscription it is only an estimate.
- GOTCHA: a failure inside the run (for example a lapsed login) is printed as the `result` on stdout with `is_error` true, not only on stderr. Show that text as the error.
- GOTCHA: the prompt is user speech. Send it on stdin (no shell), never as an argument: a transcript that starts with `-` (whisper writes "- Yeah." on a speaker change) would be read as an option (code review C1). Check on the mini that `echo hi | claude -p --output-format json` answers.

**Validation:**
```bash
go test ./internal/agent/ -v 2>&1 | tail -3
# Tests: first turn has no --resume; second turn passes the saved id; is_error -> StageError;
# default --permission-mode acceptEdits is passed; repo override wins; resume failure retries once without --resume.
```

---

### Task 8: Kokoro TTS Sidecar

**ID:** `phase1-task8`
**Complexity:** M
**Blocked By:** [`phase1-task3`]

**Description:**
A small Python process that loads Kokoro once and makes wav files on request. Go starts it at server start, talks JSON lines over stdin/stdout, and restarts it if it dies. Loading the model per request would add seconds to every turn.

**Files:**
- CREATE: `tts/pyproject.toml` -- deps `kokoro-onnx`, `soundfile`; `requires-python = ">=3.10,<3.14"`
- CREATE: `tts/kokoro_server.py`
- CREATE: `internal/tts/kokoro.go`
- CREATE: `internal/tts/kokoro_test.go`
- CREATE: `testdata/bin/fake_tts.sh` (fake sidecar: prints a version line and exits for `--version`; otherwise ignores its arguments, prints ready, reads a line, writes a tiny wav, replies ok). Tests set `tools.uv` to it.

**Implementation Details:**
- IMPLEMENT: `kokoro_server.py`:
  - args: `--model`, `--voices`
  - loads `Kokoro(model, voices)` once, prints `{"ready": true}` on stdout
  - loop: read one JSON line `{"id","text","voice","speed","out"}`; `samples, sr = kokoro.create(text, voice=voice, speed=speed, lang="en-us")`; `soundfile.write(out, samples, sr)`; print `{"id", "ok": true, "seconds": len(samples)/sr}`; on exception print `{"id","ok":false,"error":str(e)}`
  - flush stdout after every line; all logging to stderr
- IMPLEMENT: Go `Sidecar` started with `uv run --project tts python tts/kokoro_server.py --model … --voices …` from the server's working directory, which must be this repo's checkout (decided 2026-12-11, review P8: kept as is, because Phase 3 sets `WorkingDirectory` in launchd; no `tts_dir` field); waits up to 60 s for `ready`; `Speak(ctx, text, outPath) (seconds float64, err error)`; one request at a time (mutex); on broken pipe or exit, restart once and retry.
- IMPLEMENT: text cleanup before TTS: strip Markdown (code fences become "code block omitted", backticks, `#`, `*`, links to their text), collapse whitespace, cap at about 1,200 characters (Phase 3 replaces this with the spoken block).
- GOTCHA: the calls above match kokoro-onnx 0.6.1 `examples/save.py` (checked 2026-12-12): `Kokoro(model_path, voices_path)` and `samples, sample_rate = kokoro.create(text, voice=..., speed=..., lang="en-us")`. Recheck if a newer release changes them.
- GOTCHA: output is 24 kHz wav. Safari plays wav. If file size matters over the tailnet, Phase 3 can convert to AAC with ffmpeg.
- GOTCHA: first run of `uv run` creates `tts/.venv` and downloads onnxruntime and friends, which can take longer than the 60 s ready wait. Task 11 runs `uv sync --project tts` first. `tts/.venv` is gitignored.
- GOTCHA: `tts/pyproject.toml` is a `[project]` table (`name`, `version`, `requires-python`, `dependencies`) with no `[build-system]`, so uv installs the dependencies without trying to build `tts/` as a package.

**Validation:**
```bash
go test ./internal/tts/ -v 2>&1 | tail -3
python3 -m py_compile tts/kokoro_server.py && echo "PASS: sidecar compiles"
# Tests (with fake sidecar): ready handshake; Speak writes the file; sidecar crash -> restart -> success.
```

---

### Task 9: HTTP Server

**ID:** `phase1-task9`
**Complexity:** M
**Blocked By:** [`phase1-task4`, `phase1-task5`, `phase1-task6`, `phase1-task7`, `phase1-task8`]

**Description:**
Wire the stages into endpoints. One turn per repo at a time.

**Files:**
- CREATE: `internal/server/server.go`
- CREATE: `internal/server/server_test.go`
- UPDATE: `cmd/voiceserver/main.go` -- `serve` loads config, starts the sidecar, starts the server, shuts down on SIGINT/SIGTERM

**Implementation Details:**
- IMPLEMENT: endpoints:
  - `GET /healthz` -> `{"ok":true}`
  - `GET /api/repos` -> `[{"id":"ernie"}]` (never return local paths)
  - `POST /api/turn` multipart: `repo` (id), `audio` (file) -> `{"runId","transcript","reply","audioUrl":"/audio/<turn>.wav","ms":{…}}`
  - `POST /api/turn` also accepts `text` instead of `audio` (skips convert and STT; handy for tests and typing)
  - `GET /api/history?repo=<id>&n=50` -> recent log lines (AG-UI `RUN_FINISHED`/`RUN_ERROR` events), newest first
  - `GET /audio/{name}` -> serves `data_dir/audio/<name>`; `name` must match `^t_[0-9A-Za-z_]+\.wav$`
- IMPLEMENT: per-repo `sync.Mutex` via `TryLock`; busy repo -> `409 {"error":"still working on the last message for this repo"}`. Plain HTTP errors before a turn starts keep the `{"error","stage"}` shape; only turn results use AG-UI events.
- IMPLEMENT: `http.MaxBytesReader` with `max_upload_mb`; temp files in `data_dir/tmp`, deleted after the turn.
- IMPLEMENT: run the loudness check (Task 4) between convert and STT.
- IMPLEMENT: on `ErrNoSpeech` (from the loudness check or from whisper), return `200` with `reply` "I didn't catch that. Try again?" and audio for it, and skip Claude.
- IMPLEMENT: always append a log line, success or failure.
- IMPLEMENT: on startup, delete `audio/*.wav` older than 14 days.
- GOTCHA: `claude` can take minutes. `WriteTimeout` is the longest possible turn (every stage limit, claude twice for the resume retry, TTS with one sidecar restart) plus 30 s (code review C2): 950 s with the default 300 s claude timeout.
- IMPLEMENT: on shutdown, `Server.Stop` cancels running turns (claude gets SIGINT and 10 s), each is logged as `RUN_ERROR` and answered 503; then `http.Server.Shutdown` waits up to 30 s (code review C3).
- IMPLEMENT: a form with both `audio` and `text` gets 400 (code review C4).

**Validation:**
```bash
go test ./internal/server/ -v 2>&1 | tail -5
# httptest with fake tools: audio turn end to end; text turn; unknown repo -> 404;
# concurrent turn on same repo -> 409; bad audio name -> 404; history returns newest first.
```

---

### Task 10: `doctor` Command

**ID:** `phase1-task10`
**Complexity:** S
**Blocked By:** [`phase1-task2`, `phase1-task3`, `phase1-task8`]

**Description:**
One command that checks the mini is ready and prints PASS/FAIL per item.

**Files:**
- UPDATE: `cmd/voiceserver/main.go`
- CREATE: `internal/doctor/doctor.go`, `internal/doctor/doctor_test.go`
- CREATE: `testdata/config.fake.json` -- tools at `./bin/*` (fake uv is `./bin/fake_tts.sh`), repo `ernie` at `..` (the checkout), `data_dir` `./.data`
- UPDATE: the fakes in `testdata/bin/` answer doctor's probes (`ffmpeg -version`, `whisper-cli --help`, `uv --version`, `claude --version`) with one line and exit 0, instead of doing their normal fake work

**Implementation Details:**
- IMPLEMENT: checks: each tool path runs (`ffmpeg -version`, `whisper-cli --help`, `uv --version`, `claude --version` >= 2.1.259); whisper model and Kokoro files exist and are not tiny; each repo path exists and is a git repo; data dir writable; `tts/pyproject.toml` exists in the working directory; sidecar reaches `ready`. Exit code 1 if anything fails.
- IMPLEMENT: `-live` flag also runs one real `claude -p "Reply with the word ok." --output-format json` in the first repo to prove login works (costs a little usage, so it is opt-in).

**Validation:**
```bash
go test ./internal/doctor/ -v 2>&1 | tail -3
# Tests (fake tools, temp dir with `git init`): good setup -> all PASS; missing tool path -> FAIL naming it;
# tiny model file -> FAIL; claude version below 2.1.259 -> FAIL.
go build -o voiceserver ./cmd/voiceserver
./voiceserver doctor -config testdata/config.fake.json; echo "exit $?"
# One PASS/FAIL line per item. With fakes, the model-size checks FAIL (expected); every tool check should PASS.
```

---

### Task 11: Mac Mini Setup

**ID:** `phase1-task11`
**Complexity:** S
**Blocked By:** [`phase1-task10`]
**Needs Mac mini:** yes

**Description:**
Install tools, download models, write the real config, and pass `doctor`.

**Implementation Details:**
- IMPLEMENT (on the mini):
  ```bash
  brew install go ffmpeg whisper-cpp uv
  mkdir -p ~/models/whisper ~/models/kokoro
  # whisper small.en (about 470 MB)
  curl -L -o ~/models/whisper/ggml-small.en.bin \
    https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.en.bin
  # Kokoro v1.0 files (about 325 MB + 28 MB), links as in the kokoro-onnx README
  curl -L -o ~/models/kokoro/kokoro-v1.0.onnx \
    https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.1/kokoro-v1.0.onnx
  curl -L -o ~/models/kokoro/voices-v1.0.bin \
    https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.1/voices-v1.0.bin
  # run the rest from this repo's checkout
  uv sync --project tts            # first install of kokoro-onnx, so the sidecar starts within 60 s
  mkdir -p ~/.voice-server && cp config.example.json ~/.voice-server/config.json
  # edit repos[] to the real checkout paths on the mini
  go build -o voiceserver ./cmd/voiceserver
  ./voiceserver doctor && ./voiceserver doctor -live
  ```
- GOTCHA: `which claude` on the mini may be a shell alias or under `~/.local/bin`; put the full path in `tools.claude`.
- GOTCHA: check the whisper flags (`whisper-cli --help`) and fix Task 5 if they differ.

**Validation:**
```bash
./voiceserver doctor | grep -c FAIL   # expect 0
```

---

### Task 12: End-to-End Run and Timing

**ID:** `phase1-task12`
**Complexity:** S
**Blocked By:** [`phase1-task9`, `phase1-task11`]
**Needs Mac mini:** yes

**Description:**
Make realistic test audio with macOS `say`, convert it to AAC the way Safari would send it, run real turns, and record stage timings. These numbers set the Phase 3 priorities.

**Implementation Details:**
- IMPLEMENT:
  ```bash
  say -o /tmp/q1.aiff "What does this repo do, in two sentences?"
  ffmpeg -y -i /tmp/q1.aiff -c:a aac /tmp/q1.m4a
  ./voiceserver serve &
  until curl -sf localhost:8080/healthz >/dev/null; do sleep 1; done   # sidecar loads Kokoro first
  curl -s -F repo=ernie -F audio=@/tmp/q1.m4a localhost:8080/api/turn | jq .
  say -o /tmp/q2.aiff "Which file handles the JSONL event log?"
  ffmpeg -y -i /tmp/q2.aiff -c:a aac /tmp/q2.m4a
  curl -s -F repo=ernie -F audio=@/tmp/q2.m4a localhost:8080/api/turn | jq .ms
  afplay ~/.voice-server/audio/<runId>.wav
  ```
- IMPLEMENT: run 5 turns; copy the `ms` blocks into `docs/plan/benchmarks/phase1.md` with the mean per stage and peak memory from Activity Monitor (whisper + Kokoro + server).
- GOTCHA: the second question should only make sense with the first answer in context; that proves `--resume` works.

**Validation:**
```bash
tail -n 5 ~/.voice-server/logs/ernie.jsonl | jq -c '{type, stt:(.result.ms.stt // .metadata.ms.stt), claude:.result.ms.claude, tts:.result.ms.tts, err:.message}'
```

---

## Validation Commands

### Level 1: Build and Static Checks
```bash
go build ./... && go vet ./... && gofmt -l . | (! grep .) && echo "PASS: build/vet/fmt"
python3 -m py_compile tts/kokoro_server.py && echo "PASS: sidecar compiles"
```

### Level 2: Unit Tests (fake tools, runs anywhere)
```bash
go test ./... 2>&1 | tail -15
```

### Level 3: Doctor on the Mac Mini
```bash
./voiceserver doctor && ./voiceserver doctor -live
```

### Level 4: Manual End-to-End (Mac mini)
```bash
echo "1. ./voiceserver serve"
echo "2. curl a spoken question (Task 12) and play the reply wav"
echo "3. Ask a follow-up that needs the first answer; it should be understood"
echo "4. curl with silence (ffmpeg -f lavfi -i anullsrc -t 2 /tmp/s.m4a): reply is 'I didn't catch that'"
echo "5. Two curls at once to the same repo: the second gets 409"
```

---

## Phase Validation

- `go test ./...` passes with fake tools
- `voiceserver doctor` shows no FAIL on the mini
- A spoken question about a real repo gets a correct spoken answer as a wav
- A follow-up question uses the same Claude session
- Stage timings for 5 turns are in `docs/plan/benchmarks/phase1.md`

---

## Confidence Score

**Score: 8/10**

**What would make this 10/10?**
- Gap 1: whisper-cli flags were not checked against the installed version (the kokoro-onnx calls were checked against its 0.6.1 example). **Resolution: confirmed in Task 11 on the mini; the wrapper is small.**
- Gap 2: with edits allowed, a misheard request can change files. **Resolution: every repo is a git checkout, so `git diff` / `git restore` undo it; the transcript shows on screen before the reply (Phase 2).**

## Escalation Notes

- **1. What Claude may do in a repo by voice: decided 2026-12-11, edits allowed.** Default `claude.permission_mode` is `acceptEdits`: Claude can read and change files in the picked repo without asking. Other shell commands, beyond the read-only set, are still denied, because `--permission-prompts none` means nobody can approve them mid-turn. The setting is per repo, so a repo can be set lower (empty = read-only) or higher (`auto`) in config without code changes. Earlier options were read-only and auto.
- **2. Kokoro voice:** default `af_heart`. Change `kokoro.voice` after hearing a few replies; no code change.
- **3. If the Phase 1 timing shows whisper model load dominating `stt`,** Phase 3 Task 6 switches to the always-loaded `whisper-server`.
