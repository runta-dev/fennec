#!/bin/bash
set -euo pipefail
export PATH="/opt/homebrew/bin:$HOME/go/bin:$PATH"
export GOMAXPROCS="${GOMAXPROCS:-4}"
export GOFLAGS="${GOFLAGS:--p=4}"
cd "$(dirname "$0")/../.."
output="${FENNEC_TELEMETRY_RESULTS:-$HOME/.cache/fennec-ios-telemetry}"
mkdir -p "$output"
stamp=$(date +%Y%m%d-%H%M%S)
result="$output/$stamp.xcresult"
log="$output/$stamp.log"
echo "TELEMETRY_RESULTS=$result"
echo "TELEMETRY_SOURCE=$(git rev-parse HEAD)"
make ios
device=$(xcrun simctl list devices available -j | jq -r '[.devices[][] | select(.name == "Fennec Telemetry Tests")][0].udid // empty')
if [ -z "$device" ]; then
    device=$(xcrun simctl create 'Fennec Telemetry Tests' com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro)
fi
export SIMCTL_CHILD_FENNEC_TELEMETRY_LIVE_TEST="${FENNEC_TELEMETRY_LIVE_TEST:-0}"
export TEST_RUNNER_FENNEC_TELEMETRY_LIVE_TEST="${FENNEC_TELEMETRY_LIVE_TEST:-0}"
selection=(-only-testing:FennecTests/TelemetryTests -only-testing:FennecUITests/TelemetryUITests)
if [ "${1:-}" = "ui" ]; then
    selection=(-only-testing:FennecUITests/TelemetryUITests)
fi
if bash scripts/with-ios-simulator.sh "$device" xcodebuild \
    -project ios/Fennec.xcodeproj -scheme Fennec \
    -destination "platform=iOS Simulator,id=$device" \
    -derivedDataPath "$output/DerivedData" -resultBundlePath "$result" \
    -parallel-testing-enabled NO \
    -jobs 4 \
    -skipPackagePluginValidation -skipMacroValidation \
    "${selection[@]}" \
    CODE_SIGNING_ALLOWED=NO test > "$log" 2>&1; then
    tail -45 "$log"
else
    tail -100 "$log"
    exit 1
fi
xcrun xcresulttool export attachments --path "$result" --output-path "$output/$stamp-attachments"
