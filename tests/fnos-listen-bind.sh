#!/usr/bin/env bash
# Regression test for the fnOS install-wizard IPv6 bind wiring.
#
# fnOS store review rejected 0.17.1 because the package never passed
# NVR_LISTEN_HOST to the container, so the web (9090), RTSP (8554) and FTP
# (2121) listeners stayed on Go's dual-stack "::" wildcard even though the
# release notes claimed IPv4-only. This test drives the real lifecycle script
# with a stubbed docker and asserts the bind host it passes for each wizard
# value, and checks that the wizard actually declares the switch.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MAIN="$ROOT/deploy/fnos/cmd/main"
NATIVE_MAIN="$ROOT/deploy/fnos-native/cmd/main"
WIZARD="$ROOT/deploy/fnos/wizard/install"

fail() { echo "FAIL: $*" >&2; exit 1; }

# --- 1. The install wizard must expose the switch, defaulting to off. --------
python3 - "$WIZARD" <<'PY'
import json, sys
steps = json.load(open(sys.argv[1], encoding="utf-8-sig"))
items = [item for step in steps for item in step.get("items", [])]
matches = [item for item in items if item.get("field") == "wizard_ipv6"]
if not matches:
    raise SystemExit("wizard/install has no wizard_ipv6 field")
item = matches[0]
# MUST be a select, not a switch: the fnOS Switch control treats any non-empty
# initValue string ("false" included) as truthy and renders ON by default.
# Verified in the real fnOS App Center UI on 2026-12-23.
if item.get("type") != "select":
    raise SystemExit(f"wizard_ipv6 must be a select (switch renders ON for a string initValue), got {item.get('type')!r}")
init = item.get("initValue")
# fnpack's schema validates initValue as a STRING (a JSON boolean fails the
# whole package build: 'File "install" is not valid due to JSON format or
# content validation failure').
if init != "0":
    raise SystemExit(f"wizard_ipv6 must default to the off option \"0\", got initValue={init!r}")
values = {opt.get("value") for opt in item.get("options", [])}
if not {"0", "1"} <= values:
    raise SystemExit(f"wizard_ipv6 options must contain 0 and 1, got {sorted(values)}")
PY

# --- 2. cmd/main must pass the resolved host to docker run. ------------------
run_start() {
  local ipv6="$1" tmp log out
  tmp="$(mktemp -d)"
  mkdir -p "$tmp/bin" "$tmp/pkgvar" "$tmp/appdest"
  cat > "$tmp/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$DOCKER_LOG"
case "$1" in
  inspect)
    if [ -f "$DOCKER_RUN_MARK" ]; then echo true; else echo false; fi
    ;;
  run)
    touch "$DOCKER_RUN_MARK"
    ;;
esac
exit 0
DOCKER
  chmod +x "$tmp/bin/docker"
  # The start branch sleeps 2s to let the container come up; skip that in tests.
  printf '#!/usr/bin/env bash\nexit 0\n' > "$tmp/bin/sleep"
  chmod +x "$tmp/bin/sleep"

  log="$tmp/docker.log"
  : > "$log"
  local env_args=(
    "PATH=$tmp/bin:$PATH"
    "TRIM_PKGVAR=$tmp/pkgvar"
    "TRIM_APPDEST=$tmp/appdest"
    "TRIM_SYS_ARCH=amd64"
    "wizard_port=9090"
    "DOCKER_LOG=$log"
    "DOCKER_RUN_MARK=$tmp/run.marker"
  )
  [ -n "$ipv6" ] && env_args+=("wizard_ipv6=$ipv6")
  env "${env_args[@]}" bash "$MAIN" start >/dev/null 2>&1 \
    || fail "cmd/main start exited non-zero (wizard_ipv6=${ipv6:-<unset>})"
  out="$(cat "$log")"
  rm -rf "$tmp"
  printf '%s' "$out"
}

assert_host() { # assert_host <wizard value> <expected host>
  local ipv6="$1" want="$2" log
  log="$(run_start "$ipv6")"
  grep -Fq -- "-e NVR_LISTEN_HOST=$want" <<<"$log" \
    || fail "wizard_ipv6=${ipv6:-<unset>}: expected NVR_LISTEN_HOST=$want, docker args were: $log"
  grep -Fq -- "-e NVR_LISTEN_PORT=9090" <<<"$log" \
    || fail "wizard_ipv6=${ipv6:-<unset>}: NVR_LISTEN_PORT missing from docker args: $log"
}

assert_host "" "0.0.0.0"      # upgrade path: no wizard value -> IPv4 only
assert_host "0" "0.0.0.0"    # explicitly off
assert_host "false" "0.0.0.0" # switch serialized as a boolean string
assert_host "1" "::"         # opted in
assert_host "true" "::"      # switch serialized as a boolean string

# --- 3. The native package must not fall back to the dual-stack wildcard. ---
grep -Fq 'NVR_LISTEN_HOST' "$NATIVE_MAIN" \
  || fail "deploy/fnos-native/cmd/main does not set NVR_LISTEN_HOST"

echo "fnos-listen-bind: OK"