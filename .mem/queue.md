---
updated: 2026-12-19
---
## next
- [perf] Perf plan written 2026-12-19 (docs/plan/impl/perf-impl.md), not reviewed, nothing built. Waits on Brian's approval. First: Tasks 1-2 (timing marks), then his baseline run in docs/plan/benchmarks/perf-device.md. Tasks 14 (long-running claude) and 15 (chunked upload) are gated on the numbers.
- [pwa] Phase 2 built (Tasks 1-6 + Task 7 code): web/ PWA, /api/info, new-session, login check, doctor WARN. Brian's steps: docs/plan/benchmarks/phase2-device.md (desktop browser check, Tailscale Serve, iPhone checklist). Code review C1-C10 all fixed (docs/plan/reviews/phase2-code-review.md); nothing open. Task 7 step 8 checks the cross-site guard through Serve.
- [mvp] On the Mac mini: ./scripts/setup-mac.sh, edit repos[] in ~/.voice-server/config.json, then ./voiceserver doctor and doctor -live (Phase 1 Task 11).
- [perf] On the mini: ./scripts/phase1-timing.sh, paste results into docs/plan/benchmarks/phase1.md (Task 12).
- [mvp] Phase 3 plan matched to the code and reviewed twice (docs/plan/reviews/phase3-review.md); Phase 3 built (Tasks 1-5, Task 7 files; Task 6 warm whisper not built), cr 3 rounds: 16 fixed; C1-C3 resolved on "Take all three" (Dec 13), nothing open in the review; build report's 6 smaller points (keep, check on iPhone) not yet answered. Brian's steps: docs/plan/benchmarks/phase3-device.md (real claude stream recording, Kokoro timing, launchd, iPhone). Real stream shape or Kokoro timing could force parser rework.
- [test] Integration tests (tag integration, internal/integration): scripted real binary, golden server responses replayed in tools/webtest, crash/restart. Refresh golden: go test -tags integration ./internal/integration/ -run TestGolden -update. cr C1-C3 resolved 2026-12-15 (Take all three): C1 keep, C2 bind before log + port 0 in harness, C3 plain-turn ids via registry. Nothing open.
