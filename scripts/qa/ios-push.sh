#!/bin/bash
# FEN-830 simulator acceptance for Lock Screen notifications. Runs on a macOS
# worker: `fennec-terminal build-exec --platform macos -- bash scripts/qa/ios-push.sh`.
#
# 1. PushNotificationsTests (token format, payload -> thread).
# 2. PushSelfTestUITests: the simulator registers with the real APNs sandbox
#    and trades its token at the test Worker for a handle (ad-hoc signed, so
#    the aps-environment entitlement is in the build).
# 3. Sends one notification through the test Worker's /api/push/send, the
#    same route the board uses, and screenshots the simulator with it.
#
# Owns only the "Fennec Push Tests" simulator. Results: ~/.cache/fennec-ios-push.
set -euo pipefail
export PATH="/opt/homebrew/bin:$HOME/go/bin:$PATH"
export GOMAXPROCS="${GOMAXPROCS:-4}" GOFLAGS="${GOFLAGS:--p=4}"
cd "$(dirname "$0")/../.."
worker="${PUSH_WORKER:-https://fennec-website-test.runta-inc.workers.dev}"
output="$HOME/.cache/fennec-ios-push/$(date +%Y%m%d-%H%M%S)"
mkdir -p "$output"
echo "PUSH_RESULTS=$output"
echo "PUSH_SOURCE=$(git rev-parse HEAD)"
make ios > "$output/make.log" 2>&1 || { tail -40 "$output/make.log"; exit 1; }

device=$(xcrun simctl list devices available -j | jq -r '[.devices[][] | select(.name == "Fennec Push Tests")][0].udid // empty')
if [ -z "$device" ]; then
    base=$(xcrun simctl list devices available -j | jq -r '[.devices[][] | select(.name == "iPhone 18 Pro")][0].udid // empty')
    device=$(xcrun simctl clone "$base" 'Fennec Push Tests')
fi
echo "PUSH_DEVICE=$device"
xcrun simctl shutdown "$device" >/dev/null 2>&1 || true
xcrun simctl erase "$device"

common=(-project ios/Fennec.xcodeproj -scheme Fennec -destination "platform=iOS Simulator,id=$device"
    -derivedDataPath "$HOME/.cache/fennec-ios-push/DerivedData" -parallel-testing-enabled NO -jobs 4
    -skipPackagePluginValidation -skipMacroValidation)

echo "== unit tests"
bash scripts/with-ios-simulator.sh "$device" xcodebuild "${common[@]}" -resultBundlePath "$output/unit.xcresult" \
    -only-testing:FennecTests/PushNotificationsTests CODE_SIGNING_ALLOWED=NO test > "$output/unit.log" 2>&1 \
    || { tail -60 "$output/unit.log"; exit 1; }
grep -E "Executed [0-9]+ tests" "$output/unit.log" | tail -1

echo "== APNs sandbox registration on the simulator"
xcrun simctl boot "$device" 2>/dev/null || true
xcrun simctl bootstatus "$device" -b >/dev/null
export TEST_RUNNER_PUSH_WORKER_URL="$worker/api/push/register"
xcodebuild "${common[@]}" -resultBundlePath "$output/ui.xcresult" \
    -only-testing:FennecUITests/PushSelfTestUITests \
    CODE_SIGN_STYLE=Manual CODE_SIGN_IDENTITY=- DEVELOPMENT_TEAM= test > "$output/ui.log" 2>&1 \
    || { tail -80 "$output/ui.log"; exit 1; }
grep -E "Executed [0-9]+ tests" "$output/ui.log" | tail -1
codesign -d --entitlements :- "$(find "$HOME/.cache/fennec-ios-push/DerivedData/Build/Products" -path '*iphonesimulator/Fennec.app' -maxdepth 3 | head -1)" 2>/dev/null \
    | grep -A1 aps-environment || echo "WARN: no aps-environment in the simulator build's entitlements"

# xcodebuild may have shut the simulator down after the test.
xcrun simctl boot "$device" 2>/dev/null || true
xcrun simctl bootstatus "$device" -b >/dev/null
container=$(xcrun simctl get_app_container "$device" com.runta.fennec.ios data)
handle=$(cat "$container/Documents/push-handle.txt")
echo "handle: ${#handle} characters (not printed)"

echo "== notification through the Worker"
xcrun simctl launch "$device" com.apple.Preferences >/dev/null 2>&1 || true
sleep 2
status=$(curl -s -o "$output/send.json" -w '%{http_code}' -X POST "$worker/api/push/send" -H 'content-type: application/json' \
    --data "{\"handle\":\"$handle\",\"title\":\"在等 Shiqis-MacBook-Pro\",\"body\":\"FEN-830 等 Mac 推送提醒：这台 Mac 合盖或离线了，开盖或恢复联网后会自动继续。\",\"project\":\"fennec-c98514\",\"number\":830}")
echo "send: HTTP $status $(cat "$output/send.json")"
[ "$status" = 200 ]
sleep 4
xcrun simctl io "$device" screenshot "$output/banner.png" >/dev/null
echo "PUSH_SCREENSHOT=$output/banner.png"
xcrun simctl shutdown "$device" >/dev/null 2>&1 || true
