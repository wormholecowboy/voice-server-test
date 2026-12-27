# Code review of the S5/S6/S8 fixes, 2026-12-23

Branch `main` (fast-forwarded to `1e62388`, then the fixes; not committed).
Source: docs/plan/reviews/security-review-2026-12-20.md.

## Counts
- app R1: 0C/0H/2M 3L/1N (3 x /code-review high + security pass by hand; the security-review skill fails: no origin/HEAD)
- app R2: 0C/0H/0M 1L/0N
- app R3: 0C/0H/0M 0L/0N
- tests R1: 0C/0H/0M 6L/0N
- tests R2: 0C/0H/0M 0L/0N

## Fixed
- P1-5 low: launchd.sh install runs `chmod 600` on config.json.
- P2-5 nit: launchd.sh install runs `touch` then `chmod 600` on voiceserver.log before bootstrap.
- R2-1 low: record-claude.sh runs `chmod 700 "$dir"` after `mkdir -p` (umask does not change an existing folder).
- T1-1: TestRefusedLoginCutTo128Bytes counts only "server: refused login" lines.
- T2-1: the test checks the exact 128-byte cut (`"a"+127 x`).
- T2-2: TestDataDirNotHomeOrAbove has an upper-case folder above home.
- T2-3: the test checks exact resolved paths, with uncleaned inputs.
- T2-4: refused cases check the exact reason text.
- T2-5: the tests check errors from WriteFile, MkdirAll, Chtimes.
- 11 mutations each make a test fail.

## Waiting for Brian
- P1-1 medium: plist `Umask` 077 and `umask 077` in record-claude.sh pass to claude, ffmpeg, whisper, uv. Files that Claude makes in repos become 0600/0700.
  Options: 1. remove the plist Umask (launchd.sh already makes the log 0600); in record-claude.sh, set the umask only for the recording file. 2. keep 077 and document it.
- P1-2 medium: checkDataDirNotHome compares text only. A symlink to home, `/System/Volumes/Data/Users/<n>`, `/private/var/...` for a home under /var, or an NFC/NFD name gets past it. Prepare then sets home to 0700 and deletes server-named files in `<home>/tmp` and `<home>/audio`.
  Fix: run filepath.EvalSymlinks on home and data_dir (or the longest part that exists); check both the given and the resolved path.
- P1-3 low: Prepare returns an error and serve exits when os.Chmod on data_dir fails (another owner, EPERM). launchd then restarts it again and again.
  Options: 1. keep the hard stop. 2. warn and continue. 3. doctor reports "data_dir must be owned by you".
- P1-4 low: checkDataDirNotHome returns nil when os.UserHomeDir fails or is empty.
  Fix: fall back to os/user.Current().HomeDir, or return an error.

## Not from this change
- F1: TestDirAndStdin (internal/run) fails on the laptop: `pwd` prints /var/folders/..., the test wants /private/var/... . internal/run uses no changed package.
