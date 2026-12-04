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
# MacBook; report progress, not failure). It reads a local file, so waiting
# costs nothing on Jarvis or the MacBook.
set -eu
want=$(git rev-parse --verify "${1:?usage: wait-delivered.sh <commit> [timeout]}^{commit}")
ledger=${FENNEC_DELIVERY_STATE:-$HOME/.cache/fennec-delivery}/deliveries.jsonl
deadline=$(( $(date +%s) + ${2:-1800} ))
while :; do
  if [ -s "$ledger" ]; then
    git fetch --quiet origin main 2>/dev/null || true
    line=$(tail -n 50 "$ledger" | tac | while read -r entry; do
      installed=$(printf '%s' "$entry" | jq -r '.installed_sha // empty')
      [ -n "$installed" ] || continue
      if git merge-base --is-ancestor "$want" "$installed" 2>/dev/null; then
        printf '%s' "$entry" | jq -r '"DELIVERED \(.installed_sha) \(.version) \(.installed_at) \(.build_id)"'
        break
      fi
    done)
    if [ -n "$line" ]; then
      printf '%s\n' "$line"
      exit 0
    fi
  fi
  if [ "$(date +%s)" -ge "$deadline" ]; then
    echo "WAITING: no delivered package contains $want yet"
    exit 75
  fi
  sleep 15
done
