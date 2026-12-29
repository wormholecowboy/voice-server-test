# Code review: two-channels Task 5 (screen in turns, responses and the log)

**Date:** 2026-12-29. Brian: "Build task 5", "review when done". Reviewed: `28fdba0` on `claude/two-channels-stage-a-j5kkrh`. Fixes: `718c255` and the commit that adds this file.

The 5 initial passes ran in one subagent with `/code-review high`. The fix review ran in a new subagent, one app pass and one test pass. No review ran real Claude or macOS.

| Round | Counts |
|---|---|
| app R1 | 0C/0H/0M 2L/1N |
| app R2 | 0C/0H/0M 0L/0N |
| app R3 | 0C/0H/0M 0L/1N |
| tests R1 | 0C/0H/0M 2L/1N |
| tests R2 | 0C/0H/0M 0L/0N |
| app R4 (fix review) | 0C/0H/0M 1L/3N |
| tests R3 (fix review) | 0C/0H/0M 0L/1N |

The change touches no security boundary: no route, login check, form field, file path or permission changed. The fixes after the last round are small. Their tests pass, and no further round checked them.

## App findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| A1 | low | The steps of a failed turn can end with a tool call that Claude was still writing. It never ran. | Left: it shows what Claude was doing. The comment of `ErrorMetadata.Steps` says so |
| A2 | low | `phase3-device.md` told Brian to read `.reply`, which is empty for a normal reply. | Fixed |
| A3 | nit | A voice block with a line break had the break in the log of a plain turn, but not of a stream turn. | Fixed: one line in both. A plain turn still makes a pause of the break |
| A4 | nit | A comment did not say why a follow-up has no `screenSpoken`. | Fixed |
| B1 | low | A line break in the voice sounds different in the two modes. "Two tests fail", break, "The names are on screen." has no pause in a stream turn. "because the port", break, "is taken" gets a false full stop. Older than Task 5. | Left until Gate A: listen for it in the 10 real replies |
| B2, B4 | nit | Two comments. | Fixed |
| B3 | nit | A stream turn kept double blanks in `spoken`, but not in `screenSpoken`. | Fixed |

## Test findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| T1 | low | The follow-up test could pass on the log line of another turn. | Fixed |
| T2 | low | No test for a turn whose log line cannot be written. | Fixed: `TestTurnNotSavedToHistory` |
| T3 | nit | The restart test failed when it ran alone. | Fixed |
| U1 | nit | The test for line breaks does not check the voice of a stream turn. | Left with B1. A comment says so |

The build and the reviews ran 72 wrong versions of the code. The tests catch all but two: a wrong JSON name for `screenAudio` or `followUp` in the plain answer. Both fields are empty until Tasks 6 and 13.
