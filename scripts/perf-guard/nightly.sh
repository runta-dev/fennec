#!/bin/bash
# FEN-600 / FEN-648 nightly performance guard, run on the cloud computer
# (perf-guard.timer). Measures origin/main:
#   1. Cloud-local board operations on a copy of the real board,
#   2. Desktop UI operations on Jarvis (macOS) in a separate background window
#      on a preview fixture made from the same board copy,
#   3. Menubar popup open-to-interactive on Jarvis in an isolated background
#      non-activating panel,
#   4. Mac local daemon + Mac → cloud network/TTFB/per-operation round trips,
#      when the Mac is online.
# Then `perf-guard judge` checks p95 budgets and two-consecutive-run (>20%)
# median regressions and writes $RESULTS/latest.md, latest.json, history.jsonl
# and runs/. Exit 1 = a check failed, 2 = the guard itself could not run.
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
SSH_WORKER=(ssh -o ControlMaster=no -o ControlPath=none -o BatchMode=yes -o ConnectTimeout=20 -o ServerAliveInterval=10 -o ServerAliveCountMax=3 "$WORKER")
SCP_WORKER=(scp -o ControlMaster=no -o ControlPath=none -o BatchMode=yes -o ConnectTimeout=20 -o ServerAliveInterval=10 -o ServerAliveCountMax=3 -q)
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

# A copy: the board bench posts and toggles a probe thread in it; the live board is never written.
mkdir -p "$work/home/.fen"
cp -a "$BOARD" "$work/home/.fen/board" || exit 2
"$work/perf-guard" fixture -home "$work/home" -out "$work/fixture.json" || exit 2
reports=()
"$work/perf-guard" board -home "$work/home" -out "$work/board.json" -source "$SHA" && reports+=("$work/board.json")

# Desktop + Menubar on Jarvis. The fixture holds the account's data: it stays
# in a private directory there and is removed after the run.
remote='~/.cache/perf-guard'
if gzip -9 -c "$work/fixture.json" | "${SSH_WORKER[@]}" "umask 077; mkdir -p $remote && gunzip > $remote/fixture.json" \
  && "${SSH_WORKER[@]}" "set -e; export PATH=/opt/homebrew/bin:/usr/local/go/bin:\$PATH
      rc=0; rm -f $remote/desktop.json $remote/first-visit.json $remote/menubar.json $remote/input.json
      cd ~/repos/runta-dev/fennec && git fetch -q origin main
      ~/.local/bin/fennec-macbook-dev-build --build-only --tag perf-guard $SHA >$remote/build.log 2>&1
      rm -rf $remote/app $remote/src && mkdir -p $remote/src
      ditto ~/repos/runta-dev/fennec-build/build/Fennec.app $remote/app/Fennec.app
      git archive $SHA go.mod go.sum internal third_party scripts/perf-guard | tar -x -C $remote/src
      (cd $remote/src && go build -o $remote/perf-guard ./scripts/perf-guard)
      $remote/perf-guard desktop -as-console-user=false -binary $remote/app/Fennec.app/Contents/MacOS/fennec-desktop \
        -fixture $remote/fixture.json -dir $remote/run -out $remote/desktop.json -source $SHA || rc=\$?
      $remote/perf-guard desktop -as-console-user=false -binary $remote/app/Fennec.app/Contents/MacOS/fennec-desktop \
        -fixture $remote/fixture.json -dir $remote/first-run -out $remote/first-visit.json -source $SHA -only open_first || rc=\$?
      FENNEC_MENUBAR_BENCH=$remote/menubar.json FENNEC_MENUBAR_BENCH_SAMPLES=10 FENNEC_MENUBAR_BENCH_SOURCE=$SHA \
        $remote/app/Fennec.app/Contents/MacOS/Fennec >$remote/menubar.log 2>&1 || rc=\$?
      bash $remote/src/scripts/perf-guard/vm-input.sh $remote/app/Fennec.app $remote/fixture.json $remote/perf-guard $SHA $remote/input.json || rc=\$?
      rm -f $remote/fixture.json; exit \$rc"; then :; else log "jarvis ui suite failed (its report says why)"; fi
"${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/desktop.json" "$work/desktop.json" 2>/dev/null && reports+=("$work/desktop.json")
"${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/first-visit.json" "$work/first-visit.json" 2>/dev/null && reports+=("$work/first-visit.json")
"${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/menubar.json" "$work/menubar.json" 2>/dev/null && reports+=("$work/menubar.json")
"${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/input.json" "$work/input.json" 2>/dev/null && reports+=("$work/input.json")
"${SSH_WORKER[@]}" "rm -f $remote/fixture.json" 2>/dev/null || true

# Mac local daemon + Mac → cloud network probe, only when the Mac is online.
project=$("$work/perf-guard" meta -fixture "$work/fixture.json" -field project)
thread=$("$work/perf-guard" meta -fixture "$work/fixture.json" -field thread)
if ssh -o ControlMaster=no -o ControlPath=none -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=10 -o ServerAliveCountMax=3 "$MAC" true 2>/dev/null; then
  "$work/perf-guard" mac -ssh "$MAC" -project "$project" -thread "$thread" -out "$work/mac.json" && reports+=("$work/mac.json")
fi
for r in "${reports[@]}"; do cp "$r" "$RESULTS/raw-$(basename "$r")"; done
"$work/perf-guard" judge -results "$RESULTS" -source "$SHA" "${reports[@]}"
