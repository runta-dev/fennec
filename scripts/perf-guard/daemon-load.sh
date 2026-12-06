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
python3 - "$out" "${sha[a]}" "${sha[b]}" "$rounds" <<'EOF'
import json, sys
out, a, b, rounds = sys.argv[1], sys.argv[2], sys.argv[3], int(sys.argv[4])
def runs(sha):
    return [json.load(open(f"{out}/{sha[:8]}-r{r}.json")) for r in range(1, rounds + 1)]
ra, rb = runs(a), runs(b)
def median(values):
    values = sorted(values)
    n = len(values)
    return values[n // 2] if n % 2 else (values[n // 2 - 1] + values[n // 2]) / 2
rows = []
for window in ("idle", "send"):
    for key, label in (("daemon_calls_n", "daemon calls"), ("board_requests_n", "board requests"),
                       ("daemon_cpu_pct", "daemon CPU % of one core"), ("board_cpu_pct", "board CPU % of one core")):
        va, vb = median([r[window][key] for r in ra]), median([r[window][key] for r in rb])
        rows.append((f"{window}: {label}", va, vb))
lines = [f"| metric | {a[:8]} | {b[:8]} | change |", "| --- | ---: | ---: | ---: |"]
for label, va, vb in rows:
    change = f"{(vb - va) / va * 100:+.1f}%" if va else "n/a"
    lines.append(f"| {label} | {va:.3f} | {vb:.3f} | {change} |")
seen = lambda rs: median([r["send_seen_by_heads_ms"] or float("nan") for r in rs])
lines.append(f"| send seen by the heads loop, ms | {seen(ra):.1f} | {seen(rb):.1f} | |")
open(f"{out}/summary.md", "w").write("\n".join(lines) + "\n")
print("\n".join(lines))
EOF
