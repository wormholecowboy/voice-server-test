## goals
- [vision] Talk to my repos by voice from the iPhone. The M1 Mac mini (16 GB) does the speech work. Claude does the thinking inside the chosen repo.
- [mvp] Implementation plan has 3 phases: 1 server pipeline (curl), 2 iPhone PWA + Tailscale Serve, 3 spoken block + streaming (SSE) + launchd. Phase 1 built 2026-12-12 and tested with fake tools; its real run (setup, timing) waits on the mini.

## arch
- [arch] One Go binary plus a few CLI tools. JSONL instead of a database. Keep dependencies minimal.
- [arch] No local LLM. Claude does all the thinking (decided 2026-12-05).
- [arch] No LiveKit or WebRTC. Turn-based: record, transcribe, send to Claude, speak the reply. No talking over it mid-answer (decided 2026-12-05).
- [pwa] Client is a PWA, not an iOS Shortcut (decided 2026-12-08). Push-to-talk, repo picker, scrolling history. The Go server serves it.
- [pwa] MediaRecorder on Safari gives MP4/AAC. The app must stay open while recording; iOS does not let a PWA record in the background.
- [net] Only logins in `allowed_logins` get in, checked on the `Tailscale-User-Login` header (decided 2026-12-11, review P4).
- [net] Tailscale Serve gives the mini HTTPS with a real certificate. The mic needs HTTPS. The mini stays off the public internet.
- [stt] Server runs ffmpeg to make 16 kHz mono wav, then whisper.cpp transcribes it.
- [stt] Use whisper.cpp small.en, not base.en. It gets code terms and file names right more often (decided 2026-12-11).
- [claude] Claude may edit files in the picked repo: `--permission-mode acceptEdits` by default, set per repo in config (decided 2026-12-11). Other shell commands stay denied.
- [claude] `claude -p "<text>" --resume <session>` runs in the picked repo's folder. One session per repo, so the conversation carries over.
- [tts] Kokoro makes reply audio. Server returns text and an audio URL together; the PWA shows and plays both.
- [tts] Use Kokoro, not Piper, for a more natural voice (decided 2026-12-11). It needs Python or ONNX Runtime alongside the Go binary.
- [tts] Phase 3 changes step 6: with `?stream=1` replies stream over SSE as audio segments; plain POST keeps text + audio URL together.
- [tts] Speak each <spoken> sentence as soon as it arrives, including short lines before tool calls as progress cues (decided 2026-12-11, review P1).
- [pwa] Close the mic after each recording, so iOS plays replies on the loudspeaker, not quietly on the earpiece (decided 2026-12-11, review P2).
- [tts] Claude shortens long answers into natural spoken text before TTS. Start TTS on the first sentence while the rest streams.
- [log] Stream and JSONL log use AG-UI event shapes (RUN_*, TEXT_MESSAGE_*, TOOL_CALL_*, CUSTOM voice.*), camelCase, no AG-UI SDK (decided 2026-12-11). threadId = repo id, runId = turn id.
- [claude] "New conversation" button per repo writes a `voice.sessionReset` log line; the next turn starts a fresh session (decided 2026-12-11, review P5).
- [stt] ffmpeg loudness check before whisper skips near-silent memos (decided 2026-12-11, review P6).
- [claude] On timeout, claude gets SIGINT and 10 s to stop cleanly (review P7). Server shutdown does the same and logs RUN_ERROR (code review C3).
- [claude] The prompt goes to `claude -p` on stdin, never as an argument, so speech starting with "-" is safe (code review C1, 2026-12-12).
- [arch] POST /api/turn stays synchronous by default; streaming is `?stream=1` (decided 2026-12-11, review P9).
- [perf] Keep FileVault, no auto-login: after a reboot Brian logs in once and launchd starts the server (decided 2026-12-11, review P3).
- [log] One JSONL line per turn per repo. The log also feeds the history view.
- [perf] Run STT and TTS natively, not in Docker. This keeps it to about 3 GB on the mini (perf research 2026-12-04).

## reference
- [arch] Code map: cmd/voiceserver (serve, doctor); internal/{config,run,stage,audio,stt,agent,turnlog,tts,server,doctor,agui}; tts/kokoro_server.py sidecar; testdata/bin fake tools (env vars FAKE_* pick behaviour).
- [perf] Mac mini setup → scripts/setup-mac.sh; timing run → scripts/phase1-timing.sh; results go in docs/plan/benchmarks/phase1.md.
- [plan] Voice-to-repos plan → docs/plan/main.md
- [plan] Implementation plans → docs/plan/impl/phase1-impl.md, phase2-impl.md, phase3-impl.md
- [plan] Phase 2 plan review (P10-P14 resolved, all suggested options) → docs/plan/reviews/phase2-review.md
- [pwa] iPhone app (PWA) lives in web/, embedded in the binary; Mac mini + iPhone steps and results → docs/plan/benchmarks/phase2-device.md
- [perf] Performance plan (F1-F12 from the 2026-12-19 review, Tasks 1-17, stages A-F) → docs/plan/impl/perf-impl.md; device steps and tables → docs/plan/benchmarks/perf-device.md; plan review (R1-R32, J1-J6) → docs/plan/reviews/perf-plan-review.md
- [perf] Timing marks: app ?timing=1 (localStorage `timing`=on, last 20 in `timings`, line in #timing); server ms adds claudeFirstLine/Text/Spoken (stream only, from the spawn that gave the result, first `type: system` line; also in RUN_ERROR metadata.ms, Brian Dec 19) and firstAudioTTS (Kokoro work after holding the sidecar, via TimedSpeaker); agui.MS stores at least 1 ms.
- [plan] Phase 1 code review (C1-C5, all fixed 2026-12-12) → docs/plan/reviews/phase1-code-review.md
- [plan] Impl plan review (2 rounds, P1-P9 all resolved 2026-12-11) → docs/plan/reviews/impl-review.md
- [log] AG-UI spec → https://docs.ag-ui.com/sdk/js/core/events
- [plan] Source copy: Claude Doc "Voice to repos: plan so far" (2026-12-11).
