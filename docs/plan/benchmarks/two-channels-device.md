# Two channels: steps and results with real Claude

**Status:** Gate 0 passed on 2026-12-27, on the M2 laptop. The "before" timing is not run yet. The 10-prompt check (Gate A, section 4) is ready to run. Plan: `../impl/two-channels-impl.md`.

Run the steps in a normal terminal window. Steps 1 and 2 are Gate 0. They can run on the mini or on the laptop. Step 3 runs on the mini only. It gives the numbers that Gate E compares with (G5).

## 1. Get the branch

This adds a new worktree. It does not change the worktrees that you have.

```bash
cd ~/things/myc/voice-server-test/fm3snv
git fetch origin claude/two-channels-stage-a-j5kkrh
git worktree add --detach ~/things/myc/voice-server-test/stage-a FETCH_HEAD
```

If the folder `fm3snv` does not exist, start in any other worktree of this repo.

To get a newer version later:

```bash
cd ~/things/myc/voice-server-test/stage-a
git fetch origin claude/two-channels-stage-a-j5kkrh
git checkout --detach FETCH_HEAD
```

## 2. Prompt probe (Gate 0)

```bash
cd ~/things/myc/voice-server-test/stage-a
./scripts/prompt-probe.sh 2>&1 | tee ~/prompt-probe.txt
```

- The probe makes 17 short Claude calls. It makes more (36 at most) if a turn loses the cache, because it then tries again. The calls use your Claude plan.
- It works in a temp repo. It changes no real repo and no Claude settings. The voice server can keep running.
- Claude Code keeps the test conversations in `~/.claude/projects`, as it does for each conversation.
- The last lines give the verdict: `GATE 0: PASS`, or `GATE 0: NOT PASSED` and the reason.
- `UNCLEAR` means that the numbers or the answers do not prove anything. Run the probe one more time.
- Read the 4 replies of probe 3 too. Does the voice text sound right, and is the screen easy to scan? A line with "Look:" names a small problem that does not fail the gate.

Output of Brian's run on the M2 laptop (home folder written as `~`):

```text
Prompt probe, 2026-12-27 20:50
claude: 2.1.352 (Claude Code) (/opt/homebrew/bin/claude, from ~/.voice-server/config.json)

== Probe 1: does a new prompt count in an open conversation?
  … call 1: start-default
  … call 2: resume-default
        Without the flag, Claude must give the old word, MAPLE. It said: MAPLE
  … call 3: start-default
  … call 4: resume-off
PASS    Flag only on the resume: Claude followed the NEW prompt
  … call 5: start-off
  … call 6: resume-off
PASS    Flag on both turns: Claude followed the NEW prompt
model: claude-opus-5-5

== Probe 2: does the same prompt still read the cache?
   flags: --system-prompt-snapshot off
  … call 7: cache-start
  … call 8: cache-step
PASS    Same prompt: 48794 tokens from the cache, 0 read again
  … call 9: cache-step
PASS    Same prompt after a file edit: 49503 tokens from the cache, 0 read again
  … call 10: cache-step
PASS    Same prompt after a commit: 49570 tokens from the cache, 0 read again
  … call 11: cache-step
PASS    Same prompt, turn with a tool: 49634 tokens from the cache, 0 read again
  … call 12: cache-step
PASS    Same prompt after a turn with a tool: 50017 tokens from the cache, 0 read again
  … call 13: cache-changed
PASS    Changed prompt loses the cache, as expected: 11460 tokens from the cache, 38927 read again
        Changed prompt: Claude must give the new word, CEDAR. It said: CEDAR

== Probe 3: does Claude write the two blocks?
  … call 14: ask-purpose
PASS    Question 1: <spoken>, then <screen>
    | <spoken>This is a small command-line notes tool in Python that saves short notes to a text file. Be careful with one thing: adding a note deletes all the notes that are already there. The details are on screen.</spoken>
    | 
    | <screen>
    | [info] notes-app is a small Python command-line tool that saves notes to a text file.
    | 
    | ## Facts
    | - ✓ `python3 notes.py add "text"` writes a note to `notes.txt`.
    | - ✓ Any other command, for example `python3 notes.py list`, prints each note with a number.
    | - ✓ The repo has 3 files: `README.md`, `notes.py` (20 lines) and `notes.txt` (4 notes).
    | - ✓ **Bug:** `add` opens the file in `"w"` mode (`notes.py:7`). This deletes all old notes, so only the new note stays.
    | - ✓ The numbers start at 0, not 1 (`notes.py:13`).
    | - ~ If you run it with no argument, it crashes with `IndexError` (`notes.py:17`).
    | - ✓ The repo has no tests.
    | 
    | ## Next
    | If you want, I can fix the overwrite bug with append mode (`"a"`).
    | </screen>

  … call 15: ask-bug
PASS    Question 2: <spoken>, then <screen>
    | <spoken>Yes. The add function opens the notes file in write mode, so each new note erases all the old notes. I didn't change any files. I tried to test this on a temporary copy, but the session blocked the command, so this answer comes only from reading the code.</spoken>
    | 
    | <screen>
    | [info] Yes: `add` deletes all old notes each time it runs.
    | 
    | ## Facts
    | - ✓ `notes.py:7` opens the file with `open(NOTES_FILE, "w")`. I read this in the code.
    | - ~ Mode `"w"` empties the file before it writes. After `add "x"`, `notes.txt` holds only `x`.
    | - ~ Example: 4 notes + `add "test note"` → 1 note (`test note`).
    | - ~ The fix is mode `"a"` (append), which keeps the old lines.
    | - ✓ I changed no files.
    | - ✗ The runtime test did not run. The session blocked the temporary-copy test because it needed approval.
    | 
    | ## Next
    | Tell me if you want the change to `"a"`. I will wait for your go before I edit the code.
    | </screen>

  … call 16: ask-database
PASS    Question 3: <spoken>, then <screen>
    | <spoken>I have three questions. I'll ask them one at a time. The first one matters most: does only you use the notes on one computer, or do other people or devices need them too? Pick a number on screen.</spoken>
    | 
    | <screen>
    | [needs-you] I need 3 answers before I pick a database. This is the first.
    | 
    | ## Facts
    | - ~ This answer decides between a local file database and a database server.
    | - ~ Later questions: Q2 asks about extra fields (dates, tags, search). Q3 asks about moving the 4 existing notes.
    | - ✓ I changed no files.
    | 
    | ## Question
    | **Q1/3 🟠 (Important):** Who uses the notes, and where?
    | 1. Only me, on this computer.
    | 2. Only me, on more than one device.
    | 3. Other people too, at the same time.
    | 
    | ## Next
    | After your answer, I ask Q2.
    | </screen>

  … call 17: follow-up
PASS    Follow-up: only <spoken>
    | <spoken>The answer decides what kind of database fits. If only you use it on this computer, a single database file is enough, it comes with Python, and it needs no setup. If you use more devices or other people share the notes, you need a database server that all of them can reach, and that means more setup.</spoken>

== Gate 0 (17 Claude calls)
PASS    1. The new prompt counts in an open conversation
PASS    2. The same prompt still reads the cache
PASS    3. Claude writes the right blocks

GATE 0: PASS
Task 3 uses: --system-prompt-snapshot off
```

| Check | Result | Notes |
|---|---|---|
| 1. The new prompt counts in an open conversation | PASS | Also when the conversation started without the flag, as the open ones on the mini did |
| 2. The same prompt still reads the cache | PASS | 0 tokens read again in all 5 cases. The changed prompt read 38,927 tokens again, so the check can see a lost cache |
| 3. Claude writes the right blocks | PASS | No "Look:" line. `reply.go` cuts the 4 replies into the right parts, with no other text |
| Flags for Task 3 | `--system-prompt-snapshot off` | No second flag and no fallback |
| Claude Code version | 2.1.352 | Laptop. The mini had 2.1.323 on 2026-12-19 |

**Does a laptop run count?** Yes. The plan allows "mini or laptop with real Claude" for stage 0. The probe tests Claude Code and the prompt, not the speed of the Mac.

**Open point:** the behavior of the flag is not tested with the Claude Code version of the mini. Before a stage A build runs on the mini, run `claude --version` there. If it is not 2.1.352 or newer, run the probe there too.

**Small differences from the voice rules** (no rule of Gate 0, so watch them at Gate A):
- Replies 2 and 3 have 4 spoken sentences. R6 asks for 1-3. All 4 replies are under 60 words (38, 49, 39 and 58).
- The voice of reply 2 does not point to the screen (R5).

## 3. "Before" timing (G5)

**When:** Task 3 does not wait for these runs, because they use their own build of an old commit. Do them before a stage A build runs a turn in `image-wormhole` on the mini. After that, the new reply shape is in the conversation, and the old build is no longer a clean "before". Use the same Claude Code version for "before" and "after", and write it down.

These two runs measure the server without the two-channels change, on a build of `b0757c8`. Each run makes about 10 Claude turns in the `image-wormhole` conversation.

```bash
cd ~/things/myc/voice-server-test/stage-a
git worktree add --detach ~/things/myc/voice-server-test/before b0757c8
cd ~/things/myc/voice-server-test/before
uv sync --project tts
go build -o voiceserver ./cmd/voiceserver
lsof -nP -iTCP:8090 -sTCP:LISTEN
```

The last command must print nothing. If it prints a line, a voice server is running. Stop it with Control-C in its window, because the script measures the server that answers on that port. Then run the script two times. It starts and stops the new build itself.

```bash
./scripts/phase1-timing.sh image-wormhole
./scripts/phase1-timing.sh image-wormhole
```

Paste the last table of each run (the stream table). If one run is about 2 times slower than the other in every stage, do not count it, and run the script again (D14).

Before, run 1 (date, time, `claude --version`):

| # | convert | loudness | stt | claudeFirstLine | claudeFirstText | claudeFirstSpoken | firstAudioTTS | firstAudio | total |
|---|---|---|---|---|---|---|---|---|---|
| 1 | | | | | | | | | |
| 2 | | | | | | | | | |
| 3 | | | | | | | | | |
| 4 | | | | | | | | | |
| 5 | | | | | | | | | |

Before, run 2 (date, time, `claude --version`):

| # | convert | loudness | stt | claudeFirstLine | claudeFirstText | claudeFirstSpoken | firstAudioTTS | firstAudio | total |
|---|---|---|---|---|---|---|---|---|---|
| 1 | | | | | | | | | |
| 2 | | | | | | | | | |
| 3 | | | | | | | | | |
| 4 | | | | | | | | | |
| 5 | | | | | | | | | |

| | ms |
|---|---|
| Mean `firstAudio` of turns 1-4 over both runs | |
| Limit for "after" (mean + 10 %) | |

## 4. The 10-prompt check (Gate A)

This check shows if real Claude keeps to the two parts, the voice and the screen, on your own prompts. Stage B (the new app) starts only when it passes. Plan on about 10 turns of normal use. They use your Claude plan.

**Where:** the laptop is best, because Gate 0 ran there. If you use the mini, do these first, in this order: section 1 (it makes the `stage-a` folder), section 3, and `claude --version`. If the version is older than 2.1.352, also run the probe of section 2 there.

**What to expect:** the app of this build is the old one. You hear the answer, but the app shows no answer text. That is correct for now. You read the screens in step 4c.

**Safe for your setup:** the check has its own port (8095), its own folder (`~/.voice-server-gate-a`) and its own Claude conversation. Your running voice server and its history do not change. But Claude works in your real repo, and it can edit files there, as in a normal turn. Commit your work first.

### 4a. Build and start

```bash
cd ~/things/myc/voice-server-test/stage-a &&
git fetch origin claude/two-channels-stage-a-j5kkrh &&
git checkout --detach FETCH_HEAD &&
uv sync --project tts &&
go build -o voiceserver ./cmd/voiceserver &&
echo BUILT
lsof -nP -iTCP:8095 -sTCP:LISTEN
```

It must print `BUILT`, and nothing after it. If `lsof` prints a line, use another port in the next block and in the address below.

```bash
unalias claude 2>/dev/null
GATE=~/.voice-server-gate-a
mkdir -p "$GATE" && chmod 700 "$GATE"
REAL=$(jq -r '.tools.claude // "claude"' ~/.voice-server/config.json)
export REAL_CLAUDE=$(command -v "${REAL/#\~/$HOME}")
export VOICE_RECORD_DIR=$GATE/streams
jq --arg data "$GATE" --arg claude "$PWD/scripts/record-claude.sh" \
  '.listen = "127.0.0.1:8095" | .data_dir = $data | .tools.claude = $claude | .allowed_logins = []' \
  ~/.voice-server/config.json > "$GATE/config.json"
"$REAL_CLAUDE" --version
./voiceserver serve -config "$GATE/config.json"
```

The line before the server's own lines must be the version of Claude Code. If it is an error, stop with Control-C and send Claude that line.

The server records what Claude prints, so that step 4d can check it. It takes requests only from this machine. Leave this window open.

### 4b. Ask 10 questions

Open `http://127.0.0.1:8095` in Chrome and allow the microphone. Pick a repo and speak 10 prompts that you would really use. Include:

- 3 or more that make Claude read files or run something.
- 1 that asks for a list, for example "Show the open tasks in a table".
- 1 where Claude must ask you something.
- 1 small edit.

Listen for these points, and write down which question it was:

- A pause is missing between two sentences, or the voice stops too early.
- The voice reads a code word, a file path or a mark such as ✓.
- The voice reads the screen aloud: a list, a heading or `[done]`.
- You hear no answer.

### 4c. Check the shape

In a second window. Put the repo id that you picked in place of `REPO`:

```bash
cd ~/things/myc/voice-server-test/stage-a
go run ./tools/screencheck ~/.voice-server-gate-a REPO | tee ~/.voice-server-gate-a/shape.txt
```

It prints the last 10 answers, a table and a verdict: `SHAPE: PASS` needs 9 good answers of 10. Each answer has your question on top. If you asked in two repos, only the turns of one repo count. Then read each `Voice:` line against the screen under it:

- Does the voice give the main point and what you must do, and not the whole screen (R4)?
- Does it point to the screen by a section or a handle when there is more to see (R5)?
- Does a `Said before the answer:` line have code or a file path in it?
- Is there text in an `Outside the blocks:` line that you needed? The app shows it only in the debug tab.

The columns after `|` in the table have no rule. `replay` must be `yes` for each answer that you heard. The table shows at most 6 sentences for a voice, because the server cuts the rest. Step 4d shows what it cut.

### 4d. Check the recordings

```bash
for f in ~/.voice-server-gate-a/streams/*.jsonl; do
  VOICE_STREAM_FILE="$f" go test -count=1 ./internal/agent/ -run TestRecordedStream -v > "$f.txt" 2>&1 && echo "ok    $f" || echo "FAIL  $f"
  grep -hE "recorded_test.go:[0-9]+: (PROBLEM|LOOK): " "$f.txt"
done
```

- `ok` for each file is good.
- `FAIL` is expected only for a turn that you stopped, or that ended with an error in the app. For any other `FAIL`, send Claude the file with that name and `.txt` after it. It holds the answer.
- `PROBLEM` means that real Claude does something that the server does not expect. Send that line to Claude.
- `LOOK` names a text that you must check. For a line break in the voice, or a part that the server moved to the screen: did you hear a missing pause or an early stop there? For a tag in the voice: did you hear the tag, or text of the screen? For a block that does not count: step 4c shows if its text is on the screen or only in the `Outside the blocks:` line.

### 4e. Finish

Stop the server with Control-C. Send Claude the table, the `BAD:` lines and the verdict of 4c, each `FAIL`, `PROBLEM` and `LOOK` line, and what you heard. The folder `~/.voice-server-gate-a` holds your questions, the answers and the audio. Keep it until the result is in the table below, then delete it.

| Check | Result | Notes |
|---|---|---|
| Machine and Claude Code version | | |
| Shape: 9 of 10 good | | |
| R4 and R5, read by Brian | | |
| No code or path in a line before a tool (Task 3 review A3) | | |
| Message ids of a real stream (Task 4 review C1) | | |
| Line break in the voice (Task 5 review B1) | | |
| Each answer that was heard has Replay audio (Task 6 review A1) | | |
| What Kokoro says for ✓ (Task 4 review) | | |

**If the shape does not pass:** Claude changes the prompt, and you run the probe of section 2 and this check again. Rename the folder `~/.voice-server-gate-a` first, so that the old answers do not count. If replies still break, JSON replies (`--json-schema`) are the backup (D2 of the plan).

Task 20 adds its steps and tables below.
