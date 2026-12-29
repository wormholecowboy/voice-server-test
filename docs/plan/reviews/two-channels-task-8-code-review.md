# Code review: two-channels Task 8 (golden files and the shape check)

**Date:** 2026-12-29. Brian: "Build tasks 6 to 8", with a review of each. Reviewed: `8948174` on `claude/two-channels-stage-a-j5kkrh`. Fixes: `8cf7183`, `539f118`, `1ab76a6`, `6f8e50d` and the commit that adds this file.

The 4 initial passes ran in one subagent with `/code-review high`. Each fix review ran in a new subagent, one app pass and one test pass. No review ran real Claude or macOS.

| Round | Counts |
|---|---|
| app R1 | 0C/0H/3M 8L/2N |
| app R2 | 0C/0H/0M 3L/7N |
| tests R1 | 0C/0H/0M 5L/1N |
| tests R2 | 0C/0H/0M 2L/6N |
| app R3 (fix review) | 0C/0H/1M 5L/2N |
| tests R3 (fix review) | 0C/0H/0M 5L/2N |
| app R4 (fix review 2) | 0C/0H/2M 4L/1N |
| tests R4 (fix review 2) | 0C/0H/0M 4L/1N |
| app R5 (fix review 3) | 0C/0H/0M 3L/2N |
| tests R5 (fix review 3) | 0C/0H/1M 1L/0N |
| app R6 (fix review 4) | 0C/0H/0M 3L/1N |
| tests R6 (fix review 4) | 0C/0H/0M 2L/2N |

No finding is a security concern: the tool only reads files on Brian's machine. No finding is in the server: only `tools/screencheck`, the tests and the steps changed. The small fixes after the last round have tests, and no further round checked them.

**Pattern:** three of the four medium findings after R1 came from the rules that guess what an odd text means. Round 5 made those rules fewer. Do not add more of them: Brian reads each answer in step 4c.

## Medium findings, all fixed

| Id | Problem |
|---|---|
| A1 | The tool missed a repeated sentence behind a label or a handle ("Q1: …"). |
| A2 | A tag in a message before a tool made a good answer BAD. |
| A3 | Step 4d told Brian to ignore each FAIL, also a real one. |
| C1, E1 | A second screen in one answer is lost in the app, but the answer counted as good. |
| E2 | A `</screen>` that stayed on the screen was not found right after code or in a heading. |
| Y1 | A turn that Brian stops gave a false PROBLEM line. |

The low and nit findings (A4-A11, B2, B6-B10, T1-T6, U1-U8, C2-C8, V1-V7, E3-E7, X1-X5, F1-F5, Y2, G1-G3, Z1, Z2, Z4) are fixed, or covered by the list below.

## Left as they are

- Two sentences with the same words behind two different labels ("One thing: …" and "Bug: …") are no repeat. With one rule for both, "On the laptop: …" and "On the mini: …" would be a repeat.
- A second voice after the screen shows only in the `Outside the blocks:` line and as LOOK in step 4d.
- A line break in the voice can hide a repeated sentence (B1). The LOOK line covers it.
- "p.m." and the like can end a sentence (B3). Fences of `~~~` or four backticks are not read as code (B4).
- An answer with no blocks that names a tag gets one reason too many (G4). It is BAD anyway.
- The id check asks for a result line with the subtype "success" (Z3).
- The server itself: code on one line between three backticks (```` ```make test``` ````) opens a code block that does not end, so a `</screen>` after it stays on the screen. Older than Task 8. The shape check reports it. Fix it in `codeSpans` if Gate A shows it.
