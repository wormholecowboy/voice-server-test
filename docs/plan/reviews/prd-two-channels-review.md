# PRD review: two channels, add a repo, debug tab, replay, follow-up

2026-12-26 · PRD: `docs/plan/prd-two-channels.md`

## Round 1 (2 passes: 1 completeness and consistency, 2 security of F2 and new inputs)

Count: 0C/2H/12M 8L/2N.

| Id | Pass | Severity | Where | Finding | Status |
|----|------|----------|-------|---------|--------|
| P1 | 1 | high | R38/R39 | Stream mode joins all spoken clips of a turn (pre-tool lines too) into one wav, and one clip can hold sentences of 2 messages. Replay of the final part only cannot be built on it. | Fixed: R38a, R38b |
| P2 | 1 | high | R26/R30 | Repo ids must match `^[a-z0-9][a-z0-9-]*$`. `.dotfiles` fails, and a browse root itself was not addable. | Fixed: R26, R30 |
| P3 | 1 | medium | R14-R18 | Not said which log lines become screens (no speech, RUN_ERROR, follow-ups, partial), or how far back goes. | Fixed: R15a, R15b |
| P4 | 1 | medium | R17 | No fallback for a new reply with no screen or no Status line. The spoken fallback would speak screen markdown. | Fixed: R17a, R17b |
| P5 | 1 | medium | R19-R21 | No event shape for screen text, no log field, `reply` meaning unclear, which screen wins unclear. | Fixed: R19b, R20a, R20b |
| P6 | 1 | medium | R19, G1 | Tag order and tags quoted in code are not covered. A plain search for `</screen>` cuts early. | Fixed: R19a, G1 |
| P7 | 1 | medium | R18/R34 | No live steps in plain mode. The log keeps tool names only, not step texts. | Fixed: R18a, R20c |
| P8 | 1 | medium | R40-R44 | Follow-up transport, button state during a turn, and screens from before a session reset are not covered. | Fixed: R40a, R40b, R44, R46a |
| P9 | 1 | medium | R31 | Runtime add writes the repo list and lock map while handlers read them: a Go map race, and a nil lock. | Fixed: R31a, G2 |
| P10 | 1 | low | R7/R8 | Marker tokens not defined; `~` clashes with `~/` paths. | Fixed: R7, R8 |
| P11 | 1 | low | Gates | No gate for reload, plain mode, restart, race, Replay, expired audio, follow-up screen. | Fixed: G7, G8 |
| P12 | 1 | low | R12, G4 | "When possible" and "about 8" cannot be tested. | Fixed: R12, G4 |
| P13 | 1 | low | R35/R36 | "New conversation" is in the header now; its new place was not clear. | Fixed: R35, R36 |
| P14 | 1 | low | R22/R43 | One const prompt; the follow-up needs a second one picked per turn. | Fixed: R43a. Changed 2026-12-26 (Brian: "Mark the message"): one prompt and a mark in the message |
| P15 | 1 | low | R37/R39 | How the app knows audio expired, and Replay during recording, not said. | Fixed: R39, R39a |
| P16 | 2 | medium | R44 | Screen text sent back as the user's words turns tool output into user instructions. | Fixed: R44b (Brian: choice 1, quoted data from the log, 8 KB cap). Changed 2026-12-27 to choice 2 (Brian: "Disable follow-up on older screens."): no screen text goes to Claude (R44), R44b dropped |
| P17 | 2 | medium | R31 | One tap gives `acceptEdits` to forks and dotfiles; hooks and MCP servers may run commands. | Fixed: R28a (Brian: choice 1, warn and confirm) |
| P18 | 2 | medium | R27 | Input form not set; absolute paths leak; a string prefix lets `~/things/myc2` pass. | Fixed: R27a-R27d |
| P19 | 2 | low | R27/R29 | A folder swapped for a symlink after the add. | Fixed: R27e |
| P20 | 2 | medium | R29 | Two adds at once, a cut write, and ids also in config.json. | Fixed: R29a, R29b |
| P21 | 2 | medium | R30 | A reused id gets the old log and Claude session. | Fixed: R30a |
| P22 | 2 | low | R26 | Huge folders (node_modules). | Fixed: R26a |
| P23 | 2 | nit | R32 | Browse GET vs add POST and CORS not said. | Fixed: R26a, R32 |
| P24 | 2 | nit | R13 | Classes and links not limited. | Fixed: R13a |

## Round 2 (fix review, 1 pass)

Count: 0C/0H/6M 12L/2N. All fixed in the PRD.

| Id | Severity | Where | Finding | Fix |
|----|----------|-------|---------|-----|
| V1 | medium | R18/R41 | A follow-up with tools would show steps on the screen. | R18b: steps go to the status line. |
| V2 | medium | R15a/R15b | Failed screens and back/forward unclear; a failed follow-up replaced the screen. | R15a, R15b, R15c. |
| V3 | medium | R19b | "Last message with a screen" works only in stream mode. | R19b: final message only. |
| V4 | medium | R8 | `- ~/path` was colored as inferred. | R8: a space must follow the tag. |
| V5 | medium | R27e | The re-check would break config repos outside the roots. | R27e: repos.json repos only. |
| V6 | medium | R13/G3 | No gate tests script injection. | G3a. |
| V7 | low | Gates | Several requirements have no gate. | G7 list. |
| V8 | low | R15a | 50 log lines give fewer than 50 screens. | R15a: screens-only query. |
| V9 | low | R17/R17a | Old and new lines without a screen look the same. | R17a: server stores the fallback screen. |
| V10 | low | R19a | Two end rules overlap; reversed order has no expected result. | R19a: first `</screen>` not in code; R19c. |
| V11 | low | R17b | No-spoken-no-screen case; token spoken or not. | R17b. |
| V12 | low | R20a | `n` not defined; app keeps only the newest message id. | R20a. |
| V13 | low | R38b | screenAudio file name and edge cases. | R38c, R38d. |
| V14 | low | R39 | `<audio>` does not show a 404. | R39: load error = expired. |
| V15 | low | R30 | A collision on a root id would show the username. | R30 step 4. |
| V16 | low | R28/R29b | Paths compared in different forms. | R28: EvalSymlinks on both. |
| V17 | low | R26a | Time limit result not said. | R26a. |
| V18 | low | R31 | "Default mode" unclear. | R31: global mode (`EffectiveClaude`). |
| V19 | nit | R20c | Failed turns kept no steps. | R20c. |
| V20 | nit | R27a/R30a | Root label; history after a re-add. | R27a label; R30a history loss accepted. |

## Round 3 (fix review, 1 pass)

Count: 0C/0H/2M 11L/2N. All fixed in the PRD.

| Id | Severity | Where | Finding | Fix |
|----|----------|-------|---------|-----|
| W1 | medium | R19b/R20a | A pre-tool message's screen streamed live over the steps. | R20a: a streamed screen is tentative. |
| W2 | medium | R38c/R38d | A kept first clip is deleted by segment clean-up at restart. | R38d: copy to `_screen.wav`; keep list. |
| W3 | low | R46a | RUN_ERROR data is in metadata; a failed follow-up came back as a screen. | R46a. |
| W4 | low | R17a | Fallback screen built for follow-ups; "missing = old" too wide. | R17a. |
| W5 | low | R17b | Empty Status text gave no voice. | R17b. |
| W6 | low | R19c | Late `<spoken>` result conflicted with R19a. | R19c. |
| W7 | low | R19a | A stray backtick while streaming. | R19a: backtick pair on one line. |
| W8 | low | R15a/R18 | No screen after a no-speech or 409 turn. | R15d. |
| W9 | low | R18b | "Status line" name clash. | R18b: note line. |
| W10 | low | R40a/R44 | Bad or unknown `screenRunId`; failed or old screens. | R44a. |
| W11 | low | R30/R27a | Empty id gave `-2`; a `~` root showed the username. | R27a, R30 steps 4-5. |
| W12 | low | R38d/R39 | Replay with no screenAudio. | R38e. |
| W13 | low | Gates | More requirements with no gate. | G7, G8, R27e. |
| W14 | nit | R30a | Exception never applies at add time. | R30a. |
| W15 | nit | R8 | Trimmed cells, `* ` and `1. ` lists. | R8. |

## Round 4 (fix review, 1 pass)

Count: 0C/0H/0M 6L/2N. Only low and nit, so the review stops. All fixed in the PRD.

| Id | Severity | Where | Finding | Fix |
|----|----------|-------|---------|-----|
| X1 | low | R38b/R38e | Stream fallback voice belonged to no message, so Replay was off; modes differed. | R38b: fallback clips count as the final message's. |
| X2 | low | R30 | A home-folder root got the username as its id. | R30 step 1: `home`. |
| X3 | low | R44a | A follow-up on the latest failed screen got no context. | R44a: always add error text and transcript. Changed 2026-12-27: no follow-up on a failed screen. |
| X4 | low | R15d | Other HTTP refusals left the screen undefined. | R15d: any refusal before the turn runs. |
| X5 | low | R17b | The token got spoken; no-Status-line case missing. | R17b. |
| X6 | low | Gates | R38e, R44a, R30 home had no gate; R18a in the wrong gate. | G7, G8. |
| X7 | nit | R38d | Keep-list sentence not needed. | Removed. |
| X8 | nit | R19a | Fences and double backticks. | R19a. |

## Summary

| Round | Count |
|-------|-------|
| R1 (2 passes) | 0C/2H/12M 8L/2N |
| R2 | 0C/0H/6M 12L/2N |
| R3 | 0C/0H/2M 11L/2N |
| R4 | 0C/0H/0M 6L/2N |

Open: nothing. Brian decided P16 on 2026-12-26 (R44b, choice 1) and changed it on 2026-12-27 to choice 2: follow-ups work only on the newest screen (R44, R44a, R44c). The change had no review round.
