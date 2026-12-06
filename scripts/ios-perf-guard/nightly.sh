#!/bin/bash
# FEN-649 nightly iOS performance guard, run on the cloud computer
# (ios-perf-guard.timer). Measures origin/main on Jarvis iOS Simulator:
#   1. generates a real-account-scale fixture from a copy of ~/.fen/board,
#   2. builds Fennec + FennecTests + FennecUITests on Jarvis in an isolated worktree,
#   3. runs IOSPerformanceBenchmarkTests (UI + Network + Weak 3G) and
#      IOSLaunchPerformanceUITests (cold start, warm start, post-login) on a
#      Release build with PERF_BENCHMARK (judged) and on Debug (diagnostics),
#   4. judges p95 budgets and 2-consecutive-run median regressions, writing
#      $RESULTS/{status.txt,latest.md,latest.json,history.jsonl,runs/}.
# Exit 0 = PASS, 1 = benchmark failure, 2 = harness/infrastructure error.
set -u
: "${HOME:=$(getent passwd "$(id -u)" | cut -d: -f6)}"
export HOME
export PATH=/usr/local/go/bin:$PATH

RESULTS=${IOS_PERF_GUARD_RESULTS:-$HOME/.fen/ios-perf-guard}
REPO=${IOS_PERF_GUARD_REPO:-$HOME/repos/runta-dev/fennec}
TREE=${IOS_PERF_GUARD_TREE:-$HOME/repos/runta-dev/fennec-ios-perf-guard}
WORKER=${IOS_PERF_GUARD_WORKER:-shiqis-jarvis}
BOARD=${IOS_PERF_GUARD_BOARD:-$HOME/.fen/board}
SIM_NAME=${IOS_PERF_GUARD_SIM:-FennecPerfGuard}

mkdir -p "$RESULTS"
chmod 700 "$RESULTS"
exec 8>"$RESULTS/.lock"
flock -n 8 || { echo "another ios-perf-guard run is going"; exit 2; }
log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }
SHA=${1:-unknown}
work=""
archive="$RESULTS/raw"
remote_locked=0
finish() {
  status=$?
  if [ -n "$work" ]; then rm -rf "$work"; fi
  if [ "$remote_locked" -eq 1 ]; then
    ssh -o ConnectTimeout=20 "$WORKER" 'rmdir ~/.cache/ios-perf-guard/run.lock' 2>/dev/null || true
  fi
  if [ "$status" -ge 2 ]; then
    printf 'FAIL | commit=%s | iOS harness failed (exit %s); inspect service logs and %s\n' "$SHA" "$status" "$archive" > "$RESULTS/status.txt"
  fi
}
trap finish EXIT
git -C "$REPO" fetch -q origin main || { log "fetch failed"; exit 2; }
SHA=${1:-$(git -C "$REPO" rev-parse origin/main)}
if [ ! -d "$TREE" ]; then git -C "$REPO" worktree add -q --detach "$TREE" "$SHA" || exit 2; fi
git -C "$TREE" checkout -q --detach --force "$SHA" || exit 2
work=$(mktemp -d /tmp/ios-perf-guard.XXXXXX)
# Keep a private copy: a same-fixture A/B reruns this script for an older commit.
cp "${BASH_SOURCE[0]}" "$work/nightly.sh" || exit 2
archive="$RESULTS/raw/$(date -u +%Y%m%dT%H%M%SZ)-${SHA:0:8}"
mkdir -p "$archive"
log "measuring iOS commit $SHA in $work"

(cd "$TREE" && go build -o "$work/ios-perf-guard" ./scripts/ios-perf-guard) || { log "build ios-perf-guard failed"; exit 2; }
(cd "$TREE" && go build -o "$work/perf-guard" ./scripts/perf-guard) || { log "build perf-guard failed"; exit 2; }

# Build real-account-scale fixture from a copy of the board (live board never written).
if [ -n "${IOS_PERF_GUARD_FIXTURE:-}" ]; then
  cp "$IOS_PERF_GUARD_FIXTURE" "$work/fixture.json" || exit 2
else
  mkdir -p "$work/home/.fen"
  cp -a "$BOARD" "$work/home/.fen/board" || exit 2
  "$work/perf-guard" fixture -home "$work/home" -out "$work/fixture.json" || exit 2
fi
chmod 600 "$work/fixture.json"
cp "$work/fixture.json" "$RESULTS/fixture.json"
sha256sum "$RESULTS/fixture.json" > "$RESULTS/fixture.sha256"
cp "$RESULTS/fixture.json" "$RESULTS/fixture.sha256" "$archive/"

SSH_OPTS=(-o ControlMaster=no -o ControlPath=none -o ConnectTimeout=20)

# Upload compressed fixture and execute XCTest suites on Jarvis Simulator.
remote_dir='~/.cache/ios-perf-guard'
ssh "${SSH_OPTS[@]}" "$WORKER" "mkdir -p $remote_dir; mkdir $remote_dir/run.lock" || { log "worker guard already running"; exit 2; }
remote_locked=1
if ! gzip -9 -c "$work/fixture.json" | ssh "${SSH_OPTS[@]}" "$WORKER" "umask 077; mkdir -p $remote_dir /tmp/fennec-ios-perf && gunzip > /tmp/fennec-ios-perf/fixture.json"; then
  log "failed to upload fixture to $WORKER"
  exit 2
fi

ssh_rc=0
ssh "${SSH_OPTS[@]}" "$WORKER" "set -euo pipefail
  export PATH=\$HOME/go/bin:/opt/homebrew/bin:/usr/local/go/bin:\$PATH
  cd ~/repos/runta-dev/fennec
  git fetch -q origin main
  wt=\$HOME/repos/runta-dev/fennec-ios-perf-guard
  if [ ! -d \"\$wt\" ]; then
    git worktree add -q --detach \"\$wt\" \"$SHA\"
  else
    git -C \"\$wt\" checkout -q --detach --force \"$SHA\"
  fi
  core_sources=\$(git -C \"\$wt\" ls-tree HEAD mobile internal third_party go.mod go.sum | shasum -a 256 | awk '{print \$1}')
  core_cache=\$HOME/.cache/ios-perf-guard/core-\$core_sources
  if [ ! -d \"\$core_cache/FennecCore.xcframework\" ]; then
    (cd \"\$wt\" && make ios-core > $remote_dir/core.log 2>&1)
    rm -rf \"\$core_cache\" && mkdir -p \"\$core_cache\"
    ditto \"\$wt/ios/Frameworks/FennecCore.xcframework\" \"\$core_cache/FennecCore.xcframework\"
  else
    mkdir -p \"\$wt/ios/Frameworks\"
    ditto \"\$core_cache/FennecCore.xcframework\" \"\$wt/ios/Frameworks/FennecCore.xcframework\"
  fi
  (cd \"\$wt/ios\" && xcodegen generate >/dev/null)
  {
    echo source=$SHA
    echo core_sources=\$core_sources
    git -C \"\$wt\" ls-tree HEAD mobile internal third_party go.mod go.sum
    shasum -a 256 \"\$wt/ios/Frameworks/FennecCore.xcframework/ios-arm64-simulator/FennecCore.framework/FennecCore\"
    xcodebuild -version
    go version
  } > $remote_dir/build-provenance.log

  # Ensure a dedicated iPhone 18 Pro simulator clone exists so we never touch other agents' simulators.
  udid=\$(xcrun simctl list devices available | grep -m1 \"^[[:space:]]*$SIM_NAME (\" | sed -E 's/.*\\(([0-9A-F-]+)\\).*/\\1/' || true)
  if [ -z \"\$udid\" ]; then
    base=\$(xcrun simctl list devices available | grep -m1 '^[[:space:]]*iPhone 18 Pro (' | sed -E 's/.*\\(([0-9A-F-]+)\\).*/\\1/')
    udid=\$(xcrun simctl clone \"\$base\" \"$SIM_NAME\")
  fi
  trap 'xcrun simctl shutdown \"\$udid\" >/dev/null 2>&1 || true' EXIT
  xcrun simctl boot \"\$udid\" 2>/dev/null || true
  xcrun simctl bootstatus \"\$udid\" -b

  rm -f /tmp/fennec-ios-perf/unit-bench.json /tmp/fennec-ios-perf/launch-bench.json /tmp/fennec-ios-perf/launch-debug-bench.json /tmp/fennec-ios-perf/input-bench.json
  dd=$remote_dir/DerivedData
  mkdir -p \"\$dd\"
  # FennecCore headers are copied in fresh for each commit; a precompiled
  # module from the previous commit then fails the build with: has been
  # modified since the module file was built (FEN-835).
  rm -rf \"\$dd/Build/Intermediates.noindex/SwiftExplicitPrecompiledModules\"

  xcodebuild -project \"\$wt/ios/Fennec.xcodeproj\" -scheme Fennec \
    -destination \"id=\$udid\" -derivedDataPath \"\$dd\" \
    -skipPackagePluginValidation -skipMacroValidation \
    CODE_SIGNING_ALLOWED=NO ARCHS=arm64 ONLY_ACTIVE_ARCH=YES \
    build-for-testing > $remote_dir/build.log 2>&1

  xcodebuild -project \"\$wt/ios/Fennec.xcodeproj\" -scheme Fennec \
    -destination \"id=\$udid\" -derivedDataPath \"\$dd\" \
    -skipPackagePluginValidation -skipMacroValidation \
    -only-testing:FennecTests/IOSPerformanceBenchmarkTests/testFullIOSBenchmarkSuite \
    test-without-building > $remote_dir/unit.log 2>&1

  # FEN-1093: launch budgets are judged on a release build (no debug dylib,
  # optimized); PERF_BENCHMARK compiles the fixture and probes in and turns
  # telemetry off. The Debug launch run is kept as _debug diagnostics.
  ddr=$remote_dir/DerivedData-release
  mkdir -p \"\$ddr\"
  rm -rf \"\$ddr/Build/Intermediates.noindex/SwiftExplicitPrecompiledModules\"
  xcodebuild -project \"\$wt/ios/Fennec.xcodeproj\" -scheme FennecLaunchBenchmark -configuration Release \
    -destination \"id=\$udid\" -derivedDataPath \"\$ddr\" \
    -skipPackagePluginValidation -skipMacroValidation \
    -only-testing:FennecUITests/IOSLaunchPerformanceUITests \
    CODE_SIGNING_ALLOWED=NO ARCHS=arm64 ONLY_ACTIVE_ARCH=YES SWIFT_ACTIVE_COMPILATION_CONDITIONS=PERF_BENCHMARK \
    build-for-testing > $remote_dir/build-release.log 2>&1

  xcodebuild -project \"\$wt/ios/Fennec.xcodeproj\" -scheme Fennec \
    -destination \"id=\$udid\" -derivedDataPath \"\$dd\" \
    -skipPackagePluginValidation -skipMacroValidation \
    -only-testing:FennecUITests/IOSLaunchPerformanceUITests/testLaunchAndLoginBenchmarks \
    test-without-building > $remote_dir/launch-debug.log 2>&1
  mv /tmp/fennec-ios-perf/launch-bench.json /tmp/fennec-ios-perf/launch-debug-bench.json

  xcodebuild -project \"\$wt/ios/Fennec.xcodeproj\" -scheme FennecLaunchBenchmark -configuration Release \
    -destination \"id=\$udid\" -derivedDataPath \"\$ddr\" \
    -skipPackagePluginValidation -skipMacroValidation \
    -only-testing:FennecUITests/IOSLaunchPerformanceUITests/testLaunchAndLoginBenchmarks \
    test-without-building > $remote_dir/launch.log 2>&1

  bash \"\$wt/scripts/ios-perf-guard/input.sh\" \"\$wt\" \"\$udid\" \"\$dd\" \$HOME/.cache/ios-perf-guard "$SHA"

  rm -f /tmp/fennec-ios-perf/fixture.json
" || ssh_rc=$?

reports=()
if scp "${SSH_OPTS[@]}" -q "$WORKER:/tmp/fennec-ios-perf/unit-bench.json" "$work/raw-unit.json" 2>/dev/null; then
  cp "$work/raw-unit.json" "$RESULTS/raw-unit.json"
  reports+=("$work/raw-unit.json")
fi
if scp "${SSH_OPTS[@]}" -q "$WORKER:/tmp/fennec-ios-perf/launch-bench.json" "$work/raw-launch.json" 2>/dev/null; then
  cp "$work/raw-launch.json" "$RESULTS/raw-launch.json"
  reports+=("$work/raw-launch.json")
fi
# Debug launch numbers (_debug metrics) are diagnostics: archived, not judged.
if scp "${SSH_OPTS[@]}" -q "$WORKER:/tmp/fennec-ios-perf/launch-debug-bench.json" "$work/raw-launch-debug.json" 2>/dev/null; then
  cp "$work/raw-launch-debug.json" "$RESULTS/raw-launch-debug.json"
  cp "$work/raw-launch-debug.json" "$archive/"
fi
if scp "${SSH_OPTS[@]}" -q "$WORKER:/tmp/fennec-ios-perf/input-bench.json" "$work/raw-input.json" 2>/dev/null; then
  cp "$work/raw-input.json" "$RESULTS/raw-input.json"
  reports+=("$work/raw-input.json")
fi
for report in "${reports[@]}"; do cp "$report" "$archive/"; done
scp "${SSH_OPTS[@]}" -q "$WORKER:.cache/ios-perf-guard/*.log" "$archive/" 2>/dev/null || true
scp "${SSH_OPTS[@]}" -q "$WORKER:/tmp/fennec-ios-perf/*template-*.png" "$archive/" 2>/dev/null || true
scp "${SSH_OPTS[@]}" -q "$WORKER:/tmp/fennec-ios-perf/input-samples.jsonl" "$WORKER:/tmp/fennec-ios-perf/input-fixture.json" "$WORKER:/tmp/fennec-ios-perf/input-pending-*.png" "$WORKER:/tmp/fennec-ios-perf/input-final.png" "$archive/" 2>/dev/null || true
ssh "${SSH_OPTS[@]}" "$WORKER" "rm -f /tmp/fennec-ios-perf/fixture.json" 2>/dev/null || true

if [ "${#reports[@]}" -eq 0 ]; then
  log "no iOS benchmark reports produced (ssh_rc=$ssh_rc)"
  exit 2
fi

# FEN-835: a two-run regression may come from the workload, not the code; the
# fixture is regenerated from the live board every night. Measure each last
# good commit on this same fixture; the judge only fails metrics where the new
# code is slower than it, and reports the rest as workload growth.
since=()
ref_args=()
if [ -z "${IOS_PERF_GUARD_NO_AB:-}" ]; then
  mapfile -t since < <("$work/ios-perf-guard" judge -dry -results "$RESULTS" -source "$SHA" "${reports[@]}" | awk '$1 == "since" { print $2 }' | head -n 2)
fi
if [ "${#since[@]}" -gt 0 ]; then
  ssh "${SSH_OPTS[@]}" "$WORKER" 'rmdir ~/.cache/ios-perf-guard/run.lock' 2>/dev/null || true
  remote_locked=0
  for old in "${since[@]}"; do
    ab="$archive/ab-${old:0:8}"
    mkdir -p "$ab"
    log "two-run regression since $old: measuring it on the same fixture"
    IOS_PERF_GUARD_NO_AB=1 IOS_PERF_GUARD_RESULTS="$ab" IOS_PERF_GUARD_FIXTURE="$work/fixture.json" \
      bash "$work/nightly.sh" "$old" > "$ab/nightly.log" 2>&1
    log "A/B measurement of $old exited $? (log: $ab/nightly.log)"
    files=()
    for kind in unit launch input; do
      if [ -f "$ab/raw-$kind.json" ]; then files+=("$ab/raw-$kind.json"); fi
    done
    if [ "${#files[@]}" -gt 0 ]; then
      ref_args+=(-reference "$old=$(IFS=,; echo "${files[*]}")")
    fi
  done
  git -C "$TREE" checkout -q --detach --force "$SHA" || true
fi

"$work/ios-perf-guard" judge -results "$RESULTS" -source "$SHA" "${ref_args[@]}" "${reports[@]}"
judge_rc=$?
if [ "$ssh_rc" -ne 0 ]; then log "XCTest/native runner failed (ssh_rc=$ssh_rc)"; exit 2; fi
exit "$judge_rc"
