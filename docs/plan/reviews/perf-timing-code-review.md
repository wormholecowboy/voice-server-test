# Code review: timing marks (perf plan Tasks 1-2)

**Date:** 2026-12-19. Commit reviewed: `1a47c39`. Fixes: `3ea4cd8` and the commit after it.
Initial passes (app R1-R3 with `/code-review high`, tests R1-R2 by hand with mutations) ran in one subagent; the fix review (app R4, tests R3) in a second one.

| round | counts |
|---|---|
| app R1 | 0C/0H/0M 4L/2N |
| app R2 | 0C/0H/2M 2L/0N |
| app R3 | 0C/0H/0M 3L/3N |
| tests R1 | 0C/0H/1M 5L/1N |
| tests R2 | 0C/0H/0M 3L/3N |
| app R4 (fix review) | 0C/0H/0M 2L/3N |
| tests R3 (fix review) | 0C/0H/0M 2L/2N |

R4 and R3 found only low and nit items, so the review stopped there; their items are fixed too.

## Fixed

- **A7 (medium):** a localStorage error inside the marks could leave a turn stuck in "Thinking…". All timing code is now in try/catch, and `finishTurn` does its bookkeeping before it reports.
- **A8 (medium):** an older turn that ended later drew its line under a newer answer. The line is drawn only for the answer on screen (`shownMarks`).
- **T1 (medium):** the web harness fired every event in the same fake millisecond, so a mark taken at the wrong event passed. The harness now has `timing.startDelay/playingDelay/fetchDelay`, and the order check is strict.
- Low and nit: release marked when the 120 s limit stops the recording (A1); app ready once per page load (A2); doc table rows (A3); script rows labelled by turn, errors never stop it, a no-events turn still gets a row, convert and loudness columns, the doc's five turn kinds (A4, A12, A13, R4 F2, F5); entries updated in place (A5); stale status text (A6, R4 F4); `/` and `/?timing=1` share one shell cache entry (A10); refused, failed and timed-out turns kept with an `outcome`, no `done` and no line, also a 409 while an earlier turn runs (A11, R4 F1); spans explained in the device doc (A14); `accepted` only for a 202 (A15); TTS timing comment (A16); keepTiming order comment and doc line (R4 F3, suggested default).
- Tests: cross-turn, repo-change, refused, 120 s limit, storage-error and on/off state-trace flows; `SpeakTimed` wait test and a compile check that the sidecar is a `TimedSpeaker`; strict and load-scaled Go bounds; try/finally; `console.info` captured; harness drops `playing` when the src changed; plain-turn log check; timing off for the older flows.

## Decided

- **A9 (low, judgment):** a stream turn that fails or times out logged `firstAudioTTS` but no `claudeFirst*` in its RUN_ERROR `metadata.ms`. Brian, 2026-12-19: "Yes, log them". Done: `AskStream` returns the last run's first* times with an error, and `runTurn` copies them into `ms` before `fail()`. Tests: `TestStreamFirstTimingsKeptOnError`, `TestStreamFailedTurnKeepsClaudeTimings`. Nothing open.
