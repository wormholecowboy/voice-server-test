# Two-Channels Implementation Plan: Voice and Screen, Add a Repo, Debug Tab, Replay, Follow-up

**PRD Reference:** `../prd-two-channels.md` (R1-R47, G1-G8)
**Status:** Written 2026-12-26 and reviewed the same day (`../reviews/two-channels-plan-review.md`, T1-T24, U1-U8, W1-W2, X1-X3 and Y1-Y3). Tasks 1 and 2 are built and code reviewed (2026-12-27, `../reviews/two-channels-tasks-1-2-code-review.md`). Gate 0 passed on 2026-12-27 with real Claude 2.1.352 on the laptop (`../benchmarks/two-channels-device.md`): Task 3 uses only `--system-prompt-snapshot off`. Task 3 is built and code reviewed (2026-12-27, `../reviews/two-channels-task-3-code-review.md`). Task 4 is built and code reviewed (2026-12-28, `../reviews/two-channels-task-4-code-review.md`; the hard stop of D2 was added and reviewed on 2026-12-29). Task 5 is built and code reviewed (2026-12-29, `../reviews/two-channels-task-5-code-review.md`). Task 6 is built and code reviewed (2026-12-29, `../reviews/two-channels-task-6-code-review.md`). Task 7 is built and code reviewed (2026-12-29, `../reviews/two-channels-task-7-code-review.md`). Task 8 is built and code reviewed (2026-12-29, `../reviews/two-channels-task-8-code-review.md`). Next is Gate A, Brian's 10-prompt check (`../benchmarks/two-channels-device.md`, section 4). No tag shows any more, and the log keeps the screen, but do not use this build for real turns: the app does not show the screen before stage B. The "before" timing runs on the mini are open and do not block Task 3. Brian decided Q1-Q7 (below). No question is open. Changed after the review, on 2026-12-27 (Brian: "Disable follow-up on older screens."): Task 13 is smaller, see R44 in the PRD and D15.
**Base:** `main` at `b0757c8`. All Go, web and integration tests pass there (checked 2026-12-26, Linux, fake tools).

## Overview

A reply gets two parts: a voice part and a screen part. The app shows one screen at a time, and the old history moves to a debug tab. Brian can replay a screen's voice, ask a follow-up by voice, and add a repo from the app.

| Stage | Tasks | What it gives | PRD | Needs |
|---|---|---|---|---|
| 0. Proof | 1 | Proof that real Claude follows the new prompt, and a "before" timing run | R22, R43, G5 | mini or laptop with real Claude |
| A. Two channels, server | 2-8 | Parser, prompt, log fields, events, screen audio, screens query | F1, F4 (server) | Gate 0 for Task 3, and real Claude for Gate A |
| B. Two channels, app | 9-12 | Screen, tabs, live steps, back and forward, Replay | F1, F3, F4 | Chrome on the laptop |
| C. Follow-up | 13-14 | Voice-only questions about the newest screen | F5 | Chrome on the laptop |
| D. Add a repo | 15-18 | Folder browser, `repos.json`, plus button | F2 | one real repo to add at Gate D |
| E. Finish | 19-20 | Docs, `doctor`, device checks | G4-G6 | mini, later the iPhone |

**Why this order**
- Stage 0 is first because the prompt carries the whole design. If Claude does not write the two blocks, no parser or screen can help.
- Stage A is next because Replay, the debug tab and the follow-up all read the log fields that it makes.
- Tasks 15-17 (the server part of stage D) do not depend on stages A to C. They can move forward. Task 18 needs the tabs of Task 10.
- Stages A and B go to the mini together. With only stage A, `result.reply` is almost empty, so the old app shows no text.

**Critical path of one turn:** Claude text delta -> parser -> spoken sentence to the TTS queue, screen text to `voice.screen` -> the app draws the screen while the voice plays -> `RUN_FINISHED` with the final `result.screen` -> the same line goes to the log -> back, forward and Replay read it.

## Questions for Brian

### Q1 (decided: choice 1): How does Claude learn that a turn is a follow-up?

**Decision:** Brian, 2026-12-26: "Mark the message". R43a in the PRD now says this.

**The problem:** the first R43a gave a follow-up its own system prompt. Claude Code does not work that way by default.
- ✓ Claude Code records the system prompt on the first request of a conversation. Each later `--resume` uses the recorded text and ignores a new `--append-system-prompt` (`claude --help` of 2.1.358, and the [CLI reference](https://code.claude.com/docs/en/cli-reference#system-prompt-flags-in-resumed-conversations)).
- ✓ This server resumes one conversation per repo (`turnlog.LastSession`), so nearly every turn is a resume.
- ✓ `--system-prompt-snapshot off` makes Claude Code use the new text. It exists from version 2.1.257, and `doctor` already asks for 2.1.290.
- ✓ A changed system prompt makes Claude read the whole conversation again without the cache. That turn is slower and uses more of the plan ([prompt caching](https://code.claude.com/docs/en/prompt-caching)).
- ✓ Real Claude 2.1.352 does this (Gate 0, laptop, 2026-12-27). ✗ Not tested with the version on the mini.

**What this avoids:** the follow-up writes a screen that the server then drops, so the answer comes later. The new two-block prompt also does not reach the conversations that are open now.

1. **One prompt for both kinds of turn (chosen).** The prompt says: "If the message starts with [follow-up], answer with `<spoken>` only." The server puts that marker in the message. The cache stays, because the system prompt never changes between turns.
2. **Two prompts, as the first R43a said (not chosen).** Each change between a normal turn and a follow-up reads the whole conversation again.

Each turn also passes `--system-prompt-snapshot off`, so a new prompt reaches open conversations.

### Q2 (decided: choice 1): What id does a repo folder named `main` get?

**Decision:** Brian, 2026-12-26: "Parent's name". R30 in the PRD now says this.

**The problem:** the first R30 made the id only from the folder name. Brian keeps worktrees in folders such as `~/things/myc/image-wormhole/main` (✓ `.mem/long.md`). So the first repo he adds this way gets the id `main`, and the picker does not say which repo it is. The next one gets `voice-server-test-main`.

1. **For a folder named `main` or `master`, use the parent's name (chosen).** `~/things/myc/voice-server-test/main` gets `voice-server-test`. This matches the id he chose by hand for `image-wormhole`.
2. **Put the parent's name in front for every worktree:** `voice-server-test-main`.
3. **Keep the first R30:** `main`.

### Q3 (decided: choice 1): May the app add the server's own code as a repo?

**Decision:** Brian, 2026-12-26: "Yes, with a warning". The new R28b in the PRD says this.

**The problem:** `~/things/myc` is a default browse root, so `voice-server-test` can be added with one tap. Claude then has edit rights on the server that runs it. Finding S4 of the security review warns about this and is still open.

1. **Allow it, and name it in the warning that Brian must confirm (chosen).**
2. **Refuse it.**
3. **Treat it as any other repo.**

### Q4 (decided: choice 1, review T19): Must another worktree of the server also give the own-code warning?

**Decision:** Brian 2026-12-26: "Take 1 for all four". R28b in the PRD says this.

**The problem:** the first R28b compared only the server's working folder. If the server runs from `voice-server-test/fm3snv`, an add of `voice-server-test/main` gave no warning.

1. **Warn there too, when both folders share one git store (chosen).**
2. **Keep the first R28b.**

### Q5 (decided: choice 1, review T24): What shows when a follow-up has no sound?

**Decision:** Brian 2026-12-26: "Take 1 for all four". The new R41a in the PRD says this.

**The problem:** the answer to a follow-up is voice only. If Kokoro fails, the main tab shows no answer.

1. **Show the spoken text in the note line (chosen).**
2. **Show "No audio. The answer is in the Debug tab."**

### Q6 (decided: choice 1, review T18): What happens to added repos when `browse_roots` is empty?

**Decision:** Brian 2026-12-26: "Take 1 for all four". The new R25a in the PRD says this.

**The problem:** an empty list hides the plus button (D12). R27e also checks at each turn that an added repo is in a root, so each added repo then stops with an error.

1. **Keep it, and say so in the README and in the error text (chosen).**
2. **Add a second key that hides only the button.**

### Q7 (decided: choice 1): Must the add warning also name settings that let tools run without asking?

**Decision:** Brian 2026-12-26: "Take 1 for all four". R28a in the PRD says this. Task 17 has the list of settings.

**The problem:** the first R28a named only hooks and `.mcp.json`. A repo's `.claude/settings.json` can also let tools run without asking.

1. **Name them in the warning (chosen).**
2. **Leave them out.**

## Where the code does not match the PRD

| Id | PRD | What the code or Claude Code does | What the plan does |
|---|---|---|---|
| M1 | R43a | A resumed conversation keeps its first system prompt ✓ | R43a changed: one prompt and a mark in the message (Q1, Tasks 1, 3 and 13) |
| M2 | R22 | For the same reason, open conversations never get the new prompt ✓ | `--system-prompt-snapshot off` on every turn (Task 3) |
| M3 | R20c | Step texts are made only in the app (`toolText` in `web/app.js`). The server knows only tool names ✓ | The server makes the step text and sends it (`voice.step`). The app copy goes away (Tasks 4 and 11) |
| M4 | R18a, R20c | Plain mode reads one JSON result, so the server sees no tool calls ✓ | A plain turn has no `steps`. The debug tab shows none |
| M5 | R3, R19b | The log keeps only the final message's text. Text and screens of earlier messages are lost ✓ | In stream mode, `result.reply` holds the other text of all messages, and dropped screens too (Task 4) |
| M6 | R20b | `SplitReply` copies the spoken text into `reply` when there is no other text ✓ | That copy goes away. The debug tab shows `result.spoken` (Tasks 4 and 10) |
| M7 | G5 | The baseline of 2026-12-19 is from before the first-clip cut of 2026-12-20, so it can hide a slower prompt ✓ | A new "before" run on `b0757c8` (Task 1) |
| M8 | R42, R44c | If the conversation is lost, `Ask` tries again without `--resume`, with the same prompt ✓. A follow-up then has no context | A follow-up is not run again. It ends with an error (R44c, Task 13) |
| M9 | R13 | The fake page in `tools/webtest` has no tag names or attributes, so it cannot prove G3a ✓ | The harness records them and throws on `innerHTML` (Task 9) |

## Choices the plan makes

The PRD leaves these open. Each has a default here, and Brian can change any of them.

- **D1 (events):** Screen text streams as `CUSTOM voice.screen` with `{messageId, delta}`. R20a allows this. The app then does not track two open text messages, and an old open page ignores the event.
- **D2 (hard stop on the voice, Brian 2026-12-29):** The voice ends at the first of these places, so a forgotten tag never makes it read the screen aloud:
  - `</spoken>`, or `<screen>`. A `<screen>` that is a word of a spoken sentence stays spoken ("the app reads `<screen>` as a tag"). It is such a word inside code or quotes, before a mark such as a comma, and when the sentence goes on after a blank. A line break, a status or a new sentence after the tag opens the screen.
  - A status token (`[done]`, also in bold) where a sentence can start. A token before any voice text is only left out, and the voice goes on.
  - A line that starts a heading, a list, a table, or a code block. A line that starts with ✓ or ✗ stops the voice too, unless the voice begins with one.
  - The end of the sixth sentence, or of the twelfth line. The prompt asks for 1 to 3 sentences. A line break in a sentence does not end it, a blank line does. The dots in "9 p.m. in" and "No. 3" end no sentence.

  The rest of the voice block goes under Claude's screen. With no screen block, a rest with a status line is the screen, with that line on top. Any other rest goes in the built screen (D4). In a follow-up, only a tag or a status stops the voice, because no screen can show the rest. JSON replies (`--json-schema`) are the backup, if Gate A shows broken replies.
- **D3 (sections):** The sections are `## Facts`, `## Question` and `## Next`. The Status line has no heading.
- **D4 (built screen, R17a):** The first line is `[info]` alone. The spoken text follows, then the other text. `result.screenFallback: true` marks it, so G4 can count the replies that broke the shape.
- **D5 (fallback voice, R17b):** The ✓, ~ and ✗ tags are removed too, so Kokoro does not read them.
- **D6 (steps):** A shell step uses the tool's own description when it has one ("Run the tests"), else the command. A path is cut to its last part.
- **D7 (back during a turn):** Back and forward work while a turn runs. The live view is the last position. The final screen becomes the current one, as R15 says.
- **D8 (another repo):** When a turn of repo A ends while repo B is picked, the voice plays and a note names repo A. The screen of repo B stays (R14). This is also true for a follow-up. If the turn of repo A is not the newest send, its voice does not play, and the note still shows.
- **D9 (same audio file):** When a turn has no clip before the final message, `screenAudio` is the same file as `audio`.
- **D10 (bad `repos.json`):** Before the first add, the server copies a bad file to `repos.json.bad`, so a typing mistake never deletes the list.
- **D11 (hand edits):** An add reads `repos.json` again before it writes, so it keeps a change that Brian made by hand.
- **D12 (browse off):** `"browse_roots": []` turns the plus button off and stops the repos of `repos.json` (R25a, Q6). A root that does not exist is not listed, and `doctor` warns about it.
- **D13 (confirm):** The confirm sends back the warnings that the app showed. If the folder has a new warning by then, the server asks again.
- **D14 (timing limit):** G5 passes when the mean `firstAudio` of turns 1-4 over 2 runs is at most 10 % over the "before" run. The first run on 2026-12-19 was 2 times slower in every stage for an unknown reason. Repeat a run like that, and do not count it.
- **D15 (follow-up limits):** Follow-up is also off on a `[failed]` screen and after "New conversation", and a lost conversation gives an error. In these 3 cases Claude does not know the screen, and the server sends no screen text (R44). A normal turn makes a new screen, and Follow-up works again.

## Files to Create or Update

- CREATE: `scripts/prompt-probe.sh` (Task 1), `docs/plan/benchmarks/two-channels-device.md` (Task 1, filled by Brian)
- CREATE: `internal/speech/reply.go` (takes the place of `spoken.go` in Task 4), `internal/agent/{reply,steps}.go`, `internal/server/{followup,repos}.go`, `internal/repos/{store,browse,add}.go`
- CREATE: `web/screen.js`, `web/addrepo.js`, `tools/screencheck/main.go`
- CREATE tests: `testdata/reply-cases.json`, `testdata/claude-stream-{screen,screen-tool,noscreen}.jsonl`, `internal/integration/{screen,followup,repos}_test.go`, and `_test.go` files next to the new Go files
- UPDATE: `internal/agent/{claude,stream}.go`, `internal/agui/events.go`, `internal/server/{server,events}.go`, `internal/stage/stage.go`, `internal/turnlog/turnlog.go`, `internal/config/config.go`, `internal/doctor/doctor.go`, `cmd/voiceserver/main.go`
- UPDATE: `web/{app.js,api.js,index.html,style.css,sw.js,embed.go,embed_test.go}`, `tools/webtest/{harness,run}.mjs`, `tools/webtest/golden/`, `testdata/bin/claude`, `testdata/config.fake.json`, `testdata/bin/fake_tts.sh`, `internal/integration/{harness,golden,server}_test.go`, `internal/agent/stream_test.go`
- UPDATE: `config.example.json`, `README.md`, `scripts/phase1-timing.sh`, `.mem/`

## Patterns to Follow

- **Contract with real Claude first.** Each stage ends at a gate. Do not start the next stage before the gate passes.
- **Test first.** Brian approves the test list of a stage before anybody writes it. Each task starts with its failing test.
- **Integration tests before unit tests.** They run the real binary on the fake tools (`internal/integration`, build tag `integration`). Unit tests cover only the parser, the ids and the paths, where many small cases matter.
- **No mocks outside tests.** The fakes stay in `testdata/bin` and `tools/webtest`. A time or size limit that a test must reach is a package variable.
- **The log line is the last event.** `RUN_FINISHED` on the stream and the JSONL line are the same struct. A new field goes in `agui.TurnResult` or `agui.ErrorMetadata`, with `omitempty`, so old lines still load.
- **No HTML from Claude.** The app builds rows with `createElement` and `textContent`. `innerHTML` stays unused.
- **Shell version.** Each change to a web file raises `CACHE_VERSION` and every `?v=` together (`web/embed_test.go` checks it). A new module also goes in `embed.go`, `SHELL`, its import and that test.
- **No absolute path in a response.** An OS error text holds the path. Log it, and send a fixed text to the app.
- **No new dependencies.** No Go module and no JS library.

---

## Tasks

### Stage 0: Proof

### Task 1: Prompt Probe and "Before" Timing Run

**ID:** `tc-task1` · **Complexity:** S · **PRD:** R22, R43, R43a, G5 · **Blocked By:** none · **Needs:** Brian, real Claude (about 15 short calls)

**Implementation Details:**
- CREATE: `scripts/prompt-probe.sh`. It makes a temp git repo and runs `claude -p` in it. It changes no real repo.
- PROBE 1: start a conversation with prompt X, then resume it with prompt Y. Do this with and without `--system-prompt-snapshot off`. Print which prompt Claude followed.
- PROBE 2: print `cache_read_input_tokens` and `cache_creation_input_tokens` for a resume with the same prompt and `off`, and for a resume with a changed prompt and `off`. `off` makes the prompt fresh for each request, and the default prompt can hold data that changes, such as the git status ~. So also resume after a file edit, after a commit, and after a turn that used a tool.
- PROBE 3: send 3 normal questions and 1 message with the `[follow-up]` marker, with the prompt text from Task 3. Print the 4 replies.
- BRIAN: run `./scripts/phase1-timing.sh image-wormhole` two times on the mini, on a build of `b0757c8`. Paste both stream tables in `two-channels-device.md` as "before".

**Validation (Gate 0):**
- Probe 1 shows that `off` makes the new prompt count.
- Probe 2 shows that the same prompt with `off` still reads the cache in each of those cases. If it does not, try it again with `--exclude-dynamic-system-prompt-sections`.
- If probe 1 fails, or probe 2 fails with both flags, build the fallback in Task 3 (prompt version) in place of the `off` flag.
- Probe 3: the 3 normal replies have both blocks, and the follow-up has only `<spoken>`.
- Do not start Task 3 before this gate passes. Task 2 does not depend on it.

### Stage A: Two Channels, Server

### Task 2: Reply Parser with Three Parts

**ID:** `tc-task2` · **Complexity:** M · **PRD:** R1-R3, R19, R19a, R19c · **Blocked By:** none

**Implementation Details:**
- IMPLEMENT (`internal/speech/reply.go`, next to `spoken.go`): `type Reply struct`, one per text message. `Write(chunk) Parts` and `Close() Parts`, with `Parts{Spoken, Screen, Other string}`. `InSpoken() bool` replaces `InBlock()`. `SplitReply(text) Parts` is `Write` plus `Close`. `internal/agent` still uses `spoken.go`, so Task 4 deletes that file and its test, not this task.
- IMPLEMENT: states `start`, `spoken`, `afterSpoken`, `screen`, `other`. `<screen>` opens only in `start` or `afterSpoken`, after whitespace. The 40-character limit for a leading tag stays.
- IMPLEMENT: D2 as it was before 2026-12-29: `<screen>` closes an open spoken block only when it is the first text on its line. Hold a line start that can still become the tag.
- IMPLEMENT (screen end, R19a): track the current line. A line that starts with ```` ``` ```` opens or closes a fence. On other lines, backticks pair from left to right.
- IMPLEMENT: when `</screen>` comes after an unpaired backtick, hold the text from that tag. A second backtick on the line makes it code. A line end or `Close` makes it the end of the screen.
- IMPLEMENT: hold back a chunk tail that can still become the tag that the parser waits for, as `partialSuffix` does now. Release all other text at once, so the app can fill the screen line by line.
- GOTCHA: a fence that is never closed keeps `</screen>` inside the screen text. R19a says so. The screen then ends at the message end.

**Validation (G1):**
- `testdata/reply-cases.json` holds `{name, raw, spoken, screen, other}`. The Go test feeds each case whole, one byte at a time, and cut at every position. All three give the same result.
- Cases: both blocks; no blocks; only spoken; only screen; reversed order; unclosed spoken; unclosed screen; `<screen>` in an open spoken block, at a line start and in the middle of a line; text before the first tag; `</screen>` in inline code, in a fence, after a stray backtick, and in an unclosed fence; a `<spoken>` inside the screen; text after `</screen>`; a multi-byte character cut in two.

### Task 3: System Prompt and Claude Flags

**ID:** `tc-task3` · **Complexity:** S · **PRD:** R1, R2, R4-R12, R22, R43, R43a · **Blocked By:** Task 1 gate

**Implementation Details:**
- UPDATE (`internal/agent/claude.go`): the new `SystemPrompt`. It stays one line, because the fake Claude logs one argument per line. The text is in `internal/agent/system-prompt.txt`, which the probe of Task 1 reads. Embed that file (`go:embed`) and join its lines with one space, as the probe does. Text to probe in Task 1:
```
You are being spoken to by voice from a phone. The prompt is a speech transcript and may contain
misheard words; if a file name or command is unclear, ask. Your final reply has two blocks and nothing
else: <spoken>…</spoken> first, then <screen>…</screen>.
In <spoken>, give the main point and what the user must do, in one to three short sentences that a
person would say out loud, under 60 words, no code, no file paths spelled character by character, no
lists. Do not read the screen aloud; point to it by handle or section (for example "Two tests fail.
The names are on screen.").
In <screen>, write Markdown for a small phone screen, in this order. First, always: one status line that
starts with [done], [needs-you], [failed] or [info]. Then, if there are facts: "## Facts", with at most
8 bullets of one fact each, or a table of at most 4 columns for a list of items; start a claim with
✓ (checked), ~ (inferred) or ✗ (not checked) and a space. Then, only if you need an answer:
"## Question", with one question that has a handle and a priority (for example "Q1 (Important): …") and
numbered choices. Then, if there is one: "## Next", with one line on the next step. Use only headings,
bullets, numbered lists, tables, bold, inline code and code blocks; no links, images or HTML.
Before you use tools, you may write one short <spoken>…</spoken> line about what you are about to do,
with no <screen>.
If the message starts with [follow-up], answer with <spoken>…</spoken> only, and no <screen>.
```
- IMPLEMENT: `buildArgs` adds `--system-prompt-snapshot off` (M2).
- IMPLEMENT: `Opts.FollowUp bool`. It adds the marker line `[follow-up]` before the prompt text on stdin. The system prompt is the same for every turn.
- IMPLEMENT (only if probe 2 passed just with it): `buildArgs` adds `--exclude-dynamic-system-prompt-sections` too, in both modes. Then check from which version Claude Code has this flag, and raise `MinClaudeVersion` if needed.
- FALLBACK (only if Gate 0 asks for it): no `off` flag. `TurnResult` gets `promptVersion`, a short hash of `SystemPrompt`. `turnlog.LastSession` returns no session when the last turn has another version, so each repo starts one new conversation after a prompt change.
- NOTE: for the `off` flag alone, `doctor` needs no change, because `MinClaudeVersion` (2.1.290) is newer than the flag (2.1.257).

**Validation:**
- `go test ./internal/agent/`: each flag that Gate 0 chose is in the arguments of both modes; the marker is on stdin only for a follow-up; the prompt has no line break.
- The words of the prompt are checked at Gate 0 and at Gate A, not in a unit test.

### Task 4: Screen, Fallbacks and Steps in the Agent

**ID:** `tc-task4` · **Complexity:** L · **PRD:** R2, R3, R7, R17a, R17b, R18, R19b, R20, R20a-R20c, R43a, R46a · **Blocked By:** Tasks 2, 3

**Implementation Details:**
- UPDATE (`internal/agui/events.go`):
  - `TurnResult`: `Screen`, `ScreenFallback`, `ScreenSpoken`, `ScreenAudio`, `Steps`, `FollowUp`.
  - `ErrorMetadata`: `Steps`, `FollowUp`.
  - Custom names `voice.screen` (`{messageId, delta}`) and `voice.step` (`{toolCallId, text}`).
  - The note text `no speech` moves here, with `Event.NoSpeech()`. It splits the note at `; `, because `joinNote` can add text after it.
- CREATE (`internal/agent/reply.go`):
  - `StatusLine(screen) (token, text string, ok bool)` reads the first line that is not blank.
  - `FallbackSpoken(screen, other)` follows the order of R17b: Status text, then 2 sentences of the screen, then 2 sentences of the other text. It uses `tts.SpeechText` and removes the R7 tokens and the R8 tags (D5).
  - `BuildScreen(spoken, other)` makes the R17a screen (D4).
  - Both get only the parts of the final message: all texts of Claude's last message, or the `result` line in plain mode (changed 2026-12-29). The other text of earlier messages goes only to `result.reply` (M5). Otherwise the fallback speaks a pre-tool line in place of the answer.
  - Both remove the 4 tag strings from the text. With a line before the first tag, the whole message is other text, tags included.
- CREATE (`internal/agent/steps.go`): `StepText(tool string, input json.RawMessage) string`, moved from `toolText` in the app, with D6. It cuts the text to 60 characters. For cut JSON it still finds `file_path`, `pattern` or `command`.
- UPDATE (`internal/agent/stream.go`):
  - `speak` gets the message index: `speak(msg int, sentence string)`. Until Task 6, `runTurn` passes a small function that drops the index.
  - Screen text goes out as `voice.screen`. A follow-up sends none, and its screen text goes to the other text.
  - `TEXT_MESSAGE_CONTENT` carries only the other text. The copy of the spoken text in `closeBlock` goes away (M6).
  - At the end of a tool call, send `voice.step` and keep the text, at most 50. Use the input of the full `assistant` copy when it came, because the deltas are cut at 2 KB.
  - `finish` takes the final screen from the `result` line (R19b). Changed 2026-12-29: the screen comes from all texts of the message that the `result` line repeats, and of the last message when that line is empty. `FinalTexts` holds their indexes. Fallback sentences get the last one (X1).
  - `timings` also returns the steps, so a failed turn keeps them (V19).
- DELETE: `internal/speech/spoken.go` and `spoken_test.go`. The tag cases of that test go to `reply-cases.json`.
- UPDATE: `SplitReply` for plain mode returns the same parts from the one result text.
- UPDATE (tests that change on purpose): `TestSplitReply`, `TestStreamToolTurn` and `checkStreamFrames` expect the copy of the spoken text that M6 removes. Refresh the golden files in this task, and change the web golden flow that expects "Let me check the config files." in the same commit.
- GOTCHA: an empty `<screen></screen>` counts as no screen, so R17a applies. `result.screen` is then never empty for a new normal turn, and "no `screen`" still means an old line (W4).
- GOTCHA: build the fallback voice before the R17a screen. Otherwise the fallback reads the built screen.

**Validation:**
- Task 3 review A1: a reply with only a screen block, and one with no `</spoken>`, never put screen text or tags in the voice.
- `go test -race ./internal/agent/` with the new fixtures: the final message's screen wins; a screen in a pre-tool message goes only to `reply`; each fallback of R17b; the built screen; an untagged pre-tool message before an untagged final message; a line before `<spoken>`, with no tag in the voice or in the built screen; 51 steps give 50; a step of 61 characters gives 60; a timed-out turn returns its steps.
- An old log line of each kind still loads (extend `TestPhase1UsageObjectStillLoads`).

### Task 5: Screen in Turns, Responses and the Log

**ID:** `tc-task5` · **Complexity:** M · **PRD:** R16, R17a, R20b, R20c, R21, R41 · **Blocked By:** Task 4

**Implementation Details:**
- UPDATE (`internal/server/server.go`, `runTurn`): fill the new `TurnResult` fields. `turnResponse` gets `screen`, `spoken`, `screenAudio` and `followUp`. In plain mode the app makes its history row and its screen from this answer, so each field that the app reads must be in it. A "no speech" turn gets no `screen`, because Claude did not run.
- IMPLEMENT: `fail` writes `Steps` to the metadata.
- UPDATE: `testdata/bin/claude` can print a two-block result in plain mode.
- UPDATE: refresh the golden files with `-update`, and read the diff.
- UPDATE: `scripts/phase1-timing.sh` prints `.screen // .reply // .error`.

**Validation (G7):**
- Integration test `TestScreenTurns` on the real binary: a stream turn and a plain turn give the same `screen`; the log line holds it after a restart; a turn with no screen block gets the built one with `screenFallback`; a silent memo has none; a failed turn has its steps.

### Task 6: Screen Audio

**ID:** `tc-task6` · **Complexity:** M · **PRD:** R38, R38a-R38e, R39 · **Blocked By:** Task 4

**Implementation Details:**
- UPDATE (`internal/server/events.go`, `ttsQueue`): a pending sentence holds its message index. A batch takes only sentences of one message. The rest of a cut first sentence keeps the index of its sentence.
- IMPLEMENT: the queue keeps the message index of each clip, so `runTurn` can pick the clips of the final message (each index in `StreamResult.FinalTexts`).
- IMPLEMENT: join those clips to `<runId>_screen.wav`, or use D9. If the join fails, copy the first clip of the final message to that name (R38d). With no such clip, `screenAudio` stays empty (R38e).
- IMPLEMENT: in plain mode, `screenAudio` is the `audio` file. A follow-up and a "no speech" turn have none.
- UPDATE (`testdata/bin/fake_tts.sh`): a mode with samples that depend on the text, and a mode with another format per clip. Today each clip is the same silence, so no test can tell clips apart and no join can fail.
- UPDATE: refresh the golden files with `-update`, and read the diff.
- NOTE: `audioName` already accepts the name, `segmentName` does not match it, and `CleanOldAudio` deletes it after 14 days. No change there.

**Validation (G7):**
- `go test -race ./internal/server/` with the recording speaker: a pre-tool sentence and a final sentence that wait at the same time give 2 clips.
- Integration tests: the samples of `screenAudio` are only the final message's clips; the fallback voice counts as the final message in both modes; after a failed join and a restart, `GET /audio/<runId>_screen.wav` still answers 200.

### Task 7: Screens-Only History Query

**ID:** `tc-task7` · **Complexity:** S · **PRD:** R15a, R15b, R15c, R16, R17 · **Blocked By:** Task 4

**Implementation Details:**
- UPDATE (`internal/turnlog/turnlog.go`): `IsScreen(ev) bool` is true for a `RUN_FINISHED` or `RUN_ERROR` line that is not a follow-up and not "no speech". `Screens(dataDir, repo, n)` returns the newest `n` of them. `Recent` and `Screens` share one loop.
- UPDATE (`handleHistory`): `screens=1` uses `Screens`, with at most 50 lines.
- NOTE: perf plan Task 13 (read only the log tail) changes the same loop and is not built. The task that is built second adapts.

**Validation (G7):**
- Integration test `TestScreensQuery`: 60 screens, mixed with resets, silent memos, follow-ups and failed follow-ups, give the newest 50 screens; an old line with no `screen` counts; a failed normal turn counts.

### Task 8: Golden Files and the Shape Check

**ID:** `tc-task8` · **Complexity:** S · **PRD:** R6, R9, R10, R12, G4 · **Blocked By:** Tasks 3, 5-7

**Implementation Details:**
- UPDATE: `recordGolden` also records a turn with `claude-stream-screen-tool.jsonl` and `history?screens=1`, under new file names. The current recordings stay until Task 11, because the old app still reads them. Refresh with `-update`, and read the diff before the commit.
- UPDATE: `checkScripted` counts `voice.screen` as shown text too. Without this it cannot find a slow recording of a two-block turn.
- CREATE (`tools/screencheck`): reads a repo's JSONL log and prints one row for each of the last 10 normal turns. Columns: both blocks (no fallback), Status line first, bullets, table columns, a full sentence that is in both the voice and the screen, and text before the first tag. Information columns, with no pass rule: spoken words and sentences (R6), number of questions (R9), lines under Next (R10).
- NOTE: it uses the same parser functions as the server.

**Validation (Gate A):**
- Level 1-3 commands (below) pass, with `-race`.
- BRIAN: 10 typical prompts to a stage A build on a free port with its own `data_dir`, then `go run ./tools/screencheck`. At least 9 of 10 rows are good. He also reads the voice texts for R4 and R5. If not, change the prompt and run it again, before stage B starts.
- In one real recording, check that each `assistant` line has the same message id as its `message_start` (Task 4 review C1).

### Stage B: Two Channels, App

### Task 9: Screen Renderer

**ID:** `tc-task9` · **Complexity:** M · **PRD:** R7-R13a, R17 · **Blocked By:** Task 2

**Implementation Details:**
- CREATE (`web/screen.js`): `renderScreen(container, markdown)`. It reads the text line by line and makes elements only from a fixed list: `h3`, `p`, `ul`, `ol`, `li`, `table`, `thead`, `tbody`, `tr`, `th`, `td`, `strong`, `code`, `pre`, `div`, `span`.
- IMPLEMENT: classes come from one constant map: 4 status tokens and 3 claim tags. A text that is not in the map gets no class.
- IMPLEMENT: the claim tag rule of R8 for list items and trimmed table cells. `- ~/.voice-server` stays plain.
- IMPLEMENT: a screen with no Status line gets an `[info]` banner. Unknown markup, links, images and HTML stay text.
- IMPLEMENT: the fence rule and the inline code rule are the same as in Task 2.
- UPDATE (`tools/webtest/harness.mjs`): an element knows its tag name and its attributes. A write to `innerHTML`, `outerHTML` or `insertAdjacentHTML` throws (M9). `fire` does nothing on a disabled element, as in a browser. Without this, a button that turns itself off passes every test. A scroll test sets `scrollHeight` above 0 and a start value for `scrollTop`.
- UPDATE (`web/style.css`): banner colors, claim colors, table scroll on a narrow screen.

**Validation (G3, G3a):**
- Web tests: each part of the subset; each token and tag; the `~/` case; a half screen while it streams.
- The G3a strings of the PRD give no element outside the list and no attribute from the text.
- Mutation check: replace `textContent` with `innerHTML` in one place, and a test fails.

### Task 10: Two Tabs

**ID:** `tc-task10` · **Complexity:** M · **PRD:** R20c, R33-R36, R46 · **Blocked By:** Task 9

**Implementation Details:**
- UPDATE (`web/index.html`): a tab bar with "Screen" and "Debug". The header keeps the repo picker. The footer keeps the talk button. Both show on each tab. The app opens on "Screen".
- MOVE: the history list, its Play buttons, "New conversation" and the live other text go to the debug tab.
- UPDATE (`addHistoryRow`): a row shows the transcript, the spoken text, the screen markdown as plain text, the steps, and the other text when there is any. A follow-up row has the mark "follow-up". An old row shows as it does now.
- IMPLEMENT: each tab has its own scroll area. `scrollToEnd` moves only the debug list, and also runs when that tab opens. Today it scrolls `<main>`, which would move the screen away from its Status line after each turn.
- GOTCHA: hold Space records on both tabs, as now.

**Validation (G3, G8):**
- Web tests: tab change; the talk button and the picker on both tabs; a full row; an old row; a follow-up row; Play in the debug tab; "New conversation" from its new place; a finished turn does not scroll the main tab; the debug tab opens at its newest row.
- All current web flows still pass, or change in the same commit with a reason.

### Task 11: Main Tab with Live Steps, Back and Forward

**ID:** `tc-task11` · **Complexity:** L · **PRD:** R14, R15, R15a-R15d, R16-R17a, R18, R18a, R20a · **Blocked By:** Tasks 5, 7-10

**Implementation Details:**
- ORDER: build this task in two parts, each with its own commit and all web flows green. Part 1 is the turn tracking (`running`, catch-up, resume). Its one visible change: after a second send that fails, the app goes back to the turn that still runs, as it does now after a 409. The error text goes to the note line and stays there. Part 2 is the main tab on top of it.

Part 1, turn tracking:
- IMPLEMENT (running turns): `running` is a `Map` from repo to the turn that runs there, normal or follow-up. The server allows one turn per repo, so one entry is enough. The main tab and the button rules read `running`, not `pending`, because `pending` holds only the newest send. Example: a turn runs in repo A, Brian sends one in repo B and picks A again. A's steps must still show.
- IMPLEMENT: set the entry at the send. A turn that ends removes the entry only if the entry is still that turn. If a send is refused or fails (400, 401, 409, 413, 503 or a network error before the upload ends), the earlier turn of that repo gets the entry back when it still runs. `pending` goes back to `prev` in the same cases. Today only the 409 branch of `turnFailed` does that.
- IMPLEMENT: catch-up, the turn timeout and the resume after a hidden page work for each turn in `running`, not only for `pending`. Catch-up keeps a set of lost turns, and a send does not stop the catch-up of another turn that still runs. Each catch-up tick reads the log first. The timeout ends a turn only when the log has no line for it, or when the log cannot be read. Only the `pending` turn changes the state text. Without this, a lost turn stays in `running` for ever, and Follow-up stays off in that repo.

Part 2, the main tab:
- IMPLEMENT (`web/app.js`): one view model per repo: `screens` (oldest first, at most 50, keyed by `runId`), `cursor` and `note`. One `drawMain()` draws the main tab. No other code writes to the screen element.
- IMPLEMENT: the live view belongs to its turn (`turn.live`). `drawMain()` draws the one of the running turn of the picked repo.
- IMPLEMENT (position, D7): the live view is one position after the newest screen. A new turn moves there and remembers the position from before. New steps never move the position. If the turn ends with no screen and Brian is still on the live view, the remembered position comes back.
- IMPLEMENT: each turn that ends adds its screen to the list of its own repo, also when it is not `pending`. A turn that no longer holds the entry does not move the position away from the live view. If the later send is then refused, the newest screen shows.
- IMPLEMENT: each note belongs to a repo, and `drawMain()` draws the note of the picked repo. The D8 note about repo A is a note of the picked repo.
- IMPLEMENT: `screenOf(ev)` makes a screen from a log line, from the stream's last event and from a plain answer. It covers a new line, an old line (`reply` as a plain screen) and a failed line (`[failed]`, the stage text and the transcript).
- IMPLEMENT: load `history?screens=1` at start and at a repo change. Merge by `runId`, so a turn that ends during the load is not lost.
- IMPLEMENT (Task 7 review A1, B1): the server answers an unreadable log with 200 and an empty list. Make it a 500 here, together with this change in the app: clear the screens and the rows at a repo change before the load, so an error never leaves the rows of the other repo under this one.
- IMPLEMENT: `turn.live` holds the steps and the tentative screen text. `TOOL_CALL_START` adds "Using Read…", and `voice.step` replaces that text. `voice.screen` shows the screen text. A later `TOOL_CALL_START` or a new `_m` message puts the steps back.
- IMPLEMENT: plain mode shows "Working…". `RUN_FINISHED` replaces the live view with `result.screen`. `RUN_ERROR` replaces it with the failed screen.
- IMPLEMENT: `finishTurn(turn)` clears only the live view of that turn. This covers "no speech", an HTTP refusal, an upload that fails on the network, and a catch-up that times out. The screen from before then shows again, with the message as a note.
- IMPLEMENT: a new screen, back and forward start at the top of the screen.
- UPDATE: the row that the app makes for a failed plain turn gets `runId` and `followUp` in its metadata. Without `runId`, the failed turn shows two times after the next load.
- UPDATE: the web golden flows move to the new recordings, and the old recordings go away.
- UPDATE: the `firstText` timing mark is set by the first `voice.screen` or other text.
- REMOVE: `toolText` from the app (M3).
- GOTCHA: a reconnect after a hidden page sends the missed events again (P16). The live view must accept them in one burst.
- GOTCHA: the catch-up by `clientId` must give the same screen as the stream.

**Validation (G3, G8):**
- Web tests for part 1 (state text, note, history calls and open streams): a 413 and an upload error on a second send go back to the first turn, in the same repo and in another one; a turn in A, a send in B, then A's stream closes; a page hidden for longer than the turn timeout, with the answer in the log; a hidden page with turns in A and B.
- Web tests for part 2: steps, then the final screen; a tentative pre-tool screen gives way to the steps; back and forward, also during a turn (D7); a failed turn joins them; with no earlier turn that runs, 400, 401, 409, 413, 503, "no speech", a network error in the upload and a catch-up timeout restore the screen; plain mode, with the same row as a stream turn; a failed plain turn shows once after a reload; a reload with old, failed and new lines; a repo change during a turn (D8); a turn in A, a send in B, then A again: A's steps show and go on, also after B ends; a turn that ends in A leaves the steps of B alone; a 409, a 413 and an upload error during a stream turn in the same repo bring back that turn's steps; back during a turn stays there when new steps come; a first turn that ends during the upload of a second one in the same repo, with the second accepted and with it refused; a turn in A, a send in B, then A's stream closes: the log line ends A, and with no log line the timeout ends it; a hidden page with turns in A and B resumes both; a reconnect; the catch-up.
- Golden replays: the recorded stream ends on the recorded screen.

### Task 12: Replay

**ID:** `tc-task12` · **Complexity:** S · **PRD:** R37, R38d, R38e, R39, R39a, R45 · **Blocked By:** Tasks 6, 11

**Implementation Details:**
- IMPLEMENT: a Replay button on the main tab. It plays `screenAudio` of the screen that shows, or `audio` for an old line. It is off with no file, while Brian records, and on the live view.
- IMPLEMENT: a tap calls `muteReplies()` first, like the history Play button. A load error shows "Audio expired" on that screen only.

**Validation (G3, G8, Gate B):**
- Web tests: Replay after back plays the earlier file; Replay of a plain turn with no reload; expired audio; no `screenAudio`; off while recording; it stops a reply that plays; a follow-up does not change what it plays.
- Gate B: Level 1-3 pass. BRIAN: 10 minutes of real use in Chrome on the laptop, stages A and B together.

### Stage C: Follow-up

### Task 13: Follow-up Turns on the Server

**ID:** `tc-task13` · **Complexity:** S · **PRD:** R15c, R40a, R41, R42-R44a, R44c, R46a · **Blocked By:** Tasks 3, 5, 7

**Implementation Details:**
- UPDATE (`readTurnForm`): fields `followUp` (`1` or absent) and `screenRunId` (the turn id pattern, at most 64 characters). One without the other gives 400.
- CREATE (`internal/server/followup.go`): `checkFollowUp(repo, screenRunId)` returns an error for a 400, or nil. It runs after the repo lock is taken and before the 202, so no other turn can change "the newest screen".
- IMPLEMENT (R44, R44a): it passes only when all 3 are true: `screenRunId` is the newest line that `turnlog.Screens` gives, that line is a `RUN_FINISHED`, and `turnlog.LastSession` gives a session. `LastSession` is empty after a `voice.sessionReset`, so no other reset check is necessary. An old line with no `screen` passes too.
- IMPLEMENT: the 400 texts are fixed. "A newer screen is there. Ask about that one." for an id that is a screen but not the newest. "Claude does not know this screen. Use the talk button." for a failed screen and after a reset.
- IMPLEMENT (R44c): `Ask` and `AskStream` do not run a turn with `FollowUp` again when the session is gone. The error says that Claude lost the conversation and to use the talk button. Change `TestFollowUpMark` (Task 3), which expects the second run now.
- IMPLEMENT: `Opts.FollowUp` is set (Task 3 made it). The message is the mark and the transcript, nothing else.
- IMPLEMENT: the log line gets `followUp`, but no `screen`, `screenSpoken` or `screenAudio`. The logged transcript holds only what Brian said.

**Validation (G7):**
- Integration test `TestFollowUp`, which reads the stdin of the fake Claude: a follow-up on the newest screen sends the mark and the transcript, and no screen text; a second follow-up after it works too, because a follow-up is not a screen; an old line with no `screen` works.
- 400 for an older screen, a failed newest screen, a reset after the newest screen, a bad id, an unknown id, an id of another repo, and the id of a follow-up. Claude does not run, and the repo lock is free after each 400.
- A lost conversation: Claude runs one time, the turn ends with the error, and the next normal turn starts a new conversation.
- A failed follow-up is not in `screens=1` after a restart.

### Task 14: Follow-up Button

**ID:** `tc-task14` · **Complexity:** M · **PRD:** R15c, R18b, R40, R40a, R40b, R41, R41a, R44, R45, R47 · **Blocked By:** Tasks 11-13

**Implementation Details:**
- UPDATE (`web/app.js`): `startPress` gets `{followUp, screenRunId}`. The id is the one of the screen at the press, so a later back or forward does not change it. Both hold buttons use one set-up function (`touchstart`, `contextmenu` and the pointer events) and one shared CSS class with the touch rules of `#talk` (`touch-action`, `user-select`, `-webkit-touch-callout`). Without these rules, a small finger move on the iPhone starts a scroll and ends the recording early.
- UPDATE: `startPress` gets the pressed button for the pointer capture, the label and the color. Today it always uses the talk button.
- IMPLEMENT: the button is off while a turn of this repo runs (`running`, Task 11, follow-ups too), while another button or Space records, on the live view, and when no screen shows. It is also off when the screen that shows is not the newest one of the repo, is a `[failed]` screen, or has a "New conversation" line after it in the history (R44, D15). It must not turn itself off during its own press. A disabled button gets no release event, and the recording then runs to the 2-minute limit.
- IMPLEMENT: a follow-up has no live view and never moves the position. Its steps, its errors and "no speech" go to the note of its own repo, also when it is not `pending`.
- IMPLEMENT (R41a, Q5): when a follow-up ends with no `result.audio`, or its audio does not load or play, the note of its own repo shows "No audio:" and `result.spoken`. It goes in as text, never as HTML. The full text shows, and a long one wraps. The next send in this repo clears it. A follow-up whose voice Brian stopped himself, or that D8 keeps silent, does not count as "no audio".
- IMPLEMENT: when the server refuses a follow-up with 400, the note shows its text, and the app loads the screens of that repo again. A newer screen from another tab or phone then shows up.
- UPDATE (`web/api.js`): `sendTurn` sends the two fields.
- UPDATE (`web/style.css`): the button that records is red. The other one is off.

**Validation (G3, G8, Gate C):**
- Web tests: hold and release of the button sends one turn; back turns the button off, and forward to the newest screen turns it on; off on a failed screen, and after "New conversation", also after a reload; a 400 for a screen that is not the newest one any more shows its text and loads the screens again; the screen and the position stay, also after an error; steps in the note line; a follow-up in A shows no steps and no error under B's screen, and at its end only the D8 note shows there; a follow-up in A that fails after a send in B shows its error when Brian picks A again; off during a turn and a recording, also for a turn in A after a turn in B ended; Replay still plays the screen's own voice; a follow-up with no audio, and one whose audio file fails to load, show the spoken text in the note of their own repo and keep the screen, and one that Brian stops does not; hold Space sends a normal turn; plain mode.
- Gate C: Level 1-3 pass. BRIAN: 5 follow-ups in Chrome, and one look at an earlier screen: the Follow-up button is off there.

### Stage D: Add a Repo

### Task 15: Repo Store

**ID:** `tc-task15` · **Complexity:** M · **PRD:** R25, R25a, R27e, R29, R29b, R31, R31a · **Blocked By:** none

**Implementation Details:**
- UPDATE (`internal/config/config.go`): `browse_roots` (`Config.BrowseRoots`), default `~/things/myc` and `~/.dotfiles`. An empty list means off (D12). `config.example.json` gets the key.
- CREATE (`internal/repos/store.go`): `Load(cfg) *Store`. It holds the config repos, the entries of `repos.json` and one lock per repo, under one `sync.RWMutex`. Methods: `All()`, `Get(id) (Repo, *sync.Mutex, bool)`, `Check(repo) error`.
- IMPLEMENT: `Load` never fails. It logs and skips a bad file, a bad id, and an entry whose id or path is in `config.json`. It also skips a second entry with the same id or path in `repos.json`. A skipped entry stays in the file at the next write.
- IMPLEMENT: one helper `samePath(a, b)` compares two folders: `EvalSymlinks` on both, then `os.SameFile`, because the macOS file system ignores case. `Load`, the duplicate check and the own-code check use it.
- IMPLEMENT: a repo keeps its `*sync.Mutex` for the life of the server, also when a hand edit removes the entry. A new mutex would let a second turn start in a repo where a turn runs.
- UPDATE (`internal/server`): every use of `s.cfg.Repo`, `s.cfg.Repos` and `s.locks` goes through the store: `New`, `handleNewSession`, `handleRepos`, `handleHistory`, `handleTurn`. `cmd/voiceserver/main.go` logs the store's count.
- IMPLEMENT (`runTurn`): for a repo from `repos.json`, call `Check` before the first stage. It checks that the path is still in a root and still has `.git`. A failure ends the turn with `RUN_ERROR` and the new code `repo` (`internal/stage/stage.go`). The message has no path. With an empty `browse_roots` it says that `browse_roots` in `config.json` is empty, so added repos are off (R25a). `cmd/voiceserver/main.go` logs the same line once at start when `repos.json` has entries.
- UPDATE (`internal/integration/harness_test.go`, `testdata/config.fake.json`): set `browse_roots`, so no test reads a real home folder. The server gets a working folder of its own, outside the test repos. Today they are inside it, so each add would get the own-code warning (R28b).

**Validation (G2, G7):**
- Integration tests: a repo from `repos.json` works after a restart; a bad file does not stop the server; an entry with an id or path from `config.json` is skipped, also through a symlink; a double entry is skipped; a deleted `.git`, and a folder changed to a symlink out of the roots, give `RUN_ERROR` with the code `repo`; an empty `browse_roots` gives the same code and a text that names `browse_roots`, and a config repo still works; a config repo outside the roots still works.

### Task 16: Browse API

**ID:** `tc-task16` · **Complexity:** M · **PRD:** R24, R26, R26a, R27, R27a-R27d · **Blocked By:** Task 15

**Implementation Details:**
- CREATE (`internal/repos/browse.go`): `Resolve(root int, names []string) (string, error)` is the only way from client input to a path. It checks each name (no `/`, no NUL, not `.` or `..`, not empty), joins them to the root's real path, runs `filepath.EvalSymlinks`, and checks with `filepath.Rel` that the target is in a root.
- IMPLEMENT: `GET /api/browse` with no query lists the roots: `{"roots":[{"root":0,"label":"myc","git":false,"added":false}]}`. A root at the home folder has the label `home`.
- IMPLEMENT: `GET /api/browse?root=0&name=a&name=b` lists one level: `{"git":true,"added":false,"folders":[{"name":"x","git":true,"added":false}],"more":false}`.
- IMPLEMENT: leave out files, `.git`, and symlinks that go out of the roots. Sort by name. Cut at 500, and look for `.git` only in those 500.
- IMPLEMENT: one goroutine does all file work of a request: `Resolve`, the read in batches with `File.ReadDir(n)`, the link checks and the `.git` checks. `os.ReadDir` gives nothing before it has read the whole folder. After 2 s, copy the names so far under a lock and return them with `more: true`.
- IMPLEMENT: at most 4 browse reads run at once. A read that hangs keeps its place, and a request with no free place gets 503.
- GOTCHA: an OS error text holds the path. Log it, and answer "can't open this folder".
- NOTE: macOS asks for permission, or refuses, when a launchd program reads `~/Documents`, `~/Desktop` or `~/Downloads` ~. Task 19 puts this in the README.

**Validation (G2, G7):**
- Integration tests: `..`, `.`, a name with `/` or NUL, a symlink out of the roots, a sibling folder with the same prefix (`myc2`), a symlink into another root (allowed), 501 folders, a home root.
- With the time limit set to almost 0, the answer has the flag and comes at once.
- One test reads every response body of this stage and fails if it holds the temp folder's path.

### Task 17: Add API

**ID:** `tc-task17` · **Complexity:** M · **PRD:** R28, R28a, R28b, R29, R29a, R30, R30a, R31, R31a, R32 · **Blocked By:** Task 16

**Implementation Details:**
- CREATE (`internal/repos/add.go`) and `POST /api/repos` with the body `{"root":0,"names":["x"],"confirm":[]}`, at most 8 KB. It goes through the same host, cross-site and login checks as the other routes. No CORS header.
- IMPLEMENT: refuse a folder with no `.git` (400) and a folder that is a repo already (409). Use `samePath` for the comparison.
- IMPLEMENT (R28a): look for `hooks` in `.claude/settings.json` and `.claude/settings.local.json`, and for `.mcp.json`. Read only a regular file, at most 1 MB, because the folder is not trusted yet: a repo can hold a symlink to `/dev/zero`. A settings file that cannot be read or parsed counts as a warning. Do these reads before the add mutex.
- IMPLEMENT (R28a, Q7): in the same two files, look for settings that let tools run without asking. The warning names the file and the setting, not the values:
  - `permissions.allow`, `permissions.additionalDirectories` and `enabledMcpjsonServers`, when the list is not empty.
  - `permissions.defaultMode`, with a value other than `default`, `plan` or `dontAsk`. An unknown value counts.
  - `enableAllProjectMcpServers: true`.
  - `sandbox.autoAllowBashIfSandboxed: true`, or `sandbox.enabled: true` without that key ✗ (its default was not read).
  - A value of the wrong type counts as a warning too.
- NOTE: the Claude Code docs say that `claude -p` uses the `allow` rules of a repo's `settings.json` only after Brian trusted that folder in a terminal ✓ (docs, 2026-12-26). Hooks and `.mcp.json` servers run without that trust ✓ (docs). The warning shows in both cases, because he can trust the folder later. The server sends its own `--permission-mode`, which should win over `defaultMode` ~.
- IMPLEMENT (R28b): warn "this is the server's own code" when the folder is, holds, or is in the server's working folder. Take that folder from `os.Getwd` at start, after `EvalSymlinks`, because `Getwd` can return a path with a symlink in it. Then compare with `samePath` on each parent folder.
- IMPLEMENT (R28b, Q4): give the same warning when both folders share one git store. A `.git` folder is the store. A `.git` file names a folder (`gitdir: …`), and the `commondir` file in it names the store. Both can be relative paths. Read only regular files, at most 4 KB, and run no `git` command, because the folder is not trusted yet. Compare the stores with `samePath`. Find the server's store once at start, from the nearest parent of its working folder that has `.git`. With no such parent, only the folder rule applies.
- IMPLEMENT: with warnings that `confirm` does not list, answer 200 `{"added":false,"warnings":[…]}` and change nothing (D13). Else answer 201 `{"added":true,"id":"x"}`.
- IMPLEMENT (R30, R30a): `newID(folder, parent, taken)`. For `main` or `master` it tries the parent's id first, then goes to step 4 with the folder's own name. If the parent is outside the roots or is the home folder, the normal steps apply. An id is taken when the store, `repos.json` or `logs/<id>.jsonl` has it.
- IMPLEMENT (R29a, D10, D11): one add mutex covers the read of the file, the checks, the write and the change of the list. It is not the RWMutex of the store, which is held only for the swap. A slow disk then does not block turns. Write a temp file with mode 0600 in `data_dir`, sync it, rename it, then swap in the new list and lock map together. The new map holds the same mutexes for the known ids.

**Validation (G2, G7, Gate D part 1):**
- Unit table for the ids: `.dotfiles`, each step of R30, a home root, a log file that exists, `main` and `master`, two `main` folders with the same parent name, and a root that is itself named `main`.
- Integration tests: add, then a turn with no restart; add, then a restart; a duplicate through a symlink; hooks, `.mcp.json`, a setting that lets tools run without asking, and the server's own folder need a confirm; a new warning after the confirm asks again; a cross-site POST gets 403; the file mode is 0600; a hand edit survives; a bad file is copied to `repos.json.bad`.
- The bad paths of Task 16 are one shared table. Run it against the POST too: `..`, `/`, NUL, a symlink out of a root, `myc2`, and a folder without `.git`.
- Warning cases: `settings.local.json`, a file that is not valid JSON, a file over 1 MB, a symlink to `/dev/zero`, a folder with the name `settings.json`, and a folder that is, holds, or is in the server's folder, also when the server was started through a symlink.
- Settings cases (Q7): each setting of the list in `settings.json`, and `permissions.allow` in `settings.local.json`, gives its warning. An empty `allow`, only `deny` rules, `defaultMode: "plan"` and a file with only `model` give none. No response holds a value of the settings.
- Worktree cases (Q4): the server runs from one worktree. An add of another worktree and of the main checkout gives the own-code warning. A separate clone and a `.git` file that names a missing folder do not. The test makes the worktrees with `git worktree add`.
- Lock test: a turn runs in repo A, an add of repo B, then a second turn in A still gets 409.
- Race test: 20 adds during turns and history reads, with `go test -race`. A second server binary is built with `-race` too, as now.

### Task 18: Plus Button and Folder Sheet

**ID:** `tc-task18` · **Complexity:** M · **PRD:** R23, R24, R26, R28a, R28b, R31, R36 · **Blocked By:** Tasks 10, 17

**Implementation Details:**
- CREATE (`web/addrepo.js`): a `<dialog>` with the folder list, a back row, and an Add button on each folder with `.git`. A folder that is a repo already shows "added". `more: true` shows "More folders are not shown".
- IMPLEMENT: the warning step names each warning (hooks, `.mcp.json`, each setting with its file, own code) and has "Add anyway" and "Cancel".
- IMPLEMENT: after an add, load the repo list again, pick the new repo and close the sheet.
- UPDATE (`web/api.js`): `browse(root, names)` and `addRepo(root, names, confirm)`. Folder names go in as query values and JSON, never into a path string.
- IMPLEMENT: the sheet shows the server's own error text. `errorText` turns each 409 into "Still working on the last one", which is wrong here.
- IMPLEMENT: while the sheet is open, the Space handler returns before `preventDefault`, so Space still presses the buttons of the sheet and does not record. The plus button is off while Brian records, and hidden when there are no roots.

**Validation (G3, Gate D):**
- Web tests: open, go down, go back, add, warn (each kind of warning shows its name), confirm, cancel, a folder that is a repo already (409), an empty root list, Space on a button of the sheet, a folder name with `<img onerror>`.
- Gate D: Level 1-3 pass. BRIAN: add one real repo and `~/.dotfiles`, and talk to each.

### Stage E: Finish

### Task 19: Docs and Doctor

**ID:** `tc-task19` · **Complexity:** S · **Blocked By:** Tasks 1-18

**Implementation Details:**
- UPDATE (`internal/doctor/doctor.go`): WARN for a browse root that does not exist, for a bad `repos.json`, and for an empty `browse_roots` when `repos.json` has entries. Check each repo of `repos.json` like a config repo.
- UPDATE: `README.md` (tabs, screen, Replay, follow-up, plus button, `browse_roots` and what an empty list does to added repos (R25a), the add warnings, `repos.json` and how to remove a repo, the macOS folder permission), `docs/plan/main.md`, `.mem/`.

**Validation:**
- `go test ./internal/doctor/`. A person who did not build this follows the README part on `repos.json`.

### Task 20: Real Claude, Timing and Device Checks

**ID:** `tc-task20` · **Complexity:** S · **PRD:** G4, G5, G6 · **Blocked By:** Task 19 · **Needs:** Brian

**Implementation Details:**
- BRIAN (G4): 10 typical prompts on the mini, then `go run ./tools/screencheck`. All 10 rows must be good here.
- BRIAN (G5): 2 runs of `phase1-timing.sh` as "after", next to the "before" tables of Task 1. D14 gives the limit.
- BRIAN (G6): the check list in Chrome on the laptop. The iPhone part waits, because the iPhone and Tailscale are parked (2026-12-20). Its list includes a hold of the Follow-up button with a small finger move.

**Validation (Gate E):**
- All rows of `two-channels-device.md` are filled, except the iPhone rows.

---

## Requirement Map

| Requirement | Task | Checked by |
|---|---|---|
| R1 | 2, 3 | G1, G4 |
| R2 | 2, 3, 4 | G1, G4 |
| R3 | 2, 4 | G1, G4 |
| R4, R5 | 3 | Brian reads them at Gates 0, A and E |
| R6 | 3, 8 | Information column at Gate A and G4 |
| R7 | 3, 4, 9 | G3, G4 |
| R8, R11 | 3, 9 | G3, G4 |
| R9, R10 | 3, 8, 9 | G3, information column at G4 |
| R12 | 3, 8, 9 | G4 |
| R13, R13a | 9 | G3a |
| R14, R15 | 11 | G3 |
| R15a | 7, 11 | G7 |
| R15b | 7, 11 | G3, G7 |
| R15c | 7, 11, 13, 14 | G3, G7 |
| R15d | 11 | G8 |
| R16 | 5, 7, 11 | G7 |
| R17 | 7, 9, 11 | G3, G7 |
| R17a | 4, 5, 11 | G3, G7 |
| R17b | 4 | G7 |
| R18 | 4, 11 | G3 |
| R18a | 11 | G8 |
| R18b | 14 | G3 |
| R19, R19a | 2 | G1 |
| R19b | 4 | G1 |
| R19c | 2 | G1 |
| R20 | 4 | G1, G3 |
| R20a | 4, 11 | G8 |
| R20b | 4, 5 | G7 |
| R20c | 4, 5, 10 | G3, G7 |
| R21 | 5 | G7 |
| R22 | 1, 3 | Gate 0, G4 |
| R23 | 18 | G3 |
| R24 | 16, 18 | G3 |
| R25, R25a | 15 | G7 |
| R26 | 16, 18 | G2 |
| R26a | 16 | G7 |
| R27 | 16 | G2 |
| R27a | 16 | G7 |
| R27b, R27c | 16 | G2 |
| R27d | 16 | G7 |
| R27e | 15 | G7 |
| R28 | 17 | G2 |
| R28a, R28b | 17, 18 | G3, G7 |
| R29 | 15, 17 | G7 |
| R29a | 17 | G7 |
| R29b | 15 | G7 |
| R30, R30a | 17 | G7 |
| R31 | 15, 17, 18 | G2 |
| R31a | 15, 17 | G2 |
| R32 | 17 | G7 |
| R33, R34, R35 | 10 | G3 |
| R36 | 10, 18 | G3 |
| R37 | 12 | G3 |
| R38, R38a, R38b, R38c | 6 | G7 |
| R38d | 6, 12 | G7 |
| R38e, R39 | 6, 12 | G8 |
| R39a | 12 | G8 |
| R40 | 14 | G3 |
| R40a | 13, 14 | G8 |
| R40b | 14 | G8 |
| R41 | 5, 13, 14 | G3 |
| R41a | 14 | G8 |
| R42 | 13 | G7 |
| R43 | 1, 3, 13 | Gate 0, G7 |
| R43a | 1, 3, 4, 13 | Gate 0, G7 |
| R44 | 13, 14 | G7, G8 |
| R44a, R44c | 13 | G7 |
| R45 | 12, 14 | G8 |
| R46 | 10 | G8 |
| R46a | 4, 13 | G7 |
| R47 | 14 | G8 |

| PRD gate | Built in | Passes at |
|---|---|---|
| G1 parser | 2, 4 | Gate A |
| G2 browse and add | 15, 16, 17 | Gate D |
| G3 web flows | 9-12, 14, 18 | Gates B, C and D |
| G3a script injection | 9 | Gate B |
| G4 real Claude, 10 prompts | 1, 8, 20 | Gates 0 and A (early), Gate E (final) |
| G5 timing | 1, 20 | Gate E |
| G6 Brian's check | 12, 14, 18, 20 | Gate E (the iPhone part later) |
| G7 integration | 5-7, 13, 15-17 | Gates A, C and D |
| G8 web flows, replay and follow-up | 10-12, 14 | Gates B and C |

## Validation Commands

### Level 1: Build and Syntax
```bash
test -z "$(gofmt -l .)" && go vet ./... && go vet -tags integration ./... && go build ./...
for f in web/*.js tools/webtest/*.mjs; do node --check "$f" || echo "FAIL: $f"; done
```

### Level 2: Unit and Web Tests
```bash
go test -race ./...
node tools/webtest/run.mjs | grep -v ^PASS   # prints nothing when all flows pass
```

### Level 3: Integration
```bash
go test -tags integration -race -count=1 ./internal/integration/
```

### Level 4: Real Claude and Devices
Steps and tables in `../benchmarks/two-channels-device.md` (Task 1 makes it).

## Suggested Code Reviews

Brian starts each review. All passes of one review run in one subagent. Each stage has an app cycle, then a test cycle.

| Stage | App passes | Security pass | Test passes | Reason |
|---|---|---|---|---|
| A | 4 | no | 3 | The parser and the audio queue are shared by every turn |
| B | 3 | yes | 2 | The renderer handles text that Claude did not write |
| C | 3 | yes | 2 | New form fields from the client, and both hold buttons share one code path |
| D | 4 | yes | 3 | File paths from the client, and edit rights for each new repo |

## Risks

- ~ Claude may forget a block or the section order. The fallbacks keep the app usable, and `screenFallback` makes it visible. Gate A stops the work early if this happens often.
- ~ The longer prompt and the screen block make each turn a bit slower. The voice block still comes first, so the first sound should not move much. G5 checks it.
- ~ `--system-prompt-snapshot off` may cost some cache hits, for example after a Claude Code update. Task 1 measures the normal case.
- Task 11 changes the center of `web/app.js`, which has 1485 lines and many rules from earlier reviews. The current web flows are the safety net, so do not delete one without a reason in the commit. The plan review found a new gap here in each fix round, always about two turns at the same time. So the task has two parts, and its code review needs a pass on that subject alone.
- A folder that holds only a bare git store and worktrees can have a `.git` file too ~. The browser then offers it, and Claude finds no checked-out files there. The PRD allows this (R26).
- The perf plan has tasks that are not built and that change the same press and playback code in `web/app.js` (its Tasks 3-7 and 16). Do not build them at the same time as stages B and C.
- S3 and S4 of the security review are still open. Stage D makes S4 larger, because each added repo gives Claude edit rights. Fix S4 before or with stage D if Brian agrees.

## Confidence Score

7/10. The server parts are clear and can be tested well with fake tools. The open points are how well real Claude keeps to the two blocks (Task 1 and Gate A) and the size of the change in `web/app.js` (Task 11).
