#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [ "${FENNEC_CI_GUARD_ACTIVE:-}" != 1 ]; then
  exec sh scripts/ci-guard.sh --label ios -- bash scripts/verify-ios.sh "$@"
fi
device=${1:?usage: verify-ios.sh owned-simulator-uuid [xcodebuild test filters]}
shift
export FENNEC_TEST_MODE=1
. scripts/ios-validation-settings.sh
for argument in "$@"; do
  case "$argument" in
    -derivedDataPath|-resultBundlePath|-test-timeouts-enabled|-default-test-execution-time-allowance|-maximum-test-execution-time-allowance|-collect-test-diagnostics|CODE_SIGN*)
      echo "Use the shared CI validation settings; cannot override $argument" >&2
      exit 2
      ;;
  esac
done
# Keep only the 2 most recent validation runs when xcodebuild is idle so
# DerivedData (~900 MiB per run) cannot fill the internal disk. With no run
# left (the build pool's disk reclaim removes them) ls fails, and under
# pipefail that ended the script with a bare exit 1 (FEN-1251).
if ! pgrep -u "$(id -u)" -x xcodebuild >/dev/null 2>&1; then
  { ls -dt "$ios_validation_root"/run.* 2>/dev/null || true; } | tail -n +3 | while IFS= read -r stale_run; do
    [ -d "$stale_run" ] && [ ! -L "$stale_run" ] && rm -rf "$stale_run" || true
  done
fi
run_dir=$(mktemp -d "$ios_validation_root/run.XXXXXXXX")
test_seconds="${FENNEC_VERIFY_TEST_SECONDS:-180}"
exec 9>&-
# Resolve Swift packages before booting the simulator, retrying transient
# GitHub HTTP/2 or network glitches on Jarvis (FEN-1016).
resolve_ok=0
for attempt in 1 2 3; do
  if GIT_HTTP_VERSION=HTTP/1.1 xcodebuild -resolvePackageDependencies \
    -project ios/Fennec.xcodeproj -scheme Fennec \
    -derivedDataPath "$run_dir/DerivedData" \
    -skipPackagePluginValidation -skipMacroValidation; then
    resolve_ok=1
    break
  fi
  if [ "$attempt" -lt 3 ]; then
    echo "SwiftPM resolve failed (attempt $attempt/3); retrying in 15s..." >&2
    sleep 15
  fi
done
if [ "$resolve_ok" != 1 ]; then
  exit 74
fi
# Idle-wait diagnostics for UI tests (FEN-1251): when XCTest waits 60s for the
# app to go idle, print the app's running animations and this computer's load.
# Observation only. Off with FENNEC_IOS_IDLE_DIAG=0 or when only unit tests run.
diag=()
if [ "${FENNEC_IOS_IDLE_DIAG:-1}" != 0 ]; then
  diag=(bash scripts/ios-idle-diag.sh "$run_dir")
  for argument in "$@"; do
    case "$argument" in -only-testing:*) diag=() ;; esac
  done
  for argument in "$@"; do
    case "$argument" in -only-testing:FennecUITests*) diag=(bash scripts/ios-idle-diag.sh "$run_dir") ;; esac
  done
fi
exec bash scripts/with-ios-simulator.sh "$device" ${diag[@]+"${diag[@]}"} xcodebuild \
  -project ios/Fennec.xcodeproj -scheme Fennec \
  -destination "platform=iOS Simulator,id=$device" \
  -derivedDataPath "$run_dir/DerivedData" -resultBundlePath "$run_dir/tests.xcresult" \
  -parallel-testing-enabled NO -jobs 4 \
  -skipPackagePluginValidation -skipMacroValidation \
  -test-timeouts-enabled YES \
  -default-test-execution-time-allowance "$test_seconds" \
  -maximum-test-execution-time-allowance "$test_seconds" \
  -collect-test-diagnostics never CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=- \
  "$@" test
