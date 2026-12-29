# Code review: two-channels Task 4 (split replies in the agent)

**Date:** 2026-12-28. Brian: "Run the review". Reviewed: `a43b939` on `claude/two-channels-stage-a-j5kkrh`. Fixes: `0988076`, `925af8f` and the commit that adds this file.

The 5 initial passes ran in one subagent with `/code-review high`. Each fix review ran in a new subagent. No review ran real Claude or macOS.

| Round | Counts |
|---|---|
| app R1 | 0C/0H/1M 3L/2N |
| app R2 | 0C/0H/2M 3L/1N |
| app R3 | 0C/0H/0M 3L/3N |
| tests R1 | 0C/0H/1M 9L/0N |
| tests R2 | 0C/0H/2M 1L/1N |
| app R4 (fix review) | 0C/0H/1M 4L/6N |
| tests R3 (fix review) | 0C/0H/0M 6L/3N |
| app R5 (fix review 2) | 0C/0H/0M 4L/1N |
| tests R4 (fix review 2) | 0C/0H/0M 5L/2N |

No finding is a security concern. The fixes after the last round are small. Their tests pass, and no further round checked them.

## Decided by Brian (2026-12-29: "1", build the hard stop)

Both are built. The parser stops the voice by the rules of D2 in the plan, and the answer is all the text of Claude's last message. The review of this change is at the end.

| Id | Severity | Problem | Suggested |
|---|---|---|---|
| A1, A2 | medium | Only the text of Claude's result line counts as the answer. If that line is empty, or if the final message has two text parts, the real screen goes to the debug text and the app gets a bare `[info]` screen. It is not known if real Claude does this. | Take all text of Claude's last message |
| D2 | low | Claude forgets `</spoken>` and writes `<screen>` on the same line: the voice reads the whole screen aloud. | Close the voice block there when a status such as `[failed]` comes next. "The app reads `<screen>` as a tag" stays spoken text |

## App findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| A3 | medium | The stream stops inside a text, and the whole message comes later: the voice stopped in the middle. | Fixed: the rest is spoken |
| A4 | low | A message that was cut and sent again left its half screen in `reply`. Its first sentence is spoken two times. | Fixed for `reply`. The second sentence stays, because Replay needs it |
| A5, A6 | low | The final message index could name a message from before a tool call. | Fixed: it is the message that the result line repeats |
| A7, B10, C4, C5 | low, nit | A tag that is named in a sentence or in code broke the sentence. | Fixed |
| A8, B7 | low, nit | A tool call that was cut and never ran was a step. | Fixed |
| A9 | low | In a follow-up, the screen text and the text after it ran together. | Fixed |
| A10-A12, A16, B4, B5, B8, C2 | low, nit | The fallback voice read whole tables, headings and some `~` tags. | Fixed |
| A13 | nit | Tags inside code are removed from a built screen. | Left: the plan says so |
| A14, A15, A17, A18, B6, B9, B11 | nit | `#123`, a colon after the status, line breaks, comments, nested step arguments. | Fixed |
| B1, B2 | medium, low | The stream stops, and Claude Code sends another message in its place: the answer was not spoken. | Fixed for the main case, and only when the message id is another one |
| B3 | low | An answer that comes only in the result line, with a voice block, is not spoken. | Left: a wrong guess here would say every answer twice |
| C1, C3 | low | Rare forms of B1: the broken text had already ended, or it differs only in its spaces. The answer can then stay silent. The screen is right. | Left until Gate A: first check on a real stream that a message and its copy have the same id. Without that, the fix could say every answer twice |

The first form of the B1 fix compared only the words. The integration test `TestCrashRestart` then caught that one extra space made the voice say the whole answer again. So the message id decides now.

## Test findings

| Id | Severity | Problem | Result |
|---|---|---|---|
| T1 | medium | `TestRecordedStream` failed on correct real recordings with `<` in the screen. | Fixed |
| T2 | medium | The golden web flow passed when the app did not read the streamed text. | Fixed |
| T3 | medium | The guard against a slow golden recording did not work for the first clip. | Fixed |
| T4-T12, U1-U9, V1-V7 | low, nit | Missing cases: fallback voice through the server, follow-ups, blank blocks, cut arguments, retries, tables, punctuation. | Fixed |

The reviews ran about 260 wrong versions of the code. The ones that the tests did not catch gave the test findings above, or change nothing that a user can see.

## Review of the hard stop (2026-12-29)

Reviewed: `5e8fc69` (the hard stop and the whole last message). Fixes: `bf98b83`, `b7f1c5b`, `fbd3fc6`, `c25a8a0` and the commit that adds this section. Each round ran in a new subagent, one app pass and one test pass with `/code-review high`.

| Round | Counts |
|---|---|
| app R6 | 0C/0H/1M 10L/4N |
| tests R5 | 0C/0H/0M 9L/1N |
| app R7 (fix review) | 0C/0H/3M 6L/1N |
| tests R6 (fix review) | 0C/0H/0M 7L/1N |
| app R8 (fix review 2) | 0C/0H/1M 8L/1N |
| tests R7 (fix review 2) | 0C/0H/0M 6L/2N |
| app R9 (fix review 3) | 0C/0H/1M 4L/3N |
| tests R8 (fix review 3) | 0C/0H/0M 6L/3N |
| app R10 (fix review 4) | 0C/0H/0M 4L/1N |
| tests R9 (fix review 4) | 0C/0H/0M 2L/1N |

No finding is a security concern. The fixes after the last round are small. Their tests pass, and no further round checked them. No normal reply of 1 to 3 sentences was cut: the reviews tried about 246,000 of them. Millions of random replies gave the same result in one piece and in small chunks.

| Round | Severity | Problem | Result |
|---|---|---|---|
| R6 | medium | A tag that is named next to `/`, `*` or a letter ended the voice. | Fixed |
| R6 | low | A status as the first word threw the whole voice away. | Fixed: only the token is left out |
| R6 | low | "9 p.m. in", "No. 3" and a wrapped line that starts with a number ended the voice too early. | Fixed |
| R6 | low, nit | `</screen>` in code, text after the voice block, a bold status, the `•` list mark. | Fixed |
| R7 | medium | A tag in code or quotes with more words in them ended the voice. | Fixed |
| R7 | medium | After a forgotten `</spoken>`, a screen that starts with bold text, an emoji or a small letter was read aloud. | Fixed when no blank stands after the tag |
| R7 | medium | A status in a code fence cut the fence in two. | Fixed |
| R7 | low | A voice with wrapped lines ended after six lines. | Fixed: a line break ends no sentence |
| R8 | medium | After that fix, a voice of plain lines had no limit. | Fixed: ✓ and ✗ facts and the twelfth line stop it |
| R8 | low | A stray `"` or backtick before the tag. | Fixed |
| R9 | medium | A voice that begins with ✓ was not spoken. | Fixed |
| R9 | low | A tag in code after the end of a sentence in that code; a screen that starts with code right after code. | Fixed |
| R10 | low | A voice made of ✓ and ✗ lines said only the first line. | Fixed: a voice that begins with a claim tag can have more of them |
| R10 | low | Rare mixes of a stray mark and a tag in code or quotes. | Fixed |

Left, all rare. No text is lost in them:

- `"Continue?" prompt`, `Dec. 29` and `J. R. Smith` count as sentence ends. This matters only near the sixth sentence.
- `Done. <screen> **Result:**` after a forgotten `</spoken>` is read aloud, because a blank and no status follow the tag.
- A code fence that never closes hides a status after it. The screen then starts with `[info]`.
- When the voice starts with `[failed]` and Claude sends no screen, the built screen says `[info]` (D4).
- The live view can show the rest before a screen that comes in a second text. `result.screen` puts them in order at the end.
- The first list line of the rest loses its indent.
- A tag in quotes after the end of a sentence in them (`"Done. <screen>"`) opens the screen.
- A table, heading or fence on the same line as a first `[done]` is spoken.
- The twelve-line limit can cut a sentence with that many wrapped lines.
- `The 5" pipe fails now <screen>[failed] "x"`: with no end mark, a stray quote before the tag and quotes after it, the first screen line is read aloud.
- A ✓ in the voice goes to Kokoro as it is. Check at Gate A what it says.
- A fence on one line counts as a fence for `</screen>` (R19a), but not for the status line.
