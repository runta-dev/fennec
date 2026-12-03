#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export PATH="/opt/homebrew/bin:/usr/local/go/bin:$HOME/.cargo/bin:$HOME/go/bin:$PATH"
state=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
mkdir -p "$state"
GOMAXPROCS=2 go build -p 2 -o "$state/dev-build-batch-$$" ./cmd/dev-build-batch
controller="$state/dev-build-batch-$$"
trap 'rm -f "$controller"' EXIT
"$controller" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" \
  --state "$state" --installer "$PWD/scripts/dev-install-mac.sh" \
  --slots "${FENNEC_BATCH_SLOTS:-2}" --estimate "${FENNEC_BATCH_ESTIMATE:-5m}" \
  --preempt-below "${FENNEC_BATCH_PREEMPT_BELOW:-0.30}" \
  --stagger "${FENNEC_BATCH_STAGGER:-15s}"
