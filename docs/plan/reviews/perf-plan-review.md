# Performance plan review (`../impl/perf-impl.md`)

**Date:** 2026-12-19. Two passes in one subagent, reading the code each task cites. Pass 1: does the plan fit the code. Pass 2: risk and design.

**Counts:** Pass 1: 0C/3H/4M 8L/2N. Pass 2: 0C/0H/11M 4L/0N.

All F1-F12 line refs and descriptions in the plan's findings table were checked against the code and are accurate.

## Fixed in the plan (obvious)

| ID | Sev | Task | What was wrong | Fix written in |
|---|---|---|---|---|
| R1 | high | 6 | `lostpointercapture` fires after every `pointerup`, so the tail would be cut at once | ignore it and `pointercancel` after the tail starts; harness fires it |
| R2 | high | 9 | fake ffmpeg writes `RIFF-fake-wav`, so `ReadWAV` fails every fake turn | fake ffmpeg writes a real wav whose peak follows `FAKE_FFMPEG_MAX_VOLUME`; tests and goldens updated |
| R3 | high | 7 | background repos answer could overwrite `recording`; a failure dropped the cached list; `Promise.all` failed on info | separate fetches; redraw only on change; `setState` only when idle/error and not `micBusy()`; keep cached list |
| R4 | medium | 6 | harness timers would break every flow with a 200 ms tail | fake `setTimeout` driven by `advance()` |
| R5 | medium | 3 | late `start` event could set `recording` over a release | handler checks recorder, pressing and pressSeq |
| R6 | medium | 2, 9 | `omitempty` drops 0 ms stages, goldens flip | store `max(ms, 1)` |
| R7 | medium | 2 | Claude timings exist only on the stream path; timing script posts plain turns | stream turns only; script gets a `?stream=1` run |
| R8 | low | 10 | `doctor -live` builds its own args | `liveCheck` adds the new flags |
| R9 | low | 9 | wrong rule for a missing data chunk; `MaxVolumeDB` not used by doctor; no PCM check | rules corrected; remove `MaxVolumeDB` |
| R10 | low | 1, 7 | `appReady` missing; `#note` is rewritten; fake `play()` never fires `playing` | added `appReady`, `<p id="timing">`, harness fires `playing` |
| R11 | low | 12 | each text block has its own Splitter | `MinFirst` only until the turn's first `say()` |
| R12 | low | 13 | too-long line rule differs; small logs never use the new path | skip rule stated; tests force both paths; bench command fixed |
| R13 | low | files | missing files; Task 5 depends on Task 3 | added |
| R15 | low | 10 | hooks named in F6 but not handled | note: unchanged, cost shows in `claudeFirstLine` |
| R16 | nit | 6 | wrong reason a press is refused during the tail | reworded |
| R17 | nit | many | stage count, CREATE vs UPDATE, `-count=1`, gofmt/vet/check lines, front of `pending`, Task 13 stage name | corrected |
| R18 | medium | 6 | an old tail timer could stop a new press | clear on every stop; timer stops only its own recorder |
| R19 | medium | 3 | no `start` event would leave "Opening mic…" for ever | 500 ms fallback |
| R20 | medium | 3 | a hung `getUserMedia` after release kept `micBusy()` true | settle 2 s after release |
| R21 | medium | 5 | warm open in flight could leave the mic open during playback | one `warmPromise`; close on arrival unless idle |
| R24 | medium | 4, 5, 16 | audio session set in three places | one `setSession(kind)` helper |
| R27 | medium | 16 | handlers on two elements could fail the wrong clip; back-to-back unlock | per-element clip; chained unlock |
| R28 | medium | 2 | hook lines and the resume retry skew `claudeFirstLine` | first `type: system` line, from the spawn that gave the result |
| R29 | low | 1, 2 | what each mark leaves out; tail in the total | notes added; compare `firstPlay - (release + tail)` |
| R31 | low | 4 | `ec=0` may drop quiet speech under the gate; `keepmic` saved | `maxVolumeDb` in the table; `keepmic` URL only, with a warning |
| R32 | low | 15 | size limit per chunk could fill the disk | cap per `clientId`; ids checked before paths |

## Judgment calls (J1-J6)

Decided 2026-12-19, Brian: "Take all six". All suggested defaults written into the plan. Nothing open.

| ID | From | Question | Suggested default |
|---|---|---|---|
| J1 | R14 | config names for beam size/threads; debug wav cleanup | top-level `whisper_beam_size`, `whisper_threads`; delete debug wavs after 7 days |
| J2 | R25 | how the rest of a cut first sentence is spoken | alone as seq 1; batching from seq 2 |
| J3 | R22 | when the warm mic first opens | only after the first successful press |
| J4 | R23 | history Play with a warm mic | close mic, wait for tracks to end + ~150 ms, then play |
| J5 | R26 | whisper-server down after its one restart | fall back to whisper-cli for that turn, with a note |
| J6 | R30 | old app against a new server after a deploy | backward compatible for one app version; reload on `controllerchange` when idle |
