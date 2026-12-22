# Code review: security S1/S2 and first-clip skips (2026-12-21)

Scope: commits 8b59819 + 9732c52 (security review S1 Host allowlist, S2 empty
`allowed_logins` fails closed for Tailscale, first-clip cut skips code, links
and list markers). Brian: "Run the review" (2026-12-21). All rounds ran in one
subagent; the fix review ran in a new one.

## Counts

- app R1: 0C/0H/1M 2L/2N
- app R2: 0C/0H/0M 0L/2N
- app R3: 0C/0H/0M 1L/0N
- app R4: 0C/0H/0M 0L/1N
- security: 0C/0H/0M 1L/0N
- tests R1: 0C/0H/0M 3L/2N
- tests R2: 0C/0H/0M 0L/4N
- app R5 (fix review): 0C/0H/0M 4L/1N
- tests R3 (fix review): 0C/0H/0M 4L/2N

The fix review found only low and nit items, so the review stops there.

## Waiting for Brian (fixed 2026-12-22, Brian: "Fix A1 and A5")

A1: with an empty list, `plainLocal` lets a request in only when its Host is
127.0.0.1, `[::1]`, another loopback address or localhost, and it has no
`X-Forwarded-*`, `Forwarded` or `Tailscale-*` header. Serve always sets the
ts.net Host and X-Forwarded-For, so a tagged device or a failed WhoIs is
refused too. A5: `allowedHost` refuses a comma or space, and hostCheck
refuses a second X-Forwarded-Host header. Tests T1 and T8 are in, and each
check was mutation tested. Not code reviewed yet (asked Brian).

- **A1 (medium, security):** with an empty `allowed_logins`, a Serve request
  from a tagged node, or one whose WhoIs fails, has no Tailscale-User-* header,
  so it gets in. A probe confirmed 200/204. Suggested fix: with an empty list,
  let a request in only when Host is loopback or localhost and it carries no
  X-Forwarded-* and no Tailscale-* header. Test T1 goes with it.
- **A5 (nit, security):** `allowedHost` takes a comma list in X-Forwarded-Host
  as one value. Suggested fix: refuse `,` and whitespace there and in
  `crossSite`. Test T8 goes with it.

## Fixed

- A2: the app shows its own text for 403 `unknown host`, `allowed_logins is
  empty` and `cross-site request refused`.
- A3: README port wording (the port in `listen`, 8080 by default).
- A4: phase1-timing.sh sends LOGIN only when `allowed_logins` has a
  non-blank entry.
- A6: the empty-list refusal log line names X-Forwarded-For and the login
  (each capped at 128 bytes) and says later refusals are not logged.
- A7: dropped the extra `CanonicalHeaderKey`, with a comment.
- A8: an odd backtick count makes the rest after the last one a no-cut span.
- A9: removed the dead sort tie-break.
- New: a dash break right after `,`, `;` or `:` is a bullet, not a cut.
- S1x1: README and phase2-device say Serve must use HTTP mode only.
- Fix review: shell cache v5 → v6; phase3-device curl steps say to leave
  out the login header with an empty list.
- Tests T2-T7, T9, plus: Serve-shaped POST through sameSite, hostCheck and
  loginCheck; a lowercase Tailscale header on the wire; 403 asserted and
  capped login checked in the log test; dash bullets after `;` and `:`;
  backtick cases that keep earlier cuts. Each new check was mutation
  tested.

## Left as is

- Fix review nit: the web flows type the three 403 bodies by hand, so a
  reworded server message would not fail them. Recording them in the golden
  capture is more work than the risk.

## Code review of the A1/A5 fix (commit 738368b, 2026-12-22)

Brian: "Run the review". App 3 passes, a security pass and tests 2 passes ran
in one subagent; the fix review ran in a new one.

- app R1: 0C/0H/0M 3L/1N
- app R2: 0C/0H/0M 1L/1N
- app R3: 0C/0H/0M 0L/0N
- security: 0C/0H/0M 0L/0N (new; it confirmed F1 and F2)
- tests R1: 0C/0H/0M 3L/2N
- tests R2: 0C/0H/0M 1L/0N
- app R4 (fix review): 0C/0H/0M 3L/2N
- tests R3 (fix review): 0C/0H/0M 1L/2N

Waiting for Brian:
- **F2 (low, security, defense in depth):** `allowedHost` refuses only a
  comma, space and tab, so `evil.example;mini.tail1234.ts.net` (or with `"`
  or `/`) passes in X-Forwarded-Host. Not exploitable today: Go refuses `/`
  and `@` in Host, crossSite compares X-Forwarded-Host exactly, and with an
  empty list any forwarded header is refused. Suggested fix: accept only a
  real host name (labels of `[a-z0-9-]` joined by dots), a loopback IP or
  localhost.

Fixed: `plainLocal` is now `nonLocalReason`, which shares `normHost` and
`isLoopbackHost` with `allowedHost` and gives the logged reason (Host, or the
first matching header in sorted order). Comments, README, the serve log and
the doctor WARN say that only HTTP-mode Serve and Funnel are covered and the
TCP modes are open whatever `allowed_logins` holds. An empty X-Forwarded-Host
stays refused. The app's empty-list text also names a local proxy. Tests:
exact 403 bodies, more loopback Host rows, a local Host behind a proxy with
X-Forwarded-Host, the empty X-Forwarded-Host case, the logged header reason,
and the integration A5 case with the evil name first. Each was mutation
tested.

## F2 fix and its review (commit bf783a6 and the follow-up, 2026-12-22)

Brian: "Fix F2", "Review when done". `allowedHost` takes only a loopback IP
(127.0.0.0/8, ::1, IPv4-mapped), localhost or a DNS name under ts.net
(labels of a-z, 0-9 and '-', at most 253 bytes). `normHost` refuses a byte
outside '!'..'~', a port outside 1-65535 (no sign or leading zero), an
unbracketed IPv6 address, brackets around anything else and a trailing dot
on an IP address.

- app R1: 0C/0H/0M 1L/3N
- app R2: 0C/0H/0M 0L/1N
- security: 0C/0H/0M 0L/0N (new; it confirmed the non-ASCII item)
- tests R1: 0C/0H/0M 2L/2N
- tests R2: 0C/0H/0M 0L/1N
- app R3 (fix review): 0C/0H/0M 0L/3N
- tests R3 (fix review): 0C/0H/0M 1L/2N

All fixed. The fix review found only low and nit items, so the review stops
there. Each new check was mutation tested.
