#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="/opt/homebrew/bin:$HOME/go/bin:$PATH"
export FENNEC_TEST_MODE=1
export GOMAXPROCS="${GOMAXPROCS:-2}"
export GOFLAGS="${GOFLAGS:--p=2}"
cache_root="$HOME/.cache/fennec-ci"
if [ -L "$cache_root" ] && [ ! -d "$cache_root" ]; then
  cache_root="$HOME/.cache/fennec-ci-internal"
  export FENNEC_DEV_SLOTS=1
fi
output="$cache_root/ios"
mkdir -p "$output"
export FENNEC_DEV_STORAGE_DIR="$output"
. ./scripts/macos-build-pool.sh
tag=ci-ios
sha=$(git rev-parse HEAD)
pool_acquire
trap 'result=$?; pool_event "finished:$result"' EXIT
command -v gomobile >/dev/null || go install golang.org/x/mobile/cmd/gomobile
command -v gobind >/dev/null || go install golang.org/x/mobile/cmd/gobind
make ios
device=$(xcrun simctl list devices available -j | jq -r '[.devices[][] | select(.name == "Fennec Nightly Tests")][0].udid // empty')
if [ -z "$device" ]; then
  runtime=$(xcrun simctl list runtimes -j | jq -r '[.runtimes[] | select(.isAvailable and (.identifier | contains("iOS")))] | sort_by(.version | split(".") | map(tonumber)) | last | .identifier // empty')
  [ -n "$runtime" ] || { echo 'No available iOS Simulator runtime' >&2; exit 1; }
  device=$(xcrun simctl create 'Fennec Nightly Tests' "${FENNEC_NIGHTLY_DEVICE_TYPE:-com.apple.CoreSimulator.SimDeviceType.iPhone-18-Pro}" "$runtime")
fi
bash scripts/with-ios-simulator.sh "$device" xcodebuild \
  -project ios/Fennec.xcodeproj -scheme Fennec \
  -destination "platform=iOS Simulator,id=$device" \
  -derivedDataPath "$output/DerivedData" \
  -resultBundlePath "$output/$(date +%Y%m%d-%H%M%S)-$$.xcresult" \
  -parallel-testing-enabled NO -jobs 4 \
  -skipPackagePluginValidation -skipMacroValidation \
  CODE_SIGNING_ALLOWED=NO test
