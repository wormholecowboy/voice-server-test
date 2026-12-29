# PRD: two channels, add a repo, debug tab, replay, follow-up

2026-12-26 · Brian Gildea

Status: reviewed (4 rounds: P1-P24, V1-V20, W1-W15, X1-X8, `docs/plan/reviews/prd-two-channels-review.md`). P16 decided again on 2026-12-27 (R44): follow-ups work only on the newest screen. P17 decided (R28a). The plan review added R25a and R41a and widened R28a and R28b (2026-12-26). Nothing is open.

## Goal

The app gives two kinds of information that work together. The screen shows facts that Brian can scan in a few seconds. The voice explains them and says what matters. Brian also adds a repo from the app, and the old conversation view moves to a debug tab.

## Problem now

- Claude writes `<spoken>…</spoken>`, then a full answer (`internal/agent/claude.go:21`).
- The app shows the full answer as plain text with code blocks only (`web/app.js:447`).
- A long answer is slow to read on a phone. A short answer is often the same as the voice.
- To add a repo, Brian must edit `~/.voice-server/config.json` and restart the server.

## Decisions

| Id | Decision |
|----|----------|
| Q15/Q16 | The screen is markdown with fixed sections, not HTML. The app owns all styles. It adds colors and badges from fixed markers. |
| Q17 | The main tab shows one screen at a time, with back and forward buttons. |
| Q18 | While Claude works, the screen shows a live list of steps. The final screen then replaces it. |
| Q19 | The plus button browses only folders in the browse roots from config. Default roots: `~/things/myc` and `~/.dotfiles`. Only a folder with `.git` can be added. |
| Q20 | A reply has only `<spoken>` and `<screen>`. Claude writes no full answer. |

Why markdown and not HTML (Q16): HTML from Claude could carry an injected script, it uses about 2 times more tokens, it breaks while it streams, and each reply could get a new layout.

## F1: two channels

**Reply shape**
- R1. Each final reply starts with `<spoken>…</spoken>`, then `<screen>…</screen>`. The voice starts first, and the screen fills while the voice talks.
- R2. A short line before a tool call keeps its current form: `<spoken>` only, no `<screen>`.
- R3. Text outside the two blocks goes only to the debug tab.

**Parser** (P6)
- R19. The spoken parser (`internal/speech/reply.go`) also splits out the screen block while the reply streams in.
- R19a. `<screen>` counts right after `</spoken>` (whitespace allowed), at the start of a message, and as the end of an open voice block (R19d). The screen ends at the first `</screen>` that is not inside inline code or a code fence, or at the message end if there is none (V10). A line that starts with ```` ``` ```` opens or closes a code fence. Other backticks pair left to right on one line, and a backtick with no pair before the line end does not open code (W7, X8).
- R19c. Reversed order (`<screen>…</screen>` first, then `<spoken>…</spoken>`): the screen counts. The late `<spoken>` block, with its tags, is other text (debug tab only). A `<spoken>` inside the screen stays screen text. The voice then uses the fallback (R17b) (W6).
- R19b. Only the final message's screen counts, in stream mode and plain mode alike (V3). A screen in an earlier message goes only to the debug tab. If the final message has no screen, R17a applies. The final message is all the text of Claude's last message, not only its last part (Brian 2026-12-29).
- R19d. The voice has a hard stop (Brian 2026-12-29: keep the tags and add the hard stop). It ends at `</spoken>`, at `<screen>`, at a status token, at a heading, list, table or code block, and after six sentences or twelve lines. The rest goes to the screen, so no text is lost. In a follow-up, only a tag or a status token stops the voice, and the rest goes to the debug tab. In plain mode the answer is the result line, because no other text comes. The exact rule is D2 of the implementation plan.

**Voice rules**
- R4. The voice gives the main point and what Brian must do. It does not read the screen aloud.
- R5. The voice points to the screen by handle or section, for example "Two tests fail. The names are on screen."
- R6. The current limits stay: 1-3 short sentences, under 60 words, no code, no lists.

**Screen sections, in this fixed order** (from the COMM learnings, `~/.claude/skills/comm/learnings.md`)
- R7. **Status line:** one line, first. It starts with one of 4 fixed tokens: `[done]`, `[needs-you]`, `[failed]`, `[info]` (P10). The app shows it as a colored banner.
- R8. **Facts:** bullets with one fact per line (L14), or a table for a list of items (L19). Claims get ✓ / ~ / ✗ tags (L04). A tag counts only as the first character after a list item marker (`- `, `* `, `1. `), or as the first character of a table cell after trimming, and only when a space or the end of the cell comes after it: `- ~ `, `| ✓ ` (P10, V4, W15). So `- ~/.voice-server/…` stays plain. The app colors these tags.
- R9. **Question:** at most one, with a handle, a priority and numbered choices (L01, L11, L12, L15). Only when Claude needs an answer.
- R10. **Next:** one line on the next step.
- R11. Facts and Next are optional. The Status line is required.
- R12. At most 8 bullets and 4 table columns. A longer screen scrolls (P12).

**Markdown subset that the app renders**
- R13. Headings, bullets, numbered lists, tables, bold, inline code, code blocks, and the fixed tokens. Nothing else becomes markup. The app builds all elements itself and inserts text only, never HTML from Claude.
- R13a. CSS classes and badges come from a fixed map in the app, never from Claude's text. Links, images and autolinks stay plain text (P24).

**Fallbacks** (P4)
- R17. A turn from before this change has no screen. The app shows its display text as a plain screen.
- R17a. A normal turn that ran Claude and gave no screen block, and no status line after the hard stop (R19d), shows its spoken and other text as a plain screen with the `[info]` status. The server builds this screen and stores it in `result.screen` (V9). So a `RUN_FINISHED` line that is not a follow-up or "no speech" and has no `screen` is an old line (W4). Follow-ups never get this screen. A screen with no Status line gets an `[info]` banner.
- R17b. When `<spoken>` is missing, the spoken fallback (`SpokenFallback`, `internal/agent/stream.go`) speaks only the text of the screen's Status line, without its token (`[done]`). If that text is empty, or the screen has no Status line, it speaks the first 2 sentences of the screen text, after the markdown and the R7 tokens are removed (W5, X5). With no screen either, it speaks the first 2 sentences of the other text after the markdown is removed. It never speaks raw markdown or tags (V11).

**Main tab**
- R14. The main tab shows one screen at a time, for the selected repo.
- R15. Back and forward buttons move through earlier screens of this repo. A new final screen becomes the current one.
- R15a. A screen comes from a log line that is not a follow-up and not "no speech": a `RUN_FINISHED` line, or a `RUN_ERROR` line (R15b) (P3, V2). Back goes as far as the last 50 screens. The history API gets a screens-only query, so 50 log lines of other kinds do not hide screens (V8).
- R15b. A `RUN_ERROR` turn that is not a follow-up shows a `[failed]` screen that the app builds. It goes into back and forward, and after a reload it also comes from the log. A partial streamed screen is dropped on `RUN_ERROR`.
- R15c. A failed follow-up keeps the screen. The app shows the error only as a note (V2).
- R15d. A turn that writes no screen line ("no speech", or any HTTP refusal before the turn runs: 400, 401, 409, 413, 503) restores the screen from before the turn, and shows its message as a note (W8, X4).
- R16. The server keeps the screens in the JSONL log, so they stay after a reload.
- R18. While a normal turn runs in stream mode, the screen shows a live list of steps from the tool calls, for example "Reading server.go" or "Running tests". Errors show on the screen with the `[failed]` status.
- R18a. In plain mode (`?stream=0`) the screen shows "Working…" with no steps (P7).
- R18b. A follow-up shows its steps in the note line under the screen, not on the screen. The screen and back and forward do not change (V1).

**Server and API** (P5, P7)
- R20. The stream sends the screen text as it arrives, so the app can fill it line by line.
- R20a. Screen text streams as `TEXT_MESSAGE_*` events with the messageId `<runId>_s<n>`. `n` is the index of the source message (`_m<n>`). The `_s` START and END come inside that `_m` message, and the app tracks both ids (V12). A streamed screen is tentative: a later `TOOL_CALL_START` or a new `_m` message puts the steps list back. `result.screen` in `RUN_FINISHED` is the final value (W1). The implementation plan can choose a `CUSTOM voice.screen` event instead.
- R20b. The log line's `result.screen` holds the screen (R19b). `result.reply` holds only the text outside both blocks, for the debug tab.
- R20c. The log line keeps `steps`: the step texts, each cut to 60 characters, at most 50. `RUN_ERROR` lines keep them too (V19).
- R21. The plain `POST /api/turn` response gets the same `screen` field.
- R22. The system prompt (`agent.SystemPrompt`) describes the reply shape, the voice rules and the screen sections.

## F2: add a repo

**Browse**
- R23. The repo bar gets a plus button.
- R24. The plus button opens a folder browser. The server lists the folders, because the iPhone file picker shows only files on the phone.
- R25. Config gets `browse_roots`. Default: `~/things/myc` and `~/.dotfiles`.
- R25a. An empty `browse_roots` turns the plus button off. The repos in `repos.json` then stop working too, because R27e finds no root for them. The README and the error text say why (Brian 2026-12-26: "Take 1 for all four").
- R26. The browser shows folder names only, no files and no `.git`. It marks each folder that has `.git` (a folder or a worktree file). A browse root itself can be added if it has `.git` (P2).
- R26a. Browse is a GET with no side effects. It lists one level per request: at most 500 folders, sorted, with a "more not shown" flag, and a time limit of 2 s (P22, P23). When the time limit ends, it returns the names listed so far with the flag set (V17).

**Paths** (P18, P19)
- R27. The server refuses a path outside the browse roots, also after it follows symlinks.
- R27a. The client sends a root index and a list of folder names, never a path. The app labels each root with its base name, for example `myc` or `.dotfiles` (V20). A root whose real path is the home folder gets the label `home` (W11). Each name must have no `/` and no NUL, and must not be `.` or `..`.
- R27b. The server resolves the root and the target with `filepath.EvalSymlinks`. It checks that the target is inside the root with `filepath.Rel` (no `..` at the start), not with a string prefix. So `~/things/myc2` does not pass as `~/things/myc`.
- R27c. A symlinked folder is followed only if it resolves inside a root.
- R27d. Responses hold folder names only, never absolute paths. This keeps the home path and the username out of the app.
- R27e. The server saves the resolved real path. At each turn of a repo from `repos.json`, it checks again that the path is inside a root and has `.git`. Repos from `config.json` do not get this check, because they can be outside the roots (V5). A failed check ends the turn with `RUN_ERROR` (W13).

**Add**
- R28. The server refuses a folder without `.git`, and a folder that is already a repo. It compares the `filepath.EvalSymlinks` results of both paths (V16).
- R28a. Before the add, the server checks the folder for hooks in `.claude/settings.json` or `.claude/settings.local.json`, and for a `.mcp.json` file. It also looks in both settings files for settings that let tools run without asking, for example `permissions.allow` (Brian 2026-12-26: "Take 1 for all four"). If it finds any, the add API reports them, and the app shows a warning that names them. Brian must confirm before the server adds the repo (P17, Brian 2026-12-26).
- R28b. The app may add the server's own code. The server compares the folder with its own working folder: the same folder, a folder above it or a folder in it counts. Each worktree that shares the server's git store counts too (Brian 2026-12-26: "Take 1 for all four"). The add API then reports "this is the server's own code" with the R28a warnings, and Brian must confirm (Brian 2026-12-26: "Yes, with a warning").
- R29. The server saves an added repo in `repos.json` in `data_dir` (`~/.voice-server/repos.json`). It does not rewrite `config.json`.
- R29a. One mutex covers the id check, the path check, the file write and the change to the repo list. The server writes a temp file, syncs it, renames it, and sets mode 0600 (P20).
- R29b. On load, the server logs and skips a bad `repos.json`, and each entry whose id or path is also in `config.json`. `config.json` wins. A bad `repos.json` never stops the server from starting.
- R30. The repo id comes from the folder name (P2):
  1. Lowercase the name. If the folder is the home folder, use the name `home` (X2).
  2. Change each run of characters outside a-z and 0-9 to `-`.
  3. Remove a `-` at the start or the end.
  4. If the result is empty or taken, put the parent folder's id (made the same way) in front. When the parent is outside the roots (the root itself is added), or the parent is the home folder, go to step 5, so the username never shows (V15, W11).
  5. If the result is still empty, use `repo`. If it is still taken, add `-2`, `-3`, and so on (W11).
  - A folder named `main` or `master` (a worktree) takes its parent's id: `~/things/myc/voice-server-test/main` gets `voice-server-test` (Brian 2026-12-26: "Parent's name"). If that id is empty or taken, step 4 applies to the folder's own name and gives `voice-server-test-main`. If the parent is outside the roots or is the home folder, the steps apply with no change.
  - Example: `~/.dotfiles` gets the id `dotfiles`.
  - The result must match the repo id pattern `^[a-z0-9][a-z0-9-]*$` (`internal/config/config.go:31`).
- R30a. At add time, an id with an existing log file (`logs/<id>.jsonl`) counts as taken (P21, W14). This keeps a new repo from getting an old repo's history and Claude session. A repo that Brian removes and adds again gets a new id, so its old history does not show (accepted, V20).
- R31. A new repo gets the global mode from config, as a config repo with no override does (`EffectiveClaude`, now `acceptEdits`) (V18). It is available at once, with no restart.
- R31a. The server changes the repo list and creates the new repo's lock under one RWMutex, or it swaps in a new copy of the list (P9). All handlers read the list and the locks through that.
- R32. The add request is a POST. It uses the same login check and cross-site guard as the other POST requests. The server sets no CORS header (P23).

## F3: tabs

- R33. The app has 2 tabs: the main tab (F1) and a debug tab.
- R34. The debug tab has the current history view. For each turn it shows the transcript, the spoken text, the screen markdown and the tool steps (R20c).
- R35. The debug tab keeps the Play button. The "New conversation" button moves out of the header into the debug tab (P13).
- R36. The talk button and the repo bar (repo picker and plus button) show on both tabs.

## F4: replay the voice

- R37. The main tab gets a Replay button. It plays the voice of the screen that shows now, also after back or forward.
- R38. Replay plays only the spoken part of the final reply, not the short lines before tool calls.
- R38a. The TTS queue never puts sentences of 2 text messages in one clip (P1). Today stream mode joins all clips of a turn into one `<runId>.wav` (`internal/server/server.go:648`), with the pre-tool lines.
- R38b. The log line records `screenSpoken` (the spoken text of the final message, or the fallback text of R17b) and `screenAudio` (a wav of the final message's clips only). The server keeps `screenAudio` for `AudioMaxAge`, like `audio`. The fields `spoken` and `audio` keep their current meaning. The clips of the fallback voice (R17b) count as clips of the final message, in both modes (X1).
- R38c. The file name is `<runId>_screen.wav`. It matches `audioName` (`internal/server/server.go:43`) and does not match `segmentName` (`internal/server/events.go:41`), so segment clean-up does not delete it (V13).
- R38d. In plain mode, `screenAudio` is the same file as `audio`. For an old line, Replay uses `audio`. If the screen join fails, the server copies the first clip of the final message to `<runId>_screen.wav`, so segment clean-up does not delete it (W2).
- R38e. A new line with no `screenAudio` (TTS failed, or the final message made no clip) has Replay off (W12).
- R39. The server keeps reply audio for 14 days (`AudioMaxAge`). An `<audio>` element does not show the HTTP status, so the app treats a load error as expired, as the history Play button does now (`web/app.js:1404`). The Replay button then shows that the audio expired (P15, V14).
- R39a. Replay is off while Brian records. A tap stops other audio first, like the history Play button.

## F5: follow-up by voice

- R40. The main tab gets a Follow-up button, next to the talk button. Brian holds it to ask a question about the newest screen of the repo (R44).
- R40a. A follow-up is `POST /api/turn` with `followUp=1` and `screenRunId=<runId>` of the screen that shows (P8). The server uses the id only to check that this screen is still the newest one.
- R40b. The Follow-up button is off while a turn for this repo runs, and while a recording is in progress. It is also off in the cases of R44 and R44a. The server already refuses a second turn on a repo with 409.
- R41. The answer is voice only. The screen stays the same, and no new screen goes into back and forward.
- R41a. If a follow-up has no audio, the note line shows the spoken text (Brian 2026-12-26: "Take 1 for all four").
- R42. The follow-up uses the same Claude session as the other turns of this repo, so Claude knows the conversation.
- R43. For a follow-up, the system prompt asks for `<spoken>` only, no `<screen>`. Claude can still use tools.
- R43a. One system prompt covers normal turns and follow-ups. The server puts the mark `[follow-up]` in front of the message through a field in `agent.Opts`, and the prompt says that a message with this mark gets `<spoken>` only. A second system prompt does not work, because a resumed Claude conversation keeps its first one (Brian 2026-12-26: "Mark the message"). A screen block in a follow-up reply goes only to the debug tab (P14).
- R44. A follow-up works only on the newest screen of the repo. On an older screen, the Follow-up button is off. Back, forward and Replay still work there. The server never sends screen text to Claude: Claude's conversation already holds the newest screen (P16, Brian 2026-12-27: "Disable follow-up on older screens.").
- R44a. The server refuses a follow-up with 400 when `screenRunId` does not match the turn id pattern, or is not the newest screen line of this repo's log. It also refuses when Claude's conversation does not hold that screen: a `[failed]` screen (X3), or a session reset after the screen (P8). The error text says what to do: ask about the newer screen, or use the talk button.
- R44b. Dropped on 2026-12-27. It said how to quote the text of an older screen.
- R44c. If Claude lost the conversation, the server does not run the follow-up again in a new one, because that one does not hold the screen. The follow-up ends with an error that says to use the talk button.
- R45. Replay (R37) on this screen still plays the voice of the screen's own reply, not of the follow-up.
- R46. The debug tab shows each follow-up as a turn, marked "follow-up".
- R46a. The log line gets `followUp: true`: in `result` of a `RUN_FINISHED` line, and in `metadata` of a `RUN_ERROR` line (W3).
- R47. Hold Space records a normal turn, as now. The Follow-up button has no keyboard key in this version.

## Out of scope

- A button to remove a repo. Brian removes it in `repos.json`.
- Edit of the permission mode from the app.
- Images or charts on the screen.

## Validation gates

- G1. Go tests: the parser splits spoken, screen and other text correctly when the reply comes in small chunks. Cases: missing or broken tags, reversed order, tags inside inline code and code fences, an unclosed screen, and a screen in a message before the final one (R19a, R19b).
- G2. Integration tests: the browse API and the add API refuse `..`, a symlink out of a root, a sibling folder with the same prefix, a folder without `.git` and a duplicate. An added repo works in a turn with no restart. `go test -race` passes with an add during turns (R31a).
- G3. Web tests (`tools/webtest`): tabs, back and forward, live steps, the screen render, the fallbacks (R17, R17a), the plus flow, Replay, and a follow-up that keeps the screen, also when it fails (R15c, R18b).
- G3a. Web test for script injection (V6): screen text with `<img src=x onerror=…>`, `<script>`, `[x](javascript:…)`, `![i](…)` and a raw autolink shows as plain text. No new elements and no attributes come from Claude's text.
- G4. Real Claude check: Brian runs 10 typical prompts. Each reply has both blocks, the Status line comes first, the screen has at most 8 bullets, tables have at most 4 columns, and the spoken text shares no full sentence with the screen.
- G5. Timing: the first audio is not slower than in the perf baseline (`docs/plan/benchmarks/perf-device.md`).
- G6. Brian's check on the laptop in Chrome, then on the iPhone, Replay included.
- G7. Go integration tests: the add API reports hooks, `.mcp.json`, settings that let tools run without asking, and the server's own code (also another worktree of it), and adds only after a confirm (R28a, R28b); the plain mode `screen` field, screens after a reload, old log lines, an added repo after a restart (from `repos.json`), and `screenAudio` with only the final message's audio (R38a-R38d). Also (V7):
  - A bad `repos.json`, and an entry whose id or path is also in `config.json` (R29b).
  - Ids: `.dotfiles` gives `dotfiles`, a `main` folder gives its parent's id, each collision step, and an old log file (R30, R30a).
  - The path check at each turn (R27e), and the browse cap, flag and time limit (R26a).
  - The fallback speaks only the Status text (R17b).
  - A follow-up message has the `[follow-up]` mark, a normal one has not, and no message holds screen text (R43a, R44).
  - The cross-site guard refuses a cross-site add (R32).
  - Browse and add refuse names with `/` or NUL (R27a). No response holds an absolute path (R27d).
  - `repos.json` is written by temp file and rename, with mode 0600 (R29a).
  - The 50-screen cap with many other lines in the log (R15a).
  - A failed path check at a turn gives `RUN_ERROR` (R27e). With an empty `browse_roots`, the error text names that setting (R25a).
  - The screen join fails, then a restart: Replay still works (R38d).
  - A failed follow-up after a reload is not a screen (R46a, R15c).
  - A follow-up gets 400 for a bad or unknown `screenRunId`, an older screen, a `[failed]` screen, and a screen from before a session reset (R44a). A lost conversation gives an error and no second run (R44c).
  - A home-folder root gets the id `home` (R30).
- G8. Web tests: Replay of expired audio, Follow-up is off on an older screen and on again on the newest one (R44), and a follow-up marked in the debug tab. Also: Replay is off while recording and stops other audio (R39a), Follow-up is off during a turn (R40b), a tentative screen in a pre-tool message gives way to the steps list (R20a), a no-screen turn restores the screen (R15d), plain mode shows "Working…" (R18a), Replay is off with no `screenAudio` (R38e), and a follow-up with no audio shows its spoken text in the note line (R41a).

## Risks

- ~ A longer system prompt and a screen block make each turn a bit slower. G5 checks this.
- ~ Claude may not follow the section order every time. R11, R17a and R17b keep the app usable when it does not.
- The folder browser shows folder names in the roots to each allowed login. R27 limits it to the roots, and R27d keeps absolute paths out.
- Each added repo gives Claude edit rights there (`acceptEdits`). Hooks and MCP servers in a repo, and shell files in `~/.dotfiles`, can run code. R28a warns about hooks, MCP servers and settings that let tools run without asking, before the add (P17). The check runs only at the add. A setting that comes into the repo later gives no warning.
