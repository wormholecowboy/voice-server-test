# Voice to Repos

Talk to your repos by voice from an iPhone. A home-screen web app records a question; a Go server on an M1 Mac mini turns it into text (ffmpeg and whisper.cpp small.en), runs Claude Code in the picked repo (`claude -p --resume`, one conversation per repo), and speaks the answer with Kokoro. Each spoken sentence plays as soon as it is ready, while Claude keeps working. Every turn is one line of JSONL in `~/.voice-server/logs/`, which is also the app's history.

The plan and its decisions are in `docs/plan/` (start with `docs/plan/main.md`).

## Set up the Mac mini

1. Install Claude Code and log in once (`claude`, then `/login`).
2. From this checkout:
   ```bash
   ./scripts/setup-mac.sh
   ```
   It installs go, ffmpeg, whisper-cpp, uv and jq with Homebrew, downloads the models (about 820 MB) to `~/models/`, sets up the Kokoro sidecar in `tts/`, and writes `~/.voice-server/config.json` with the tool paths it found. It never overwrites an existing config.
3. Edit `repos` in `~/.voice-server/config.json` to the real checkout paths.
4. Check everything:
   ```bash
   go build -o voiceserver ./cmd/voiceserver
   ./voiceserver doctor          # every line PASS (a WARN says what to look at)
   ./voiceserver doctor -live    # also makes one small real claude call
   ```
5. Energy settings: in System Settings, prevent automatic sleeping when the display is off, and start up automatically after a power failure. The mini must not sleep.

## Config

`~/.voice-server/config.json` (see `config.example.json`):

| field | what it is |
|---|---|
| `listen` | where the server listens, `127.0.0.1:8080`. Keep it on 127.0.0.1: Tailscale Serve is the only way in |
| `data_dir` | logs, reply audio and temp files, `~/.voice-server`. Give it a folder of its own: start-up sets it to 0700 and deletes the server's old temp files and reply audio in it, so `/`, the home folder and any folder above home are refused |
| `repos` | `id` (shown in the app) and `path`; optional `permission_mode` and `allowed_tools` per repo |
| `tools` | absolute paths to `ffmpeg`, `whisper` (whisper-cli), `claude` and `uv`. launchd does not read your shell profile, so a bare name like `claude` may not be found; `doctor` warns about it. `which claude` gives the path (often `~/.local/bin/claude`) |
| `whisper_model` | the ggml small.en model |
| `kokoro` | `model`, `voices`, `voice` (`af_heart`) and `speed` |
| `claude` | `timeout_seconds` per turn, the default `permission_mode` (`acceptEdits` lets Claude edit files in the repo) and `allowed_tools` |
| `max_upload_mb`, `min_max_volume_db` | upload size limit, and the loudness below which a memo counts as silent |
| `allowed_logins` | Tailscale logins allowed to use the server. Empty means only this machine: a request gets in only when its Host is a loopback address (127.0.0.0/8, `::1`, or IPv4-mapped `::ffff:127.x.x.x`) or localhost and it has no `X-Forwarded-*`, `Forwarded` or `Tailscale-*` header, so everything through Tailscale Serve (HTTP mode) or Funnel is refused. The TCP modes are open whatever this list holds, so never use them |

Permission modes per repo: a repo's own `permission_mode` overrides the `claude` one for that repo only. `""` passes no `--permission-mode`, so Claude cannot edit files without asking (and over voice it cannot ask); `"plan"` keeps it to planning.

Once `allowed_logins` is set, local scripts need your login too: `LOGIN=you@example.com ./scripts/phase1-timing.sh`.

The server answers only requests whose `Host` (and `X-Forwarded-Host`, when set) is one host: a loopback address (127.0.0.0/8, `[::1]`, or IPv4-mapped `[::ffff:127.x.x.x]`), `localhost`, or a DNS name under `ts.net` (letters, digits and `-`), with an optional port 1-65535; anything else gets 403 `unknown host`. This stops a web page from reaching the server through DNS rebinding. Open it as `http://127.0.0.1:<port>`, with the port in `listen` (8080 by default), not under another name.

## Tailscale Serve

Step by step in `docs/plan/benchmarks/phase2-device.md` (Task 7). In short: turn on MagicDNS and HTTPS Certificates in the Tailscale admin console, put your login in `allowed_logins`, then

```bash
tailscale serve --bg http://127.0.0.1:8080
# Use this HTTP mode only. --tcp and --tls-terminated-tcp add no login
# header, so the login check cannot tell who is asking (security review S2).
tailscale serve status        # shows https://<mini-name>.<tailnet>.ts.net
```

Use `serve`, never `funnel`. The setting survives a reboot.

## Run it with launchd

```bash
./deploy/launchd.sh install     # build, run doctor, write ~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist, load it
./deploy/launchd.sh restart     # after a git pull: build and restart with the new binary
./deploy/launchd.sh status
./deploy/launchd.sh uninstall
```

It runs as you, in your login session, so Claude's login is available. launchd starts it again if it crashes (at most every 10 s). On stop it gives running turns up to 75 s to end and be logged. The template is `deploy/com.wormholecowboy.voiceserver.plist`.

By hand, the install is:

```bash
go build -o voiceserver ./cmd/voiceserver
sed -e "s|__HOME__|$HOME|g" -e "s|__CHECKOUT__|$PWD|g" deploy/com.wormholecowboy.voiceserver.plist \
  > ~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist
plutil -lint ~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist
launchctl bootout gui/$(id -u)/com.wormholecowboy.voiceserver 2>/dev/null   # only when reinstalling
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.wormholecowboy.voiceserver.plist
```

## Logs

```bash
tail -f ~/.voice-server/voiceserver.log
```

It grows by a few lines per turn and is never rotated. If it ever matters, empty it with `: > ~/.voice-server/voiceserver.log`. Each repo's turns are in `~/.voice-server/logs/<repo>.jsonl`. Reply audio older than 14 days is deleted at startup and once a day.

## On the iPhone

1. Turn Tailscale on, open `https://<mini-name>.<tailnet>.ts.net` in Safari, then Share, Add to Home Screen. Open it from the icon.
2. Pick a repo, hold the button, speak, let go. The spoken part plays while Claude works; the full answer shows as text. Stop (or a new press) stops the audio.
3. **New conversation** starts a fresh Claude session for that repo. The history keeps the old turns above a divider.
4. History rows have a Play button for the whole reply.

To see how long each step of a turn takes, open the address with `?timing=1` (and `?timing=0` to turn it off). The app then shows one line under each answer (mic, upload, transcript, first text, first sound, in ms on the phone) and keeps the last 20 turns' marks in browser storage under `timings`. As with `?stream`, the home-screen app may keep its own storage, so the switch may only reach Safari. Each history line's `result.ms` also holds the server's side, and stream turns add `claudeFirstLine`, `claudeFirstText`, `claudeFirstSpoken` and `firstAudioTTS`.

If streaming misbehaves on the phone, open the address with `?stream=0` at the end: the app then waits for whole answers, as in Phase 2, until it is opened once with `?stream=1`. The setting is kept per browser storage, and the home-screen app may have its own (Phase 3 device steps check this), so this may only switch the app in Safari.

## After a reboot

FileVault stays on and there is no automatic login, so after a reboot log in once at the mini (or over Screen Sharing). The server starts then, by itself. Set the Tailscale app to open at login.

## Tests

Everything is tested with fake tools in `testdata/bin`, so no Mac, claude, whisper or Kokoro is needed:

```bash
go vet ./... && go test -race ./...
node tools/webtest/run.mjs            # the app's flows against a fake page
./voiceserver serve -config testdata/config.fake.json   # fake tools on port 8089
```

## Integration tests

These build `cmd/voiceserver` and run the real binary as its own process on the fake tools, with a temp config based on `testdata/config.fake.json`, temp git repos, port 0 (the server picks a free port and the test reads it from the log) and a temp data dir, so nothing is written to `testdata/`. They are behind the `integration` build tag, so plain `go test ./...` skips them:

```bash
go test -tags integration -count=1 ./internal/integration/        # all of them, about 45 s
go test -race -tags integration -count=1 ./internal/integration/  # the server binary is built with -race too
```

- `TestServerScripted`: every route over real HTTP (info, repos, a plain turn with audio and with text, a stream turn read frame by frame, resume with `Last-Event-ID` and `?after=`, 204 after the end, the WAV files, history, 409, new session, cross-site and curl requests). `TestLoginCheck` checks the routes with `allowed_logins` set, `TestSigintDuringTurn` stops the server during two turns, and `TestRealFFmpeg` runs audio turns through a real `ffmpeg` if one is on `PATH`.
- `TestCrashRestart`: kills the server with SIGKILL in the middle of a spoken reply, starts it again on the same data dir and checks the cleanup, history (also with a cut last log line), the repo lock and the resumed session. `TestTermRestart` is the same with SIGTERM.
- `TestTwoBlockTurns` and `TestScreenTurns`: replies with a voice block and a screen block, in both modes. The voice says only its own block, and the screen is in the log line, in the last stream event and in the plain answer, also after a restart. A reply with no screen block, a failed turn and a silent memo are checked too.
- `TestScreenAudio`: what Replay will play, read from the wav files, because the Kokoro fake can write the text of a clip as its samples. `TestScreensQuery`: `GET /api/history?screens=1` in a log full of other lines.
- `TestGolden`: records what the server sends for one plain and two stream turns and compares it with `tools/webtest/golden/`, after fixing runIds, timestamps and ms timings and dropping keep-alive pings. `node tools/webtest/run.mjs` feeds those files into the app (those of the second stream turn from two-channels Task 11 on), so a format change on either side fails a test.
- `TestPromptProbe`: runs `scripts/prompt-probe.sh` on a fake Claude (`testdata/bin/claude-probe`) and checks its verdict for each way in which the gate can fail. Real Claude is tested only by a run of that script (`docs/plan/benchmarks/two-channels-device.md`).

After a format change you meant to make, refresh the golden files, check the diff, and run the app's flows on them:

```bash
go test -tags integration -count=1 ./internal/integration/ -run TestGolden -update
node tools/webtest/run.mjs
```
