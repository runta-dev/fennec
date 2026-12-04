#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
trap 'result=$?; printf "\nLONG_VERIFY_COMPLETE {\"event\":\"completed\",\"exit_code\":%s,\"reason\":\"ios-setup-error\"}\n" "$result"' EXIT
printf 'LONG_VERIFY phase=startup step=ios-settings\n'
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
exec bash scripts/long-verify.sh --xcode --device "$device" \
  --startup "${FENNEC_VERIFY_STARTUP:-20m}" --total "${FENNEC_VERIFY_TOTAL:-60m}" \
  --idle "${FENNEC_VERIFY_IDLE:-5m}" --test "${FENNEC_VERIFY_TEST_SECONDS:-180}s" \
  --diagnostics "${FENNEC_VERIFY_DIAGNOSTICS:-30s}" --output "$run_dir/watchdog" -- \
  bash scripts/with-ios-simulator.sh "$device" xcodebuild \
  -project ios/Fennec.xcodeproj -scheme Fennec \
  -destination "platform=iOS Simulator,id=$device" \
  -derivedDataPath "$run_dir/DerivedData" -resultBundlePath "$run_dir/tests.xcresult" \
  -parallel-testing-enabled NO -jobs 4 \
  -skipPackagePluginValidation -skipMacroValidation \
  -test-timeouts-enabled YES \
  -default-test-execution-time-allowance "${FENNEC_VERIFY_TEST_SECONDS:-180}" \
  -maximum-test-execution-time-allowance "${FENNEC_VERIFY_TEST_SECONDS:-180}" \
  -collect-test-diagnostics never CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=- \
  "$@" test
