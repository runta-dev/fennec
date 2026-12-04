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
GOMAXPROCS=2 go build -p 2 -o "$tools/" ./cmd/dev-build-batch ./cmd/dev-build-record ./cmd/dev-build-metrics ./cmd/dev-build-ready
# Keep only the 5 newest compiled tool snapshots so main pushes do not grow
# tools/ unbounded (FEN-851).
ls -dt "$state/tools"/* 2>/dev/null | tail -n +6 | while IFS= read -r old_tools; do
  [ "$old_tools" != "$tools" ] || continue
  rm -rf "$old_tools" 2>/dev/null || true
done
controller="$tools/dev-build-batch"
slots=${FENNEC_BATCH_SLOTS:-3}
# Admitted through build-exec's reserved lane while Jarvis was over its load
# gate: bounded to one build slot (FEN-829).
if [ "${FENNEC_BUILD_ADMISSION:-}" = reserved ]; then slots=1; fi
"$tools/dev-build-metrics" --state "$state" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" > "$state/metrics.json.tmp"
mv "$state/metrics.json.tmp" "$state/metrics.json"
"$controller" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" \
  --state "$state" --installer "$PWD/scripts/dev-install-mac.sh" \
  --slots "$slots" --estimate "${FENNEC_BATCH_ESTIMATE:-5m}" \
  --preempt-below "${FENNEC_BATCH_PREEMPT_BELOW:-0.30}" \
  --stagger "${FENNEC_BATCH_STAGGER:-15s}" --idle-exit "${FENNEC_BATCH_IDLE_EXIT:-1m}"
"$tools/dev-build-metrics" --state "$state" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" > "$state/metrics.json.tmp"
mv "$state/metrics.json.tmp" "$state/metrics.json"
# Installation on the user's MacBook runs in its own cloud service
# (scripts/deliver-macos-batch.sh, FEN-847), so packaging never waits on it.
