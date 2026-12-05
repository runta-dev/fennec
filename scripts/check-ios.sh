#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="/opt/homebrew/bin:$HOME/go/bin:$PATH"
if [ "${FENNEC_CI_GUARD_ACTIVE:-}" != 1 ]; then
  exec sh scripts/ci-guard.sh --label ios -- bash scripts/check-ios.sh "$@"
fi
export FENNEC_TEST_MODE=1
export GOMAXPROCS="${GOMAXPROCS:-2}"
export GOFLAGS="${GOFLAGS:--p=2}"
# gomobile bind runs `go mod tidy` in a temporary module and hits GOPROXY.
# On Jarvis, proxy.golang.org can time out; probe quickly and prefer goproxy.cn
# with fallback when proxy.golang.org is unreachable (FEN-1021).
if [ -z "${GOPROXY:-}" ]; then
  if curl -sfI --max-time 3 https://proxy.golang.org/ >/dev/null 2>&1; then
    export GOPROXY="https://proxy.golang.org|https://goproxy.cn,direct"
  else
    export GOPROXY="https://goproxy.cn|https://proxy.golang.org,direct"
  fi
fi
. ./scripts/ios-validation-settings.sh
output="$ios_validation_root"
mkdir -p "$output"
export FENNEC_DEV_STORAGE_DIR="$output"
. ./scripts/macos-build-pool.sh
tag=ci-ios
sha=$(git rev-parse HEAD)
pool_acquire
trap 'result=$?; pool_event "finished:$result"' EXIT
command -v gomobile >/dev/null || go install golang.org/x/mobile/cmd/gomobile 9>&-
command -v gobind >/dev/null || go install golang.org/x/mobile/cmd/gobind 9>&-
make ios 9>&-
device=$(xcrun simctl list devices available -j | jq -r '[.devices[][] | select(.name == "Fennec Nightly Tests")][0].udid // empty')
if [ -z "$device" ]; then
  device_type="${FENNEC_NIGHTLY_DEVICE_TYPE:-com.apple.CoreSimulator.SimDeviceType.iPhone-18-Pro}"
  # Xcode can install device-specific runtimes (e.g. iOS-27-2-iPhone19-4) with
  # the same version as the general one; only pick a runtime that runs device_type.
  runtime=$(xcrun simctl list runtimes -j | jq -r --arg type "$device_type" '[.runtimes[] | select(.isAvailable and (.identifier | contains("iOS")) and any(.supportedDeviceTypes[]?; .identifier == $type))] | sort_by(.version | split(".") | map(tonumber)) | last | .identifier // empty')
  [ -n "$runtime" ] || { echo "No available iOS Simulator runtime for $device_type" >&2; exit 1; }
  device=$(xcrun simctl create 'Fennec Nightly Tests' "$device_type" "$runtime")
fi
# Start every run from a clean simulator: UI tests that sign in leave the
# app signed in, and a booted leftover device keeps that state (FEN-828).
xcrun simctl shutdown "$device" >/dev/null 2>&1 || true
xcrun simctl erase "$device"
# No CODE_SIGNING_ALLOWED=NO: the project ad-hoc signs simulator builds, and
# an unsigned app gets a Keychain error at launch, which the sign-in page
# shows as "Couldn't save your sign-in" (FEN-828). -collect-test-diagnostics
# never: a failing run otherwise spends up to 10 minutes on simctl diagnose;
# the result bundle still keeps each test's logs.
# The performance suites belong to scripts/ios-perf-guard, which runs them
# with its own fixture in /tmp/fennec-ios-perf (owned by that user, 0700).
bash scripts/verify-ios.sh "$device" \
  -skip-testing:FennecTests/IOSPerformanceBenchmarkTests \
  -skip-testing:FennecUITests/IOSLaunchPerformanceUITests 9>&-
