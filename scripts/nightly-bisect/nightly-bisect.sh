#!/bin/bash
# FEN-817: one pass of the nightly failure bisector on the cloud computer
# (nightly-bisect.timer, every 10 minutes). Builds the tool from origin/main
# and handles the newest failed nightly run of each workflow, once.
# See docs/nightly-bisect.md.
set -u
: "${HOME:=$(getent passwd "$(id -u)" | cut -d: -f6)}"
export HOME
export PATH=/usr/local/go/bin:$HOME/.local/fennec/bin:$PATH
REPO=${NIGHTLY_BISECT_REPO:-$HOME/repos/runta-dev/fennec}
TREE=${NIGHTLY_BISECT_TREE:-$HOME/repos/runta-dev/fennec-nightly-bisect-tool}
STATE=${NIGHTLY_BISECT_STATE:-$HOME/.fen/nightly-bisect}
mkdir -p "$STATE"
exec 8>"$STATE/.build.lock"
flock -n 8 || exit 0
git -C "$REPO" fetch -q origin main || exit 2
SHA=$(git -C "$REPO" rev-parse origin/main)
if [ ! -d "$TREE" ]; then git -C "$REPO" worktree add -q --detach "$TREE" "$SHA" || exit 2; fi
if [ "$(cat "$STATE/.built" 2>/dev/null)" != "$SHA" ] || [ ! -x "$STATE/nightly-bisect" ]; then
  git -C "$TREE" checkout -q --detach --force "$SHA" || exit 2
  (cd "$TREE" && go build -o "$STATE/nightly-bisect.new" ./scripts/nightly-bisect) || exit 2
  mv "$STATE/nightly-bisect.new" "$STATE/nightly-bisect" && echo "$SHA" > "$STATE/.built"
fi
exec 8>&-
exec "$STATE/nightly-bisect" run "$@"
