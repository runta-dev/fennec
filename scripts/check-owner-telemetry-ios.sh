#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="/opt/homebrew/bin:$HOME/go/bin:$PATH"
export FENNEC_TEST_MODE=1
export GOMAXPROCS=2
export GOFLAGS=-p=2
output="$HOME/.cache/fennec-owner-telemetry-qa"
mkdir -p "$output"
curl -fsS --max-time 5 http://127.0.0.1:18746/qa/evidence | jq -e '.project == "telemetry-qa"' >/dev/null
make ios
device=$(xcrun simctl list devices available -j | jq -r '[.devices[][] | select(.name == "FEN-846 Owner Telemetry")][0].udid // empty')
if [ -z "$device" ]; then
  device_type=com.apple.CoreSimulator.SimDeviceType.iPhone-18-Pro
  runtime=$(xcrun simctl list runtimes -j | jq -r --arg type "$device_type" '[.runtimes[] | select(.isAvailable and any(.supportedDeviceTypes[]?; .identifier == $type))] | sort_by(.version | split(".") | map(tonumber)) | last | .identifier // empty')
  device=$(xcrun simctl create 'FEN-846 Owner Telemetry' "$device_type" "$runtime")
fi
bash scripts/with-ios-simulator.sh "$device" xcodebuild \
  -project ios/Fennec.xcodeproj -scheme Fennec \
  -destination "platform=iOS Simulator,id=$device" \
  -derivedDataPath "$output/DerivedData" \
  -resultBundlePath "$output/$(date +%Y%m%d-%H%M%S)-$$.xcresult" \
  -parallel-testing-enabled NO -jobs 4 \
  -skipPackagePluginValidation -skipMacroValidation \
  -only-testing:FennecTests/TelemetryTests \
  -only-testing:FennecUITests/TelemetryUITests/testInstalledOwnerReplyChain \
  CODE_SIGNING_ALLOWED=NO test
