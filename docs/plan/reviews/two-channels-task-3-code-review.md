# Code review: two-channels Task 3 (system prompt and Claude flags)

**Date:** 2026-12-27. Brian: "Run the review". Reviewed: `ecb5c5c` on `claude/two-channels-stage-a-j5kkrh`. Fixes: `766fe1f` and the commit that adds this file. The plan change `abb0782` was not part of it.

The 4 initial passes ran in one subagent with `/code-review high`. The fix review ran in a new subagent. No review ran real Claude or macOS.

| Round | Counts |
|---|---|
| app R1 | 0C/0H/0M 3L/0N |
| app R2 | 0C/0H/0M 2L/4N |
| tests R1 | 0C/0H/1M 5L/1N |
| tests R2 | 0C/0H/0M 1L/4N |
| app R3 (fix review) | 0C/0H/0M 0L/0N |
| tests R3 (fix review) | 0C/0H/0M 1L/1N |

No finding is a security concern. No fix changed what the server does.

## App findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| A1 | low | Until Task 4, the old splitter can also speak the screen block, when Claude sends no `<spoken>` or no `</spoken>`. | Left: Task 4 replaces the splitter. Its tests must cover both replies |
| A2 | low | 2 of the 4 real replies at Gate 0 had more than 3 spoken sentences. | Left: Gate A checks it with 10 prompts |
| A3 | low | The new prompt puts the "no code, no file paths" rule only on the final voice block, not on the short line before a tool. | Open, Brian. Default: leave it until Gate A, because a change of the prompt needs a new probe run |
| A4 | low | Older than Task 3: `sessionGone` is a loose pattern on all of stderr. A plain turn (`Ask`) that fails for another reason can run a second time in a new conversation. Shown with a fake: `tmux session work not found` and an API error gave 2 runs. | Open, Brian |
| A5 | low | Typed text that starts with `[follow-up]` gets a voice-only answer. Voice cannot do this, because `whisper.go` removes `[...]`. | Open, Brian. Default: accept it |
| A6, A8, A9 | nit | Comments: the snapshot holds until a compact, the cost of a new prompt, the reason for one line, do not change the variable. | Fixed |
| A7 | nit | A file with CRLF line ends puts `\r` in the prompt. | Left: `TestSystemPromptIsOneLine` catches it |

## Test findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| T1 | medium | The fake Claude wrote its record line by line. Two runs at the same time mixed their lines, so `TestServerScripted` failed now and then (7 of 16 under load, 4 of 16 before Task 3). | Fixed, see U1: 0 of 16 under load |
| T2, T3, T5 | low | No test saw a missing flag on a follow-up, a repeated flag, or the message as an argument. | Fixed: `checkArgs` compares the exact list |
| T4 | low | Nothing linked the mark in the code to the mark in the prompt. | Fixed: a test |
| T6 | low | Only the integration tests saw a wrong join of the prompt lines. | Fixed: `TestJoinLines` |
| T8 | low | Older: no test for "no second run after Claude said something". | Fixed: `TestStreamNoRetryAfterText`, fake mode `resume_fail_late` |
| T9 | nit | The last subtest failed when it ran alone. | Fixed: it skips |
| T7, T10, T11 | nit | Comments. | Fixed |
| T12 | nit | Extra line breaks at the end of stdin are not seen. | Left: no effect on a turn |
| U1 | low | The fix of T1 was one write in dash, but not in bash (`/bin/sh` on macOS). | Fixed: `cat` appends the record. 200 runs in pairs had no mixed record, in dash and in bash |
| U2 | nit | With only some subtests (`-run`), the last one can fail. | Comment |

Each new test was seen to fail on a copy with the wrong code.
