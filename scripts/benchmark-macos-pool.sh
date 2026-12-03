#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export PATH="/opt/homebrew/bin:/usr/local/go/bin:$HOME/.cargo/bin:$HOME/go/bin:$PATH"
state=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
root=$(cat "$state/external-build-root")
[ -d "$root" ]
tools="$state/tools/$(git rev-parse HEAD)"
mkdir -p "$tools"
GOMAXPROCS=2 go build -p 2 -o "$tools/" ./cmd/dev-build-benchmark ./cmd/dev-build-ready
exec "$tools/dev-build-benchmark" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}" \
  --installer "$PWD/scripts/dev-install-mac.sh" --state "$state" \
  --ready-tool "$tools/dev-build-ready" --output "${root%/*}/benchmark-$(date +%Y%m%d-%H%M%S)"
