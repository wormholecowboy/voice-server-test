# Phase 2: Mac mini and iPhone steps, and device results

**Status:** not run yet. Tasks 1 to 6 and the code for Task 7 are built. The steps below are Phase 2 Task 7 (Tailscale Serve on the mini) and Task 8 (the iPhone test). They assume Phase 1 is set up on the mini (`scripts/setup-mac.sh`, `voiceserver doctor` passing).

## Before the phone: try it on the Mac (optional, 2 minutes)

```bash
cd ~/path/to/voice-server-test && git pull
go build -o voiceserver ./cmd/voiceserver
./voiceserver serve -config testdata/config.fake.json    # fake tools, port 8089
```

Open http://localhost:8089 in Safari or Chrome on the Mac, allow the mic, hold the button, speak, let go. You should see "Sending…", then "Thinking…", then a canned reply ("Fake reply about the repo"). The fake audio file will not play, so "(audio failed)" next to the reply is expected. Check the browser console (Develop -> Show JavaScript Console) for red errors. Stop with Ctrl-C.

## Task 7: Tailscale Serve on the mini

1. In the Tailscale admin console (DNS page), turn on **MagicDNS** and **HTTPS Certificates**. One time only.
2. Find your Tailscale login: the email or name shown at the top of the Tailscale menu on the Mac, or on the Users page of the admin console.
3. Add it to `~/.voice-server/config.json`:
   ```json
   "allowed_logins": ["you@example.com"]
   ```
4. Rebuild and restart the server, then check:
   ```bash
   go build -o voiceserver ./cmd/voiceserver
   ./voiceserver doctor          # expect "PASS  allowed logins: 1 login(s)"
   ./voiceserver serve           # leave running (launchd comes in Phase 3)
   ```
   If `allowed_logins` is empty, `doctor` prints a WARN and `serve` logs a warning: then only the mini itself can use the server, and every request through Tailscale Serve gets 403 `not allowed: allowed_logins is empty on the server`.
5. In another terminal:
   ```bash
   tailscale serve --bg http://127.0.0.1:8080     # the port in config "listen"; HTTP mode only, never --tcp or --tls-terminated-tcp
   tailscale serve status                          # shows https://<mini-name>.<tailnet>.ts.net
   curl -s https://<mini-name>.<tailnet>.ts.net/healthz   # {"ok":true}; the first call can take a few seconds
   ```
   Use `serve`, never `funnel` (funnel puts it on the public internet). If `tailscale` is not found, turn on the CLI in the Tailscale app's settings, or use `/Applications/Tailscale.app/Contents/MacOS/Tailscale`.
6. Check that the login check works, from another device signed in as you (a laptop, not the mini):
   ```bash
   curl -s -o /dev/null -w '%{http_code}\n' -H 'Tailscale-User-Login: someone@else' https://<mini-name>.<tailnet>.ts.net/api/repos
   ```
   Expect **200**: Serve replaced the made-up header with your login. **403** means a client's header got through; stop and tell Claude.
   If a request you expect to pass gets 403, the server log shows the refused login once (`refused login ...`), which tells you the exact spelling to put in `allowed_logins`.
7. Local scripts now need your login: `LOGIN=you@example.com ./scripts/phase1-timing.sh`.
8. Check that the app's own requests get through Serve: open `https://<mini-name>.<tailnet>.ts.net` in a browser on the laptop and press **New conversation**. Expect "New conversation started". If it shows an error and the server log shows a 403 with "cross-site request refused", Serve passed a different host than the page's own; tell Claude. The server refuses a POST whose `Origin` does not match the host, so other web pages cannot start turns (review C1).

## Task 8: iPhone test

1. With Tailscale on, open `https://<mini-name>.<tailnet>.ts.net` in Safari, then Share -> Add to Home Screen, and open it from the icon.
2. Go through the checklist and fill in the results below.

- iPhone model:
- iOS version (the screen wake lock needs 18.4 or later in a home-screen app):
- Date:

| Check | Result |
|---|---|
| Opens full screen from the home-screen icon (no Safari bar) | |
| First hold asks for the mic. Does it ask again on each recording? On each launch? | |
| Time from press to the button turning red (speech before that is lost) | |
| Hold, speak, release: transcript appears and is right | |
| Reply plays with the silent switch on, and with it off | |
| Reply comes from the loudspeaker at normal volume, not quietly from the earpiece | |
| Stop button stops the audio | |
| Picking another repo shows that repo's history | |
| Two quick turns in a row: the second shows "Still working on the last one" | |
| New conversation: the divider shows, and the next answer does not remember earlier turns | |
| A turn over a minute (ask Claude to read several files) still comes back | |
| Lock the screen with the side button during a long turn: on return the app shows "Waiting for the answer" and then the answer | |
| Status goes from "Sending…" to "Thinking…" once the upload is in | |
| During a turn longer than Auto-Lock, the screen stays on; once idle it dims as usual | |
| Switch to another app during a long turn and come back: the screen stays on again | |
| Switching apps while recording stops it with "Recording stops if the app is closed" | |
| With Tailscale off on the phone: "Can't reach the mini (is Tailscale on?)" | |
| With the mini asleep or `voiceserver` stopped: the app opens within a few seconds and says it can't reach the mini | |

## Time from release to first sound (5 turns)

| turn | seconds |
|---|---|
| 1 | |
| 2 | |
| 3 | |
| 4 | |
| 5 | |

## Quirks seen
