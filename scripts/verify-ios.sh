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
run_dir=$(mktemp -d "$ios_validation_root/run.XXXXXXXX")
test_seconds="${FENNEC_VERIFY_TEST_SECONDS:-180}"
exec 9>&-
exec bash scripts/with-ios-simulator.sh "$device" xcodebuild \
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
