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
remote='~/.cache/perf-guard'
cleanup() {
  "${SSH_WORKER[@]}" "rm -f $remote/fixture.json" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT
log "measuring $SHA in $work"
(cd "$TREE" && go build -o "$work/perf-guard" ./scripts/perf-guard) || { log "build failed"; exit 2; }

# Copies: the board bench posts and toggles a probe thread in it; the live board is never written.
# Keep a clean base copy in case we need a matched-fixture board comparison against a baseline commit.
mkdir -p "$work/home-base/.fen" "$work/home/.fen"
cp -a "$BOARD" "$work/home-base/.fen/board" || exit 2
cp -a "$work/home-base/.fen/board" "$work/home/.fen/board" || exit 2
"$work/perf-guard" fixture -home "$work/home-base" -out "$work/fixture.json" || exit 2
reports=()
"$work/perf-guard" board -home "$work/home" -out "$work/board.json" -source "$SHA" && reports+=("$work/board.json")
"$work/perf-guard" computer-use -out "$work/computer-use.json" -source "$SHA" && reports+=("$work/computer-use.json")

# Desktop + Menubar on Jarvis. The fixture holds the account's data: it stays
# in a private directory there and is removed in cleanup (after any same-fixture A/B).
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
      exit \$rc"; then :; else log "jarvis ui suite failed (its report says why)"; fi
"${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/desktop.json" "$work/desktop.json" 2>/dev/null && reports+=("$work/desktop.json")
"${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/first-visit.json" "$work/first-visit.json" 2>/dev/null && reports+=("$work/first-visit.json")
"${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/menubar.json" "$work/menubar.json" 2>/dev/null && reports+=("$work/menubar.json")
"${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/input.json" "$work/input.json" 2>/dev/null && reports+=("$work/input.json")

# Mac local daemon + Mac → cloud network probe, only when the Mac is online.
project=$("$work/perf-guard" meta -fixture "$work/fixture.json" -field project)
thread=$("$work/perf-guard" meta -fixture "$work/fixture.json" -field thread)
if ssh -o ControlMaster=no -o ControlPath=none -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=10 -o ServerAliveCountMax=3 "$MAC" true 2>/dev/null; then
  "$work/perf-guard" mac -ssh "$MAC" -project "$project" -thread "$thread" -out "$work/mac.json" && reports+=("$work/mac.json")
fi

# FEN-676: before failing any 2nd-consecutive >20% median regression, compare
# the candidate metrics against the last clean baseline (or parent) commit on
# the exact same fixture so data growth is labeled "data_change" instead of a
# code regression.
judge_extra=()
CMP_COUNT=0
CMP_SHA=""
CMP_DESKTOP_OPS=""
CMP_OPEN_FIRST=0
CMP_INPUT=0
CMP_MENUBAR=0
CMP_BOARD=0
cand_env=$("$work/perf-guard" candidates -results "$RESULTS" -source "$SHA" -format shell "${reports[@]}" 2>/dev/null || true)
if [ -n "$cand_env" ]; then
  eval "$cand_env"
fi
if [ "$CMP_COUNT" -gt 0 ]; then
  if [ -z "$CMP_SHA" ] || [ "$CMP_SHA" = "$SHA" ] || ! git -C "$REPO" cat-file -e "${CMP_SHA}^{commit}" 2>/dev/null; then
    CMP_SHA=$(git -C "$REPO" rev-parse "${SHA}^" 2>/dev/null || true)
  fi
  if [ -n "$CMP_SHA" ] && [ "$CMP_SHA" != "$SHA" ]; then
    log "same-fixture comparison against $CMP_SHA (ops=$CMP_DESKTOP_OPS open_first=$CMP_OPEN_FIRST input=$CMP_INPUT menubar=$CMP_MENUBAR board=$CMP_BOARD)"
    judge_extra+=(-compare-source "$CMP_SHA")
    if [ "$CMP_BOARD" -eq 1 ]; then
      mkdir -p "$work/home-cmp/.fen" "$work/cmp-src"
      cp -a "$work/home-base/.fen/board" "$work/home-cmp/.fen/board"
      git -C "$REPO" archive "$CMP_SHA" go.mod go.sum internal third_party scripts/perf-guard | tar -x -C "$work/cmp-src"
      if (cd "$work/cmp-src" && go build -o "$work/perf-guard-cmp" ./scripts/perf-guard) \
        && "$work/perf-guard-cmp" board -home "$work/home-cmp" -out "$work/compare-board.json" -source "$CMP_SHA"; then
        judge_extra+=(-compare "$work/compare-board.json")
      fi
    fi
    if [ -n "$CMP_DESKTOP_OPS" ] || [ "$CMP_OPEN_FIRST" -eq 1 ] || [ "$CMP_MENUBAR" -eq 1 ] || [ "$CMP_INPUT" -eq 1 ]; then
      if "${SSH_WORKER[@]}" "set -e; export PATH=/opt/homebrew/bin:/usr/local/go/bin:\$PATH
          rc=0; rm -f $remote/cmp-desktop.json $remote/cmp-first-visit.json $remote/cmp-menubar.json $remote/cmp-input.json
          cd ~/repos/runta-dev/fennec
          ~/.local/bin/fennec-macbook-dev-build --build-only --tag perf-guard-cmp $CMP_SHA >$remote/cmp-build.log 2>&1
          rm -rf $remote/cmp-app && mkdir -p $remote/cmp-app
          ditto ~/repos/runta-dev/fennec-build/build/Fennec.app $remote/cmp-app/Fennec.app
          if [ -n '$CMP_DESKTOP_OPS' ]; then
            $remote/perf-guard desktop -as-console-user=false -binary $remote/cmp-app/Fennec.app/Contents/MacOS/fennec-desktop \
              -fixture $remote/fixture.json -dir $remote/cmp-run -out $remote/cmp-desktop.json -source $CMP_SHA -only '$CMP_DESKTOP_OPS' || rc=\$?
          fi
          if [ '$CMP_OPEN_FIRST' -eq 1 ]; then
            $remote/perf-guard desktop -as-console-user=false -binary $remote/cmp-app/Fennec.app/Contents/MacOS/fennec-desktop \
              -fixture $remote/fixture.json -dir $remote/cmp-first-run -out $remote/cmp-first-visit.json -source $CMP_SHA -only open_first || rc=\$?
          fi
          if [ '$CMP_MENUBAR' -eq 1 ]; then
            FENNEC_MENUBAR_BENCH=$remote/cmp-menubar.json FENNEC_MENUBAR_BENCH_SAMPLES=10 FENNEC_MENUBAR_BENCH_SOURCE=$CMP_SHA \
              $remote/cmp-app/Fennec.app/Contents/MacOS/Fennec >$remote/cmp-menubar.log 2>&1 || rc=\$?
          fi
          if [ '$CMP_INPUT' -eq 1 ]; then
            bash $remote/src/scripts/perf-guard/vm-input.sh $remote/cmp-app/Fennec.app $remote/fixture.json $remote/perf-guard $CMP_SHA $remote/cmp-input.json || rc=\$?
          fi
          exit \$rc"; then :; else log "jarvis comparison suite failed"; fi
      "${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/cmp-desktop.json" "$work/compare-desktop.json" 2>/dev/null && judge_extra+=(-compare "$work/compare-desktop.json")
      "${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/cmp-first-visit.json" "$work/compare-first-visit.json" 2>/dev/null && judge_extra+=(-compare "$work/compare-first-visit.json")
      "${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/cmp-menubar.json" "$work/compare-menubar.json" 2>/dev/null && judge_extra+=(-compare "$work/compare-menubar.json")
      "${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/cmp-input.json" "$work/compare-input.json" 2>/dev/null && judge_extra+=(-compare "$work/compare-input.json")
    fi
  fi
fi

"${SSH_WORKER[@]}" "rm -f $remote/fixture.json" 2>/dev/null || true
for r in "${reports[@]}"; do cp "$r" "$RESULTS/raw-$(basename "$r")"; done
"$work/perf-guard" judge -results "$RESULTS" -source "$SHA" "${judge_extra[@]}" "${reports[@]}"
