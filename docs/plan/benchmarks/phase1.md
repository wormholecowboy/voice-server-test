# Phase 1 benchmarks: end-to-end turns on the Mac mini

**Status:** not run yet. Fill this in from `./scripts/phase1-timing.sh` (Phase 1 Task 12).

- Machine: M1 Mac mini, 16 GB
- Date:
- Claude Code version (`claude --version`):
- whisper.cpp version (`whisper-cli --version` or brew info):
- Repo asked about:

## Stage timings (ms)

`loudness` is the ffmpeg volumedetect check that skips silent memos (review P6).

| turn | convert | loudness | stt | claude | tts | total |
|---|---|---|---|---|---|---|
| 1 | | | | | | |
| 2 | | | | | | |
| 3 | | | | | | |
| 4 | | | | | | |
| 5 | | | | | | |
| mean | | | | | | |

## Checks

- [ ] Follow-up questions 3 and 5 were understood (proves `--resume`)
- [ ] Silence gave "I didn't catch that"
- [ ] Two turns at once on one repo: the second got 409
- [ ] Reply audio plays (`afplay`) and the voice is fine (else change `kokoro.voice`)

## Loudness threshold (`min_max_volume_db`, default -40)

`maxVolumeDb` is in each log line's `result`. Note what a quiet room, a whisper and normal speech give:

| recording | maxVolumeDb |
|---|---|
| quiet room | |
| whispering | |
| normal speech | |

## Peak memory (Activity Monitor)

| process | peak |
|---|---|
| whisper-cli | |
| python (Kokoro) | |
| voiceserver | |

## What this means for Phase 3

- If `stt` is mostly model load, switch to `whisper-server` (Phase 3 Task 6).
- If `tts` is large next to `claude`, speaking the first sentence early (P1) matters more.
