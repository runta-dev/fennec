#!/bin/bash
# FEN-1093: launch benchmarks as a release ships, with Debug kept as a
# diagnostic. Run on a macOS worker from a Fennec checkout, normally through
#   fennec-terminal build-exec --platform macos --wait 60m -- \
#     bash scripts/ios-perf-guard/launch-rounds.sh FIXTURE [ROUNDS] [SIM]
#
# Builds the app twice from this checkout: Release with PERF_BENCHMARK (the
# benchmark harness compiled in, telemetry off, no debug dylib; the budget
# numbers) and Debug (ENABLE_DEBUG_DYLIB; `_debug` metrics). Then it runs
# IOSLaunchPerformanceUITests ROUNDS times on one dedicated Simulator,
# alternating Release and Debug so host load hits both alike, and prints every
# report plus pooled median/p95 and one Go `GODEBUG=inittrace=1` launch.
# Reports stay in ~/.cache/ios-launch-rounds/<checkout hash>/.
set -euo pipefail
export PATH=$HOME/go/bin:/opt/homebrew/bin:/usr/local/go/bin:$PATH

fixture=${1:?usage: launch-rounds.sh FIXTURE [ROUNDS] [SIM]}
rounds=${2:-3}
sim_name=${3:-FennecLaunchRounds}
wt=$(pwd)
[ -f "$wt/ios/project.yml" ] || { echo "run from a Fennec checkout" >&2; exit 2; }
[ -f "$fixture" ] || { echo "no fixture at $fixture" >&2; exit 2; }
fixture=$(cd "$(dirname "$fixture")" && pwd)/$(basename "$fixture")
source_id=$(git -C "$wt" rev-parse --short HEAD)-$(git -C "$wt" status --porcelain | shasum | cut -c1-8)
out=$HOME/.cache/ios-launch-rounds/$source_id
mkdir -p "$out"
cache=$HOME/.cache/ios-perf-guard
echo "source=$source_id fixture_sha256=$(shasum -a 256 "$fixture" | cut -c1-64) rounds=$rounds sim=$sim_name out=$out"

core_sources=$(git -C "$wt" ls-tree HEAD mobile internal third_party go.mod go.sum | shasum -a 256 | awk '{print $1}')
core_cache=$cache/core-$core_sources
if [ ! -d "$core_cache/FennecCore.xcframework" ]; then
  (cd "$wt" && make ios-core > "$out/core.log" 2>&1)
  rm -rf "$core_cache" && mkdir -p "$core_cache"
  ditto "$wt/ios/Frameworks/FennecCore.xcframework" "$core_cache/FennecCore.xcframework"
else
  mkdir -p "$wt/ios/Frameworks"
  rm -rf "$wt/ios/Frameworks/FennecCore.xcframework"
  ditto "$core_cache/FennecCore.xcframework" "$wt/ios/Frameworks/FennecCore.xcframework"
fi
(cd "$wt/ios" && xcodegen generate >/dev/null)
echo "core_sources=$core_sources"
xcodebuild -version | head -1

# A Simulator of our own, same device type and runtime as FennecPerfGuard,
# so other agents' runs never share it.
udid=$(xcrun simctl list devices available | grep -m1 "^[[:space:]]*$sim_name (" | sed -E 's/.*\(([0-9A-F-]+)\).*/\1/' || true)
if [ -z "$udid" ]; then
  udid=$(xcrun simctl create "$sim_name" com.apple.CoreSimulator.SimDeviceType.iPhone-18-Pro com.apple.CoreSimulator.SimRuntime.iOS-27-2)
fi
echo "simulator=$sim_name $udid"
locked=0
cleanup() {
  xcrun simctl shutdown "$udid" >/dev/null 2>&1 || true
  if [ "$locked" -eq 1 ]; then rmdir "$cache/run.lock" 2>/dev/null || true; fi
}
trap cleanup EXIT

build() { # configuration, derived data, extra settings...
  local config=$1 dd=$2
  shift 2
  mkdir -p "$dd"
  rm -rf "$dd/Build/Intermediates.noindex/SwiftExplicitPrecompiledModules"
  xcodebuild -project "$wt/ios/Fennec.xcodeproj" -scheme FennecLaunchBenchmark -configuration "$config" \
    -destination "id=$udid" -derivedDataPath "$dd" \
    -skipPackagePluginValidation -skipMacroValidation \
    -only-testing:FennecUITests/IOSLaunchPerformanceUITests \
    CODE_SIGNING_ALLOWED=NO ARCHS=arm64 ONLY_ACTIVE_ARCH=YES "$@" \
    build-for-testing > "$out/build-$config.log" 2>&1 || { tail -40 "$out/build-$config.log"; return 1; }
}
dd_release=$cache/DerivedData-launch-release
dd_debug=$cache/DerivedData-launch-debug
build Release "$dd_release" 'SWIFT_ACTIVE_COMPILATION_CONDITIONS=PERF_BENCHMARK'
build Debug "$dd_debug"
app_release=$(ls -d "$dd_release"/Build/Products/Release-iphonesimulator/Fennec.app)
echo "release binary: $(stat -f %z "$app_release/Fennec") bytes, debug dylib: $(ls "$app_release" | grep -c debug.dylib || true)"

# The guard's lock keeps the nightly runner and these rounds apart.
until mkdir "$cache/run.lock" 2>/dev/null; do echo "waiting for $cache/run.lock"; sleep 30; done
locked=1
xcrun simctl boot "$udid" 2>/dev/null || true
xcrun simctl bootstatus "$udid" -b >/dev/null

run() { # configuration, derived data, round
  local config=$1 dd=$2 round=$3
  rm -f /tmp/fennec-ios-perf/launch-bench.json
  TEST_RUNNER_FENNEC_IOS_PERF_FIXTURE=$fixture \
  xcodebuild -project "$wt/ios/Fennec.xcodeproj" -scheme FennecLaunchBenchmark -configuration "$config" \
    -destination "id=$udid" -derivedDataPath "$dd" \
    -skipPackagePluginValidation -skipMacroValidation \
    -only-testing:FennecUITests/IOSLaunchPerformanceUITests/testLaunchAndLoginBenchmarks \
    test-without-building > "$out/launch-$config-$round.log" 2>&1 || { tail -40 "$out/launch-$config-$round.log"; return 1; }
  cp /tmp/fennec-ios-perf/launch-bench.json "$out/launch-$config-$round.json"
  echo "round $round $config done $(date -u +%FT%TZ)"
}
for round in $(seq 1 "$rounds"); do
  if [ $((round % 2)) -eq 1 ]; then
    run Release "$dd_release" "$round"; run Debug "$dd_debug" "$round"
  else
    run Debug "$dd_debug" "$round"; run Release "$dd_release" "$round"
  fi
done

# Go package initialization inside the release app on this Simulator.
xcrun simctl install "$udid" "$app_release"
SIMCTL_CHILD_GODEBUG=inittrace=1 xcrun simctl launch --console-pty --terminate-running-process "$udid" com.runta.fennec.ios \
  -PerfRealisticScale YES -PerfFixturePath "$fixture" -homeMode tasks > "$out/inittrace.log" 2>&1 &
launcher=$!
sleep 8
xcrun simctl terminate "$udid" com.runta.fennec.ios >/dev/null 2>&1 || true
wait "$launcher" 2>/dev/null || true
echo "== Go inittrace (release, top 12 by ms; total)"
grep '^init ' "$out/inittrace.log" | awk '{print $5, $2}' | sort -gr | head -12 || true
grep '^init ' "$out/inittrace.log" | awk '{t+=$5; n++} END {printf "total %.2f ms over %d packages\n", t, n}' || true

echo "== pooled samples"
python3 - "$out" <<'EOF'
import glob, json, math, os, sys
pool = {}
for path in sorted(glob.glob(os.path.join(sys.argv[1], "launch-*-*.json"))):
    for name, m in json.load(open(path))["metrics"].items():
        pool.setdefault(name, []).extend(m["values"])
def pct(v, p):
    v = sorted(v); return v[max(0, min(len(v) - 1, math.ceil(len(v) * p) - 1))]
def med(v):
    v = sorted(v); n = len(v); return v[n // 2] if n % 2 else (v[n // 2 - 1] + v[n // 2]) / 2
print(json.dumps({k: {"n": len(v), "median": round(med(v), 2), "p95": round(pct(v, 0.95), 2), "worst": round(max(v), 2)} for k, v in sorted(pool.items())}, indent=1))
EOF

echo "== release launch steps, median ms after the launch was dispatched (FEN-1097)"
python3 - "$out" <<'EOF2'
import glob, os, re, sys
steps = {}
for path in sorted(glob.glob(os.path.join(sys.argv[1], "launch-Release-*.log"))):
    for line in open(path, errors="replace"):
        m = re.search(r"FEN-1097 launch steps \(release\) #(\d+): (.*)", line)
        if not m or m.group(1) == "0":
            continue
        for name, value in re.findall(r"(\w+)=(-?\d+)", m.group(2)):
            steps.setdefault(name, []).append(int(value))
def med(v):
    v = sorted(v); n = len(v); return v[n // 2] if n % 2 else (v[n // 2 - 1] + v[n // 2]) / 2
for name, values in sorted(steps.items(), key=lambda kv: med(kv[1])):
    print(f"{name:22s} {med(values):8.1f}  (n={len(values)})")
EOF2
