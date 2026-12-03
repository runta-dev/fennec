#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export PATH="/opt/homebrew/bin:/usr/local/go/bin:$HOME/.cargo/bin:$HOME/go/bin:$PATH"
state=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
mkdir -p "$state"
mkdir -p "$HOME/.local/bin"
install -m 755 scripts/qa/test-slot.sh "$HOME/.local/bin/fennec-test-slot.new"
mv "$HOME/.local/bin/fennec-test-slot.new" "$HOME/.local/bin/fennec-test-slot"
tools="$state/tools/$(git rev-parse HEAD)"
mkdir -p "$tools"
GOMAXPROCS=2 go build -p 2 -o "$tools/" ./cmd/dev-build-batch ./cmd/dev-build-record ./cmd/dev-build-metrics ./cmd/dev-build-ready ./cmd/batch-acceptance
controller="$tools/dev-build-batch"
"$tools/dev-build-metrics" --state "$state" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" > "$state/metrics.json.tmp"
mv "$state/metrics.json.tmp" "$state/metrics.json"
"$controller" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" \
  --state "$state" --installer "$PWD/scripts/dev-install-mac.sh" \
  --slots "${FENNEC_BATCH_SLOTS:-2}" --estimate "${FENNEC_BATCH_ESTIMATE:-5m}" \
  --preempt-below "${FENNEC_BATCH_PREEMPT_BELOW:-0.30}" \
  --stagger "${FENNEC_BATCH_STAGGER:-15s}" --idle-exit "${FENNEC_BATCH_IDLE_EXIT:-1m}"
"$tools/dev-build-metrics" --state "$state" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" > "$state/metrics.json.tmp"
mv "$state/metrics.json.tmp" "$state/metrics.json"
"$tools/dev-build-ready" --state "$state" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" > "$state/ready.json.tmp"
mv "$state/ready.json.tmp" "$state/ready.json"
if [ -s "$state/ready.json" ]; then
  identity=$(jq -r .build_id "$state/ready.json")
  case "$identity" in *[!A-Za-z0-9_.-]*|'') exit 2 ;; esac
  acceptance="$state/acceptance/$identity"
  if ! jq -e '.completed_at != null and .completed_at != ""' "$acceptance/evidence/report.json" >/dev/null 2>&1; then
    if [ -e "$acceptance" ]; then mv "$acceptance" "$acceptance.incomplete-$(date +%s)"; fi
    bash scripts/accept-macos-batch.sh "$state/ready.json" "$tools" "$acceptance"
  fi
fi
