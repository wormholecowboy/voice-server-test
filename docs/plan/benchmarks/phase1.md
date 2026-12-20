# Phase 1 benchmarks: end-to-end turns on the Mac mini

**Status:** run on 2026-12-19 with `./scripts/phase1-timing.sh image-wormhole`. All checks pass except the voice check, which waits for Brian to listen.

- Machine: M1 Mac mini, 16 GB
- Date: 2026-12-19
- Claude Code version (`claude --version`): 2.1.323
- whisper.cpp version (`whisper-cli --version` or brew info): 1.9.6 (Homebrew `whisper.cpp`), model `ggml-small.en.bin`
- Repo asked about: `image-wormhole` (`~/things/myc/image-wormhole/main`)
- Server: `listen` set to `127.0.0.1:8090`, because 8080 is in use on this Mac.
- Memos: made with macOS `say`, sent as AAC.

## Stage timings (ms)

`loudness` is the ffmpeg volumedetect check that skips silent memos (review P6).

| turn | convert | loudness | stt | claude | tts | total |
|---|---|---|---|---|---|---|
| 1 | 77 | 79 | 18904 | 9362 | 6303 | 34728 |
| 2 | 46 | 64 | 1775 | 17302 | 4424 | 23614 |
| 3 | 50 | 55 | 1602 | 6808 | 5611 | 14128 |
| 4 | 55 | 50 | 1531 | 9032 | 5925 | 16596 |
| 5 | 50 | 66 | 1988 | 4517 | 4497 | 11121 |
| mean | 55 | 62 | 5160 | 9404 | 5352 | 20037 |

Turn 1 `stt` is a cold start: it was the first whisper run after the model download, so the 465 MB model was not in the file cache. Turns 2 to 5 give 1.5 to 2.0 s. The mean without turn 1 is 1724 ms.

Second run, 21:28 the same day. This run is about 2 times faster in every stage, so the first run was slowed by something on the Mac (cause not known):

| turn | convert | loudness | stt | claude | tts | total |
|---|---|---|---|---|---|---|
| 1 | 36 | 35 | 1160 | 11138 | 4506 | 16879 |
| 2 | 33 | 35 | 1027 | 13676 | 3353 | 18127 |
| 3 | 33 | 35 | 1129 | 4255 | 2767 | 8222 |
| 4 | 33 | 34 | 835 | 8695 | 2873 | 12473 |
| 5 | 33 | 35 | 982 | 5003 | 3269 | 9324 |
| mean | 33 | 34 | 1026 | 8553 | 3353 | 13005 |

Two questions name things from the voice-server repo (the JSONL event log, launchd in the README). In `image-wormhole`, Claude answered from that repo, so the replies are longer than usual. Turn 2 (`claude` 17.3 s) searched the repo.

## Checks

- [x] Follow-up questions 3 and 5 were understood (proves `--resume`). Turn 5 listed all four earlier questions.
- [x] Silence gave "I didn't catch that" (`note: "no speech"`).
- [x] Two turns at once on one repo: the second got 409 (one 200, one 409).
- [ ] Reply audio plays (`afplay`) and the voice is fine (else change `kokoro.voice`). Brian to listen: `afplay ~/.voice-server/audio/t_20261219T230416_1035.wav`

## Loudness threshold (`min_max_volume_db`, default -40)

`maxVolumeDb` is in each log line's `result`. Note what a quiet room, a whisper and normal speech give:

| recording | maxVolumeDb |
|---|---|
| quiet room | -91 (digital silence from `anullsrc`, not a real room) |
| whispering | not measured (needs a real mic) |
| normal speech | -1.7 to -2.7 (`say` memos, 9 turns) |

The real-room and whisper rows need recordings from the iPhone mic (Phase 2 Task 8).

## Peak memory

Sampled with `ps` RSS every 0.3 s during the whole script run, not with Activity Monitor.

| process | peak |
|---|---|
| whisper-cli | 836 MB |
| python (Kokoro) | 595 MB |
| voiceserver | 17 MB |

## Stream turns (`?stream=1`)

The same script run also gave the perf baseline's server table. It is in `perf-device.md` (Baseline, second table).

## What this means for Phase 3

- If `stt` is mostly model load, switch to `whisper-server` (Phase 3 Task 6). Warm `stt` is 0.8 to 1.2 s for a short memo in the second run (1.5 to 2.0 s in the slow first run). This run does not show how much of that is model load.
- If `tts` is large next to `claude`, speaking the first sentence early (P1) matters more. Plain `tts` (whole reply) is 4.4 to 6.3 s, which is 50 to 100 % of `claude` on short replies. In the stream turns, `firstAudioTTS` is 1.1 to 6.0 s.
