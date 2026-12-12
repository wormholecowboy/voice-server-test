# Voice to repos: plan so far

2026-12-11 · Brian Gildea

Status: plan only, nothing built yet.

## Goal

Talk to my repos by voice from my iPhone. The M1 Mac mini (16 GB) does the speech work, and Claude does the thinking inside the chosen repo.

## Decisions so far

- No local LLM. Claude does all the thinking (Dec 5).
- Skip LiveKit and WebRTC. It's record, transcribe, send to Claude, speak the reply, so there's no talking over it mid-answer (Dec 5).
- Use a PWA on the iPhone instead of an iOS Shortcut (Dec 8).
- Keep dependencies minimal: one Go binary plus a few CLI tools, and JSONL instead of a database.
- Use whisper.cpp small.en for transcription. A misheard file name sends Claude the wrong way, and the mini has the memory for it (Dec 11).
- Use AG-UI event shapes (names and camelCase fields) for the stream to the PWA and the JSONL log, with no AG-UI SDK or dependency (Dec 11).
- Allow Claude to edit files in the picked repo (`acceptEdits`), set per repo (Dec 11).
- Use Kokoro for TTS. It sounds much more natural over many replies. It needs Python or ONNX Runtime alongside the Go binary (Dec 11).

## Pipeline

1. **PWA:** a push-to-talk button, a repo picker and a scrolling history. It records with MediaRecorder (Safari gives MP4/AAC), is served by the Go server itself, and gets added to the home screen.
2. **Transport:** Tailscale Serve puts the mini on HTTPS with a real certificate, which the mic needs, and keeps it off the public internet.
3. **Convert:** the server runs ffmpeg to turn the upload into 16 kHz mono wav.
4. **Transcribe:** whisper.cpp (small.en) turns the wav into text.
5. **Think:** `claude -p "<text>" --resume <session>` runs in the picked repo's folder, with one session per repo so the conversation carries over.
6. **Speak:** Kokoro makes the reply audio. The server returns the text and an audio URL together, so the PWA shows the words and plays them.
7. **Log:** one JSONL line per turn per repo, which also feeds the history view.

## Constraints and notes

- The app has to stay open while recording, because iOS won't let a PWA record in the background.
- Running STT and TTS natively (not in Docker) keeps it to about 3 GB on the mini (from the Dec 4 perf research).
- Have Claude shorten long answers into something that sounds natural spoken aloud before TTS.
- Starting TTS on the first sentence while the rest streams in keeps it feeling quick.

## Open questions

- ~~Piper or Kokoro for TTS.~~ Resolved (Dec 11): Kokoro.
- ~~whisper.cpp model size: base.en or small.en.~~ Resolved (Dec 11): small.en.
- ~~Repo name and where this project lives on GitHub.~~ Resolved (2026-12-12): this repo, wormholecowboy/voice-server-test.

## Implementation phases

Plans written 2026-12-12. Each phase file has tasks with validation steps, and marks the tasks that need the Mac mini or the iPhone.

| Phase | File | What it delivers |
|-------|------|------------------|
| 1 | [impl/phase1-impl.md](impl/phase1-impl.md) | Go server pipeline on the mini: audio in, spoken reply out, driven by `curl`. Config, ffmpeg, whisper.cpp, `claude -p` with one session per repo, Kokoro sidecar, JSONL log, `doctor`, real timings. |
| 2 | [impl/phase2-impl.md](impl/phase2-impl.md) | iPhone PWA served by the Go server: push-to-talk, repo picker, history, playback. Tailscale Serve HTTPS. Real-device test. |
| 3 | [impl/phase3-impl.md](impl/phase3-impl.md) | Spoken `<spoken>` summary for TTS, streaming with first-sentence TTS over SSE, launchd service, cleanup, README, latency check. |

Claude may edit files in the picked repo (`acceptEdits`, set per repo in config). Decided Dec 11.
