#!/bin/bash
# Phase 1 Task 12: real end-to-end turns on the Mac mini, with stage timings.
#   ./scripts/phase1-timing.sh [repo-id]      (default repo: ernie)
#   LOGIN=you@example.com ./scripts/phase1-timing.sh   once allowed_logins is set
# Starts ./voiceserver serve if nothing answers on the configured port,
# makes spoken questions with `say`, sends them as AAC the way Safari
# would, and prints a Markdown table for docs/plan/benchmarks/phase1.md.
set -euo pipefail
cd "$(dirname "$0")/.."

REPO=${1:-ernie}
CONFIG=${CONFIG:-$HOME/.voice-server/config.json}
LISTEN=$(jq -r '.listen // "127.0.0.1:8080"' "$CONFIG")
DATA=$(jq -r '.data_dir // "~/.voice-server"' "$CONFIG"); DATA=${DATA/#\~/$HOME}
# Like config.go: ./ and ../ resolve against the config file's folder.
case $DATA in .|..|./*|../*) DATA="$(cd "$(dirname "$CONFIG")" && pwd)/$DATA" ;; esac
URL="http://$LISTEN"
# Once allowed_logins is set, API calls need the Tailscale login header
# (Phase 2 Task 7). /healthz stays open. The odd expansion keeps macOS
# bash 3.2 happy with an empty array under set -u.
AUTH=()
[ -n "${LOGIN:-}" ] && AUTH=(-H "Tailscale-User-Login: $LOGIN")
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"; [ -n "${SERVER_PID:-}" ] && kill -INT "$SERVER_PID" 2>/dev/null || true' EXIT

if ! curl -sf "$URL/healthz" >/dev/null; then
  echo "==> starting voiceserver serve (Kokoro loads first)"
  ./voiceserver serve -config "$CONFIG" >"$WORK/serve.log" 2>&1 &
  SERVER_PID=$!
  for _ in $(seq 1 120); do curl -sf "$URL/healthz" >/dev/null && break; sleep 1; done
  curl -sf "$URL/healthz" >/dev/null || { cat "$WORK/serve.log"; exit 1; }
fi

memo() { # memo NAME "text"
  say -o "$WORK/$1.aiff" "$2"
  ffmpeg -nostdin -loglevel error -y -i "$WORK/$1.aiff" -c:a aac "$WORK/$1.m4a"
}

QUESTIONS=(
  "What does this repo do, in two sentences?"
  "Which file handles the JSONL event log?"
  "Why that file and not another one? Answer in one sentence."
  "What was the last commit about?"
  "Sum up what I asked you so far, in one sentence."
)

echo "==> ${#QUESTIONS[@]} turns on repo $REPO (questions 3 and 5 only make sense if --resume works)"
: > "$WORK/ms.jsonl"
i=0
for q in "${QUESTIONS[@]}"; do
  i=$((i+1))
  memo "q$i" "$q"
  curl -s "${AUTH[@]+"${AUTH[@]}"}" --form-string repo="$REPO" -F audio=@"$WORK/q$i.m4a" "$URL/api/turn" >"$WORK/r$i.json"
  jq -c --arg q "$q" '{q:$q, heard:.transcript, reply:(.reply // .error), note, ms}' "$WORK/r$i.json"
  jq -c '.ms // empty' "$WORK/r$i.json" >> "$WORK/ms.jsonl"
done

echo
echo "==> Silence check (expect \"I didn't catch that\")"
ffmpeg -nostdin -loglevel error -y -f lavfi -i anullsrc=r=44100:cl=mono -t 2 -c:a aac "$WORK/silence.m4a"
curl -s "${AUTH[@]+"${AUTH[@]}"}" --form-string repo="$REPO" -F audio=@"$WORK/silence.m4a" "$URL/api/turn" | jq -c '{reply, note}'

echo
echo "==> Busy check (expect one 200 and one 409)"
for n in 1 2; do
  curl -s -o /dev/null -w "%{http_code}\n" "${AUTH[@]+"${AUTH[@]}"}" --form-string repo="$REPO" \
    --form-string text="Reply with the word ok." "$URL/api/turn" &
  sleep 0.3
done
wait

echo
echo "==> Stream turns (?stream=1, as the app sends them): Claude start-up and first audio"
: > "$WORK/sms.jsonl"
for n in 1 2 3; do
  memo "s$n" "${QUESTIONS[$((n-1))]}"
  run=$(curl -s "${AUTH[@]+"${AUTH[@]}"}" --form-string repo="$REPO" -F audio=@"$WORK/s$n.m4a" "$URL/api/turn?stream=1" | jq -r '.runId // empty')
  [ -n "$run" ] || { echo "stream turn $n: no runId"; continue; }
  # The event stream ends after RUN_FINISHED or RUN_ERROR; the last data line is it.
  curl -sN "${AUTH[@]+"${AUTH[@]}"}" "$URL/api/turns/$run/events" | sed -n 's/^data: //p' | tail -1 | jq -c '.result.ms // .metadata.ms' >> "$WORK/sms.jsonl"
done
echo
echo "| turn | stt | claudeFirstLine | claudeFirstText | claudeFirstSpoken | firstAudioTTS | firstAudio | total |"
echo "|---|---|---|---|---|---|---|---|"
jq -r -s 'to_entries[] | "| s\(.key+1) | \(.value.stt // 0) | \(.value.claudeFirstLine // 0) | \(.value.claudeFirstText // 0) | \(.value.claudeFirstSpoken // 0) | \(.value.firstAudioTTS // 0) | \(.value.firstAudio // 0) | \(.value.total) |"' "$WORK/sms.jsonl"
echo "(Paste this table into docs/plan/benchmarks/perf-device.md, second Baseline table.)"

echo
echo "==> Paste into docs/plan/benchmarks/phase1.md"
echo
echo "| turn | convert | loudness | stt | claude | tts | total |"
echo "|---|---|---|---|---|---|---|"
jq -r -s 'to_entries[] | "| \(.key+1) | \(.value.convert // 0) | \(.value.loudness // 0) | \(.value.stt // 0) | \(.value.claude // 0) | \(.value.tts // 0) | \(.value.total) |"' "$WORK/ms.jsonl"
[ -s "$WORK/ms.jsonl" ] && jq -r -s 'def m(k): (map(.[k] // 0) | add / length | floor);
  "| mean | \(m("convert")) | \(m("loudness")) | \(m("stt")) | \(m("claude")) | \(m("tts")) | \(m("total")) |"' "$WORK/ms.jsonl"
echo
echo "Play the last reply:  afplay \"$DATA/audio/$(jq -r '.runId' "$WORK/r$i.json").wav\""
echo "Peak memory: read whisper-cli, python (Kokoro) and voiceserver in Activity Monitor during a turn."
