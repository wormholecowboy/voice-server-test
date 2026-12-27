#!/bin/bash
# Records what claude prints, so the stream parser can be checked against
# real output (docs/plan/benchmarks/phase3-device.md). Point tools.claude
# in the config at this script for a few turns, then point it back.
#   REAL_CLAUDE       the real claude (default: claude on PATH)
#   VOICE_RECORD_DIR  where recordings go (default ~/.voice-server/streams)
# Each run writes <time>-<pid>.jsonl there and passes everything through.
set -u

REAL=${REAL_CLAUDE:-$(command -v claude)}
if [ -z "$REAL" ] || [ "$REAL" = "$0" ]; then
  echo "record-claude.sh: set REAL_CLAUDE to the real claude" >&2
  exit 1
fi
if [ "${1:-}" = "--version" ]; then exec "$REAL" "$@"; fi

# Recordings hold prompts and replies: keep them from other macOS
# accounts (security review S5).
umask 077
dir=${VOICE_RECORD_DIR:-$HOME/.voice-server/streams}
mkdir -p "$dir"
chmod 700 "$dir" # umask does not change a folder that already exists
out="$dir/$(date +%Y%m%dT%H%M%S)-$$.jsonl"

# exec, so claude itself gets the server's SIGINT and its exit status
# goes straight back; tee copies its output on the side.
exec "$REAL" "$@" > >(tee "$out")
