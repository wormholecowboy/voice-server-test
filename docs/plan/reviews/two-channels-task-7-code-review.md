# Code review: two-channels Task 7 (screens-only history query)

**Date:** 2026-12-29. Brian: "Build tasks 6 to 8", with a review of each. Reviewed: `ab960a8` on `claude/two-channels-stage-a-j5kkrh`. Fixes: `b37ba54`, the commit after it, and the commit that adds this file.

The 4 initial passes ran in one subagent with `/code-review high`. Each fix review ran in a new subagent, one app pass and one test pass. No review ran real Claude or macOS.

| Round | Counts |
|---|---|
| app R1 | 0C/0H/0M 1L/1N |
| app R2 | 0C/0H/0M 0L/0N |
| tests R1 | 0C/0H/0M 3L/4N |
| tests R2 | 0C/0H/0M 2L/2N |
| app R3 (fix review) | 0C/0H/1M 0L/0N |
| tests R3 (fix review) | 0C/0H/0M 1L/2N |
| app R4 (fix review 2) | 0C/0H/0M 0L/0N |
| tests R4 (fix review 2) | 0C/0H/0M 1L/0N |

No finding is a security concern: the query gives only lines that the full history already gives. The fix after the last round adds one test case, and no further round checked it.

## App findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| A1 | low | A log that cannot be read looks like a repo with no turns. Older than Task 7. | Left for Task 11, see B1 |
| A2 | nit | `screens=true` gives the full history, with no error. | Left: the app sends `screens=1` |
| B1 | medium | The fix of A1 (an error in place of the empty list) made today's app keep the rows of the other repo after a repo change. | Fixed: the error is out again. Task 11 now adds it together with the change in the app |

## Test findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| T1-T5 | low | Missing cases: a failure in another stage, the screen text in the answer, a built screen, a screen with a note, and more than 500 lines after the screens. | Fixed |
| U1, V1 | low | Missing cases: a damaged log and one that cannot be read. | Fixed |
| T6-T8, T10, T11, U2, U3 | nit | Weak checks and comments. | Fixed |
| T9 | nit | The test overwrites the fake ffmpeg just before it runs. | Left: two older tests do the same |

The build and the reviews ran about 70 wrong versions of the code. The ones that the tests did not catch gave the test findings above.

Seen on the way, older than Task 7 and not proved: if the log cannot be read, the next turn starts a new Claude conversation and does not say so.
