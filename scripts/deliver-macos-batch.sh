#!/bin/sh
# Install the newest successful main batch package on the user's MacBook
# (FEN-847). Runs on the cloud computer from fennec-macos-delivery.timer.
#
# This is the delivery step: once the package is installed and the installed
# commit contains a thread's commit, the thread goes to review and the user
# accepts it on the installed app. There is no agent-side acceptance,
# screenshot check, Jarvis capacity wait or nightly wait before delivery.
#
#   1. Read the newest successful Desktop package on main from Jarvis's build
#      log (dev-build-ready, read-only; no build slot or load admission).
#   2. Stream that signed bundle to the MacBook through the cloud computer.
#   3. Install it there with scripts/dev-install-mac.sh in reuse-only mode
#      (never compiles on the MacBook) and in the background (open -g: no
#      window activation, theme or input change).
#   4. Verify the installed commit contains the package commit, then append
#      one line to $state/deliveries.jsonl. scripts/wait-delivered.sh reads it.
#
# Exit 75 means "try again on the next tick" (MacBook offline, Jarvis
# unreachable, another delivery running); systemd treats it as success.
set -eu
worker=${FENNEC_BATCH_WORKER:-shiqis-jarvis}
mac=${FENNEC_DELIVERY_MAC:-Shiqis-MacBook-Pro.local}
state=${FENNEC_DELIVERY_STATE:-$HOME/.cache/fennec-delivery}
repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$state"
exec 9>"$state/lock"
flock -n 9 || exit 75
ssh_mac() { timeout "$1" ssh -o BatchMode=yes -o ConnectTimeout=15 -o ControlMaster=no -o ControlPath=none "$mac" "$2"; }
ssh_worker() { timeout "$1" ssh -o BatchMode=yes -o ConnectTimeout=15 -o ControlMaster=no -o ControlPath=none "$worker" "$2"; }
log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }

ready=$(ssh_worker 60 's=$HOME/.cache/fennec-dev-install; t=$(ls -td "$s"/tools/*/dev-build-ready 2>/dev/null | head -n 1); [ -n "$t" ] || exit 75; "$t" --state "$s" --repo "${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}"') || {
  log "could not read the newest package from $worker"
  exit 75
}
[ -n "$ready" ] || exit 0
build_id=$(printf '%s' "$ready" | jq -r .build_id)
sha=$(printf '%s' "$ready" | jq -r .source_sha)
app=$(printf '%s' "$ready" | jq -r .artifact)
built_at=$(printf '%s' "$ready" | jq -r '.finished_at // .at')
case "$build_id" in *[!A-Za-z0-9_.-]*|'') log "bad build id"; exit 2 ;; esac
case "$sha" in *[!0-9a-f]*) log "bad sha"; exit 2 ;; esac
[ "${#sha}" = 40 ] || { log "bad sha"; exit 2; }
case "$app" in *[!A-Za-z0-9_./-]*|'') log "bad artifact path"; exit 2 ;; esac
[ "$(cat "$state/delivered-sha" 2>/dev/null || true)" != "$sha" ] || exit 0
# A package whose installation failed twice waits for the next one.
failures=$(cat "$state/failures-$sha" 2>/dev/null || echo 0)
[ "$failures" -lt 2 ] || exit 0

git -C "$repo" fetch --quiet origin main
record() {
  status=$1 installed=$2 version=$3
  started_at=$4
  jq -cn --arg build_id "$build_id" --arg sha "$sha" --arg installed "$installed" \
    --arg version "$version" --arg mac "$mac" --arg status "$status" \
    --arg built_at "$built_at" --arg started_at "$started_at" \
    --arg installed_at "$(TZ=Asia/Singapore date +%Y-%m-%dT%H:%M:%S%:z)" --argjson ready "$ready" \
    '{schema:1,status:$status,build_id:$build_id,source_sha:$sha,installed_sha:$installed,version:$version,mac:$mac,built_at:$built_at,delivery_started_at:$started_at,installed_at:$installed_at,covered_threads:($ready.covered_threads // [])}' \
    >> "$state/deliveries.jsonl"
  printf '%s\n' "$sha" > "$state/delivered-sha"
  rm -f "$state/failures-$sha"
}
started_at=$(TZ=Asia/Singapore date +%Y-%m-%dT%H:%M:%S%:z)

installed=$(ssh_mac 60 'cat ~/.cache/fennec-dev-install/installed-commit 2>/dev/null || true') || {
  log "$mac is offline; delivery of $build_id waits"
  exit 75
}
if [ -n "$installed" ] && git -C "$repo" merge-base --is-ancestor "$sha" "$installed" 2>/dev/null; then
  version=$(ssh_mac 60 'defaults read /Applications/Fennec.app/Contents/Info.plist CFBundleShortVersionString' || true)
  record already_installed "$installed" "$version" "$started_at"
  exit 0
fi

log "delivering $build_id ($sha) to $mac"
# The MacBook runs the installer from its own worktree at the package commit,
# so it never depends on the user's checkout state.
ssh_mac 300 "set -e; cd ~/repos/runta-dev/fennec && git fetch --quiet origin
w=\$HOME/repos/runta-dev/fennec-delivery
[ -e \"\$w/.git\" ] || git worktree add --quiet --detach \"\$w\" $sha
git -C \"\$w\" checkout --quiet --detach --force $sha" || { log "could not prepare the MacBook worktree"; exit 75; }
dest='$HOME/.cache/fennec-dev-install/delivered-artifacts'
ssh_worker 900 "a=\$(dirname '$app'); [ \"\$(cat \"\$a/commit\")\" = $sha ] && tar -C \"\$a\" -czf - Fennec.app commit" |
  ssh_mac 900 "set -e; d=$dest/$sha-desktop1; if [ -d \"\$d/Fennec.app\" ]; then cat >/dev/null; exit 0; fi
rm -rf \"\$d.part\"; mkdir -p \"\$d.part\"; tar -xzf - -C \"\$d.part\"
[ \"\$(cat \"\$d.part/commit\")\" = $sha ]; codesign --verify --deep --strict \"\$d.part/Fennec.app\"
mv \"\$d.part\" \"\$d\"
ls -dt $dest/*-desktop1 | tail -n +4 | while read -r old; do rm -rf \"\$old\"; done" || {
  log "could not copy $build_id to $mac"
  exit 75
}
install_log=/tmp/fennec-dev-install-batch-$(printf '%s' "$sha" | cut -c1-12).log
ssh_mac 60 "cd ~/repos/runta-dev/fennec-delivery && FENNEC_BUILD_DESKTOP=1 FENNEC_DEV_BACKGROUND=1 FENNEC_DEV_REUSE_ONLY=1 FENNEC_DEV_ARTIFACT_DIR=$dest nohup scripts/dev-install-mac.sh --tag batch $sha > $install_log 2>&1 < /dev/null & echo started" >/dev/null || {
  log "could not start the install on $mac"
  exit 75
}
# The app restart drops the relay and this ssh call with it; ask again and
# dev-install-wait.sh answers at once from the finished log.
deadline=$(( $(date +%s) + 1800 ))
until result=$(ssh_mac 1500 "~/repos/runta-dev/fennec-delivery/scripts/dev-install-wait.sh $install_log 1400") &&
  printf '%s\n' "$result" | grep -qE '^(INSTALL_OK|SKIP|FAILED)'; do
  [ "$(date +%s)" -lt "$deadline" ] || { log "install on $mac did not finish in 30 minutes"; exit 75; }
  sleep 20
done
case "$result" in
  FAILED*)
    echo $((failures + 1)) > "$state/failures-$sha"
    # Logged, not a unit failure: the timer keeps running for the next package.
    log "install of $build_id failed: $result"
    exit 0 ;;
esac
installed=$(ssh_mac 60 'cat ~/.cache/fennec-dev-install/installed-commit') || exit 75
version=$(ssh_mac 60 'defaults read /Applications/Fennec.app/Contents/Info.plist CFBundleShortVersionString') || exit 75
git -C "$repo" merge-base --is-ancestor "$sha" "$installed" || {
  echo $((failures + 1)) > "$state/failures-$sha"
  log "installed commit $installed does not contain $sha"
  exit 0
}
record installed "$installed" "$version" "$started_at"
log "installed $build_id on $mac: $version ($installed)"
