## goals
- [vision] Talk to my repos by voice from the iPhone. The M1 Mac mini (16 GB) does the speech work. Claude does the thinking inside the chosen repo.
- [mvp] Implementation plan has 3 phases: 1 server pipeline (curl), 2 iPhone PWA + Tailscale Serve, 3 spoken block + streaming (SSE) + launchd. Phase 1 built 2026-12-12; its real run on the mini (setup, doctor -live, timing) done 2026-12-19.

## learnings
- [perf] On the mini, `listen` is `127.0.0.1:8090`, because Brian uses 8080. Tailscale Serve must point at 8090.
- [perf] Bare repo layout. On the laptop, the code is in the `main` worktree (fast-forwarded to fm3snv 2026-12-23). The mini may use a `fm3snv` worktree (not checked).
- [tts] Kokoro on an idle M1: about 0.24 s per second of audio. The first call after start costs about 0.6 s more. A short sentence takes about 0.5 s.
- [stt] Warm whisper small.en: 0.8-1.2 s for a short memo.
- [perf] Peak RSS in a timing run: whisper-cli 836 MB, Kokoro 595 MB, voiceserver 17 MB.
- [claude] Real claude 2.1.323 still prints a `result` line after SIGINT, with `is_error` and subtype `error_during_execution`. The parser counts it as a failed turn.
- [claude] The usage in a `result` line adds up all requests of a turn. For the cache numbers of one request, read the usage of each `assistant` line in stream-json (real Claude 2.1.352 gives them).

## gotchas
- [pwa] A history load that fails after a repo change leaves the rows of the other repo on the screen (web/app.js, loadHistory). So the server must not answer 500 for an unreadable log before Task 11 clears the list first.
- [test] `go test -tags integration` without `-count=1` can give a cached "ok" after a server change, because the test builds the binary itself.
- [pwa] web/app.js follows only the newest send (`pending`). An earlier turn in another repo gets no catch-up, timeout or resume. Two-channels Task 11 part 1 fixes this (plan review W1, X1).
- [claude] Claude Code records the system prompt on a conversation's first request. `--resume` reuses it and ignores a new `--append-system-prompt` until a compact or a new conversation. `--system-prompt-snapshot off` (2.1.257+) makes the new text count, but a changed prompt reads the whole conversation again without the cache. Source: CLI reference and `claude --help` 2.1.358. Tested with real Claude 2.1.352 on the laptop, 2026-12-27 (Gate 0): with `off`, the new text counts on a resume, and the same text keeps the whole cache after a file edit, a commit and a tool turn. Not tested with the version on the mini.
- [claude] Never speak a whole message on a text mismatch alone: its copy can differ by one space, and the voice then says the answer twice. stream.go replaces a cut text only when the API message id is another one.
- [claude] A lost conversation gives exit 1 and "No conversation found with session ID: <id>" on stderr (real Claude Code 2.1.358). Only that text, with our id, runs a turn again without --resume. A looser match can make an edit twice.
- [pwa] Chrome keeps its own mic choice; it can differ from the macOS default. A virtual input (BlackHole) sends pure zeros: the server logs maxVolumeDb -91 and "no speech". Check with a getUserMedia snippet in the tab console (track label).
- [pwa] A Continuity iPhone mic made getUserMedia take 4-5 s on the laptop and pinged the phone. Words before "Recording" shows are lost.
- [test] Claude-in-Chrome tabs could not open the mic: getUserMedia never resolved there, even with permission granted. Test mic code in the user's own tab.
- [test] A test that runs a script which can find `claude` must put the fake first on PATH and clear CLAUDE and CONFIG, or `go test` can start real Claude turns. runProbe in internal/integration/probe_test.go does this.
- [test] macOS has no `timeout` command; a loop that uses it reports every mutation as "not caught".
- [test] curl is blocked for Claude. Send API calls from Chrome: open 127.0.0.1:8090 and call fetch() in the page (Brian chose this 2026-12-19). Project scripts that call curl inside still run.
- [perf] The first timing run after setup was 2 times slower in every stage. Repeat a run before you trust the numbers.
- [claude] On a resumed session, Claude can answer from memory and use no tool. Call POST /api/repos/{id}/new-session first to force a tool call.

- [test] TestDirAndStdin (internal/run) fails on the laptop: `pwd` gives /var/..., the test wants /private/var/.... Not a server bug.
- [review] The security-review skill fails here (no origin/HEAD). Apply its checklist to `git diff` by hand.

## arch
- [claude] Replies keep the <spoken>/<screen> tags, and the server puts a hard stop on the voice (plan D2, internal/speech/voice.go). Compared with JSON and 4 other designs on 2026-12-28; JSON is the backup (Brian 2026-12-29). The answer of a stream turn is all the text of Claude's last message, not the result line.
- [arch] One Go binary plus a few CLI tools. JSONL instead of a database. Keep dependencies minimal.
- [arch] No local LLM. Claude does all the thinking (decided 2026-12-05).
- [arch] No LiveKit or WebRTC. Turn-based: record, transcribe, send to Claude, speak the reply. No talking over it mid-answer (decided 2026-12-05).
- [pwa] Client is a PWA, not an iOS Shortcut (decided 2026-12-08). Push-to-talk, repo picker, scrolling history. The Go server serves it.
- [pwa] MediaRecorder on Safari gives MP4/AAC. The app must stay open while recording; iOS does not let a PWA record in the background.
- [net] Only logins in `allowed_logins` get in, checked on the `Tailscale-User-Login` header (decided 2026-12-11, review P4). An empty list means only this machine: only a loopback/localhost Host with no X-Forwarded-*, Forwarded or Tailscale-* header gets in (security S2 2026-12-21, A1 2026-12-22, nonLocalReason in web.go). This covers HTTP-mode Serve and Funnel only: Serve --tcp/--tls-terminated-tcp let a client send Host: 127.0.0.1 with no headers, so they are open whatever allowed_logins holds; never use them. X-Forwarded-Host: one non-empty value (A5). Host and X-Forwarded-Host must be one real host: loopback IP, localhost or a DNS name under ts.net (labels a-z0-9-), numeric port, brackets only for IPv6 (F2, 2026-12-22).
- [net] Host check: only loopback, localhost and DNS names under ts.net (numeric port 1-65535, see F2 above) get in, X-Forwarded-Host too; stops DNS rebinding (security S1, 2026-12-21). Open the app as http://127.0.0.1:<listen port> (8080 default, 8090 on the mini). Serve must use HTTP mode, never --tcp/--tls-terminated-tcp.
- [net] data_dir: start-up sets it to 0700 and deletes only server-made names (tmp/ `upload-<digits>`, `<runId>.wav`; audio/ `t_*.wav` and `t_*.wav.tmp`). Config refuses `/`, home and any folder above home (S5/S6, 2026-12-23).
- [net] Tailscale Serve gives the mini HTTPS with a real certificate. The mic needs HTTPS. The mini stays off the public internet.
- [stt] Server runs ffmpeg to make 16 kHz mono wav, then whisper.cpp transcribes it.
- [stt] Use whisper.cpp small.en, not base.en. It gets code terms and file names right more often (decided 2026-12-11).
- [claude] Claude may edit files in the picked repo: `--permission-mode acceptEdits` by default, set per repo in config (decided 2026-12-11). Other shell commands stay denied.
- [claude] `claude -p "<text>" --resume <session>` runs in the picked repo's folder. One session per repo, so the conversation carries over.
- [tts] Kokoro makes reply audio. Server returns text and an audio URL together; the PWA shows and plays both.
- [tts] Use Kokoro, not Piper, for a more natural voice (decided 2026-12-11). It needs Python or ONNX Runtime alongside the Go binary.
- [tts] Voice is bm_daniel, a British man (Brian 2026-12-26), set in ~/.voice-server/config.json. The sidecar sends lang en-gb for a voice that starts with b, else en-us.
- [tts] Phase 3 changes step 6: with `?stream=1` replies stream over SSE as audio segments; plain POST keeps text + audio URL together.
- [tts] Speak each <spoken> sentence as soon as it arrives, including short lines before tool calls as progress cues (decided 2026-12-11, review P1).
- [pwa] Desktop: hold Space is push-to-talk too (F6, 2026-12-26). Only the input that started a press ends it. Space on a focused other button still records (A2 kept). A fast "no speech" answer after a new press goes to history only (X2 kept). The silent-mic warning uses the server's maxVolumeDb (<= -90 dB), not a client AudioContext meter (iOS route risk).
- [pwa] Close the mic after each recording, so iOS plays replies on the loudspeaker, not quietly on the earpiece (decided 2026-12-11, review P2).
- [tts] Claude shortens long answers into natural spoken text before TTS. Start TTS on the first sentence while the rest streams.
- [log] Stream and JSONL log use AG-UI event shapes (RUN_*, TEXT_MESSAGE_*, TOOL_CALL_*, CUSTOM voice.*), camelCase, no AG-UI SDK (decided 2026-12-11). threadId = repo id, runId = turn id.
- [claude] "New conversation" button per repo writes a `voice.sessionReset` log line; the next turn starts a fresh session (decided 2026-12-11, review P5).
- [stt] ffmpeg loudness check before whisper skips near-silent memos (decided 2026-12-11, review P6).
- [claude] On timeout, claude gets SIGINT and 10 s to stop cleanly (review P7). Server shutdown does the same and logs RUN_ERROR (code review C3).
- [claude] The prompt goes to `claude -p` on stdin, never as an argument, so speech starting with "-" is safe (code review C1, 2026-12-12).
- [pwa] Two channels (Brian 2026-12-26): a reply is <spoken> then <screen>, no full answer (Q20). Screen = markdown with fixed sections (Status token, Facts, Question, Next), not HTML: injection, tokens, streaming (Q16). Main tab: one screen, back/forward (Q17); live tool steps while working (Q18).
- [net] Add-repo browser lists only folders in config browse_roots (default ~/things/myc, ~/.dotfiles); only folders with .git (Q19, 2026-12-26). The add warns about repo hooks, .mcp.json and settings that let tools run without asking (permissions.allow etc.), and needs a confirm (P17, R28a). The server's own code can be added too, with its own warning, also for another worktree of it (same git store) (R28b, 2026-12-26). Empty browse_roots also stops the added repos (R25a). A folder named main or master takes its parent's id (R30, 2026-12-26).
- [claude] One system prompt for normal turns and follow-ups; the server marks a follow-up with [follow-up] in the message (R43a, Brian 2026-12-26: "Mark the message"). A second system prompt does not reach a resumed conversation.
- [pwa] A follow-up works only on the newest screen, and the server never sends screen text to Claude (R44, Brian 2026-12-27: "Disable follow-up on older screens."). This replaces the quoted screen text of 2026-12-26. Also off on a failed screen and after "New conversation" (D15).
- [arch] POST /api/turn stays synchronous by default; streaming is `?stream=1` (decided 2026-12-11, review P9).
- [perf] Keep FileVault, no auto-login: after a reboot Brian logs in once and launchd starts the server (decided 2026-12-11, review P3).
- [log] One JSONL line per turn per repo. The log also feeds the history view.
- [perf] Run STT and TTS natively, not in Docker. This keeps it to about 3 GB on the mini (perf research 2026-12-04).

## reference
- [arch] Code map: cmd/voiceserver (serve, doctor); internal/{config,run,stage,audio,stt,agent,turnlog,tts,server,doctor,agui}; tts/kokoro_server.py sidecar; testdata/bin fake tools (env vars FAKE_* pick behaviour).
- [perf] Mac mini setup → scripts/setup-mac.sh; timing run → scripts/phase1-timing.sh; results go in docs/plan/benchmarks/phase1.md.
- [perf] Mini config: ~/.voice-server/config.json; only repo `image-wormhole` → ~/things/myc/image-wormhole/main. Models in ~/models/{whisper,kokoro}. Real claude recordings → ~/.voice-server/streams/.
- [perf] Device results → docs/plan/benchmarks/phase1.md (2 runs), perf-device.md (server baseline), phase3-device.md (§2 recordings, §3 Kokoro).
- [plan] Voice-to-repos plan → docs/plan/main.md
- [plan] Implementation plans → docs/plan/impl/phase1-impl.md, phase2-impl.md, phase3-impl.md
- [plan] Two-channels PRD (F1 voice + screen, F2 add repo, F3 debug tab, F4 replay, F5 follow-up; R1-R47 + sub-ids, G1-G8) → docs/plan/prd-two-channels.md; review (4 rounds, P/V/W/X) → docs/plan/reviews/prd-two-channels-review.md; implementation plan (20 tasks, stages 0 and A-E, map of every R and G to a task) → docs/plan/impl/two-channels-impl.md; plan review (5 rounds, T/U/W/X/Y) → docs/plan/reviews/two-channels-plan-review.md
- [claude] The two-block system prompt is in internal/agent/system-prompt.txt (one sentence group per line, joined with a space). scripts/prompt-probe.sh tests it with real Claude. claude.go embeds it as `SystemPrompt`, and TestPromptProbe checks that the probe and the server send the same text. Run the probe again after a change of the text.
- [tts] Reply parser with three parts → internal/speech/reply.go (Reply, SplitReply, Parts); cases in testdata/reply-cases.json. internal/agent/reply.go fills in what Claude left out (SplitReply → Answer: FallbackSpoken, BuildScreen, StatusLine); internal/agent/steps.go makes the step texts (StepText). Events: voice.screen {messageId, delta}, voice.step {toolCallId, text}. Fixtures: testdata/claude-stream-{screen,screen-tool,noscreen}.jsonl.
- [log] The log line of a turn has `result.screen`, `screenFallback`, `screenSpoken` and `steps` (a failed turn: `metadata.steps`), filled in runTurn (internal/server/server.go). The plain answer (`turnResponse`) must repeat each field that the app reads. A "no speech" line has no screen. `turnInput.followUp` has no form field until Task 13.
- [tts] One clip never holds sentences of two text messages (ttsQueue, internal/server/events.go). `screenAudio` is the voice of the final message only: `<runId>_screen.wav`, or the same file as `audio` when no other message spoke. Segment clean-up never deletes it. Tests: FAKE_TTS_SAY_TEXT writes a clip's text as its samples, FAKE_TTS_NEW_RATES makes every join fail.
- [log] `GET /api/history?repo=<id>&screens=1` gives only the lines that the main tab shows (turnlog.IsScreen: no follow-up, no "no speech", no reset; failed turns count), newest first, at most 50.
- [test] Gate A tool: `go run ./tools/screencheck <data_dir> <repo id>` reads the log, prints the last 10 answers, a table and SHAPE: PASS or NOT PASSED (9 of 10). `TestRecordedStream` on a real recording prints PROBLEM and LOOK lines for the open points of the Task 4-6 reviews.
- [test] Golden files of a two-block turn: screen.sse, screen-accepted.json, history-screens.json. The app tests use them from Task 11 on.
- [review] Two-channels Task 7 code review (A1-A2, B1, T1-T11, U1-U3, V1) → docs/plan/reviews/two-channels-task-7-code-review.md
- [review] Two-channels Task 6 code review (A1-A9, B1-B3, T1-T10, U1-U3) → docs/plan/reviews/two-channels-task-6-code-review.md
- [review] Two-channels Task 5 code review (A1-A4, B1-B4, T1-T3, U1) → docs/plan/reviews/two-channels-task-5-code-review.md
- [review] Two-channels Task 4 code review (A1-A18, B1-B11, C1-C5, T1-T12, U1-U9, V1-V7; hard stop R6-R10) → docs/plan/reviews/two-channels-task-4-code-review.md
- [review] Two-channels Task 3 code review (A1-A9, T1-T12, U1-U2) → docs/plan/reviews/two-channels-task-3-code-review.md
- [review] Two-channels Tasks 1-2 code review (A1-A20, B1-B7, C1-C4, D1-D5, T1-T17, U1-U7, V1-V3) → docs/plan/reviews/two-channels-tasks-1-2-code-review.md
- [plan] Phase 2 plan review (P10-P14 resolved, all suggested options) → docs/plan/reviews/phase2-review.md
- [pwa] iPhone app (PWA) lives in web/, embedded in the binary; Mac mini + iPhone steps and results → docs/plan/benchmarks/phase2-device.md
- [perf] Performance plan (F1-F12 from the 2026-12-19 review, Tasks 1-17, stages A-F) → docs/plan/impl/perf-impl.md; device steps and tables → docs/plan/benchmarks/perf-device.md; plan review (R1-R32, J1-J6) → docs/plan/reviews/perf-plan-review.md
- [perf] Timing marks: app ?timing=1 (localStorage `timing`=on, last 20 in `timings`, line in #timing); server ms adds claudeFirstLine/Text/Spoken (stream only, from the spawn that gave the result, first `type: system` line; also in RUN_ERROR metadata.ms, Brian Dec 19) and firstAudioTTS (Kokoro work after holding the sidecar, via TimedSpeaker); agui.MS stores at least 1 ms.
- [net] Security review 2026-12-20 → docs/plan/reviews/security-review-2026-12-20.md (S1, S2, S5, S6, S8 fixed; S3, S4, S7, S9-S12 open).
- [net] S5/S6/S8 code review and open decisions → .mem/artifacts/ref_security-s5-s6-s8-review.md
- [plan] Phase 1 code review (C1-C5, all fixed 2026-12-12) → docs/plan/reviews/phase1-code-review.md
- [plan] Impl plan review (2 rounds, P1-P9 all resolved 2026-12-11) → docs/plan/reviews/impl-review.md
- [log] AG-UI spec → https://docs.ag-ui.com/sdk/js/core/events
- [plan] Source copy: Claude Doc "Voice to repos: plan so far" (2026-12-11).
