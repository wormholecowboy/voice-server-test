# Phase 3: Mac mini and iPhone steps, and device results

**Status:** §1 to §3 run on 2026-12-19 without Tailscale (results below). §4 (launchd) and §5 (iPhone) are not run yet. Tasks 1 to 5 and the files and code for Task 7 are built and tested with fake tools (2026-12-12). Task 6 (warm whisper) is not built: it is only for the case where Task 8 shows whisper's start-up time matters. The steps below are Brian's: the streaming smoke test on the mini, recording a real claude stream, Kokoro's time per sentence, the launchd install and reboot check (Task 7), and the iPhone test (Task 8). They assume Phase 2 is set up on the mini (Tailscale Serve, `allowed_logins`, `voiceserver doctor` passing).

## Where real tools could force rework

Nothing here has met a real claude, Kokoro or iPhone yet. The parser and the audio queue rest on these assumptions. Step 2 below checks the claude ones against a real run.

**claude `-p --output-format stream-json --verbose --include-partial-messages`** (from the docs, checked against nothing real):

1. **Text comes from the deltas only.** Each text block streams as `content_block_delta` lines with `text_delta`. The complete `assistant` message that repeats the block (it comes before the block's `content_block_stop`) is ignored when the block got deltas, and used only for a block that got none. If the real copy comes at another time or with other text, the reply would show twice on screen and the spoken part would play twice.
2. **`message_stop` ends every API message, also a cut one** (Claude Code 2.1.290 or later, which `doctor` now requires). Every open text message and tool call is closed there. If a cut stream ends without it, they are still closed when claude exits, but the screen may show a tool as running until then.
3. **The `result` line** (`type: "result"`) carries the final text, `session_id`, `total_cost_usd`, `usage` and `is_error`. The last one wins. With no `result` line (for example after a SIGINT) the turn is a failure, as a timeout is today, and the next turn does not resume that session.
4. **`--verbose` is required** with `stream-json` and `-p`. If the real claude refuses the flags, every stream turn fails at the claude step while plain turns still work.
5. **`parent_tool_use_id`**: lines where it is not null belong to a subagent and are skipped, so a subagent's tool calls never show as yours. `stream_event` lines are assumed to always have it null (subagent deltas are not forwarded). If they are forwarded, subagent text would show and be spoken.
6. **Blocks are matched by `index`**, which restarts at 0 in each API message. A `tool_use` block's `id` and `name` come in `content_block_start`, its arguments as `input_json_delta` with `partial_json`, and the result in the next `user` message as a `tool_result` with `tool_use_id` and `content` (a string or a list of blocks).
7. **Other line types are ignored** (`system`, `thinking` blocks, anything new). A new type that carries answer text would be missed.

**Kokoro and playback:**

1. **First sentence alone, then batches (P19).** The first spoken sentence goes to Kokoro by itself; after that, whatever sentences of the same text message are complete when Kokoro is free go as one clip. This assumes one short sentence takes well under a second on the M1 and that each call has little fixed overhead. If a short sentence takes over about 1.5 s, first audio is late however the queue works.
2. **Every clip has the same WAV format** (24 kHz, mono, 16-bit PCM as the sidecar writes it), so the clips can be joined into `<runId>.wav` for history (P18). If two clips differ, the join fails: the turn's note says "only the first part of the audio is kept", and the history Play button plays only the first clip. The Replay file (`<runId>_screen.wav`, the final message only) follows the same rule, with the note "Replay has only the first part of the voice".
3. **The sidecar does one request at a time.** The queue never sends two at once, so a slow clip delays the next one but never mixes them.
4. **iOS starts the next clip quickly** on the same `<audio>` element after `ended`, without a new tap. The clips are fetched as soon as they are announced, so only iOS's own start-up gap remains.

**What to send Claude if any of these turn out different:** the recorded stream file from step 2 (scrubbed as described there), the output of the `TestRecordedStream` run, the turn's `RUN_FINISHED` or `RUN_ERROR` line from `~/.voice-server/logs/<repo>.jsonl`, and the lines for that turn from `~/.voice-server/voiceserver.log` (the `kokoro_server:` lines too). Say what you saw on the phone or heard. For playback problems, also the iOS version.

## 1. Streaming smoke test on the mini (Level 3)

Pull, build and restart the server (by hand, or `./deploy/launchd.sh restart` once step 4 is done). `doctor` should pass, including the new line for claude's version (2.1.290 or later) and "tool paths" (a WARN means a bare tool name, see step 4).

```bash
cd ~/path/to/voice-server-test && git pull
go build -o voiceserver ./cmd/voiceserver
./voiceserver doctor
./voiceserver serve        # leave running for now, in its own terminal
```

In another terminal:

```bash
LOGIN=you@example.com     # your entry in allowed_logins
H="Tailscale-User-Login: $LOGIN"
# With an empty allowed_logins, leave out -H "$H": the server refuses any
# request with a Tailscale header then (security review S2).
ID=$(curl -s -H "$H" --form-string repo=ernie --form-string text="Say hello in two sentences." \
  "localhost:8080/api/turn?stream=1" | jq -r .runId)
echo "$ID"                                       # t_..., answered at once (202)
curl -sN --max-time 120 -H "$H" localhost:8080/api/turns/$ID/events
```

Expect `retry: 2000`, then frames of `id: <n>` and `data: {...}`: `RUN_STARTED`, steps, `TEXT_MESSAGE_*` while Claude writes, `CUSTOM` `voice.audio` with a `/audio/<runId>_0.wav` URL as soon as the first spoken sentence is done, and `RUN_FINISHED` last. The stream ends by itself. Then:

```bash
curl -s -o /dev/null -w '%{http_code}\n' -H "$H" localhost:8080/api/turns/$ID/events?after=1000   # 204: nothing left
curl -s -H "$H" "localhost:8080/api/history?repo=ernie&n=1" | jq '.[0].result | {spoken, segments, spokenFallback, toolCalls, ms}'
```

Check that `spokenFallback` is `false` (Claude wrote a `<spoken>` block) and that `ms.firstAudio` is well below `ms.total`. Do one more with a question that makes Claude read a file ("What does the README say about launchd?"): you should see `TOOL_CALL_START` with `"toolCallName":"Read"` and, usually, a short spoken line before it.

The plain POST still works as before: `curl -s -H "$H" --form-string repo=ernie --form-string text=hi localhost:8080/api/turn | jq '{spoken, screen, reply}'` shows the answer without tags. For a normal reply, `reply` is empty.

## 2. Record a real claude stream

This checks the parser against real output, which nothing here could do. `scripts/record-claude.sh` passes everything through to the real claude and saves a copy of what it prints.

1. In `~/.voice-server/config.json`, set `"claude"` under `tools` to the full path of `scripts/record-claude.sh` in this checkout. Keep the old value; the script finds the real claude on `PATH` (or set `REAL_CLAUDE` in the environment the server runs in).
2. Restart the server and do three turns from the phone or with curl as in step 1: a plain question, one that reads a file, and one you stop mid-answer by stopping the server (Ctrl-C in its terminal, or `./deploy/launchd.sh restart`).
3. Put `"claude"` back to the real path and restart.
4. The recordings are in `~/.voice-server/streams/`, one `.jsonl` per run. Check each one:
   ```bash
   VOICE_STREAM_FILE=$HOME/.voice-server/streams/<file>.jsonl go test ./internal/agent/ -run TestRecordedStream -v
   ```
   It prints every event the parser made (`recorded_test.go`), what it would speak, the reply and the session. It fails if no `result` line was read, if spoken tags are left in the reply, or if nothing would be spoken. The stopped run is expected to fail with "claude printed no result line" if the real claude prints none after a SIGINT; note whether it printed one.
5. Look at the printed events for doubled text (assumption 1), a tool call left open (2), and any subagent tool calls showing (5).
6. If they look right, scrub them (replace your home path with `/repo`, the session ids with `sess-fake-1`) and replace `testdata/claude-stream-text.jsonl` and `testdata/claude-stream-tool.jsonl` with them, then run `go test ./...`. If anything looks wrong, send them to Claude as described above.

Result:

Run on 2026-12-19, Claude Code 2.1.323, repo `image-wormhole`, turns sent from the app page with `fetch()` (no phone, no Tailscale). Recordings are in `~/.voice-server/streams/` (not scrubbed into `testdata/` yet).

| recording | events look right | spoken right | result line read | notes |
|---|---|---|---|---|
| plain question | yes | yes | yes | `20261219T190456-80658.jsonl`. "Say hello in two sentences." No doubled text. |
| reads a file | yes | yes | yes | `20261219T190632-81870.jsonl`. After a new session, "Open the file go.mod ...". `TOOL_CALL_START Read`, 11 args, `TOOL_CALL_END`, `TOOL_CALL_RESULT`; spoken cue "Let me open the go.mod file." before the tool. A turn on the old session (`20261219T190615-81452.jsonl`) used no tool, because Claude had read the README in an earlier turn. |
| stopped mid-answer | n/a | n/a | yes, `is_error` | `20261219T190647-82134.jsonl`. Server got SIGINT 10 s into the turn. Real claude still printed a `result` line, with subtype `error_during_execution`, so the test fails with "claude: subtype error_during_execution". History has `RUN_ERROR` "server shutting down". |

No line in any recording has a non-null `parent_tool_use_id` (no subagent ran). New fields in the `result` line (`queued_turn_count`, `result_index`, `model_usage_since_last_result`) are ignored, as expected.

## 3. Kokoro time per sentence

Every Kokoro call writes a line like `kokoro_server: id=12 61 chars -> 3.9s audio in 0.6s` to `~/.voice-server/voiceserver.log` (or to the terminal when the server runs by hand). After step 1 and step 2:

```bash
grep 'kokoro_server: id=' ~/.voice-server/voiceserver.log | tail -20
```

Fill in a few. The first clip of a turn is one sentence (P19); later clips can be several.

Two server runs on 2026-12-19. Run 1 is the stream part of `phase1-timing.sh`; run 2 is the §1 and §2 turns about an hour later.

| chars | seconds of audio | seconds to make | first clip of its turn? |
|---|---|---|---|
| 85 | 5.2 | 2.95 | yes (run 1, stream turn 1) |
| 51 | 3.5 | 2.23 | yes (run 1, stream turn 2) |
| 154 | 10.6 | 6.03 | yes (run 1, stream turn 3) |
| 50 | 2.8 | 1.28 | yes (run 1, stream turn 4) |
| 58 | 3.4 | 1.18 | yes (run 2, turn A) |
| 34 | 2.0 | 0.58 | yes (run 2, turn B) |
| 28 | 2.3 | 0.63 | yes (run 2, turn B2) |
| 156 | 11.1 | 2.69 | no (run 2, turn B) |

Run 1 made audio at about 0.5 s per second of audio; run 2 at about 0.25 s. The cause is not known yet. In run 1, three of four first clips took more than 1.5 s. Stream turn 3's first sentence was 154 characters, which is too long for a first clip.

If one sentence takes more than about 1.5 s to make, tell Claude before the iPhone test: the first spoken sentence would need to be shorter (a prompt change), not the queue.

## 4. launchd (Task 7)

1. Make every path under `tools` in `~/.voice-server/config.json` absolute. launchd does not read your shell profile; `which claude` gives the path, often `~/.local/bin/claude` (written out in full). `./voiceserver doctor` prints `WARN  tool paths: ...` for any that is not.
2. Stop the server you started by hand (Ctrl-C), then:
   ```bash
   ./deploy/launchd.sh install
   ./deploy/launchd.sh status          # state = running, a pid
   curl -s localhost:8080/healthz      # {"ok":true}
   tail -f ~/.voice-server/voiceserver.log
   ```
   `install` builds, runs `doctor`, writes `~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist` from the template with your home and this checkout filled in, checks it with `plutil -lint` and loads it.
3. Crash check: `kill -9 <pid>` (the pid from `status`). Within about 10 s, `status` shows it running again with a new pid.
4. Stop check: start a long turn from the phone ("read every file in internal and summarise them"), then `launchctl kill SIGTERM gui/$(id -u)/com.wormholecowboy.voiceserver`. The log shows "shutting down: stopping running turns", the turn ends as a `RUN_ERROR` in history ("server shutting down"), and launchd starts the server again.
5. Reboot check: restart the mini and log in once (at the mini or over Screen Sharing). Without starting anything by hand, `curl -s https://<mini-name>.<tailnet>.ts.net/healthz` from another device answers `{"ok":true}`, and `tailscale serve status` on the mini still shows the proxy.
6. After any later `git pull`: `./deploy/launchd.sh restart`.

| Check | Result |
|---|---|
| `install` ran clean and `status` shows running | |
| `kill -9`: running again within about 10 s | |
| SIGTERM during a turn: the turn is logged as RUN_ERROR, server back up | |
| After a reboot and one login: healthz answers over ts.net | |
| `tailscale serve status` still shows the proxy after the reboot | |

## 5. iPhone test (Task 8)

The app updates itself to v4 on the next open (open it twice if the old one shows: the first open fetches the new files). Streaming is on by default.

- iPhone model:
- iOS version:
- Date:

### Ten turns

Five quick questions and five that make Claude read several files. After each one, read its numbers from history:

```bash
curl -s -H "$H" "localhost:8080/api/history?repo=ernie&n=10" | jq -r '.[] | select(.type=="RUN_FINISHED") | .result | [.ms.firstAudio, .ms.claudeFirstLine, .ms.claudeFirstText, .ms.firstAudioTTS, .ms.total, .segments, .spokenFallback] | @tsv'
```

| # | question (short) | firstAudio ms | claudeFirstLine | claudeFirstText | firstAudioTTS | total ms | segments | spokenFallback | how the voice sounded |
|---|---|---|---|---|---|---|---|---|---|
| 1 | | | | | | | | | |
| 2 | | | | | | | | | |
| 3 | | | | | | | | | |
| 4 | | | | | | | | | |
| 5 | | | | | | | | | |
| 6 | | | | | | | | | |
| 7 | | | | | | | | | |
| 8 | | | | | | | | | |
| 9 | | | | | | | | | |
| 10 | | | | | | | | | |

Target: on quick questions, first audio within about 1.5 s of Claude's first spoken sentence finishing. Long tool-using turns are bound by Claude's own time.

### Checks

| Check | Result |
|---|---|
| The spoken part starts before the full answer is on screen | |
| The screen shows the full answer; only the short spoken part is read out | |
| The gap between clips is not distracting | |
| A pre-tool line ("Let me check...") plays before the answer | |
| The status line shows the tool ("Reading main.go...") while Claude works | |
| Stop mid-answer stops the rest of that turn's audio; the text still finishes | |
| Lock the screen during a long stream turn and come back: the app reconnects (plays only clips not yet heard) or, if the turn ended meanwhile, shows the answer without playing it | |
| Switch to another app for a few seconds during a long stream turn and come back: the app opens a new stream each time (code review C1), clips not yet heard play once the missed events are in, and none plays twice | |
| Tap Play on a long older history row, then talk; when the reply's first clip is ready it stops the old clip and plays. Tapping Play on a history row while the reply is speaking stops the rest of the reply (code review C3) | |
| Silent switch on, then off: clips play both times | |
| Two quick turns in a row: "Still working on the last one", and the first turn's text and audio carry on | |
| New conversation: the divider shows, and the next answer does not remember earlier turns | |
| With Tailscale off: "Can't reach the mini (is Tailscale on?)" | |
| History Play on the stream turn plays the whole joined reply | |
| `?stream=0` (P17): open `https://<mini-name>.<tailnet>.ts.net/?stream=0` in Safari and do a turn there: it waits for the whole answer, as in Phase 2. Then open the home-screen icon: does it still stream? (iOS likely gives the home-screen app its own storage, and it always opens at `/`, so the switch may only reach Safari.) `?stream=1` in Safari turns it back on | |

## Quirks seen
