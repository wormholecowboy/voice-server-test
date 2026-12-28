# Two-channels plan review (`../impl/two-channels-impl.md`)

**Date:** 2026-12-26. Brian: "Run the review". Three passes in one subagent, then fixes, then a fix review in a new subagent. Locked: the PRD review (P1-X8, P16, P17) and Q1-Q3.

Pass 1: does the plan fit the code. Pass 2: security and robustness. Pass 3: completeness and tests.

## Round 1 (3 passes)

Count: 0C/0H/11M 13L/0N (pass 1: 6M 4L, pass 2: 4M 6L, pass 3: 1M 3L).

| Id | Pass | Severity | Task | Finding | Status |
|----|------|----------|------|---------|--------|
| T1 | 1 | medium | 4, 5, 8 | The old app's golden web flows and 2 Go tests fail before stage B; `checkScripted` can no longer find a slow recording. | Fixed: Tasks 4, 8, 11 |
| T2 | 1 | medium | 14 | "Off while Brian records" turns the Follow-up button off during its own press, so the release is lost. | Fixed: Task 14 |
| T3 | 1 | medium | 10, 11 | `scrollToEnd` moves the main tab to its bottom after each turn. | Fixed: Tasks 10, 11 |
| T4 | 1 | medium | 5, 11 | The plain answer lacks fields that the app reads; a failed plain turn has no `runId`. | Fixed: Tasks 5, 11 |
| T5 | 1 | medium | 4 | The fallback voice could speak a pre-tool line in place of the answer. | Fixed: Task 4 |
| T6 | 1 | medium | 11 | An upload that fails and a catch-up that times out leave "Working…" on the screen. | Fixed: Task 11 |
| T7 | 1 | low | order | "Blocked By" and "Needs" were wrong in some places. | Fixed: overview, Tasks 4, 5 |
| T8 | 1 | low | 6 | The fake Kokoro makes equal clips, so the tests prove nothing. | Fixed: Task 6 |
| T9 | 1 | low | 15, 17 | The test repos are inside the server's folder, so each add warns. | Fixed: Task 15 |
| T10 | 1 | low | 18 | A 409 shows the wrong text; Space does not press the sheet's buttons. | Fixed: Task 18 |
| T11 | 2 | medium | 13 | The quote escape fails for 5 or 8 characters in a row. | Fixed: Task 13. Not needed since 2026-12-27: no screen text goes to Claude (R44) |
| T12 | 2 | medium | 15, 17 | New locks at an add let two turns run in one repo; a slow disk blocks turns. | Fixed: Tasks 15, 17 |
| T13 | 2 | medium | 17 | A settings file that links to `/dev/zero` fills the memory. | Fixed: Task 17 |
| T14 | 2 | medium | 1 | The probe does not test a repo that changes; the fallback had no task. | Fixed: Tasks 1, 3 |
| T15 | 2 | low | 13 | The note `new session` can have more text after it. | Fixed: Tasks 4, 13 |
| T16 | 2 | low | 16 | `os.ReadDir` gives no partial list; the time limit covers too little. | Fixed: Task 16 |
| T17 | 2 | low | 15, 17 | Paths are compared in different forms; double entries in `repos.json`. | Fixed: Tasks 15, 17 |
| T18 | 2 | low | 15 | An empty `browse_roots` also stops the added repos. | Fixed: R25a, Tasks 15, 19 (Q6, Brian: choice 1) |
| T19 | 2 | low | 17 | Another worktree of the server gives no own-code warning. | Fixed: R28b, Task 17 (Q4, Brian: choice 1) |
| T20 | 2 | low | 2 | `<screen>` in a spoken sentence cuts the voice. | Fixed: D2, Task 2 |
| T21 | 3 | medium | 2, 4 | A line before the first tag makes the voice read the tags. | Fixed: Tasks 2, 4 |
| T22 | 3 | low | 17 | The bad paths are not tested on the add API. | Fixed: Task 17 |
| T23 | 3 | low | 8, map | R4-R6, R9 and R10 had no real check. | Fixed: Task 8, map |
| T24 | 3 | low | 14 | A follow-up with no sound shows no answer. | Fixed: R41a, Task 14 (Q5, Brian: choice 1) |

## Round 2 (fix review, 1 pass, new subagent)

Count: 0C/0H/1M 7L/0N. All fixed in the plan.

| Id | Severity | Task | Finding | Status |
|----|----------|------|---------|--------|
| U1 | medium | 11 | One live view for all turns: a 409 or a turn of another repo removes the steps of a turn that still runs. | Fixed: the live view belongs to its turn |
| U2 | low | 4-6 | One more Go test changes; the golden files fail between Tasks 5 and 8. | Fixed: Tasks 4, 5, 6 |
| U3 | low | 9 | The fake page presses disabled buttons and has no scroll height, so two tests cannot fail. | Fixed: Task 9 |
| U4 | low | 17 | A server started through a symlink gives no own-code warning. | Fixed: Task 17 |
| U5 | low | 3 | The second flag of Gate 0 was in no task. | Fixed: Task 3 |
| U6 | low | 11, 12 | Task 11 needs Task 8, and tested a button of Task 12. | Fixed: Tasks 11, 12 |
| U7 | low | 2, 4 | The code would not build between Tasks 2 and 4, and between Tasks 4 and 6. | Fixed: Tasks 2, 4 |
| U8 | low | 14 | The Follow-up button had no touch rules for the iPhone. | Fixed: Tasks 14, 20 |

## Round 3 (fix review, 1 pass, new subagent)

Count: 0C/0H/1M 1L/0N. Both fixed in the plan.

| Id | Severity | Task | Finding | Status |
|----|----------|------|---------|--------|
| W1 | medium | 11, 14 | The main tab reads only the newest send. After a send in another repo, or a failed second send, the steps of a turn that still runs go away, and Follow-up turns on too early. | Fixed: one running turn per repo |
| W2 | low | 11 | The drawing rule did not allow Back during a turn (D7). | Fixed: Task 11 |

## Round 4 (fix review of Tasks 11 and 14, 1 pass, new subagent)

Count: 0C/0H/1M 2L/0N. All fixed in the plan.

| Id | Severity | Task | Finding | Status |
|----|----------|------|---------|--------|
| X1 | medium | 11 | A turn that loses its connection while another repo has the newest send never ends in the app, so its steps stay and Follow-up stays off. | Fixed: catch-up, timeout and resume for each running turn |
| X2 | low | 11 | Two turns of one repo can overlap during an upload. | Fixed: Task 11 |
| X3 | low | 11, 14 | The note line had no repo. | Fixed: a note per repo |

## Round 5 (fix review of Tasks 11 and 14, 1 pass, new subagent)

Count: 0C/0H/0M 3L/0N. Only low, so the review stops. All fixed in the plan.

| Id | Severity | Task | Finding | Status |
|----|----------|------|---------|--------|
| Y1 | low | 11, 14 | The D8 note and the follow-up test did not agree. | Fixed: D8, Task 14 |
| Y2 | low | 11 | Part 1 has a visible change and had no tests of its own. | Fixed: Task 11 |
| Y3 | low | 11 | The timeout ends a lost turn before the app reads the log. | Fixed: Task 11 |

## Summary

| Round | Count |
|-------|-------|
| R1 (3 passes) | 0C/0H/11M 13L/0N |
| R2 | 0C/0H/1M 7L/0N |
| R3 | 0C/0H/1M 1L/0N |
| R4 | 0C/0H/1M 2L/0N |
| R5 | 0C/0H/0M 3L/0N |

Pattern: rounds 2 to 4 each found one medium in Task 11, always about two turns at the same time in `web/app.js`. The app follows only the newest send. Task 11 now has two parts, and the turn tracking comes first.

Closed 2026-12-26: Brian took choice 1 for T19 (Q4), T24 (Q5) and T18 (Q6): "Take 1 for all four". Nothing is open. These edits came after round 5 and had no review round of their own.

Changed 2026-12-27, Brian: "Disable follow-up on older screens." Task 13 lost the quoted screen text, `Opts.FreshPrompt` and the log field `screenRunId`. Task 14 turns the button off (D15). This change had no review round either.

Not counted, because P17 was locked: the add warning covered hooks and `.mcp.json`, but not settings that let tools run without asking. Brian's fourth pick closes this too: R28a and Task 17 now cover them (Q7).
