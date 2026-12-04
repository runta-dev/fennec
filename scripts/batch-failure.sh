#!/bin/sh
# Report a failed macOS main batch build on Jarvis (FEN-950). Runs on the cloud
# computer from a checkout of runta-dev/fennec.
#
#   scripts/batch-failure.sh                    newest batch attempt on main
#   scripts/batch-failure.sh --commit <sha>     newest attempt that contains <sha>
#   scripts/batch-failure.sh --watch [seconds]  Monitor mode: print one block per
#                                               newly failed or recovered batch
#
# Per-thread work is never compiled or tested (FEN-789); compile errors only
# show up in the batch, so this is how they become visible right away.
#
# One-shot output starts with one of:
#   BATCH_OK       <build_id> <sha> <state>      (state: succeeded, running, none)
#   BATCH_FAILED   build=<id> sha=<sha> kind=build ...  exit 3: compile/package
#                  error; first_error, introduced_by, last_good and log follow
#   BATCH_RETRYING build=<id> sha=<sha> kind=infra ...  exit 4: died before it
#                  built (git fetch timeout, lock); the controller retries it
# Exit 75: Jarvis could not be read.
set -eu
worker=${FENNEC_BATCH_WORKER:-shiqis-jarvis}
remote_state='$HOME/.cache/fennec-dev-install'
delivery=${FENNEC_DELIVERY_STATE:-$HOME/.cache/fennec-delivery}
repo=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mode=latest want= interval=60
while [ $# -gt 0 ]; do
  case "$1" in
    --commit) want=${2:?--commit needs a sha}; mode=commit; shift 2 ;;
    --watch) mode=watch; shift; case "${1:-}" in ''|*[!0-9]*) ;; *) interval=$1; shift ;; esac ;;
    *) echo "usage: batch-failure.sh [--commit <sha> | --watch [seconds]]" >&2; exit 2 ;;
  esac
done
ssh_worker() { timeout "$1" ssh -o BatchMode=yes -o ConnectTimeout=15 -o ControlMaster=no -o ControlPath=none "$worker" "$2"; }
known() { git -C "$repo" cat-file -e "$1^{commit}" 2>/dev/null || timeout 30 git -C "$repo" fetch --quiet origin main 2>/dev/null || true; }

# attempts: one JSON line per batch attempt, newest first:
# {build_id, sha, dispatched_at, completed_at, failure, preempted, kind}
attempts() {
  ssh_worker 30 "grep -E '\"event\":\"(dispatched|completed)\"' $remote_state/batch-events.jsonl | tail -n 200" |
    jq -sc 'reduce .[] as $e ({}; .[$e.build_id] += (if $e.event == "dispatched"
        then {build_id: $e.build_id, sha: $e.source_sha, dispatched_at: $e.at}
        else {completed_at: $e.at, failure: ($e.failure_reason // ""), preempted: ($e.preempted // false), kind: ($e.failure_kind // "")} end))
      | [.[] | select(.sha != null)] | sort_by(.dispatched_at) | reverse | .[]'
}

# pick <attempts>: the attempt to judge (newest, or newest containing $want).
pick() {
  printf '%s\n' "$1" | while IFS= read -r line; do
    [ -n "$line" ] || continue
    if [ "$mode" = commit ]; then
      sha=$(printf '%s' "$line" | jq -r .sha)
      known "$sha"
      git -C "$repo" merge-base --is-ancestor "$want" "$sha" 2>/dev/null || continue
    fi
    printf '%s\n' "$line"
    break
  done
}

# describe <attempt>: prints the report and returns 0 ok, 3 build failure, 4 infra.
describe() {
  build=$(printf '%s' "$1" | jq -r .build_id)
  sha=$(printf '%s' "$1" | jq -r .sha)
  if [ "$(printf '%s' "$1" | jq -r '.completed_at // empty')" = "" ]; then
    printf 'BATCH_OK %s %s running\n' "$build" "$sha"; return 0
  fi
  failure=$(printf '%s' "$1" | jq -r .failure)
  if [ -z "$failure" ] || [ "$(printf '%s' "$1" | jq -r .preempted)" = true ]; then
    printf 'BATCH_OK %s %s succeeded\n' "$build" "$sha"; return 0
  fi
  at=$(printf '%s' "$1" | jq -r .completed_at)
  case "$build" in *[!A-Za-z0-9_.-]*) echo "bad build id" >&2; return 75 ;; esac
  log=$(ssh_worker 30 "tail -n 600 $remote_state/attempts/$build.log" 2>/dev/null || true)
  # A build that recorded a result has "building" in its log; one that died at
  # fetch/checkout/lock did not get that far (the controller retries it).
  kind=$(printf '%s' "$1" | jq -r .kind)
  if [ -z "$kind" ]; then
    if printf '%s\n' "$log" | grep -q '] building'; then kind=build; else kind=infra; fi
  fi
  known "$sha"
  if [ "$kind" = infra ]; then
    printf 'BATCH_RETRYING build=%s sha=%s kind=infra reason="%s" at=%s\n' "$build" "$sha" "$failure" "$at"
    printf '%s\n' "$log" | grep -v '^\[' | tail -n 3 | sed 's/^/  /'
    printf 'The build died before compiling; the batch controller retries it within minutes.\n'
    return 4
  fi
  printf 'BATCH_FAILED build=%s sha=%s kind=build reason="%s" at=%s\n' "$build" "$sha" "$failure" "$at"
  printf '  commit: %s\n' "$(git -C "$repo" log -1 --format='%h %s' "$sha" 2>/dev/null || echo "$sha")"
  # First compiler error: Swift/Go/clang "path:line:col: error: ...", Rust
  # "error[E..]: ..." followed by "--> path:line:col".
  first=$(printf '%s\n' "$log" | awk '
    !found && /(^|: )error(\[[A-Z0-9]+\])?: / && !/error: (could not compile|aborting|Recipe|linking)/ { found=1; n=0 }
    found { print; if (++n >= 8) exit }')
  location=
  if [ -n "$first" ]; then
    printf 'first_error:\n%s\n' "$(printf '%s\n' "$first" | sed 's/^/  /')"
    location=$(printf '%s\n' "$first" | sed -n -E '1s#^([^ :]+):([0-9]+):[0-9]+: .*#\1:\2#p; s#^ *--> ([^ :]+):([0-9]+):[0-9]+.*#\1:\2#p' | head -n 1)
  else
    printf 'first_error: (no compiler error line; log tail)\n'
    printf '%s\n' "$log" | tail -n 12 | sed 's/^/  /'
  fi
  good=$(jq -r '.source_sha // empty' "$delivery/ready.json" 2>/dev/null || true)
  introduced=
  if [ -n "$location" ]; then
    path=$(printf '%s' "${location%:*}" | sed -E 's#^.*/fennec-build(-[0-9]+)?/##')
    line=${location##*:}
    if ! git -C "$repo" cat-file -e "$sha:$path" 2>/dev/null; then
      # Rust paths are relative to the crate; find the unique repo path.
      match=$(git -C "$repo" ls-tree -r --name-only "$sha" | grep -E "(^|/)$(printf '%s' "$path" | sed 's/[.[\*^$]/\\&/g')$" || true)
      [ "$(printf '%s\n' "$match" | grep -c .)" != 1 ] || path=$match
    fi
    blamed=$(git -C "$repo" blame --porcelain -L "$line,$line" "$sha" -- "$path" 2>/dev/null | head -n 1 | cut -d' ' -f1 || true)
    if [ -n "$blamed" ]; then
      introduced=$(TZ=Asia/Singapore git -C "$repo" log -1 --format='%h %an %ad %s' --date=format-local:'%m-%d %H:%M (UTC+8)' "$blamed")
      printf 'introduced_by: %s  (git blame %s:%s)\n' "$introduced" "$path" "$line"
    fi
  fi
  if [ -z "$introduced" ] && [ -n "$good" ]; then
    printf 'introduced_by: one of the commits since the last good package %s:\n' "$(git -C "$repo" rev-parse --short "$good")"
    git -C "$repo" log --format='  %h %s' "$good..$sha" 2>/dev/null | head -n 15
  fi
  [ -z "$good" ] || printf 'last_good: %s (newest published package)\n' "$(git -C "$repo" log -1 --format='%h %s' "$good" 2>/dev/null || echo "$good")"
  main=$(git -C "$repo" rev-parse origin/main 2>/dev/null || true)
  if [ -n "$main" ] && [ "$main" != "$sha" ] && git -C "$repo" merge-base --is-ancestor "$sha" "$main" 2>/dev/null; then
    printf 'main_since: %s commit(s) on main after %s; a fix there gets a new batch. Wait on the fix commit, not the broken one.\n' \
      "$(git -C "$repo" rev-list --count "$sha..$main")" "$(git -C "$repo" rev-parse --short "$sha")"
  fi
  printf 'log: ssh %s cat ~/.cache/fennec-dev-install/attempts/%s.log\n' "$worker" "$build"
  return 3
}

if [ "$mode" = watch ]; then
  # Monitor mode: stays running; prints a block when the newest completed
  # attempt fails (once per build) and one line when a later one succeeds.
  last= failing=
  while :; do
    if list=$(attempts 2>/dev/null); then
      newest=$(printf '%s\n' "$list" | jq -c 'select(.completed_at != null)' | head -n 1)
      id=$(printf '%s' "$newest" | jq -r '.build_id // empty')
      if [ -n "$id" ] && [ "$id" != "$last" ]; then
        last=$id
        status=0; report=$(describe "$newest") || status=$?
        if [ "$status" = 0 ]; then
          [ -z "$failing" ] || printf 'BATCH_RECOVERED %s\n' "$report"
          failing=
        else
          failing=$id; printf '%s\n\n' "$report"
        fi
      fi
    fi
    sleep "$interval"
  done
fi

if [ "$mode" = commit ]; then
  want=$(git -C "$repo" rev-parse --verify "$want^{commit}" 2>/dev/null || { known "$want"; git -C "$repo" rev-parse --verify "$want^{commit}"; })
fi
list=$(attempts) || { echo "could not read batch events on $worker" >&2; exit 75; }
chosen=$(pick "$list")
if [ -z "$chosen" ]; then
  printf 'BATCH_OK - %s none\n' "${want:-main}"; exit 0
fi
status=0; describe "$chosen" || status=$?
exit "$status"
