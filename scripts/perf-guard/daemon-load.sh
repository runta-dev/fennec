#!/bin/bash
# FEN-1087: request count and CPU of the daemon and the cloud board while a
# Desktop window sits on a quiet channel, then sends one message, compared
# between two revisions. See internal/cli/daemon_board_load_test.go for the
# three processes and the Desktop loops they repeat, and
# docs/performance-guard.md ("Daemon and board load") for how to read it.
#
#   scripts/perf-guard/daemon-load.sh [-idle 300] [-after 60] [-rounds 2] <base-rev> <rev> <out-dir>
#
# Each round runs both revisions at the same time, so they share the
# machine's load. The test file is taken from this checkout and copied onto
# each revision's worktree (it also runs on revisions that predate it).
# Run it from the cloud computer through build-exec, e.g.
#   fennec-terminal build-exec -- scripts/perf-guard/daemon-load.sh v0.5.45 main /tmp/load
set -euo pipefail
idle=300 after=60 rounds=2
while [ $# -gt 3 ]; do
  case "$1" in
    -idle) idle=$2; shift 2 ;;
    -after) after=$2; shift 2 ;;
    -rounds) rounds=$2; shift 2 ;;
    *) break ;;
  esac
done
[ $# -eq 3 ] || { sed -n 2,15p "$0"; exit 2; }
base=$1 rev=$2 out=$3
root=$(git rev-parse --show-toplevel)
test_file=$root/internal/cli/daemon_board_load_test.go
mkdir -p "$out"
work=$(mktemp -d)
cleanup() {
  for name in a b; do git -C "$root" worktree remove --force "$work/$name" >/dev/null 2>&1 || true; done
  rm -rf "$work"
}
trap cleanup EXIT
declare -A sha
for pair in "a:$base" "b:$rev"; do
  name=${pair%%:*} ref=${pair#*:}
  sha[$name]=$(git -C "$root" rev-parse "$ref^{commit}")
  git -C "$root" worktree add --detach "$work/$name" "${sha[$name]}" >/dev/null
  cp "$test_file" "$work/$name/internal/cli/"
  (cd "$work/$name" && go test -c -o "$work/$name.test" ./internal/cli/)
done
for round in $(seq 1 "$rounds"); do
  for name in a b; do
    (cd "$work/$name/internal/cli" &&
      FENNEC_DAEMON_LOAD_SOURCE=${sha[$name]} FENNEC_DAEMON_LOAD_OUT=$out/${sha[$name]:0:8}-r$round.json \
      FENNEC_DAEMON_LOAD_IDLE_S=$idle FENNEC_DAEMON_LOAD_AFTER_S=$after \
      "$work/$name.test" -test.run '^TestDaemonBoardLoad$' -test.count=1 -test.timeout=30m >"$out/${sha[$name]:0:8}-r$round.log" 2>&1) &
  done
  wait
done
(cd "$root" && go run ./scripts/perf-guard daemon-load-summary -out "$out" -rounds "$rounds" "${sha[a]}" "${sha[b]}")
