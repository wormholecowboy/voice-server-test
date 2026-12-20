---
updated: 2026-12-19
---
## next
- [perf] Perf plan (docs/plan/impl/perf-impl.md) is reviewed, J1-J6 are decided, and Tasks 1-2 (timing marks, A9) are built and reviewed. The server baseline was done 2026-12-19 (run 2 in docs/plan/benchmarks/perf-device.md). Next: the phone-side baseline (needs Tailscale; a desktop browser at 127.0.0.1:8090 is only a stand-in), then Stage B on Brian's go-ahead. Shell is v5, not deployed. Tasks 14 and 15 are gated on the numbers.
- [tts] Long first spoken sentences (115 and 171 chars) make the first clip take 1.9-2.7 s; short ones take 0.5 s. Check the perf plan for a "short first sentence" rule and suggest a prompt change.
- [pwa] Phase 2 built, code review all fixed. Brian's steps: docs/plan/benchmarks/phase2-device.md (Tailscale Serve to port 8090, allowed_logins, iPhone checklist). Brian skipped Tailscale for now (2026-12-19). Task 7 step 8 checks the cross-site guard through Serve.
- [mvp] Phase 3 device steps: §1-§3 done 2026-12-19 (parser holds on real claude output). Left: §4 launchd (ask before install; reboot check needs Tailscale), §5 iPhone test, and the build report's 6 smaller points.
- [test] Integration tests (tag integration, internal/integration): scripted real binary, golden server responses replayed in tools/webtest, crash/restart. Refresh golden: go test -tags integration ./internal/integration/ -run TestGolden -update. Nothing open.
## qs
- [test] Real stream recordings in ~/.voice-server/streams/: add them as new short fixtures plus a parse test (suggested), swap the old fixtures as §2 step 6 says, or do nothing? The swap breaks many tests and copies image-wormhole code into the repo. (asked 2026-12-19)
- [pwa] Is the Kokoro voice OK? Listen: `afplay ~/.voice-server/audio/t_20261219T230416_1035.wav` (asked 2026-12-19)
- [perf] Why was the first timing run (18:03, just after setup) 2 times slower in every stage? (asked 2026-12-19)
