#!/bin/bash
# FEN-600 nightly performance guard, run on the cloud computer
# (perf-guard.timer). Measures origin/main:
#   1. the cloud board's operations on a copy of the real board,
#   2. the Desktop operations on Jarvis (macOS): a build of the commit in a
#      background window on a preview fixture made from the same copy,
#   3. the send path from the person's Mac to the cloud, when it is online.
# Then `perf-guard judge` checks budgets and the history and writes
# $RESULTS/latest.md, latest.json, history.jsonl and runs/. Exit 1 = a check
# failed (the summary names it), 2 = the guard itself could not run.
# See docs/performance-guard.md.
set -u
# systemd starts it without HOME.
: "${HOME:=$(getent passwd "$(id -u)" | cut -d: -f6)}"
export HOME
export PATH=/usr/local/go/bin:$PATH
RESULTS=${PERF_GUARD_RESULTS:-$HOME/.fen/perf-guard}
REPO=${PERF_GUARD_REPO:-$HOME/repos/runta-dev/fennec}
TREE=${PERF_GUARD_TREE:-$HOME/repos/runta-dev/fennec-perf-guard}
WORKER=${PERF_GUARD_WORKER:-shiqis-jarvis}
MAC=${PERF_GUARD_MAC:-Shiqis-MacBook-Pro.local}
BOARD=${PERF_GUARD_BOARD:-$HOME/.fen/board}
mkdir -p "$RESULTS"
exec 8>"$RESULTS/.lock"
flock -n 8 || { echo "another perf-guard run is going"; exit 2; }
log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }

git -C "$REPO" fetch -q origin main || { log "fetch failed"; exit 2; }
SHA=${1:-$(git -C "$REPO" rev-parse origin/main)}
if [ ! -d "$TREE" ]; then git -C "$REPO" worktree add -q --detach "$TREE" "$SHA" || exit 2; fi
git -C "$TREE" checkout -q --detach --force "$SHA" || exit 2
work=$(mktemp -d /tmp/perf-guard.XXXXXX)
trap 'rm -rf "$work"' EXIT
log "measuring $SHA in $work"
(cd "$TREE" && go build -o "$work/perf-guard" ./scripts/perf-guard) || { log "build failed"; exit 2; }

# A copy: the board bench posts into it; the live board is never written.
mkdir -p "$work/home/.fen"
cp -a "$BOARD" "$work/home/.fen/board" || exit 2
"$work/perf-guard" fixture -home "$work/home" -out "$work/fixture.json" || exit 2
reports=()
"$work/perf-guard" board -home "$work/home" -out "$work/board.json" -source "$SHA" && reports+=("$work/board.json")

# Desktop on Jarvis. The fixture holds the account's data: it stays in a
# private directory there and is removed after the run.
remote='~/.cache/perf-guard'
# Desktop starts straight from this ssh session (-as-console-user=false):
# `launchctl asuser` over ssh stops with "Could not switch to audit
# session", and the console belongs to this user anyway (FEN-606).
# The link to Jarvis is slow for big files: the fixture goes compressed over
# ssh, and the runner is built there from the same commit.
if gzip -9 -c "$work/fixture.json" | ssh -o ConnectTimeout=20 "$WORKER" "umask 077; mkdir -p $remote && gunzip > $remote/fixture.json" \
  && ssh "$WORKER" "set -e; export PATH=/opt/homebrew/bin:/usr/local/go/bin:\$PATH
      rc=0; rm -f $remote/desktop.json
      cd ~/repos/runta-dev/fennec && git fetch -q origin main
      ~/.local/bin/fennec-macbook-dev-build --build-only --tag perf-guard $SHA >$remote/build.log 2>&1
      rm -rf $remote/app $remote/src && mkdir -p $remote/src
      ditto ~/repos/runta-dev/fennec-build/build/Fennec.app $remote/app/Fennec.app
      git archive $SHA go.mod go.sum internal third_party scripts/perf-guard | tar -x -C $remote/src
      (cd $remote/src && go build -o $remote/perf-guard ./scripts/perf-guard)
      $remote/perf-guard desktop -as-console-user=false -binary $remote/app/Fennec.app/Contents/MacOS/fennec-desktop \
        -fixture $remote/fixture.json -dir $remote/run -out $remote/desktop.json -source $SHA || rc=\$?
      rm -f $remote/fixture.json; exit \$rc"; then :; else log "desktop suite failed (its report says why)"; fi
scp -q "$WORKER:.cache/perf-guard/desktop.json" "$work/desktop.json" && reports+=("$work/desktop.json")
ssh -o ConnectTimeout=20 "$WORKER" "rm -f $remote/fixture.json" 2>/dev/null

# The Mac's send path, only when it is online.
project=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["perf_guard"]["project"])' "$work/fixture.json")
if ssh -o ConnectTimeout=15 "$MAC" true 2>/dev/null; then
  "$work/perf-guard" mac -ssh "$MAC" -project "$project" -out "$work/mac.json" && reports+=("$work/mac.json")
fi
for r in "${reports[@]}"; do cp "$r" "$RESULTS/raw-$(basename "$r")"; done
"$work/perf-guard" judge -results "$RESULTS" -source "$SHA" "${reports[@]}"
