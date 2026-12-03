#!/usr/bin/env bash
set -euo pipefail
export PATH="$HOME/go/bin:/opt/homebrew/bin:$PATH"
tree=$1
device=$2
derived=$3
logs=$4
source_sha=$5
directory=/tmp/fennec-ios-perf
mkdir -p "$logs" "$directory"
chmod 700 "$directory"
rm -f "$directory/input-ready.json" "$directory/input-done" "$directory/input-bench.json" "$directory/input-fixture.json"
rm -f "$directory/input-verify.json" "$directory/input-verified.json" "$directory/input-samples.jsonl"
rm -f "$directory/input-reframe" "$directory/input-reframed.json" "$directory"/input-*.png "$directory"/message-template-*.png
(cd "$tree" && go build -o "$logs/siminput" ./scripts/ios-perf-guard/siminput)
xcodebuild -project "$tree/ios/Fennec.xcodeproj" -scheme Fennec \
  -destination "id=$device" -derivedDataPath "$derived" \
  -parallel-testing-enabled NO -skipPackagePluginValidation -skipMacroValidation \
  -only-testing:FennecUITests/IOSLaunchPerformanceUITests/testKeyboardInputBenchmarks \
  test-without-building > "$logs/input-test.log" 2>&1 &
test_pid=$!
trap 'touch "$directory/input-done"; wait "$test_pid" || true' EXIT
status=0
"$logs/siminput" -device "$device" -developer "$(xcode-select -p)" -source "$source_sha" -dir "$directory" > "$logs/input.log" 2>&1 || status=$?
touch "$directory/input-done"
wait "$test_pid" || status=1
trap - EXIT
exit "$status"
