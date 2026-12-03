#!/bin/sh
# O3 KR1 build pipeline numbers (FEN-829): one JSON line read from the main
# batch build log on Jarvis.
#
#   scripts/build-kr.sh [--window 24h] [--format json|perf-guard]
#
# Fields to read: push_to_installable_p95_ms (GitHub push time to signed
# Desktop package containing it; target <= 600000), warm_build_p95_ms
# (target <= 300000), observed_waiting_peak (target <= 3). Null means no
# samples in the window, not zero. compile_verdicts and slow_builds say which
# commits made builds recompile. The nightly perf-guard records the same
# numbers with --format perf-guard (budgets build.*), see docs/build-records.md.
set -eu
worker=${FENNEC_BUILD_WORKER:-shiqis-jarvis}
window=24h
format=json
while [ $# -gt 0 ]; do
  case "$1" in
    --window) window=$2; shift ;;
    --format) format=$2; shift ;;
    *) echo "usage: $0 [--window 24h] [--format json|perf-guard]" >&2; exit 2 ;;
  esac
  shift
done
case "$window" in *[!0-9hms]*|'') echo "invalid window" >&2; exit 2 ;; esac
case "$format" in json|perf-guard) ;; *) echo "invalid format" >&2; exit 2 ;; esac
exec ssh -o BatchMode=yes -o ConnectTimeout=20 -o ControlMaster=no -o ControlPath=none "$worker" \
  "d=\$HOME/.cache/fennec-dev-install; tool=\$(ls -t \$d/tools/*/dev-build-metrics | head -n 1); \"\$tool\" --state \"\$d\" --repo \"\$HOME/repos/runta-dev/fennec\" --window $window --format $format"
