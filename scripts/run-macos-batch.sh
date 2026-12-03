#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export PATH="/opt/homebrew/bin:/usr/local/go/bin:$HOME/.cargo/bin:$HOME/go/bin:$PATH"
state=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
mkdir -p "$state"
tools="$state/tools/$(git rev-parse HEAD)"
mkdir -p "$tools"
GOMAXPROCS=2 go build -p 2 -o "$tools/" ./cmd/dev-build-batch ./cmd/dev-build-record ./cmd/dev-build-metrics ./cmd/batch-acceptance
controller="$tools/dev-build-batch"
"$tools/dev-build-metrics" --state "$state" > "$state/metrics.json.tmp"
mv "$state/metrics.json.tmp" "$state/metrics.json"
"$controller" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" \
  --state "$state" --installer "$PWD/scripts/dev-install-mac.sh" \
  --slots "${FENNEC_BATCH_SLOTS:-2}" --estimate "${FENNEC_BATCH_ESTIMATE:-5m}" \
  --preempt-below "${FENNEC_BATCH_PREEMPT_BELOW:-0.30}" \
  --stagger "${FENNEC_BATCH_STAGGER:-15s}" --idle-exit "${FENNEC_BATCH_IDLE_EXIT:-1m}"
"$tools/dev-build-metrics" --state "$state" > "$state/metrics.json.tmp"
mv "$state/metrics.json.tmp" "$state/metrics.json"
