#!/bin/sh
set -eu
device=${1:?usage: with-ios-simulator.sh device-uuid command args...}
shift
[ "$#" -gt 0 ]
export FENNEC_SIMULATOR_UDID="$device"
booted=0
cleanup() {
  if [ "$booted" = 1 ]; then xcrun simctl shutdown "$device" >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if xcrun simctl boot "$device"; then
  booted=1
  # Under scripts/ci-guard.sh, a cancelled step's simulator is shut down
  # even when this script is killed before its cleanup runs (FEN-923).
  if [ -n "${FENNEC_CI_GUARD_SIMULATORS:-}" ]; then printf '%s\n' "$device" >> "$FENNEC_CI_GUARD_SIMULATORS"; fi
fi
xcrun simctl bootstatus "$device" -b
# Run the command as a child and pass INT/TERM on to it: run in the
# foreground, a cancelled CI step left xcodebuild running on its own,
# holding the only build slot until it finished (FEN-828).
"$@" &
child=$!
trap 'kill -INT "$child" 2>/dev/null; wait "$child" || true; exit 130' INT
trap 'kill -TERM "$child" 2>/dev/null; wait "$child" || true; exit 143' TERM
wait "$child"
