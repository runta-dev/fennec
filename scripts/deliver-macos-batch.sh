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
#   2. Stage that signed bundle on the cloud computer, then send the MacBook
#      only the files that differ from its installed app (the relay is slow).
#   3. Install it there with scripts/dev-install-mac.sh in reuse-only mode
#      (never compiles on the MacBook) and in the background (open -g: no
#      window activation, theme or input change).
#   4. Verify the installed commit contains the package commit, then append
#      one line to $state/deliveries.jsonl (scripts/wait-delivered.sh reads
#      it for manual diagnosis).
#   5. Report the installed build to the board (`thread delivered`, FEN-878):
#      threads waiting in "delivering" whose commit it contains go to review.
#      A newer failed batch build is reported with `thread build-failed`, which
#      wakes only the thread whose commit broke it. Threads never wait here.
#
# Exit 75 means "try again on the next tick" (MacBook offline, Jarvis
# unreachable, another delivery running); systemd treats it as success.
set -eu
worker=${FENNEC_BATCH_WORKER:-shiqis-jarvis}
worker_from_mac=${FENNEC_DELIVERY_WORKER_FROM_MAC:-$worker}
if [ "$worker_from_mac" = shiqis-jarvis ]; then worker_from_mac=jarvis; fi
case "$worker_from_mac" in *[!A-Za-z0-9_.@-]*|'') exit 2 ;; esac
mac=${FENNEC_DELIVERY_MAC:-Shiqis-MacBook-Pro.local}
state=${FENNEC_DELIVERY_STATE:-$HOME/.cache/fennec-delivery}
repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$state"
exec 9>"$state/lock"
flock -n 9 || exit 75
ssh_mac() { timeout "$1" ssh -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -o ControlMaster=no -o ControlPath=none "$mac" "$2"; }
ssh_worker() { timeout "$1" ssh -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -o ControlMaster=no -o ControlPath=none "$worker" "$2"; }
project=${FENNEC_DELIVERY_PROJECT:-fennec-c98514}
# The board answers from this checkout which threads a build contains.
board_thread() { (cd "$repo" && timeout 180 fennec-terminal thread "$@"); }
# FEN-878: the newest installed build moves every "delivering" thread whose
# commit it contains to review. Repeated each tick: a thread may report
# `pushed` after the build that contains it was installed.
report_delivered() {
  last=$(grep '"status":"installed"' "$state/deliveries.jsonl" 2>/dev/null | tail -n 1)
  [ -n "$last" ] || return 0
  d_sha=$(printf '%s' "$last" | jq -r '.installed_sha // empty')
  d_version=$(printf '%s' "$last" | jq -r '.version // empty')
  d_build=$(printf '%s' "$last" | jq -r '.build_id // empty')
  case "$d_sha" in *[!0-9a-f]*|'') return 0 ;; esac
  if [ -n "$d_version" ]; then
    board_thread delivered "$project" "$d_sha" "$d_version" ${d_build:+"$d_build"} >&2 || true
  else
    board_thread delivered "$project" "$d_sha" >&2 || true
  fi
}
# FEN-878: the newest finished Desktop batch build failed after the newest
# good package ($1): wake only the thread whose commit the log points at.
report_build_failure() {
  good=$1
  last=$(ssh_worker 60 'grep "\"event\":\"finish\"" "$HOME/.cache/fennec-dev-install/builds.jsonl" | grep "\"desktop\":true" | grep -v "\"preempted\":true" | tail -n 1') || return 0
  [ -n "$last" ] || return 0
  printf '%s' "$last" | jq -e '(.exit_code // 0) != 0 or ((.failure_reason // "") != "")' >/dev/null 2>&1 || return 0
  f_build=$(printf '%s' "$last" | jq -r '.build_id // empty')
  f_sha=$(printf '%s' "$last" | jq -r '.source_sha // empty')
  f_reason=$(printf '%s' "$last" | jq -r '.failure_reason // empty')
  case "$f_build" in *[!A-Za-z0-9_.-]*|'') return 0 ;; esac
  case "$f_sha" in *[!0-9a-f]*|'') return 0 ;; esac
  [ "$f_sha" != "$good" ] || return 0
  ! grep -qxF "$f_build" "$state/failed-reported" 2>/dev/null || return 0
  f_log=$(ssh_worker 60 "tail -c 60000 \$HOME/.cache/fennec-dev-install/attempts/$f_build.log" 2>/dev/null || true)
  { printf 'failure: %s\n' "$f_reason"; printf '%s\n' "$f_log"; } |
    board_thread build-failed "$project" "$f_sha" "${good:--}" "$f_build" >&2 &&
    printf '%s\n' "$f_build" >> "$state/failed-reported"
}
log() {
  at=$(TZ=Asia/Singapore date +%Y-%m-%dT%H:%M:%S%:z)
  printf '%s %s\n' "$at" "$*" >&2
  jq -cn --arg at "$at" --arg sha "${sha:-}" --arg message "$*" \
    '{at:$at,source_sha:$sha,message:$message}' > "$state/progress.tmp"
  mv "$state/progress.tmp" "$state/progress.json"
}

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
printf '%s\n' "$ready" > "$state/ready.tmp"
mv "$state/ready.tmp" "$state/ready.json"
report_build_failure "$sha" || true
report_delivered || true
[ "$(cat "$state/delivered-sha" 2>/dev/null || true)" != "$sha" ] || exit 0
# A package whose installation failed twice waits for the next one.
failures=$(cat "$state/failures-$sha" 2>/dev/null || echo 0)
[ "$failures" -lt 2 ] || { log "installation failed twice for $sha; waiting for a newer package"; exit 0; }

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

ssh_mac 60 'if [ -e "/Library/Application Support/Fennec/patrol-machine" ] || [ "$(scutil --get ComputerName 2>/dev/null)" = "Fennec Patrol QA" ]; then echo "ERROR: fennec-patrol requires notarized stable releases to preserve inspection login. Use disposable vm1/vm2 (acquire --slot vm without --persistent) for batch acceptance." >&2; exit 2; fi' || {
  guard_status=$?
  [ "$guard_status" != 2 ] || exit 2
  log "$mac is unavailable; patrol protection could not be checked"
  exit 75
}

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
mac_home=$(ssh_mac 60 'printf %s "$HOME"') || { log "$mac is offline"; exit 75; }
case "$mac_home" in /Users/*) ;; *) log "unexpected MacBook home"; exit 2 ;; esac
case "$mac_home" in *[!A-Za-z0-9_./-]*) log "unexpected MacBook home"; exit 2 ;; esac
dest="$mac_home/.cache/fennec-dev-install/delivered-artifacts"
target="$dest/$sha-desktop1"
direct=0
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
case "$installed" in *[!0-9a-f]*|'') installed_base= ;; *) installed_base=$installed ;; esac
if [ "${#installed_base}" = 40 ]; then
  base_app="$(dirname "$(dirname "$app")")/$installed_base-desktop1/Fennec.app"
  block="${app%/Fennec.app}/delivery-block-$installed_base"
  if ssh_worker 30 "test -d '$base_app' && command -v zstd >/dev/null && command -v rsync >/dev/null" &&
    ssh_mac 30 "test -x /opt/homebrew/bin/zstd && ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=yes '$worker_from_mac' test -d '$app'"; then
    if block_sizes=$(ssh_worker 300 "set -e
rm -rf '$block.base'; cp -cR '$base_app' '$block.base'
rsync -ac --delete --no-whole-file --protocol=29 --only-write-batch='$block.rsync' '$app/' '$block.base/'
zstd -q -19 -T2 -f '$block.rsync' -o '$block.rsync.zst'
wc -c < '$block.rsync'; wc -c < '$block.rsync.zst'
rm -rf '$block.base'; rm -f '$block.rsync.sh'"); then
      block_bytes=$(printf '%s\n' "$block_sizes" | head -n 1 | tr -d ' ')
      packed_bytes=$(printf '%s\n' "$block_sizes" | tail -n 1 | tr -d ' ')
      transfer_start=$(date +%s)
      log "tailnet block transfer started: $installed_base -> $sha, $block_bytes delta bytes -> $packed_bytes zstd bytes"
      if ssh_mac 540 "set -e
[ \"\$(cat ~/.cache/fennec-dev-install/installed-commit)\" = '$installed_base' ] || exit 75
rm -rf '$target.block'; mkdir -p '$target.block'
cp -cR /Applications/Fennec.app '$target.block/Fennec.app'
payload_start=\$(date +%s)
ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=yes -o Compression=no -o ServerAliveInterval=15 -o ServerAliveCountMax=3 '$worker_from_mac' 'cat $block.rsync.zst' > '$target.block/update.rsync.zst'
printf 'tailnet block payload received in %s seconds\\n' \"\$(( \$(date +%s) - payload_start ))\"
/opt/homebrew/bin/zstd -q -d '$target.block/update.rsync.zst' -o '$target.block/update.rsync'
rsync -a --delete --read-batch='$target.block/update.rsync' '$target.block/Fennec.app/'
codesign --verify --deep --strict '$target.block/Fennec.app'
printf '%s\\n' '$sha' > '$target.block/commit'
rm -f '$target.block/update.rsync' '$target.block/update.rsync.zst'
if [ -d '$target' ]; then rm -rf '$target.block'; else mv '$target.block' '$target'; fi"; then
        direct=1
        log "tailnet block transfer and verification finished in $(( $(date +%s) - transfer_start )) seconds: $sha"
      else
        transfer_status=$?
        case "$transfer_status" in
          75)
            log "installed base changed; reading the new base on the next tick: $sha"
            exit 75 ;;
          255|124|137)
            log "block transfer connection failed (exit $transfer_status); retrying on the next tick: $sha"
            exit 75 ;;
        esac
        log "block reconstruction failed (exit $transfer_status); falling back to file delta: $sha"
        ssh_mac 60 "rm -rf '$target.block'" || true
      fi
    fi
  fi
fi
archive="${app%/Fennec.app}/delivery-delta.tar.xz"
if [ "$direct" = 0 ] && ssh_mac 30 "ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=yes '$worker_from_mac' test -d '$app'" &&
  ssh_mac 120 'cd /Applications/Fennec.app 2>/dev/null && find . -type f -exec shasum -a 256 {} + || true' > "$work/old" &&
  ssh_worker 120 "cd '$app' && find . -type f -exec shasum -a 256 {} +" > "$work/new" &&
  ssh_worker 30 "cd '$app' && find . \\( -type f -o -type l \\)" > "$work/files" &&
  ssh_worker 30 "cd '$app' && find . -type l" > "$work/links"; then
  if grep -q "'" "$work/files" "$work/old"; then log "bundle path with a quote"; exit 2; fi
  awk 'FILENAME == ARGV[1] { old[substr($0, 67)] = substr($0, 1, 64); next }
    { path = substr($0, 67); if (old[path] != substr($0, 1, 64)) print path }' "$work/old" "$work/new" > "$work/changed"
  cat "$work/links" >> "$work/changed"
  sed 's|^./|Fennec.app/|' "$work/changed" > "$work/archive-files"
  printf 'commit\n' >> "$work/archive-files"
  removed=$(awk -v root="$target.direct/Fennec.app" 'FILENAME == ARGV[1] { keep[$0] = 1; next }
    { path = substr($0, 67); if (!keep[path]) printf " '\''%s/%s'\''", root, substr(path, 3) }' "$work/files" "$work/old")
  if transfer_sizes=$(ssh_worker 300 "set -e; cat > '$archive.files'
tar -C '${app%/Fennec.app}' -cf '$archive.raw' -T '$archive.files'
xz -9 -T2 -c '$archive.raw' > '$archive.tmp'
mv '$archive.tmp' '$archive'
wc -c < '$archive.raw'; wc -c < '$archive'
rm -f '$archive.raw' '$archive.files'" < "$work/archive-files"); then
  raw_bytes=$(printf '%s\n' "$transfer_sizes" | head -n 1 | tr -d ' ')
  transfer_bytes=$(printf '%s\n' "$transfer_sizes" | tail -n 1 | tr -d ' ')
  transfer_start=$(date +%s)
  log "tailnet SSH transfer started: $worker_from_mac -> $mac ($sha), $raw_bytes raw bytes -> $transfer_bytes xz bytes"
  if ssh_mac 540 "set -e
rm -rf '$target.direct'
mkdir -p '$target.direct'
if [ -d /Applications/Fennec.app ]; then cp -cR /Applications/Fennec.app '$target.direct/Fennec.app'; fi
payload_start=\$(date +%s)
ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=yes -o Compression=no -o ServerAliveInterval=15 -o ServerAliveCountMax=3 '$worker_from_mac' 'cat $archive' | tar -xJf - -C '$target.direct'
printf 'tailnet payload received and unpacked in %s seconds\\n' \"\$(( \$(date +%s) - payload_start ))\"
${removed:+rm -f --$removed}
[ \"\$(cat '$target.direct/commit')\" = '$sha' ]
codesign --verify --deep --strict '$target.direct/Fennec.app'
if [ -d '$target' ]; then rm -rf '$target.direct'; else mv '$target.direct' '$target'; fi"; then
    direct=1
    log "tailnet SSH transfer finished in $(( $(date +%s) - transfer_start )) seconds: $sha"
  else
    transfer_status=$?
    case "$transfer_status" in
      255|124|137)
        log "direct transfer connection failed (exit $transfer_status); retrying on the next tick: $sha"
        exit 75 ;;
    esac
    log "direct SSH transfer failed; falling back to relay: $sha"
    ssh_mac 60 "rm -rf '$target.direct'" || true
  fi
  fi
fi
if [ "$direct" = 0 ]; then
# Stage the bundle here first: Jarvis -> cloud is fast (about 2 minutes for
# 150 MB), and a staged copy survives a broken MacBook transfer.
stage="$state/stage/$sha-desktop1"
if [ ! -d "$stage/Fennec.app" ]; then
  rm -rf "$stage.part"
  mkdir -p "$stage.part"
  ssh_worker 900 "a=\$(dirname '$app'); [ \"\$(cat \"\$a/commit\")\" = $sha ] && tar -C \"\$a\" -cf - Fennec.app commit | gzip -1" |
    tar -xzf - -C "$stage.part" && [ "$(cat "$stage.part/commit" 2>/dev/null)" = "$sha" ] || {
    rm -rf "$stage.part"
    log "could not stage $build_id from $worker"
    exit 75
  }
  mv "$stage.part" "$stage"
  ls -dt "$state"/stage/*-desktop1 | tail -n +3 | while read -r old; do rm -rf "$old"; done
fi
# The cloud -> MacBook relay carries about 125 KB/s (2026-12-04), so the whole
# bundle would take 20 minutes. Send only files that differ from the installed
# app (gzip), plus the full file list; the MacBook rebuilds the bundle from an
# APFS clone of the installed app and codesign checks the result.
# The MacBook's relay refuses `rm -rf` on a path held in a shell variable, so
# every path the MacBook deletes is resolved here and sent as a literal.
ssh_mac 300 'cd /Applications/Fennec.app 2>/dev/null && find . -type f -exec shasum -a 256 {} + || true' > "$work/old" || {
  log "could not read the installed bundle on $mac"
  exit 75
}
(cd "$stage/Fennec.app" && find . -type f -exec sha256sum {} +) > "$work/new"
(cd "$stage/Fennec.app" && find . \( -type f -o -type l \)) > "$work/files"
if grep -q "'" "$work/files" "$work/old"; then log "bundle path with a quote"; exit 2; fi
awk 'FILENAME == ARGV[1] { old[substr($0, 67)] = substr($0, 1, 64); next }
  { path = substr($0, 67); if (old[path] != substr($0, 1, 64)) print path }' "$work/old" "$work/new" > "$work/changed"
(cd "$stage/Fennec.app" && find . -type l) >> "$work/changed"
# Files the installed app has and the new bundle does not, as literal paths.
removed=$(awk -v root="$target.part/Fennec.app" 'FILENAME == ARGV[1] { keep[$0] = 1; next }
  { path = substr($0, 67); if (!keep[path]) printf " '\''%s/%s'\''", root, substr(path, 3) }' "$work/files" "$work/old")
cp "$stage/commit" "$work/.delivery-commit"
log "sending $(wc -l < "$work/changed") of $(wc -l < "$work/files") files of $build_id to $mac"
tar -cf - -C "$work" .delivery-commit -C "$stage/Fennec.app" -T "$work/changed" | gzip -9 |
  ssh_mac 3600 "set -e; if [ -d '$target/Fennec.app' ]; then cat >/dev/null; exit 0; fi
rm -rf '$target.part'; mkdir -p '$target.part'
if [ -d /Applications/Fennec.app ]; then cp -cR /Applications/Fennec.app '$target.part/Fennec.app'; else mkdir '$target.part/Fennec.app'; fi
tar -xf - -C '$target.part/Fennec.app'
mv '$target.part/Fennec.app/.delivery-commit' '$target.part/commit'
${removed:+rm -f --$removed}
[ \"\$(cat '$target.part/commit')\" = $sha ]
codesign --verify --deep --strict '$target.part/Fennec.app'
mv '$target.part' '$target'" || {
  log "could not copy $build_id to $mac; retrying on the next tick"
  exit 75
}
fi
# Keep the newest three delivered packages on the MacBook.
log "package verified; pruning old packages before installation: $sha"
ssh_mac 60 "ls -dt '$dest'/*-desktop1 '$dest'/*.part 2>/dev/null" | grep -vxF "$target" | grep -E "^$dest/[0-9a-f]{40}-desktop1(\.part)?$" |
  awk -v t="$target" '/\.part$/ { print; next } ++n > 2 { print }' | while read -r old; do
    ssh_mac 120 "rm -rf '$old'" || true
  done
install_log=/tmp/fennec-dev-install-batch-$(printf '%s' "$sha" | cut -c1-12).log
log "installing $sha; MacBook log: $install_log"
ssh_mac 60 "cd ~/repos/runta-dev/fennec-delivery && FENNEC_BUILD_DESKTOP=1 FENNEC_DEV_BACKGROUND=1 FENNEC_DEV_REUSE_ONLY=1 FENNEC_DEV_ARTIFACT_DIR=$dest nohup scripts/dev-install-mac.sh --tag batch $sha > $install_log 2>&1 < /dev/null & echo started" >/dev/null || {
  # The install restarts the app, which drops the relay and can cut this call
  # after the installer started; carry on to the wait when its log exists.
  sleep 30
  ssh_mac 120 "test -f $install_log" || {
    log "could not confirm installer startup on $mac; it may already be running; retrying on the next tick"
    exit 75
  }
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
log "installer finished; verifying installed commit and version: $sha"
installed=$(ssh_mac 60 'cat ~/.cache/fennec-dev-install/installed-commit') || exit 75
version=$(ssh_mac 60 'defaults read /Applications/Fennec.app/Contents/Info.plist CFBundleShortVersionString') || exit 75
git -C "$repo" merge-base --is-ancestor "$sha" "$installed" || {
  echo $((failures + 1)) > "$state/failures-$sha"
  log "installed commit $installed does not contain $sha"
  exit 0
}
record installed "$installed" "$version" "$started_at"
log "installed $build_id on $mac: $version ($installed)"
report_delivered || true
