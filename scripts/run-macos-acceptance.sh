#!/bin/sh
# Optional, manual: install the newest successful main batch package in a
# disposable Tart VM and run the registered acceptance scripts (FEN-816
# consumer). Since FEN-847 it is not part of delivery and has no timer:
# packages go straight to the user's MacBook (scripts/deliver-macos-batch.sh)
# and the user accepts there. Run it by hand on Jarvis when a scripted check
# is wanted; nothing waits for it.
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export PATH="/opt/homebrew/bin:/usr/local/go/bin:$HOME/.cargo/bin:$HOME/go/bin:$PATH"
state=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
mkdir -p "$state" "$HOME/.local/bin"
install -m 755 scripts/qa/test-slot.sh "$HOME/.local/bin/fennec-test-slot.new"
mv "$HOME/.local/bin/fennec-test-slot.new" "$HOME/.local/bin/fennec-test-slot"
tools="$state/tools/$(git rev-parse HEAD)"
if [ ! -x "$tools/batch-acceptance" ] || [ ! -x "$tools/dev-build-ready" ]; then
  mkdir -p "$tools"
  GOMAXPROCS=2 go build -p 2 -o "$tools/" ./cmd/dev-build-ready ./cmd/batch-acceptance
fi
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
