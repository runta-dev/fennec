#!/bin/sh
# Wait on the cloud computer until a commit is installed on the user's MacBook
# by the batch delivery service (scripts/deliver-macos-batch.sh, FEN-847).
#
#   scripts/wait-delivered.sh <commit> [timeout-seconds, default 1800]
#
# Run it from a checkout that has fetched origin/main. Prints one line and
# exits 0 once a delivered package contains <commit>:
#
#   DELIVERED <installed-sha> <version> <installed_at> <build_id>
#
# Then report the thread resolved with that version: the user accepts on the
# installed app. Exits 75 on timeout (still waiting for the batch build or the
# MacBook; report progress, not failure).
#
# Exits 3 at once when the newest batch that contains <commit> failed to build
# (FEN-950): stdout starts with BATCH_FAILED and names the batch, the first
# compile error and the commit that introduced it (scripts/batch-failure.sh).
# Fix it on main, then wait on the fix commit: failures of older batches do
# not count for it. A batch that died before compiling (github.com timeout)
# is retried by the controller, so that is printed and the wait goes on.
# Delivery is read from a local file; the batch check reads one file on Jarvis
# over SSH once a minute.
set -eu
want=$(git rev-parse --verify "${1:?usage: wait-delivered.sh <commit> [timeout]}^{commit}")
state=${FENNEC_DELIVERY_STATE:-$HOME/.cache/fennec-delivery}
ledger=$state/deliveries.jsonl
limit=${2:-1800}
case "$limit" in ''|*[!0-9]*) echo 'timeout must be a nonnegative number of seconds' >&2; exit 2 ;; esac
started=$(date +%s)
deadline=$((started + limit))
next_progress=0
progress() {
  printf 'WAITING %s elapsed=%ss timeout=%ss\n' "$want" "$(( $(date +%s) - started ))" "$limit" >&2
  ready_sha=$(jq -r '.source_sha // empty' "$state/ready.json" 2>/dev/null || true)
  if [ -n "$ready_sha" ] && git merge-base --is-ancestor "$want" "$ready_sha" 2>/dev/null; then
    printf 'stage=delivery: package %s is published; awaiting verified installation receipt\n' "$ready_sha" >&2
  else
    printf 'stage=build-or-discovery: no locally known published package contains this commit; latest package=%s\n' "${ready_sha:-unknown}" >&2
  fi
  if [ -s "$state/progress.json" ]; then
    jq -r '"delivery: \(.message) [sha=\(.source_sha), updated=\(.at)]"' "$state/progress.json" >&2 || true
  fi
  for unit in fennec-macos-batch.service fennec-macos-delivery.service; do
    budget=$((deadline - $(date +%s)))
    [ "$budget" -gt 0 ] || break
    [ "$budget" -le 2 ] || budget=2
    printf '%s: ' "$unit" >&2
    timeout "$budget" systemctl show "$unit" -p ActiveState -p SubState --value 2>/dev/null | tr '\n' ' ' >&2 || true
    printf '\n' >&2
    budget=$((deadline - $(date +%s)))
    [ "$budget" -gt 0 ] || break
    [ "$budget" -le 2 ] || budget=2
    TZ=Asia/Singapore timeout "$budget" journalctl -u "$unit" -n 3 --no-pager -o short-iso >&2 2>/dev/null || true
  done
}
while :; do
  if [ -s "$ledger" ]; then
    line=$(tail -n 50 "$ledger" | tac | while read -r entry; do
      installed=$(printf '%s' "$entry" | jq -r '.installed_sha // empty')
      [ -n "$installed" ] || continue
      if ! git cat-file -e "$installed^{commit}" 2>/dev/null; then
        remaining=$((deadline - $(date +%s)))
        if [ "$remaining" -gt 0 ]; then
          [ "$remaining" -le 10 ] || remaining=10
          timeout "$remaining" git fetch --quiet origin main 2>/dev/null || true
        fi
      fi
      if git merge-base --is-ancestor "$want" "$installed" 2>/dev/null; then
        printf '%s' "$entry" | jq -r '"DELIVERED \(.installed_sha) \(.version) \(.installed_at) \(.build_id)"'
        break
      fi
      [ "$(date +%s)" -lt "$deadline" ] || break
    done)
    if [ -n "$line" ]; then
      printf '%s\n' "$line"
      exit 0
    fi
  fi
  if [ "$(date +%s)" -ge "$deadline" ]; then
    progress
    echo "WAITING: timeout; no delivered receipt contains $want (ledger: $ledger). Stage evidence above; still working, exit 75." >&2
    exit 75
  fi
  if [ "$(date +%s)" -ge "$next_progress" ]; then
    budget=$((deadline - $(date +%s)))
    if [ "$budget" -gt 5 ]; then
      [ "$budget" -le 90 ] || budget=90
      check=0
      report=$(timeout "$budget" sh "$(dirname -- "$0")/batch-failure.sh" --commit "$want" 2>/dev/null) || check=$?
      case "$check" in
        3) printf '%s\n' "$report"; exit 3 ;;
        4) printf '%s\n' "$report" >&2 ;;
      esac
    fi
    progress
    next_progress=$(( $(date +%s) + 60 ))
  fi
  remaining=$((deadline - $(date +%s)))
  [ "$remaining" -gt 0 ] || continue
  [ "$remaining" -le 15 ] || remaining=15
  sleep "$remaining"
done
