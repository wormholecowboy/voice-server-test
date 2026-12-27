#!/bin/bash
# Phase 3 Task 7: run the voice server as a LaunchAgent on the Mac mini.
# Run from this repo's checkout:
#   ./deploy/launchd.sh install     build, write the plist, load it (again)
#   ./deploy/launchd.sh restart     build and restart with the new binary
#   ./deploy/launchd.sh uninstall   stop it and remove the plist
#   ./deploy/launchd.sh status      show what launchd knows about it
# Logs: tail -f ~/.voice-server/voiceserver.log
set -euo pipefail

cd "$(dirname "$0")/.."

LABEL=com.wormholecowboy.voiceserver
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
TARGET="gui/$(id -u)"

if [ "$(uname -s)" != "Darwin" ]; then
  echo "This script is for the Mac mini (macOS)." >&2
  exit 1
fi

build() {
  echo "==> Building ./voiceserver"
  go build -o voiceserver ./cmd/voiceserver
}

loaded() {
  launchctl print "$TARGET/$LABEL" >/dev/null 2>&1
}

case "${1:-}" in
  install)
    build
    if [ ! -e "$HOME/.voice-server/config.json" ]; then
      echo "No ~/.voice-server/config.json yet: run ./scripts/setup-mac.sh first." >&2
      exit 1
    fi
    echo "==> Checking the setup (voiceserver doctor)"
    ./voiceserver doctor || { echo "doctor found a problem; fix it, then install again." >&2; exit 1; }
    mkdir -p "$HOME/Library/LaunchAgents" "$HOME/.voice-server"
    # Other macOS accounts must not read the config or log (security review S5).
    # launchd appends to the log, so making it here first fixes its mode
    # on a first install too.
    chmod 700 "$HOME/.voice-server"
    chmod 600 "$HOME/.voice-server/config.json"
    touch "$HOME/.voice-server/voiceserver.log"
    chmod 600 "$HOME/.voice-server/voiceserver.log"
    echo "==> Writing $PLIST"
    sed -e "s|__HOME__|$HOME|g" -e "s|__CHECKOUT__|$PWD|g" "deploy/$LABEL.plist" > "$PLIST"
    plutil -lint "$PLIST"
    if loaded; then
      echo "==> Unloading the old one first"
      launchctl bootout "$TARGET/$LABEL" || true
      sleep 1
    fi
    echo "==> Loading it"
    launchctl bootstrap "$TARGET" "$PLIST"
    echo "Done. Check: curl -s http://127.0.0.1:8080/healthz ; tail -f ~/.voice-server/voiceserver.log"
    ;;
  restart)
    if ! loaded; then
      echo "$LABEL is not loaded: run ./deploy/launchd.sh install first." >&2
      exit 1
    fi
    build
    echo "==> Restarting with the new binary"
    launchctl kickstart -k "$TARGET/$LABEL"
    ;;
  uninstall)
    if loaded; then
      echo "==> Stopping it"
      launchctl bootout "$TARGET/$LABEL" || true
    fi
    rm -f "$PLIST"
    echo "Removed $PLIST. ~/.voice-server (config, logs, audio) is left as it is."
    ;;
  status)
    launchctl print "$TARGET/$LABEL" | grep -E 'state =|pid =|last exit code' || echo "not loaded"
    ;;
  *)
    echo "usage: $0 install|restart|uninstall|status" >&2
    exit 2
    ;;
esac
