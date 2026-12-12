# Phase 1 code review (cr, 3 rounds in one agent, 2026-12-12)

Reviewed `git diff 409f0b1..HEAD` (the Phase 1 build, commit 61c32f9) plus each round's fixes.
Rounds: 1 found 5, 2 found 2, 3 found 1. Three were fixed in the review; the other five (C1-C5) were fixed on Brian's "Fix all five" (2026-12-12).

## Fixed

- R2 `scripts/phase1-timing.sh`: the mean row divided by zero when no turn returned timings, and `set -e` stopped the script. The mean row now runs only when there are timings.
- R2 `scripts/phase1-timing.sh`: a relative `data_dir` resolved against the checkout, not the config file's folder, so the `afplay` hint was wrong. It now resolves like `config.go`.
- R3 `internal/audio/convert.go`: a zero-sample recording (a very short tap) made volumedetect print no `max_volume`, so the turn failed with a 500. `n_samples: 0` now counts as silence ("I didn't catch that"). Checked against real ffmpeg.

## Concerns (all fixed 2026-12-12, as suggested)

- **C1 (medium)** `internal/agent/claude.go` `Args`: the prompt is a positional argument after `-p`. A transcript that starts with `-` (whisper can print "- Yeah." on a speaker change) would be read as an unknown option and the turn fails. Options: (a) send the prompt on stdin, suggested; (b) put `--` before the prompt; (c) prefix a space. **Fixed: the prompt goes on stdin; test with a prompt that starts with "-".**
- **C2 (low)** `internal/server/server.go` `HTTPServer`: `WriteTimeout` is claude timeout + 60 s, but a turn can run longer (resume retry runs claude twice; a sidecar restart adds up to 120 s). The turn still finishes and is logged, but the phone sees a dropped connection. Options: compute it from all stage limits, suggested; or shrink retries to fit. **Fixed: `server.TurnBudget` sums every stage limit; WriteTimeout is that plus 30 s (950 s at the default).**
- **C3 (low)** `cmd/voiceserver/main.go`: shutdown waits 30 s, then exits; a running turn (up to 300 s) is cut off, its claude may keep running, and no log line is written. Options: wait the full claude timeout; or SIGINT the running claude and log a `RUN_ERROR`, suggested. **Fixed: `Server.Stop` sends running claude SIGINT, logs each turn as RUN_ERROR "server shutting down" and answers 503; new turns get 503.**
- **C4 (low)** `internal/server/server.go` `runTurn`: a form with both audio and text uses the audio, but the log and response start from the typed text, so a failed or silent memo shows text that was never sent. Options: reject both-at-once with 400, suggested; or only use text for text turns. **Fixed: audio and text together get 400.**
- **C5 (low)** `internal/doctor/doctor.go` `liveCheck`: parses all of stdout, while turns take the last JSON line, so a repo hook that prints first makes `doctor -live` fail though turns would work. Options: export and reuse `agent`'s last-JSON-line helper, suggested; or copy it. **Fixed: `doctor -live` uses `agent.LastJSONLine`.**
