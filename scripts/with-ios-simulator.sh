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
if xcrun simctl boot "$device"; then booted=1; fi
xcrun simctl bootstatus "$device" -b
"$@"
