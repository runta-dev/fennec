#!/bin/bash
# usage: ios-idle-diag.sh run-dir command args...
#
# Runs an iOS test command (xcodebuild ... test) on the booted simulator
# FENNEC_SIMULATOR_UDID with idle-wait diagnostics (FEN-1251). XCTest waits up
# to 60 seconds for the app to go idle before each UI action and then prints
# "App animations complete notification not received". When that happens this
# prints to the CI log, prefixed [ios-idle-diag]:
#   - the animations the app still had running, with their views
#     (logged by UITestIdleProbe in the Debug app, which this turns on), and
#   - the load on this computer: build processes, CPU, memory, booted
#     simulators.
# At the end it prints how many idle waits each UI test had. It only
# observes: the command's output, exit status and tests are unchanged.
set -uo pipefail
dir=${1:?usage: ios-idle-diag.sh run-dir command args...}
shift
device=${FENNEC_SIMULATOR_UDID:?ios-idle-diag.sh runs under with-ios-simulator.sh}
key=FennecUITestIdleProbe
out="$dir/xcodebuild.log"
probe="$dir/idle-probe.log"
waits="$dir/idle-waits.txt"
: > "$out"; : > "$probe"; : > "$waits"
rm -f "$dir/idle-out.fifo" "$dir/idle-mon.fifo" "$dir/idle-stop"
mkfifo "$dir/idle-out.fifo" "$dir/idle-mon.fifo"

say() { printf '[ios-idle-diag] %s\n' "$*"; }

load_snapshot() {
  say "load: $(uptime | sed 's/^ *//')"
  top -l 1 -n 0 2>/dev/null | grep -E '^(CPU usage|PhysMem)' | while IFS= read -r l; do say "load: $l"; done
  say "load: $(memory_pressure 2>/dev/null | grep -i 'free percentage' | sed 's/^ *//')"
  say "load: booted simulators: $(xcrun simctl list devices booted 2>/dev/null | grep -c '(Booted)')"
  say "load: build processes (pid %cpu rss-KiB elapsed command):"
  ps -axo pid=,pcpu=,rss=,etime=,args= 2>/dev/null \
    | grep -E 'xcodebuild|XCBBuildService|swift-frontend|swift-build|clang|ld64|cargo|rustc|go (build|test|vet)|gomobile|golangci|dev-install|dev-build|simctl (boot|create|erase|install|clone)|xctest' \
    | grep -v -E 'grep -E|ios-idle-diag|xcodebuild\.log$' | cut -c1-200 | head -25 | while IFS= read -r l; do say "  $l"; done
  say "load: top CPU (%cpu rss-KiB pid name):"
  ps -axr -o pcpu=,rss=,pid=,comm= 2>/dev/null | head -8 \
    | awk '{ c = $0; sub(/^ *[^ ]+ +[^ ]+ +[^ ]+ +/, "", c); n = split(c, p, "/"); printf "%6s %8s %6s %s\n", $1, $2, $3, p[n] }' | while IFS= read -r l; do say "  $l"; done
}

probe_snapshot() {
  # The last complete probe block: lines after the last header line.
  awk '/FENNEC_IDLE_PROBE seq=[0-9]+ animating_layers=/ { n = 0; delete b } /FENNEC_IDLE_PROBE seq=/ { b[n++] = $0 } END { for (i = 0; i < n; i++) print b[i] }' "$probe" \
    | sed -E 's/^([0-9-]+ [0-9:.]+).*FENNEC_IDLE_PROBE /\1 /' | cut -c1-320 \
    | while IFS= read -r l; do say "  $l"; done
}

snapshot() {
  say "===== $1 (test: ${2:-none}, $(date '+%Y-%m-%d %H:%M:%S %z'))"
  say "running animations in the app (latest probe, every 5s):"
  if grep -q 'FENNEC_IDLE_PROBE seq=' "$probe"; then probe_snapshot; else say "  (no probe output yet)"; fi
  load_snapshot
  say "====="
}

monitor() {
  local test="" pending=0 snapped=0 last
  last=$(date +%s)
  while :; do
    if IFS= read -r -t 5 line; then
      last=$(date +%s); pending=0; snapped=0
      case "$line" in
        *"Test Case '-["*"]' started."*)
          test=${line#*-[}; test=${test%%]*}; test=${test#FennecUITests.}; test=${test/ //} ;;
        *"Wait for "*" to idle"*) pending=1 ;;
        *"App animations complete notification not received"*)
          printf '%s\n' "$test" >> "$waits"
          snapshot "60s idle wait ended without idle" "$test" ;;
      esac
    else
      # macOS bash 3.2 returns 1 for both a timeout and EOF.
      [ -e "$dir/idle-stop" ] && break
      if [ "$pending" = 1 ] && [ "$snapped" = 0 ] && [ $(( $(date +%s) - last )) -ge 20 ]; then
        snapped=1
        snapshot "app not idle for 20s, XCTest still waiting" "$test"
      fi
    fi
  done
}

summary() {
  local total
  total=$(grep -c . "$waits")
  say "===== idle waits per UI test ($total in total)"
  grep -E "Test Case '-\[FennecUITests\.[^]]*\]' (passed|failed|skipped)" "$out" \
    | sed -E "s/.*-\[FennecUITests\.([^] ]*) ([^]]*)\]' ([a-z]+) \(([0-9.]+) seconds\).*/\1\/\2 \3 \4s/" \
    | awk -v waits="$waits" 'BEGIN { while ((getline t < waits) > 0) c[t]++ } { printf "[ios-idle-diag]   %-70s %-7s %8s  idle-waits=%d\n", $1, $2, $3, c[$1] + 0; seen[$1] = 1 }
      END { for (t in c) if (!seen[t]) printf "[ios-idle-diag]   %-70s %-7s %8s  idle-waits=%d\n", t, "-", "-", c[t] }'
  say "====="
}

if ! xcrun simctl spawn "$device" defaults write -g "$key" -bool YES; then
  say "could not turn on the app's animation probe; idle waits will show load only"
fi
xcrun simctl spawn "$device" log stream --style compact --level default \
  --predicate 'eventMessage CONTAINS "FENNEC_IDLE_PROBE"' > "$probe" 2>&1 &
logpid=$!
tail -n +1 -F "$out" > "$dir/idle-mon.fifo" 2>/dev/null &
tailpid=$!
monitor < "$dir/idle-mon.fifo" &
monpid=$!
tee "$out" < "$dir/idle-out.fifo" &
teepid=$!
"$@" > "$dir/idle-out.fifo" 2>&1 &
child=$!

stop_observers() {
  wait "$teepid" 2>/dev/null
  sleep 2 # let tail -F hand the last lines to the monitor
  : > "$dir/idle-stop"
  kill "$tailpid" 2>/dev/null; wait "$monpid" 2>/dev/null
  kill "$logpid" 2>/dev/null; wait "$logpid" 2>/dev/null
  xcrun simctl spawn "$device" defaults delete -g "$key" >/dev/null 2>&1 || true
  rm -f "$dir/idle-out.fifo" "$dir/idle-mon.fifo" "$dir/idle-stop"
}
trap 'kill -INT "$child" 2>/dev/null; wait "$child"; stop_observers; exit 130' INT
trap 'kill -TERM "$child" 2>/dev/null; wait "$child"; stop_observers; exit 143' TERM
wait "$child"
status=$?
stop_observers
summary
exit "$status"
