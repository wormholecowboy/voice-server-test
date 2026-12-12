# Implementation plan review

2026-12-12 · two review rounds over `docs/plan/impl/phase1-impl.md`, `phase2-impl.md`, `phase3-impl.md`, against `../main.md` and `.mem/long.md`.

Checked against: Claude Code headless docs (code.claude.com/docs/en/headless), kokoro-onnx README, `examples/save.py` and `pyproject.toml` (v0.6.1), the whisper.cpp README, the Tailscale Serve docs and WebKit bug 218012.

## Round 1: fixed

- phase1: the validation commands now build the binary with `go build -o voiceserver ./cmd/voiceserver`. `go build ./...` writes no binary, so `./voiceserver` did not exist.
- phase1 Task 1: each subcommand has its own flag set, with `-config` after the subcommand. This matches how the plan calls it (`doctor -config …`, `serve -config …`, launchd).
- phase1: added the missing `internal/doctor/` and `testdata/config.fake.json` to the file tree. The fake config is created in Task 10, because Task 10 and Phase 2 use it but no task created it.
- phase1 Task 2: paths starting with `./` or `../` now resolve against the config file's folder, so the fake config can work with absolute-path validation.
- phase1 Task 4: the fake ffmpeg writes a placeholder file. The fixed wav it used to copy would have been gitignored by `*.wav`. `sample.m4a` is marked optional, and `testdata/.data/` is gitignored.
- phase1 Task 7: `total_cost_usd` is the running total for the whole conversation when you use `--resume` (per the docs). The log field is renamed to `session_cost_usd`, and the Phase 3 `done` event changed to match.
- phase1 Task 7: added a note that a failure inside a run (for example a lapsed login) comes back as `result` with `is_error` true. The fake claude now answers `--version`.
- phase1 Task 8: confirmed the `Kokoro(...)` and `create(...)` calls against the 0.6.1 example and replaced the "could not check" gotcha. Also updated the Confidence gap.
- phase1 Task 8: the sidecar command now runs `uv run --project tts …` from the checkout. The old `<repo>` placeholder was undefined and clashed with the relative script path.
- phase1 Task 8: added the pyproject shape and the first-run download time, which can go past the 60 s ready wait.
- phase1 Task 10: Blocked By now includes Task 3 (exec helper) and Task 8 (the sidecar check).
- phase1 Task 10: the validation now runs unit tests plus a smoke run. With fake models, the size checks always FAIL, so `doctor … && PASS` could never pass.
- phase1 Task 11: added exact Kokoro download commands. They use release `model-files-v1.1`, as in the current README. Also added `uv sync --project tts`, and Kokoro's size is now about 350 MB.
- phase1 Task 12: the script now waits for `/healthz` before the first curl, because the sidecar is still loading.
- phase2 Task 1: `//go:embed` lists only the files that exist so far, and each later task adds its own. Embedding files that didn't exist yet broke the Task 1 build.
- phase2 Task 1: the validation uses `$!` instead of `%1`, and the sw.js header check moves to Task 2.
- phase2 Task 3: `app.js` is now a CREATE (no task created it) and registers `sw.js`.
- phase2 Task 3: the client timeout is a constant above the server's `WriteTimeout`, because the PWA can't read `claude.timeout_seconds`.
- phase2 Task 4: `pointerleave` is replaced with `lostpointercapture`. With pointer capture on, `pointerleave` doesn't fire.
- phase2 Task 7: the funnel check was `grep -qi 'no'`, which wouldn't detect Funnel. It now fails if status shows "Funnel on". Also added a note on the CLI path for the Mac app.
- phase2 Task 8: the checklist now covers reply audio playing from the earpiece at low volume while the mic is open.
- phase3: added the `reset` SSE event that Task 3 sends but the event list was missing. Task 5 now handles it.
- phase3 Task 4: repo, busy, size and missing-input errors stay synchronous on the POST. The SSE handler extends its write deadline, because the server `WriteTimeout` would otherwise cut the stream.
- phase3 Task 7: added `launchctl bootout` before reinstalling. The cleanup step no longer repeats the Phase 1 startup cleanup.
- phase3 Task 7: added a note that a LaunchAgent needs Brian to be logged in, which means auto-login (not possible with FileVault on) and Tailscale opening at login.

## Round 2: fixed

- phase1 Task 8 and Task 10: the fakes now answer doctor's probes (`-version`, `--help`, `--version`). Otherwise the fake ffmpeg would write a file called `-version` and the fake uv would hang waiting for stdin.
- phase1 Task 6: the log line format now has the `note` field that Task 7 writes.
- phase2 Task 3: Blocked By now includes Task 2, because `app.js` registers `sw.js`.
- phase3 Task 3: no task swapped in the spoken-block system prompt. It now replaces the Phase 1 prompt for every turn.
- phase3 Task 3: the earliest tool-call signal is the `content_block_start` event for a `tool_use` block, which arrives before the full `assistant` message.
- phase3 Task 4: `?sync=1` also speaks only the spoken block, so curl and the PWA hear the same thing.

## Open concerns

- **P1 (high), resolved 2026-12-11:** Brian chose to speak each spoken sentence as it arrives; written into phase3 Patterns, Task 3 and the system prompt.
  Original: "speak only text after the last tool call" has no signal it can act on.** You can't tell that a text block is the final one until the message ends, and waiting for that throws away first-sentence streaming. Option: speak each spoken sentence as it arrives and accept that a pre-tool sentence ("Let me check the files") may play as a progress cue. Alternatively, tell Claude in the prompt to write `<spoken>` only in its final message, and reset on `tool_use`.
- **P2 (high), resolved 2026-12-11:** Brian chose to close the mic after each recording; written into phase2 Task 4, Task 8 checklist and Escalation Notes.
  Original: iOS can send playback to the earpiece at low volume while a mic stream is open.** WebKit bug 218012 is still reported on iOS 18. Phase 2 Task 4 keeps the stream open between turns, so every reply may play quietly. Option: stop the tracks after each recording and check in Phase 2 Task 8 whether Safari asks again. Otherwise switch `navigator.audioSession.type` to `play-and-record` while recording and back to `playback` after.
- **P3 (medium), resolved 2026-12-11:** Brian took the suggestion: keep FileVault, no auto-login; log in once after a reboot (phase3 Task 7, README).
  Original: unattended reboot needs auto-login.** A LaunchAgent and the keychain-held Claude login only exist after Brian logs in, and auto-login requires FileVault to be off. Option: accept auto-login on the mini without FileVault, or accept that the server only comes back after someone logs in.
- **P4 (medium), resolved 2026-12-11:** Brian took the suggestion: `allowed_logins` check on the `Tailscale-User-Login` header (phase2 Task 7, config in phase1).
  Original: the tailnet is the only access control, and Claude can edit files.** Any device on the tailnet, including a shared node, could drive edits. Option: check the `Tailscale-User-Login` header that Serve adds and allow only Brian's login, or add the shared token now rather than later.
- **P5 (medium), resolved 2026-12-11:** Brian took the suggestion: "New conversation" button and `voice.sessionReset` log line (phase1 Task 6, phase2 Task 6).
  Original: one Claude session per repo grows forever.** Cost, compaction and stale context all pile up with nothing to reset them. Option: add a "new conversation" button in the PWA (clears the session for that repo), or start a fresh session after N hours idle.
- **P6 (low), resolved 2026-12-11:** Brian took the suggestion: ffmpeg volumedetect check before whisper, `min_max_volume_db` default -40 (phase1 Tasks 4 and 9).
  Original: whisper can invent words on silence or noise** (for example "Thank you."), and those go to Claude. That isn't always `[BLANK_AUDIO]`. Option: `--suppress-nst`, whisper.cpp VAD (`--vad` with a VAD model), or a minimum loudness check with ffmpeg before STT.
- **P7 (low), resolved 2026-12-11:** Brian took the suggestion: `WaitDelay` 10 s for claude (phase1 Task 3).
  Original: `WaitDelay` of 2 s may be too short for Claude to end the turn after SIGINT** before Go sends SIGKILL. Option: use a longer `WaitDelay` (about 10 s) for claude only.
- **P8 (low), resolved 2026-12-11:** Brian took the suggestion: kept as is; launchd sets `WorkingDirectory` (phase1 Task 8).
  Original: the server must run from the repo checkout,** because the sidecar path is relative to `tts/`. Option: keep it as is (launchd sets `WorkingDirectory`), or add a `tts_dir` config field.
- **P9 (low), resolved 2026-12-11:** Brian took the suggestion: sync stays the default; streaming with `?stream=1` (phase3 Tasks 4 and 5).
  Original: Phase 3 changes the default for `POST /api/turn`** to async. That breaks Phase 1 curl scripts and the Phase 2 PWA until Phase 3 Task 5 lands. Option: keep it as is with `?sync=1`, or make streaming opt-in (`?stream=1`) so the old default stays.

## Not verified

- The `whisper-cli` flags (`-nt`, `-np`, `-l`) and the binary names the Homebrew `whisper-cpp` formula installs. The README points to `-h`, and Phase 1 Task 11 already checks them on the mini.
- `whisper-server` flags and form fields beyond `file` and `response_format`. Phase 3 Task 6 already says to check them.
- The exact wording of `tailscale serve status` output. The Funnel check assumes "Funnel on" appears when Funnel is on.
- The size of `ggml-small.en.bin`: Hugging Face was unreachable from here. The README lists small at 466 MiB.
