# Two channels: steps and results with real Claude

**Status:** Gate 0 and the "before" timing are not run yet. Plan: `../impl/two-channels-impl.md`.

Run all of this on the mini, in a normal terminal window. Do the steps in this order. Steps 1 and 2 are Gate 0. Step 3 gives the numbers that Gate E compares with (G5). Task 3 must wait for Gate 0.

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

- The probe makes 17 short Claude calls. It makes more (about 26 at most) if a turn loses the cache, because it then tries again. The calls use your Claude plan.
- It works in a temp repo. It changes no real repo and no Claude settings. The voice server can keep running.
- Claude Code keeps the test conversations in `~/.claude/projects`, as it does for each conversation.
- The last lines give the verdict: `GATE 0: PASS`, or `GATE 0: NOT PASSED` and the reason.
- `UNCLEAR` means that the numbers or the answers do not prove anything. Run the probe one more time.
- Read the 4 replies of probe 3 too. Does the voice text sound right, and is the screen easy to scan? A line with "Look:" names a small problem that does not fail the gate.

Paste the full output here:

```text
(not run yet)
```

| Check | Result | Notes |
|---|---|---|
| 1. The new prompt counts in an open conversation | | |
| 2. The same prompt still reads the cache | | |
| 3. Claude writes the right blocks | | |
| Flags for Task 3 | | |
| Claude Code version | | |

## 3. "Before" timing (G5)

These two runs measure the server as it is now, on a build of `b0757c8`. Each run makes about 10 Claude turns in the `image-wormhole` conversation.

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

Before, run 1 (date, time):

| # | convert | loudness | stt | claudeFirstLine | claudeFirstText | claudeFirstSpoken | firstAudioTTS | firstAudio | total |
|---|---|---|---|---|---|---|---|---|---|
| 1 | | | | | | | | | |
| 2 | | | | | | | | | |
| 3 | | | | | | | | | |
| 4 | | | | | | | | | |
| 5 | | | | | | | | | |

Before, run 2 (date, time):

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

Tasks 8 and 20 add their steps and tables below.
