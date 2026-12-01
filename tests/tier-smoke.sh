#!/usr/bin/env bash
# Tiny-tier smoke (#1230 part 2): boot the real binary with the tiny budget
# profile and assert the idle footprint stays inside the low-end envelope.
#
# This is deliberately an idle smoke, not a recording benchmark: it catches
# gross regressions (a dependency that doubles the heap, a cache budget that
# ignores the tier, a config default that spins up per-camera buffers at boot)
# without needing cameras or ffmpeg on the runner. A synthetic-stream variant
# belongs to the soak job (#1222), where flakiness has somewhere to live.
set -euo pipefail

# CI builds the Go binary without the SPA (no npm build in this job), and the
# server deliberately refuses to start with an empty embedded UI. This smoke
# exercises the HTTP API and memory footprint, not the web assets, so opt into
# the documented headless mode.
export NVR_ALLOW_EMPTY_UI="${NVR_ALLOW_EMPTY_UI:-1}"

BIN="${BIN:-/tmp/mibee-nvr}"
PORT="${SMOKE_PORT:-19090}"
LIMIT_KB="${SMOKE_RSS_LIMIT_KB:-204800}" # 200 MiB
DIR="$(mktemp -d)"
PID=""

cleanup() {
  if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  rm -rf "$DIR"
}
trap cleanup EXIT

"$BIN" init \
  --data-dir "$DIR/data" \
  --listen "127.0.0.1:$PORT" \
  --password "smoke-test-password" \
  --config "$DIR/nvr.yaml" >/dev/null

"$BIN" --config "$DIR/nvr.yaml" >"$DIR/nvr.log" 2>&1 &
PID=$!

ready=""
for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1; then
    ready=1
    break
  fi
  if ! kill -0 "$PID" 2>/dev/null; then
    # wait returns the child's exit status; under set -e a bare wait aborts the
    # script here and swallows the very diagnostics we need.
    code=0
    wait "$PID" 2>/dev/null || code=$?
    echo "NVR exited during startup (exit=$code):"
    tail -200 "$DIR/nvr.log"
    exit 1
  fi
  sleep 0.5
done
if [ -z "$ready" ]; then
  echo "NVR did not answer /api/health within 30s:"
  tail -200 "$DIR/nvr.log"
  exit 1
fi

# Let startup work settle (discovery listeners, initial sweeps) before sampling.
sleep 2

rss_kb=$(awk '/^VmRSS:/ {print $2}' "/proc/$PID/status")
echo "tier-smoke: rss_kb=$rss_kb limit_kb=$LIMIT_KB"
if [ -z "$rss_kb" ]; then
  echo "could not read VmRSS for pid $PID"
  exit 1
fi
if [ "$rss_kb" -gt "$LIMIT_KB" ]; then
  echo "idle RSS $rss_kb kB exceeds the tiny-tier envelope $LIMIT_KB kB"
  exit 1
fi
echo "tier-smoke: OK"
