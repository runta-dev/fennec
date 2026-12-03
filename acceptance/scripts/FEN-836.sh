#!/bin/sh
# FEN-836: the cloud board's thread detail and Mark done stay within their
# performance guard budgets on the real board. The board runs in the cloud
# binary the installed app deploys, which a macOS test VM cannot run, so the
# evidence is the nightly guard's report for a source that contains this
# change (FENNEC_PERF_GUARD_LATEST: a copy of ~/.fen/perf-guard/latest.json).
set -eu
latest=${FENNEC_PERF_GUARD_LATEST:-}
if [ -z "$latest" ] || [ ! -s "$latest" ] || ! command -v jq >/dev/null 2>&1; then
  echo 'No nightly performance guard report (or jq) to read; set FENNEC_PERF_GUARD_LATEST.' >&2
  exit 75
fi
cp "$latest" "${FENNEC_ACCEPTANCE_OUTPUT:?}/perf-guard-latest.json"
source=$(jq -r '.run.source' "$latest")
if ! git merge-base --is-ancestor "${FENNEC_ACCEPTANCE_SHA:?}" "$source" 2>/dev/null; then
  echo "The guard measured $source, which does not contain $FENNEC_ACCEPTANCE_SHA yet." >&2
  exit 75
fi
for metric in board.thread_detail_ms board.mark_done_ms; do
  p95=$(jq -r --arg m "$metric" '.run.p95[$m] // empty' "$latest")
  if [ -z "$p95" ]; then
    echo "$metric is missing from the report." >&2
    exit 1
  fi
  if jq -e --arg m "$metric" '.run.failed[]? | select(.metric == $m)' "$latest" >/dev/null; then
    echo "$metric failed: p95 $p95 ms." >&2
    exit 1
  fi
  echo "$metric p95 $p95 ms within budget"
done
