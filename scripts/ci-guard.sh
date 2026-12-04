#!/bin/sh
# Runs a self-hosted CI step under cmd/ci-guard, so cancelling the step stops
# everything it started (FEN-923). Use it with exec, so the guard is the
# process the runner signals:
#   run: exec sh scripts/ci-guard.sh --label ios -- bash scripts/check-ios.sh
set -eu
cd "$(dirname "$0")/.."
export PATH="/opt/homebrew/bin:/usr/local/go/bin:$PATH"
dir=${FENNEC_CI_GUARD_DIR:-$HOME/.cache/fennec-ci-guard}
mkdir -p "$dir/bin"
binary=$(mktemp "$dir/bin/ci-guard.XXXXXXXX")
if ! perl -e 'alarm 120; exec @ARGV' go build -o "$binary" ./cmd/ci-guard; then
  rm -f "$binary"
  exit 125
fi
# Other steps may be running an older copy; rename leaves theirs intact.
mv -f "$binary" "$dir/bin/ci-guard"
export FENNEC_CI_GUARD_DIR="$dir"
exec "$dir/bin/ci-guard" "$@"
