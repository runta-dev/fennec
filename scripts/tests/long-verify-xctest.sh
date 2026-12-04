#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../.."
export PATH="/opt/homebrew/bin:$PATH"
artifacts=$(mktemp -d "${TMPDIR:-/tmp}/fennec-watchdog-xctest.XXXXXXXX")
frameworks="$(xcode-select -p)/Platforms/MacOSX.platform/Developer/Library/Frameworks"
libraries="$(xcode-select -p)/Platforms/MacOSX.platform/Developer/usr/lib"
xcrun swiftc -g -F "$frameworks" -I "$libraries" -L "$libraries" -lXCTestSwiftSupport \
  -Xlinker -rpath -Xlinker "$frameworks" -Xlinker -rpath -Xlinker "$libraries" \
  scripts/tests/long-verify-xctest.swift -o "$artifacts/fixture"
for mode in pass fail hang; do
  expected=0
  reason=success
  if [ "$mode" = fail ]; then expected=1; reason=command-failed; fi
  if [ "$mode" = hang ]; then expected=124; reason=test-timeout; fi
  set +e
  FENNEC_WATCHDOG_XCTEST_MODE="$mode" bash scripts/long-verify.sh --xcode \
    --startup 10s --test 2s --total 20s --idle 10s --diagnostics 5s --grace 1s \
    --output "$artifacts/$mode" -- "$artifacts/fixture"
  result=$?
  set -e
  [ "$result" = "$expected" ]
  [ "$(plutil -extract exit_code raw "$artifacts/$mode/completion.json")" = "$expected" ]
  [ "$(plutil -extract reason raw "$artifacts/$mode/completion.json")" = "$reason" ]
done
grep -q 'WatchdogFixture.testExample' "$artifacts"/hang/stack-*.txt
printf 'PASS native XCTest success/failure/hang, completion events and sampled test stack; artifacts=%s\n' "$artifacts"
