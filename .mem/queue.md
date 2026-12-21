---
updated: 2026-12-21
---
## next
- [net] Security review 2026-12-20 (docs/plan/reviews/security-review-2026-12-20.md). S1 and S2 fixed 2026-12-21 (Brian: "Yes to both"): Host allowlist (loopback + *.ts.net, any port; X-Forwarded-Host checked too); empty allowed_logins refuses any request carrying Tailscale-User-* or Tailscale-Funnel-Request (healthz stays open). Not code reviewed yet (asked Brian). S3-S12 left for later.
- [perf] Perf plan (docs/plan/impl/perf-impl.md) is reviewed, J1-J6 are decided, and Tasks 1-2 (timing marks, A9) are built and reviewed. The server baseline was done 2026-12-19 (run 2 in docs/plan/benchmarks/perf-device.md). Brian 2026-12-20: iPhone baseline and Tailscale parked, desktop first. Shell is v5, not deployed. Tasks 14 and 15 are gated on the numbers.
- [tts] Long first spoken sentences (115 and 171 chars) made the first clip take 1.9-2.7 s; short ones 0.5 s. 2026-12-20 Brian: "Start that fix": built the first-clip cut (perf Task 11 cut + J2, internal/speech/firstcut.go). Code reviewed 2026-12-20 (docs/plan/reviews/perf-firstcut-code-review.md); Fix review done, only L/N. A2/A3 built 2026-12-21 (Brian: "Yes to both"): no cut inside inline code or links or before a list/quote/heading marker. A7 left as is. Brian checks it with phase1-timing.sh (steps at the end of perf-device.md). A long opener with no clause break is not cut; a SystemPrompt line asking for a short first sentence would cover that (not done, only suggested).
- [pwa] Phase 2 built, code review all fixed. Brian's steps: docs/plan/benchmarks/phase2-device.md (Tailscale Serve to port 8090, allowed_logins, iPhone checklist). Brian skipped Tailscale for now (2026-12-19). Task 7 step 8 checks the cross-site guard through Serve.
- [mvp] Phase 3 device steps: §1-§3 done 2026-12-19 (parser holds on real claude output). Left: §4 launchd (ask before install; reboot check needs Tailscale), §5 iPhone test, and the build report's 6 smaller points.
- [test] Integration tests (tag integration, internal/integration): scripted real binary, golden server responses replayed in tools/webtest, crash/restart. Refresh golden: go test -tags integration ./internal/integration/ -run TestGolden -update. Nothing open.
## qs
- [test] Real stream recordings in ~/.voice-server/streams/: add them as new short fixtures plus a parse test (suggested), swap the old fixtures as §2 step 6 says, or do nothing? The swap breaks many tests and copies image-wormhole code into the repo. (asked 2026-12-19)
- [pwa] Is the Kokoro voice OK? Listen: `afplay ~/.voice-server/audio/t_20261219T230416_1035.wav` (asked 2026-12-19)
- [perf] Why was the first timing run (18:03, just after setup) 2 times slower in every stage? (asked 2026-12-19)
