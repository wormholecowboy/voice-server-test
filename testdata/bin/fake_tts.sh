#!/bin/sh
# Fake Kokoro sidecar for tests, run in place of uv. It ignores its
# arguments (uv run --project tts python tts/kokoro_server.py ...). Each
# request writes a valid 24 kHz mono 16-bit wav of 0.1 s of silence, like
# Kokoro's format, so segment wavs can be joined. Env:
#   FAKE_TTS_CRASH_FILE  if this file exists, delete it and exit on the first request
#   FAKE_TTS_NO_READY    if set, never print ready
#   FAKE_TTS_FAIL        if set, answer every request with ok:false and this error
#   FAKE_TTS_DELAY       if set, seconds to sleep before each answer
if [ "$1" = "--version" ]; then
  echo "uv 0.0.0-fake"
  exit 0
fi
if [ -n "$FAKE_TTS_NO_READY" ]; then
  sleep 30
  exit 1
fi
echo "fake sidecar loading" >&2
echo '{"ready": true}'
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed 's/^{"id":"\([^"]*\)".*/\1/')
  out=$(printf '%s' "$line" | sed 's/.*"out":"\([^"]*\)".*/\1/')
  if [ -n "$FAKE_TTS_CRASH_FILE" ] && [ -e "$FAKE_TTS_CRASH_FILE" ]; then
    rm -f "$FAKE_TTS_CRASH_FILE"
    echo "fake crash" >&2
    exit 1
  fi
  if [ -n "$FAKE_TTS_FAIL" ]; then
    echo '{"id":"'"$id"'","ok":false,"error":"'"$FAKE_TTS_FAIL"'"}'
    continue
  fi
  if [ -n "$FAKE_TTS_DELAY" ]; then sleep "$FAKE_TTS_DELAY"; fi
  # RIFF header: data 4800 bytes, fmt PCM, 1 channel, 24000 Hz, 48000 bytes/s, align 2, 16 bits.
  printf 'RIFF\344\022\000\000WAVEfmt \020\000\000\000\001\000\001\000\300\135\000\000\200\273\000\000\002\000\020\000data\300\022\000\000' > "$out"
  head -c 4800 /dev/zero >> "$out"
  echo '{"id":"'"$id"'","ok":true,"seconds":0.5}'
done
