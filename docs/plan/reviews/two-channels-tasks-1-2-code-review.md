# Code review: two-channels Tasks 1 and 2 (prompt probe, reply parser)

**Date:** 2026-12-27. Reviewed: `f7bff2d..97cbc14` on `claude/two-channels-stage-a-j5kkrh`. Fixes: the commits after `97cbc14`.

The initial passes of each cycle ran in one subagent with `/code-review high`. Each fix review ran in a new subagent. No review ran real Claude, macOS or bash 3.2.

| Round | Counts | What ran |
|---|---|---|
| app R1 | 0C/0H/1M 2L/0N | parser against the PRD |
| app R2 | 0C/0H/3M 2L/1N | probe script |
| app R3 | 0C/0H/0M 6L/5N | all app files again |
| app R4 (fix review) | 0C/0H/1M 5L/1N | |
| app R5 (fix review) | 0C/0H/1M 2L/1N | |
| app R6 (fix review) | 0C/0H/0M 2L/3N | |
| tests R1 | 0C/0H/1M 4L/4N | |
| tests R2 | 0C/0H/2M 5L/1N | with 108 mutants |
| tests R3 (fix review) | 0C/0H/1M 4L/2N | |
| tests R4 (fix review) | 0C/0H/0M 0L/3N | |

## Does a probe run on `97cbc14` still count?

The prompt text did not change. Only the script changed. A run on `97cbc14` in a normal terminal counts when all of this is true:
- No line of probe 2 says `FAIL` or `UNCLEAR`.
- Each of the 3 normal replies starts with `<spoken>`, has one spoken block, and has `<screen>` right after it.
- The follow-up reply is one `<spoken>` block and nothing else.

Otherwise, run the new version.

## App findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| A1 | medium | The probe passed a reply with text before `<spoken>` or with two spoken blocks. The server drops the screen of such a reply. | Fixed: the pattern follows `reply.go` |
| A2 | low | After a closing fence of 4 or more backticks, a later backtick on the line could hide `</screen>`. | Fixed in `reply.go`, with 2 cases |
| A3 | low | A relative claude path did not work. | Fixed |
| A4 | medium | The code word had to be in capitals. | Fixed |
| A5 | medium | With `GIT_DIR` set (a git hook, a dotfiles shell), the probe committed to that real repo. | Fixed: it unsets git's own list of such variables |
| A6 | medium | One cache miss by chance failed the gate. | Fixed: the round runs one more time (see B1, C1, C2) |
| A7 | low | An API error late in the run gives no verdict. | Text says to run it again |
| A8 | nit | With `record-claude.sh`, the output could be read too early. | Fixed with `cat` |
| A9 | low | A claude that does not start was called "too old". | Fixed |
| A10 | low | An indented ` ``` ` is not a fence. | Left: R19a says "a line that starts with" |
| A11 | low | A lost cache in the tool turn itself was not seen. | Fixed |
| A12 | low | Tokens sent without the cache were not seen. | Fixed: `UNCLEAR` |
| A13 | low | A missing code word changed the cache verdict. | Fixed: only the old word fails it |
| A14-A17 | nit | Wrong or missing texts. | Fixed |
| A18 | low | A broken config started another claude with no warning. | Fixed: it stops |
| A19 | nit | The parser is slow on 20,000 `</screen>` tags after a stray backtick (0.5 s). | Left: 1 ms at 1,000 tags |
| A20 | low | A second round could read the cache of the first one. | Fixed |
| B1 | medium | The retry after a tool turn could pass with no tool turn before it. | Fixed: a whole round repeats, not a step |
| B2, B3, B5 | low | Other gaps of the retry by step. | Fixed by the same change |
| B4 | low | The probe waits for each process that holds Claude's output. | Left, with a comment |
| B6, B7 | low, nit | A relative or missing `CONFIG`; empty blocks passed. | Fixed |
| C1 | medium | An answer from the old prompt got a second try. | Fixed: only a lost cache repeats the round |
| C2-C4 | low, nit | Two misses in different cases; `CONFIG` check when `CLAUDE` is set; texts. | Fixed |
| D1, D3-D5 | low, nit | A note for repeated blocks; comments; the call limit in the device file. | Fixed |
| D2 | low | One odd answer in the control turn makes the probe try the second flag. | Left: probe 1 has shown two times that the flag works |

## Test findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| T1 | medium | With `CLAUDE` or `CONFIG` set in the shell, `go test` could start real Claude turns. | Fixed: both are cleared, and the fake is first on `PATH` |
| T3 | medium | In the fake, a lost cache read 0 tokens. That hid a wrong rule for "lost". | Fixed: a part always stays in the cache |
| T4 | medium | No case told the two checks of probe 1 apart. | Fixed |
| T11 | low | 4 parser cases were missing. | Fixed: 53 cases now |
| T2, T5-T10, T12-T17 | low, nit | Missing modes and checks for flags, conversation, error kinds and folders. | Fixed |
| U1 | medium | No case had a follow-up with text around its block, or with no block. | Fixed: 3 modes |
| U2-U7, V1-V3 | low, nit | Start folders, mode names, failure output, comments. | Fixed |

One mutant of the probe survives on purpose: it takes the cache size from the first request of a turn, not the last. The tool result in the probe is too small to make a difference.
