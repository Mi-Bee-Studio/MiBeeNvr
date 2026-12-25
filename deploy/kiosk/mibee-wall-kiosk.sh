#!/bin/sh
# MiBee wall kiosk launcher.
#
# Starts a fullscreen Chromium on the wall and keeps it signed in. Intended for
# a dedicated screen (TV, touch panel, signage). The SPA is opened with
# ?kiosk=1: the app header and the wall toolbar hide themselves and the grid
# fits the screen without stretching. The chrome comes back from the top edge,
# a tap, or the H key.
#
# Configuration: ~/.config/mibee-wall/kiosk.env (see kiosk.env.example).
# Dependencies: chromium + Node.js 22 or newer (built-in WebSocket).
set -u

CONF="${MIBEE_KIOSK_CONF:-$HOME/.config/mibee-wall/kiosk.env}"
if [ -r "$CONF" ]; then
  # shellcheck disable=SC1090
  . "$CONF"
fi

: "${NVR_URL:?NVR_URL is required (e.g. http://192.168.1.10:9090)}"
NVR_URL="${NVR_URL%/}"
: "${NVR_USER:=admin}"
: "${NVR_PASS:?NVR_PASS is required}"
: "${CDP_PORT:=9222}"
: "${PROFILE_DIR:=$HOME/.cache/mibee-wall/chromium-profile}"
: "${WAYLAND_DISPLAY:=wayland-0}"
: "${XDG_RUNTIME_DIR:=/run/user/$(id -u)}"
export WAYLAND_DISPLAY XDG_RUNTIME_DIR

CHROMIUM_BIN="${CHROMIUM_BIN:-}"
if [ -z "$CHROMIUM_BIN" ]; then
  for candidate in /usr/lib/chromium/chromium chromium chromium-browser google-chrome; do
    if command -v "$candidate" >/dev/null 2>&1; then CHROMIUM_BIN="$candidate"; break; fi
  done
fi
if [ -z "$CHROMIUM_BIN" ]; then
  echo "mibee-wall: chromium not found" >&2
  exit 1
fi

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
BOOTSTRAP="$SCRIPT_DIR/kiosk-bootstrap.mjs"
mkdir -p "$(dirname "$PROFILE_DIR")"

# Autostart can race the compositor; wait for its socket (max 60s).
i=0
while [ ! -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY" ] && [ "$i" -lt 60 ]; do
  sleep 1
  i=$((i + 1))
done

while true; do
  if ! pgrep -f "user-data-dir=$PROFILE_DIR" >/dev/null 2>&1; then
    # Launch the binary directly where possible: the Debian/RPi wrapper adds
    # --force-renderer-accessibility and extension flags that a wall does not
    # need and that cost CPU.
    "$CHROMIUM_BIN" \
      --user-data-dir="$PROFILE_DIR" \
      --remote-debugging-port="$CDP_PORT" \
      --remote-debugging-address=127.0.0.1 \
      --remote-allow-origins='*' \
      --ozone-platform=wayland \
      --password-store=basic \
      --kiosk \
      --noerrdialogs --disable-infobars --disable-session-crashed-bubble \
      --no-first-run --no-default-browser-check \
      --autoplay-policy=no-user-gesture-required \
      --enable-gpu-rasterization --use-angle=gles \
      --disable-dev-shm-usage \
      about:blank >/dev/null 2>&1 &
  fi
  NVR_URL="$NVR_URL" NVR_USER="$NVR_USER" NVR_PASS="$NVR_PASS" CDP_PORT="$CDP_PORT" node "$BOOTSTRAP" || true
  # The bootstrap exits on any CDP timeout / unresponsive renderer. Kill the
  # (possibly wedged) browser so the next iteration starts a clean pair —
  # leaving Chromium alive would reconnect the watchdog to the same stuck tab.
  pkill -f "user-data-dir=$PROFILE_DIR" 2>/dev/null || true
  sleep 5
done