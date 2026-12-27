#!/bin/bash
# Phase 1 Task 11: set up the Mac mini. Run from this repo's checkout:
#   ./scripts/setup-mac.sh
# Safe to run again: it skips downloads that are already there and never
# overwrites ~/.voice-server/config.json.
set -euo pipefail

cd "$(dirname "$0")/.."

if [ "$(uname -s)" != "Darwin" ]; then
  echo "This script is for the Mac mini (macOS)." >&2
  exit 1
fi
if ! command -v brew >/dev/null; then
  echo "Homebrew is needed first: https://brew.sh" >&2
  exit 1
fi

echo "==> Installing tools with Homebrew (go, ffmpeg, whisper-cpp, uv, jq)"
brew install go ffmpeg whisper-cpp uv jq

fetch() { # fetch URL DEST
  if [ -s "$2" ]; then
    echo "    have $2"
  else
    echo "    downloading $2"
    curl -fL --progress-bar -o "$2.part" "$1"
    mv "$2.part" "$2"
  fi
}

echo "==> Downloading models (about 820 MB in total)"
mkdir -p ~/models/whisper ~/models/kokoro
fetch https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.en.bin \
  ~/models/whisper/ggml-small.en.bin
fetch https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.1/kokoro-v1.0.onnx \
  ~/models/kokoro/kokoro-v1.0.onnx
fetch https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.1/voices-v1.0.bin \
  ~/models/kokoro/voices-v1.0.bin

echo "==> Installing the Kokoro sidecar's Python packages (tts/.venv)"
uv sync --project tts

echo "==> Config"
# 0700: other macOS accounts must not read the config, log or recordings
# (security review S5).
mkdir -p ~/.voice-server
chmod 700 ~/.voice-server
if [ -e ~/.voice-server/config.json ]; then
  echo "    keeping existing ~/.voice-server/config.json"
else
  cp config.example.json ~/.voice-server/config.json
  # Fill in the tool paths found on this machine.
  for t in ffmpeg whisper-cli uv claude; do
    p=$(command -v "$t" || true)
    key=$t; [ "$t" = whisper-cli ] && key=whisper
    if [ -n "$p" ]; then
      /usr/bin/sed -i '' "s|\"$key\": \"[^\"]*\"|\"$key\": \"$p\"|" ~/.voice-server/config.json
    fi
  done
  echo "    wrote ~/.voice-server/config.json"
  echo "    EDIT repos[] in it to the real checkout paths on this Mac before serving."
fi
chmod 600 ~/.voice-server/config.json

echo "==> Checking whisper-cli flags (-m -f -l -nt -np are used)"
whisper-cli --help 2>&1 | grep -E -- '(^|\s)-(m|f|l|nt|np)[ ,]' || \
  echo "    WARNING: could not find the expected flags; compare with internal/stt/whisper.go"

echo "==> Building voiceserver"
go build -o voiceserver ./cmd/voiceserver

echo "==> doctor"
./voiceserver doctor || {
  echo
  echo "Fix the FAIL lines above (often repos[] or a tool path in ~/.voice-server/config.json), then run:"
  echo "  ./voiceserver doctor && ./voiceserver doctor -live"
  exit 1
}
echo
echo "Next: ./voiceserver doctor -live   (one real Claude call, uses a little usage)"
echo "Then: ./scripts/phase1-timing.sh"
