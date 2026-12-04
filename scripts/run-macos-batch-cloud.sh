#!/bin/sh
set -eu
cd "${FENNEC_BATCH_CHECKOUT:-/root/repos/runta-dev/fennec-batch-runtime}"
git diff --quiet
git diff --cached --quiet
git fetch --quiet origin main
git checkout --quiet --detach origin/main
runtime="$HOME/.cache/fennec-batch-runtime"
mkdir -p "$runtime"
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
# --reserve (FEN-829): when Jarvis is over the load gate the batch still gets
# its one reserved run (memory/disk gates apply); it then packages with one slot.
exec "$runtime/fennec-terminal" build-exec --platform macos --worker shiqis-jarvis --reserve --wait 5m -- \
  env GOMAXPROCS=2 GOFLAGS=-p=2 FENNEC_BUILD_DESKTOP=1 sh scripts/run-macos-batch.sh
