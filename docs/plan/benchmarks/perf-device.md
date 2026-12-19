# Performance: Mac mini and iPhone steps and results

**Status:** not run yet. Plan: `../impl/perf-impl.md`.

## Setup

- App opened with `?timing=1` (Task 1). Marks are ms from `press` on the phone.
- Server fields from the history line: `curl -s -H "$H" "localhost:8080/api/history?repo=<repo>&n=5" | jq -r '.[] | select(.type=="RUN_FINISHED") | .result.ms'`
- Network path: `tailscale ping <iphone-name>` (direct or DERP, ms):

## Turns

1. Short question ("What does main.go do?")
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

| # | convert | loudness | stt | claudeFirstLine | claudeFirstText | claudeFirstSpoken | firstAudioTTS | firstAudio | total |
|---|---|---|---|---|---|---|---|---|---|
| 1 | | | | | | | | | |
| 2 | | | | | | | | | |
| 3 | | | | | | | | | |
| 4 | | | | | | | | | |
| 5 | | | | | | | | | |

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
