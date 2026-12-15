# Integration tests code review

**Reviewed:** 2026-12-13, commit 1c1652a (diff from 13e1efe) on `claude/project-thread-8hik2r`: the integration tests in `internal/integration`, the golden files and flows in `tools/webtest`, and the `turnlog.Append` newline fix. Three rounds in one agent, on Brian's "Code review x 3". 16 findings fixed (round 1: 9, round 2: 4, round 3: 3), 3 judgment calls (C1-C3), all resolved on 2026-12-15 on Brian's "Take all three" (suggested options). Nothing is open. Nothing here could be checked on the mini or on macOS; the macOS points below come from reading the code.

Not repeated here, since it was already known: after a crash, unreferenced segment files stay until the 14-day cleanup.

The `turnlog.Append` fix itself holds up: appends are serialised by the package mutex, an empty file gets no leading newline, a file cut inside a multi-byte character or inside a line gets one, the newline goes out in the same `O_APPEND` write as the event, and a failed `Stat` or `ReadAt` only falls back to the old behaviour. Readers already skip a partial last line. No change was needed there; a test was added for the empty file and the cut character.

## Fixed

### Round 1

- `server_test.go` (`TestRealFFmpeg`): the silent memo's `audioUrl` check compared a missing value (`nil`) with `""`, so it could never fail. It now checks for a non-empty string.
- `server_test.go`, `crash_test.go`: five checks read `ev.Result`, `ev.Metadata` or `m["error"].(string)` without a nil or type check. A panic ends the test binary without cleanup, so the other parallel tests' servers kept running. They now fail the test instead.
- `harness_test.go`: Ctrl-C or SIGTERM ended the test binary at once, and the servers, in process groups of their own, never got the terminal's signal, so they kept running with their Kokoro fakes. `TestMain` now catches the signal, kills every server's group and the Kokoro fakes, removes the temp folder and exits 1.
- `harness_test.go` (`waitHealthy`): if two tests got the same free port, the second could take the first one's `/healthz` answer as its own while it was still starting Kokoro, then fail to bind and send its requests to the other server. An answer now counts only after the server's own log says it listens on that address and not that the address is in use.
- `harness_test.go` (`crash`): after SIGKILL the Kokoro fake (its own process group) can still finish a segment wav, so the stopped turn's segment count could grow between the check and the restart. `crash` now waits for the fake to end.
- `golden_test.go`: a `: ping` comment (every 15 s) would land in `stream.sse` if the recording ever ran that long, and fail the comparison. Normalising now drops it; the app never sees comments. README says so.
- `golden_test.go` (`checkScripted`): a clip later than scripted (a slow Kokoro fake) showed up only as a golden diff, which reads like a format change and invites `-update`. It now fails with "the recording ran slower than scripted" when a clip comes after its message's text.
- `harness_test.go` (`leftovers`): the comment said it finds the claude wrapper, but the wrapper execs `testdata/bin/claude`, so only the server and the Kokoro fake name the folder; the process group covers claude. The `pgrep` pattern is now quoted and ends in `/`, so one folder cannot match another that starts with the same name.
- `turnlog_test.go`: the partial-line test ignored errors from `Append` and `OpenFile` (a nil file would panic). Checked now, and `TestAppendAfterEmptyAndCutRune` covers an empty file and a file cut inside a UTF-8 character.

### Round 2

- `harness_test.go`, `server_test.go`: `TestServerScripted`'s subtests used the harness with the parent's `t`, so any harness `Fatal` in a subtest ended the whole test with "subtest may have called FailNow on a parent test" and skipped every later subtest. `s.run` now points the harness at the subtest. Checked by injecting a failure: only that subtest fails.
- `harness_test.go`: the temp repos' git commands inherited `GIT_*` variables and global hooks. Run from a git hook, `GIT_DIR` and `GIT_INDEX_FILE` would have pointed `git add` and `git commit` at the real repo; a global `core.hooksPath` would have run Brian's hooks on the temp commit. Git now runs with `GIT_*` removed, `core.hooksPath=/dev/null` and no signing. Checked with `GIT_DIR` set to the real repo: it stays untouched.
- `server_test.go` (`checkStreamFrames`): a stream with no id events indexed `ids[0]` and panicked. It now fails the test.
- `README.md`: "`TestLoginCheck` does the same" overstated it; it now says it checks the routes with `allowed_logins` set.

### Round 3

- `harness_test.go`: a closed terminal (SIGHUP) left the servers running too. The signal handler now also takes SIGHUP. Checked by sending SIGINT and SIGHUP mid-run: no process or temp folder left.
- `harness_test.go`, `testdata/bin/fake_tts.sh`: "no stage ever times 0 ms" covered ffmpeg and whisper but not Kokoro. A very fast machine could time a fake clip at 0 ms, which drops `ms.tts` from the answer and fails `msKeys` and the golden files. The fake now takes `FAKE_TTS_DELAY`, and the integration servers set 10 ms.
- `README.md`: the crash test line now says it also checks history with a cut last log line.

## Concerns C1-C3

- **C1 (low): a panic or a `-timeout` still leaves the servers running.** Both end the test binary without running cleanups or the signal handler, and the servers sit in their own process groups. Options: (a) keep, and if it happens, find them with `pgrep -fl voiceserver-it-`; (b) a watchdog in `TestMain` that stops the servers a few seconds before `-timeout` (covers the timeout, not a panic); (c) start each server through a small `sh` wrapper that holds a pipe from the test binary and kills its group when the pipe closes (covers both, but signals then go through the wrapper, so `TestSigintDuringTurn` and the crash tests need the server's own pid from it). **Suggested: (a)**; the panics found in round 1 are fixed, and the default timeout is 10 minutes for a 15 s run.
  - **Resolved 2026-12-15: (a).** Done: nothing changed; find leftovers with `pgrep -fl voiceserver-it-`.
- **C2 (low): the server logs "listening on" before it binds, and the free-port race keeps a tiny window.** `cmd/voiceserver` starts `ListenAndServe` in a goroutine and logs "listening on http://..." at once, so a bind failure logs "listening" and then "address already in use". The harness now waits for that line and checks for the error after `/healthz`, but a bind failure a few ms later still slips through. Options: (a) keep; (b) in `serve`, call `net.Listen` first, log the real address from the listener, then `Serve` (the log line becomes true, `listen: 127.0.0.1:0` works, and the harness can read the port from the log instead of picking one, which removes the race). **Suggested: (b)**, a small change to production code.
  - **Resolved 2026-12-15: (b).** Done: `cmd/voiceserver` calls `net.Listen` first, logs the listener's real address, then `Serve`. The harness writes `listen: 127.0.0.1:0`, reads the port from the "listening on" line, and no longer picks a free port or retries on "address already in use".
- **C3 (low): two turns in the same second share a runId 1 time in 65536.** Stream turns draw an id that is not in the registry, but plain turns use `turnlog.NewTurnID()` directly, and the id is the second plus 4 random hex characters. Two repos' turns in the same second would then share audio files; `TestGolden` (a plain and a stream turn usually in the same second) would fail once in 65536 runs. Options: (a) keep; (b) draw plain-turn ids through the registry too, so no two live turns share one (no format change); (c) 8 random hex characters (a format change: `segmentName`, the tests' patterns and the golden normalising). **Suggested: (b).**
  - **Resolved 2026-12-15: (b).** Done: plain turns take their id from the registry with `reserve`, which skips ids held by running stream turns and other plain turns; the id is released 2 s after the turn. New test `TestRunIDsUniqueAcrossPlainAndStream`.

## Checks after the fixes

After each round and at the end: `gofmt -l .` (empty), `go vet ./...`, `go vet -tags integration ./...`, `go test -count=1 -race ./...`, `go test -race -tags integration -count=1 ./internal/integration/` three times in a row (about 13 s each), `node --check` on `web/*.js` and `tools/webtest/*.mjs`, `node tools/webtest/run.mjs` (44 flows) and eslint on `web/*.js` all pass. No child processes were left, `testdata/.data` does not exist and no `voiceserver-it-` temp folder was left. The refresh command (`-run TestGolden -update`) was run and wrote the same golden files byte for byte; the plain (no `-race`) integration run also passes, in about 12 s. Not run: macOS (process groups, BSD `pgrep`, Homebrew `ffmpeg`), the mini.
