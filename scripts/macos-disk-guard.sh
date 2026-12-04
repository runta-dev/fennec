#!/bin/sh
# Internal-disk guard for Jarvis (FEN-829, FEN-851). Runs as root from the
# LaunchDaemon com.fennec.disk-guard every five minutes. When the internal disk
# has less than FENNEC_DISK_GUARD_MIN_GIB (32, above the 30 GiB build pool
# floor) free, it removes least recently used regenerable caches until
# FENNEC_DISK_GUARD_TARGET_GIB (40) is free:
#   - old batch tool snapshots in /Users/shiqi/.cache/fennec-dev-install/tools
#     beyond the newest 5,
#   - inactive build-exec snapshots in /Users/shiqi/.cache/fennec/build (non-
#     symlink, no live lock, excluding fennec-batch-runtime-*),
#   - fennecci CI caches on the internal disk (cargo targets, iOS DerivedData,
#     old .xcresult bundles), skipped while a CI compiler runs,
#   - Xcode DerivedData project folders of shiqi and fennecci, skipped while
#     that user runs xcodebuild.
# Nothing used in the last hour is removed. Never touches oMLX (~/.omlx,
# ~/models), signing keychains, or active build slots. Every removal is one JSON
# line in /Users/Shared/fennec-build-pool/disk-guard.jsonl, read by the nightly
# perf-guard through dev-build-metrics (build.disk_guard_cleanups).
# FENNEC_DISK_GUARD_DRY_RUN=1 prints the LRU order and what it would remove.
set -u
min_gib=${FENNEC_DISK_GUARD_MIN_GIB:-32}
target_gib=${FENNEC_DISK_GUARD_TARGET_GIB:-40}
log=${FENNEC_DISK_GUARD_LOG:-/Users/Shared/fennec-build-pool/disk-guard.jsonl}
free_kib() { df -Pk / | awk 'NR==2 {print $4}'; }
free=$(free_kib)
[ "$free" -lt $((min_gib * 1048576)) ] || exit 0

ci_busy=0
if pgrep -u fennecci -x cargo >/dev/null 2>&1 || pgrep -u fennecci -x rustc >/dev/null 2>&1 ||
  pgrep -u fennecci -x xcodebuild >/dev/null 2>&1 || pgrep -u fennecci -x swift-frontend >/dev/null 2>&1; then
  ci_busy=1
fi

candidates() {
  if [ -d /Users/shiqi/.cache/fennec-dev-install/tools ]; then
    ls -dt /Users/shiqi/.cache/fennec-dev-install/tools/* 2>/dev/null | tail -n +6
  fi
  for path in /Users/shiqi/.cache/fennec/build/*; do
    [ -d "$path" ] || continue
    [ ! -L "$path" ] || continue
    case "$(basename "$path")" in
      fennec-batch-runtime-*|fennec-be42eeedaf) continue ;;
    esac
    lock_busy=0
    for lk in "$path"/lock.*; do
      [ -d "$lk" ] || continue
      lpid=$(cat "$lk/pid" 2>/dev/null || true)
      if [ -n "$lpid" ] && kill -0 "$lpid" 2>/dev/null; then
        lock_busy=1
        break
      fi
    done
    [ "$lock_busy" = 0 ] || continue
    printf '%s\n' "$path"
  done
  if [ "$ci_busy" = 0 ]; then
    for path in /Users/fennecci/.cache/fennec-ci-internal/*/target \
      /Users/fennecci/.cache/fennec-ci-internal/ios/*.xcresult \
      /Users/fennecci/.cache/fennec-ci-internal/ios/DerivedData \
      /Users/fennecci/Library/Developer/Xcode/DerivedData/*; do
      printf '%s\n' "$path"
    done
  fi
  if ! pgrep -u shiqi -x xcodebuild >/dev/null 2>&1; then
    for path in /Users/shiqi/Library/Developer/Xcode/DerivedData/*; do
      printf '%s\n' "$path"
    done
  fi
}

# Last use: newest modification time of anything in the top four levels.
now=$(date +%s)
list=$(mktemp)
trap 'rm -f "$list"' EXIT
candidates | while IFS= read -r path; do
  [ -e "$path" ] || continue
  case "$(basename "$path")" in *.noindex|SDK*) continue ;; esac
  used=$(find "$path" -maxdepth 4 -exec stat -f %m {} + 2>/dev/null | sort -n | tail -n 1)
  [ -n "$used" ] || continue
  [ $((now - used)) -ge 3600 ] || continue
  printf '%s\t%s\n' "$used" "$path"
done | sort -n > "$list"

at=$(date +%Y-%m-%dT%H:%M:%S%z | sed 's/\(..\)$/:\1/')
while IFS="$(printf '\t')" read -r used path; do
  free=$(free_kib)
  [ "$free" -lt $((target_gib * 1048576)) ] || break
  size=$(du -sk "$path" 2>/dev/null | awk '{print $1}')
  if [ "${FENNEC_DISK_GUARD_DRY_RUN:-0}" = 1 ]; then
    printf 'would remove %s (%s KiB, last used %s)\n' "$path" "${size:-0}" "$(date -r "$used" '+%F %T')"
    continue
  fi
  rm -rf "$path" || continue
  after=$(free_kib)
  escaped=$(printf '%s' "$path" | sed 's/\\/\\\\/g; s/"/\\"/g')
  printf '{"schema":1,"at":"%s","path":"%s","last_used":%s,"size_kib":%s,"free_before_kib":%s,"free_after_kib":%s,"min_gib":%s}\n' \
    "$at" "$escaped" "$used" "${size:-0}" "$free" "$after" "$min_gib" >> "$log"
done < "$list"
