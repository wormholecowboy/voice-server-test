# Code review: two-channels Task 6 (screen audio)

**Date:** 2026-12-29. Brian: "Build tasks 6 to 8", with a review of each. Reviewed: `99182ff` on `claude/two-channels-stage-a-j5kkrh`. Fixes: `75d6218` and the commit that adds this file.

The 5 initial passes ran in one subagent with `/code-review high`. The fix review ran in a new subagent, one app pass and one test pass. No review ran real Claude or macOS.

| Round | Counts |
|---|---|
| app R1 | 0C/0H/0M 2L/3N |
| app R2 | 0C/0H/0M 2L/1N |
| app R3 | 0C/0H/0M 0L/1N |
| tests R1 | 0C/0H/0M 4L/2N |
| tests R2 | 0C/0H/0M 3L/1N |
| app R4 (fix review) | 0C/0H/0M 1L/2N |
| tests R3 (fix review) | 0C/0H/0M 0L/3N |

No security pass ran. The server makes the file name from its own turn id, and no route, form field or permission changed. The fixes after the last round are small. Their tests pass, and no further round checked them.

## App findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| A1 | low | When Claude's result line repeats none of the streamed texts, Replay is off and no note says why. The voice did play. | Left until Gate A: a real stream shows if this happens (as C1 of the Task 4 review) |
| A2 | low | A crash in the middle of a write left a `.wav.tmp` file for good. | Fixed: start-up deletes it |
| A3 | nit | The note about Replay was wrong when no file was made. | Fixed |
| A4 | nit | With a full disk, Replay is off, although one kept clip could serve. | Left: rare |
| A5 | nit | A comment. | Fixed |
| A6, B1 | low | After a power loss, a joined file can be empty or cut. Start-up then deleted the good clips. | Fixed: it keeps them. A cut joined file still plays only its first part |
| A7 | low | When Kokoro fails on one clip, the rest of the turn has no voice. Older than Task 6. | Left for Brian: speak on after a failed line before a tool, or leave it (default) |
| A8, B2 | nit | A clip that is no valid wav is copied, and Replay cannot play it. | Left: no way found for Kokoro to make one |
| A9, B3 | nit | Two notes in the docs and the memory. | Fixed |

## Test findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| T1, T2, T6-T9 | low | Missing cases: a restart, a failed write, a final message in two texts, a failed plain turn, Kokoro failing inside the answer, clips that must stay. | Fixed |
| T4 | low | The test of a failed join could fail on a very slow machine. | Fixed: more time between the sentences |
| T3, T5, T10, U1-U3 | nit | Weak checks and comments. | Fixed |

The build and the reviews ran about 100 wrong versions of the code. The ones that the tests did not catch gave the test findings above, or change nothing that a user can see. The gap that the Task 5 review left open (a wrong JSON name for `screenAudio` in the plain answer) is closed.
