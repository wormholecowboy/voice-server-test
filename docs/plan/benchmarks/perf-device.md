# Performance: Mac mini and iPhone steps and results

**Status:** Baseline server table done (2026-12-19). The phone table and the later tasks are not run yet. Plan: `../impl/perf-impl.md`.

## Setup

- App opened with `?timing=1` (Task 1). Marks are ms from `press` on the phone. The line under each answer shows mic, upload, transcript, first text and first sound; all marks of the last 20 turns are in Web Inspector > Storage > Local Storage > `timings` (Mac Safari > Develop > your iPhone). iOS may give the home-screen app its own storage, so `?timing=1` may only switch on the app in Safari: do the baseline in Safari if the home-screen app shows no line.
- Server side in one go: `./scripts/phase1-timing.sh <repo>` now ends with a stream-turn table of five turns of the same kinds (short, short, follow-up, reads a file, silence; turns 2 and 3 repeat its Phase 1 questions) and the same columns as the second Baseline table below: paste it in as it is.
- The line does not show every span in the first table. For release→recStop, firstText→firstAudioEvent and firstAudioEvent→firstPlay, subtract the stored marks (each is ms after `press`) in that turn's `timings` entry. A turn with an `outcome` other than `finished` (error, refused, timeout) has no `done` mark and draws no line. An entry with no `outcome` is a turn still running, or cut off when the app closed.
- Server fields from the history line: `curl -s -H "$H" "localhost:8080/api/history?repo=<repo>&n=5" | jq -r '.[] | select(.type=="RUN_FINISHED") | .result.ms'`
- Network path: `tailscale ping <iphone-name>` (direct or DERP, ms):

## Turns

1. Short question ("What is the main entry point of this repo?")
2. Short question
3. Short follow-up
4. A question that reads a file
5. Silence (hold 2 s, say nothing)

## Baseline (before Stage B)

| # | micLive | release→recStop | recStop→uploaded | uploaded→transcript | transcript→firstText | firstText→firstAudioEvent | firstAudioEvent→firstPlay | release→firstPlay |
|---|---|---|---|---|---|---|---|---|
| 1 | | | | | | | | |
| 2 | | | | | | | | |
| 3 | | | | | | | | |
| 4 | | | | | | | | |
| 5 | | | | | | | | |

Server side, 2026-12-19 21:28, `./scripts/phase1-timing.sh image-wormhole` (`say` memos, repo `image-wormhole`). Turn 4 asked about a README section that this repo does not have, so Claude searched for it. This is the baseline to compare against.

| # | convert | loudness | stt | claudeFirstLine | claudeFirstText | claudeFirstSpoken | firstAudioTTS | firstAudio | total |
|---|---|---|---|---|---|---|---|---|---|
| 1 | 33 | 35 | 970 | 435 | 2848 | 3153 | 533 | 4727 | 15884 |
| 2 | 34 | 35 | 823 | 442 | 2754 | 3154 | 1855 | 5903 | 6742 |
| 3 | 33 | 35 | 924 | 437 | 2420 | 2859 | 2694 | 6548 | 6549 |
| 4 | 33 | 35 | 868 | 434 | 2654 | 2960 | 527 | 4426 | 20011 |
| 5 | 34 | 35 |  |  |  |  | 541 | 611 | 611 |

First clip of each turn (Kokoro log): 30, 115, 171 and 33 characters. The two long first sentences (turns 2 and 3) are why `firstAudioTTS` is 1.9 and 2.7 s there and about 0.5 s in turns 1 and 4.

An earlier run the same day (18:03, just after setup) was about 2 times slower in every stage. Each stage took longer: `stt` 1.6 to 2.2 s, `claudeFirstLine` 0.7 to 1.1 s, and Kokoro 0.5 s for each second of audio against 0.24 s. Its `firstAudio` was 9.0 to 23.2 s. The cause is not known. Do not use it as the baseline. Its table is in `phase1.md` (stage timings).

App open (tap on icon → "Hold to talk"): mini reachable ___ ms, Tailscale off ___ ms.

## Task 4: mic settings (mic kept open, `?keepmic=1`)

| setting | reply loud on loudspeaker? | transcript quality (5 phrases) | maxVolumeDb (quiet phrase) |
|---|---|---|---|
| `ec=1` (today) | | | |
| `ec=0` | | | |
| `ec=0&session=1` | | | |

## Task 5: warm mic (`?warmmic=1`)

| check | result |
|---|---|
| micLive - press (mean of 5) | |
| 10 turns in a row, any quiet playback? | |
| history Play from idle, loud? | |
| mic indicator while idle acceptable? | |

## Task 6: tail after release (phrases ending in a file name)

| phrase | no tail | 200 ms tail |
|---|---|---|

## Task 8: whisper variants (`scripts/stt-bench.sh`, 10 memos)

| model | beam | mean ms | transcripts wrong |
|---|---|---|---|

## Task 10 and 11: Claude and Kokoro options

| option | claudeFirstText / firstAudioTTS (mean of 3) | how it sounded / answer quality |
|---|---|---|

## Task 16: clip gaps (speaker recorded on the Mac)

| | gap 1 | gap 2 | gap 3 |
|---|---|---|---|
| before | | | |
| after | | | |

## After (all chosen settings)

Repeat the two Baseline tables here.

## Task 11: first-clip cut (desktop, 2026-12-20)

Built: a first spoken sentence over 80 bytes of raw text (Markdown included; an en or em dash or a curly quote is 3 bytes) is cut at its first clause break (`, ; : – — -`) at least 25 bytes in, if at least 15 bytes follow. A cut at a dash keeps the dash as a pause (no full stop is added). The first part is clip 0, the rest is clip 1 on its own, later sentences batch from clip 2. A long opener with no such break is not cut.

Check on the mini (no phone needed):
1. Rebuild and restart voiceserver from the fm3snv worktree.
2. Run `./scripts/phase1-timing.sh image-wormhole` and compare its stream table with the baseline above: `firstAudioTTS` and `firstAudio` on turns with a long first sentence (baseline turns 2 and 3: 1855 and 2694 ms for Kokoro).
3. The Kokoro log line (`chars -> s audio in s`) shows the first clip's length in characters of the cleaned text: a cut opener's first clip is the part up to its first break, so it is shorter than the whole opener.
4. Optional, in Chrome at `http://127.0.0.1:8090/?timing=1`: the line under each answer shows `first sound` (release to first clip playing).

| turn | first clip chars | firstAudioTTS | firstAudio | cut? |
|---|---|---|---|---|
| | | | | |
