#!/bin/bash
# On-demand performance guard for the cloud browser, menu bar and batch builds.
set -u
# systemd starts it without HOME.
: "${HOME:=$(getent passwd "$(id -u)" | cut -d: -f6)}"
export HOME
export PATH=/usr/local/go/bin:$PATH
RESULTS=${PERF_GUARD_RESULTS:-$HOME/.fen/perf-guard}
REPO=${PERF_GUARD_REPO:-$HOME/repos/runta-dev/fennec}
TREE=${PERF_GUARD_TREE:-$HOME/repos/runta-dev/fennec-perf-guard}
WORKER=${PERF_GUARD_WORKER:-shiqis-jarvis}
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
trap 'rm -rf "$work"' EXIT
log "measuring $SHA in $work"
(cd "$TREE" && go build -o "$work/perf-guard" ./scripts/perf-guard) || { log "build failed"; exit 2; }

reports=()
"$work/perf-guard" computer-use -out "$work/computer-use.json" -source "$SHA" && reports+=("$work/computer-use.json")

# Run the isolated Menubar benchmark from the selected build on Jarvis.
if "${SSH_WORKER[@]}" "set -e; umask 077; export PATH=/opt/homebrew/bin:/usr/local/go/bin:\$PATH
      mkdir -p $remote
      rm -f $remote/menubar.json
      cd ~/repos/runta-dev/fennec && git fetch -q origin main
      ~/.local/bin/fennec-macbook-dev-build --build-only --tag perf-guard $SHA >$remote/build.log 2>&1
      app_src=\$(grep '^BUILD_ONLY_OK ' $remote/build.log | tail -n 1 | sed 's/.*, bundle //; s/)\$//')
      test -d \"\$app_src\"
      rm -rf $remote/app && mkdir -p $remote/app
      ditto \"\$app_src\" $remote/app/Fennec.app
      FENNEC_MENUBAR_BENCH=$remote/menubar.json FENNEC_MENUBAR_BENCH_SAMPLES=10 FENNEC_MENUBAR_BENCH_SOURCE=$SHA \
        $remote/app/Fennec.app/Contents/MacOS/Fennec >$remote/menubar.log 2>&1"; then
  "${SCP_WORKER[@]}" "$WORKER:.cache/perf-guard/menubar.json" "$work/menubar.json" 2>/dev/null && reports+=("$work/menubar.json")
else
  log "Jarvis Menubar benchmark failed"
fi

# O3·KR1 (FEN-829): main batch build pipeline numbers from Jarvis's build log.
if sh "$TREE/scripts/build-kr.sh" --format perf-guard > "$work/build-pipeline.json" 2>"$work/build-pipeline.log"; then
  reports+=("$work/build-pipeline.json")
else
  log "build pipeline numbers unavailable: $(tail -n 1 "$work/build-pipeline.log")"
fi

for report in "${reports[@]}"; do cp "$report" "$RESULTS/raw-$(basename "$report")"; done
"$work/perf-guard" judge -results "$RESULTS" -source "$SHA" "${reports[@]}"
