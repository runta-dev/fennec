#!/bin/sh
set -eu
runtime="$HOME/.cache/fennec-batch-runtime"
mkdir -p "$runtime"
volume_failure="$runtime/worker-volume-unavailable"
[ ! -e "$volume_failure" ] || exit 75
# Exit 42 inside the remote probe for JarvisData mount/read failures so a
# transient SSH timeout or disconnect (exit 124/255) retries on the next tick
# instead of permanently latching worker-volume-unavailable (FEN-1044).
probe_status=0
timeout --kill-after=5 25 ssh -o BatchMode=yes -o ConnectTimeout=10 -o ControlMaster=no -o ControlPath=none shiqis-jarvis /bin/sh -s <<'PROBE' || probe_status=$?
cd / || exit 42
(
  /sbin/mount | /usr/bin/grep -q ' on /Volumes/JarvisData (apfs,' || exit 42
  exec /bin/ls -f /Volumes/JarvisData/FennecBuilds-FEN789/shiqi >/dev/null
) &
probe=$!
(sleep 15; kill -KILL "$probe" 2>/dev/null) &
watchdog=$!
wait "$probe"
result=$?
kill "$watchdog" 2>/dev/null || true
wait "$watchdog" 2>/dev/null || true
if [ "$result" -ne 0 ]; then
  exit 42
fi
exit 0
PROBE
if [ "$probe_status" -eq 42 ]; then
  printf '%s\n' 'JarvisData is unavailable or its read probe timed out. Batch paused; recover the volume, then remove this file to resume.' > "$volume_failure"
  printf 'macOS batch: JarvisData probe failed; retries paused. After recovery remove %s\n' "$volume_failure" >&2
  exit 1
elif [ "$probe_status" -ne 0 ]; then
  printf 'macOS batch: SSH probe to shiqis-jarvis failed (exit %s); will retry on next timer tick\n' "$probe_status" >&2
  exit "$probe_status"
fi
cd "${FENNEC_BATCH_CHECKOUT:-/root/repos/runta-dev/fennec-batch-runtime}"
# Pre-flight root disk check (FEN-1165): reclaim caches before git checkout/build
# when root free space drops below 4 GiB or usage reaches 90%.
root_avail_mb=$(df -Pm / | awk 'NR==2 {print $4}')
root_use_pct=$(df -P / | awk 'NR==2 {gsub(/%/, "", $5); print $5}')
if [ -n "$root_avail_mb" ] && [ -n "$root_use_pct" ] && { [ "$root_avail_mb" -lt 4096 ] || [ "$root_use_pct" -ge 90 ]; }; then
  printf 'macOS batch: root disk low (%s%% used, %s MiB avail); running cloud-disk-guard sweep\n' "$root_use_pct" "$root_avail_mb" >&2
  if [ -x "$HOME/.local/bin/cloud-disk-guard" ]; then
    "$HOME/.local/bin/cloud-disk-guard" sweep --threshold=85 --force --log="$HOME/.local/state/cloud-disk-sweep.log" >&2 || true
  fi
fi
# Self-heal an interrupted detached checkout (e.g. ENOSPC mid-checkout, FEN-1165)
# while refusing to discard changes if someone checked out a named branch.
if ! git symbolic-ref -q HEAD >/dev/null 2>&1; then
  git reset --hard --quiet HEAD
  git clean -fd --quiet
else
  git diff --quiet
  git diff --cached --quiet
fi
git fetch --quiet origin main
git checkout --quiet --detach origin/main
revision=$(git rev-parse HEAD)
if [ "$(cat "$runtime/source" 2>/dev/null || true)" != "$revision" ] || [ ! -x "$runtime/fennec-terminal" ]; then
  /root/.local/fennec/bin/fennec-terminal build-exec --platform linux --wait 5m -- \
    env GOMAXPROCS=2 GOFLAGS=-p=2 /usr/local/go/bin/go build -o "$runtime/fennec-terminal.new" ./cmd/fennec-terminal
  mv "$runtime/fennec-terminal.new" "$runtime/fennec-terminal"
  printf '%s\n' "$revision" > "$runtime/source"
fi
# Verified push times for push-to-installable (FEN-829): GitHub's repository
# activity API records each main push. Kept here and copied to Jarvis's build
# state; best effort, it never blocks a build.
sync_pushes() {
  [ -s "$runtime/push-tracking-since" ] || date -u +%Y-%m-%dT%H:%M:%SZ > "$runtime/push-tracking-since"
  timeout 30 gh api 'repos/runta-dev/fennec/activity?ref=refs/heads/main&per_page=100' \
    --jq '.[] | select(.activity_type == "push" or .activity_type == "force_push" or .activity_type == "pr_merge" or .activity_type == "merge_queue_merge") | {after, before, pushed_at: .timestamp, type: .activity_type}' \
    > "$runtime/pushes.new"
  touch "$runtime/pushes.jsonl"
  cat "$runtime/pushes.jsonl" "$runtime/pushes.new" | jq -sc 'unique_by(.after + .pushed_at) | sort_by(.pushed_at) | .[]' > "$runtime/pushes.tmp"
  mv "$runtime/pushes.tmp" "$runtime/pushes.jsonl"
  digest=$(cat "$runtime/pushes.jsonl" "$runtime/push-tracking-since" | sha256sum | cut -c1-64)
  [ "$digest" != "$(cat "$runtime/pushes.synced" 2>/dev/null || true)" ] || return 0
  tar -C "$runtime" -cf - pushes.jsonl push-tracking-since |
    timeout 60 ssh -o BatchMode=yes -o ConnectTimeout=15 -o ControlMaster=no -o ControlPath=none shiqis-jarvis \
      'd=$HOME/.cache/fennec-dev-install; mkdir -p "$d/.pushes" && tar -xf - -C "$d/.pushes" && mv "$d/.pushes/push-tracking-since" "$d/" && mv "$d/.pushes/pushes.jsonl" "$d/"'
  printf '%s\n' "$digest" > "$runtime/pushes.synced"
}
sync_pushes || echo "push time sync failed; continuing" >&2
# Hand Jarvis main over SSH (FEN-950): its github.com:443 fetches time out for
# minutes at a time, which failed the batch with exit 128 while the fix sat on
# main. The controller and installer then use this ref when their fetch fails.
timeout 120 git push --quiet --force \
  "ssh://shiqis-jarvis/~/repos/runta-dev/fennec" "$revision:refs/remotes/origin/main" ||
  echo "push of main to Jarvis failed; Jarvis fetches from GitHub itself" >&2
# --reserve (FEN-829): when Jarvis is over the load gate the batch still gets
# its one reserved run (memory/disk gates apply); it then packages with one slot.
status=0
"$runtime/fennec-terminal" build-exec --platform macos --worker shiqis-jarvis --reserve --wait 5m -- \
  env GOMAXPROCS=2 GOFLAGS=-p=2 FENNEC_BUILD_DESKTOP=1 sh scripts/run-macos-batch.sh || status=$?
# Put a failed batch in this unit's journal at once (FEN-950); the details
# (first compile error, introducing commit) come from scripts/batch-failure.sh.
timeout 120 sh scripts/batch-failure.sh >&2 || true
exit "$status"
