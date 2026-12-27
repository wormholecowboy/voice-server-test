# Security review of the whole app, 2026-12-20

Asked by Brian ("run a security review on the entire app as well"). Whole tree reviewed by hand: cmd/, internal/, web/, tts/, scripts/, deploy/, testdata and git history (the `security-review` skill could not run: this checkout has no `origin/HEAD`). **Status:** S1 and S2 fixed 2026-12-21 on Brian's "Yes to both" (not code reviewed yet). S3-S12 left for later, as he asked. S5, S6 and S8 fixed 2026-12-23 (Brian: plan approved): the data folder is set to 0700 at start-up and by the setup scripts, the plist sets Umask 077, `record-claude.sh` sets `umask 077`; `data_dir` refuses `/`, home and any folder above home, and start-up deletes only `upload-<digits>` and `<runId>.wav` in tmp/ and only `t_*.wav` reply audio; a refused login is cut to 128 bytes before the log and the dedupe map.

**Counts:** 0C/0H/2M 4L/6I. Locked decisions (acceptEdits, Tailscale login as the only auth, turn-based design) are not findings; weaknesses in how they are enforced are.

## Medium

| ID | Where | Path | Fix |
|---|---|---|---|
| S1 | `internal/server/server.go` Handler, `internal/server/web.go` (no Host check) | DNS rebinding: a web page open in a browser on the mini makes same-origin requests to `127.0.0.1:8090` under its own name, sets `Tailscale-User-Login` itself, then posts turns (Claude edits files) and reads history. Verified with a probe on the real handler (202 on POST /api/turn, 200 on /api/repos). Chrome's private-network block stops most of it; Safari and Firefox do not. | Host allowlist before the login check: `127.0.0.1:<port>`, `localhost:<port>`, `[::1]:<port>` and the mini's ts.net name (new `public_host` config, or any `*.ts.net`). Refuse others with 403/421. |
| S2 | `internal/server/web.go:96-98`, `cmd/voiceserver/main.go:136-138`, `config.example.json` | An empty `allowed_logins` turns the login check off (only a warning). `setup-mac.sh` copies the example with an empty list. Once Serve is on, anyone on the tailnet (other users, shared or tagged nodes) gets in. Verified by probe. | Fail closed: with an empty list, allow only requests with no `Tailscale-User-*` / `Tailscale-Funnel-Request` header (local desktop testing), refuse anything from Serve or Funnel, and log it. |

## Low

| ID | Where | Path | Fix |
|---|---|---|---|
| S3 | `internal/server/web.go:105` | Any local process or other macOS account can call `127.0.0.1:8090` with Brian's login header. Inferred. | Have Serve proxy to a 0600 unix socket if Tailscale supports it; otherwise document that the mini is single-user. |
| S4 | `internal/agent/claude.go:107-122` | Prompt injection from repo content can make Claude edit `.claude/settings*.json`, `.git/hooks/*`, `CLAUDE.md`, or the voiceserver checkout itself if it is a configured repo. Inferred. | Server always adds deny rules for `.claude/**` and `.git/**` edits; config refuses a repo that contains the server's own folder. |
| S5 | `scripts/setup-mac.sh:47`, `deploy/launchd.sh:41`, the plist, `scripts/record-claude.sh`, `Prepare` | The data dir is 0755 and `voiceserver.log`, `config.json` and `streams/*.jsonl` are 0644, so other local accounts can read them. Inferred. | `mkdir -m 700`, `os.Chmod(dataDir, 0o700)` in Prepare, `Umask` 077 in the plist, `umask 077` in record-claude.sh. |
| S6 | `internal/server/server.go:107-110`, `internal/config/config.go:160-168` | Start-up empties `<data_dir>/tmp` and cleans old `audio/*.wav`; a `data_dir` of `/` or `~` would delete `/tmp/*` or `~/tmp/*`. Verified by reading. | Refuse `/` and the home folder as data_dir; delete only names the server makes. |

## Info

- **S7:** the turn log is read whole on every turn and history load, and no log is rotated (plan Task 13 covers the read).
- **S8:** the refused-login log key has no length cap (a local process can write ~100 MB). Cut it to 128 bytes.
- **S9:** ffmpeg picks its demuxer from the upload's content; no file-read path found with ffmpeg 6.1.1. Defence in depth: `-protocol_whitelist file` and a `-format_whitelist`.
- **S10:** error replies and RUN_ERROR history include tool stderr and local paths (allowed users only).
- **S11:** no per-login ownership of repos, history or audio; fine for one user.
- **S12:** no limit on concurrent uploads or SSE connections (allowed users only).

## Checked and sound

XSS (only `textContent`), service worker scope (shell GETs only), no CORS headers, the cross-site guard, path checks on audio names, run ids and repo ids, prompt on stdin (no argument injection), upload size limits, loopback-only listen, the sidecar protocol, and no secrets in the tree or git history.
