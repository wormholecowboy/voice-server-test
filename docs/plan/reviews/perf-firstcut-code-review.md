# Code review: first-clip cut (perf plan Task 11 cut + J2)

**Date:** 2026-12-20. Commit reviewed: `9b4f0e1`. Fixes: `eb02423` and the commit after it.
Initial passes (app R1-R2 with `/code-review high`, tests R1-R2 by hand with mutations) ran in one subagent; the fix review (app R3, tests R3) ran in a second one, together with the whole-app security review (`security-review-2026-12-20.md`).

| round | counts |
|---|---|
| app R1 | 0C/0H/2M 4L/5N |
| app R2 | 0C/0H/0M 0L/1N |
| tests R1 | 0C/0H/0M 4L/3N |
| tests R2 | 0C/0H/0M 0L/2N |
| app R3 (fix review) | 0C/0H/0M 1L/4N |
| tests R3 (fix review) | 0C/0H/0M 2L/1N |

R3 found only low and nit items, so the review stopped there; they are fixed too.

## Fixed

- **A1 (medium):** a cut at a dash got a full stop added by `SpeechText`, so Kokoro read the first clip as a finished sentence. A line that ends in a dash after a space now keeps it as a pause; other dash endings (`---`, `--`, `<-`) still get a full stop (R3 F1, suggested default).
- **A4 (low):** the 15-byte rest rule counted the space after the mark. Now measured on the trimmed rest.
- **A8:** no cut when `SpeechText` would empty the head; `alone` is reset at each seq 0 (defensive).
- Docs and comments (A5, A6 bytes not characters, A9, A10 build note, A11, A12, R3 F2-F4).
- Tests: thresholds pinned with literals (80/25/15), every break mark, two commas, padding, rest to the front of the queue, raw vs cleaned clip text, a failing cut first clip, a head that cleans to empty, multi-line dash endings, JSON errors checked.

## Decided 2026-12-21 (Brian: "Yes to both"), built

A2 and A3 done with the suggested defaults: `CutFirst` skips a break inside inline code or a Markdown link and one followed by a list number, bullet, `>` or `#`, and takes the next usable break. A7 left as is (lengths on raw Markdown).

## Were open

- **A2 (medium, judgment):** a break inside inline code or a Markdown link splits the pair, so `SpeechText` no longer removes the marks and Kokoro can read a URL or backticks aloud. Suggested default: skip breaks inside `` `…` `` and `[…](…)`.
- **A3 (low, judgment):** a break just before a list number, `>`, `#` or bullet makes `SpeechText` drop that marker from the rest ("1)" is lost). Suggested default: skip such breaks.
- **A7 (nit, judgment):** the 80/25/15 limits count raw Markdown (link URLs, `**`). Suggested default: leave as is unless A2 is done by cutting the cleaned text.
