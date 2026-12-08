#!/bin/sh

pool_init() {
  pool_dir=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
  mkdir -p "$pool_dir"
  pool_lock_dir=${FENNEC_DEV_LOCK_DIR:-$(cat "$pool_dir/lock-dir" 2>/dev/null || printf '%s' "$pool_dir")}
  pool_started=$(date +%s)
  pool_parent=$(ps -o ppid= -p "$$" | tr -d ' ')
  pool_slots=${FENNEC_DEV_SLOTS:-$(cat "$pool_dir/slots" 2>/dev/null || true)}
  if [ -z "$pool_slots" ]; then
    pool_cores=$(sysctl -n hw.ncpu)
    pool_memory=$(sysctl -n hw.memsize)
    pool_slots=$((pool_cores / 6))
    pool_by_memory=$((pool_memory / 25769803776))
    [ "$pool_slots" -le "$pool_by_memory" ] || pool_slots=$pool_by_memory
    [ "$pool_slots" -ge 1 ] || pool_slots=1
    [ "$pool_slots" -le 3 ] || pool_slots=3
  fi
  case "$pool_slots" in 1|2|3|4|5) ;; *) echo 'FENNEC_DEV_SLOTS must be between 1 and 5' >&2; return 2 ;; esac
  pool_base=${FENNEC_DEV_BUILD_DIR:-$HOME/repos/runta-dev/fennec-build}
  pool_configured_slots=$pool_slots
  pool_configured_base=$pool_base
  pool_external_base=$(cat "$pool_dir/external-build-root" 2>/dev/null || true)
  pool_resolve_storage
  if [ -n "${FENNEC_DEV_BUILD_DIR:-}" ]; then pool_slots=1; fi
}

pool_resolve_storage() {
  pool_slots=$pool_configured_slots
  pool_base=$pool_configured_base
  pool_storage_dir=$pool_dir
  if [ -z "${FENNEC_DEV_BUILD_DIR:-}" ] && [ -n "$pool_external_base" ]; then
    if [ -d "$pool_external_base" ]; then
      pool_base=$pool_external_base
      pool_storage_dir=$pool_external_base
    else
      pool_base="$HOME/repos/runta-dev/fennec-build-internal"
      pool_slots=1
      if [ "${pool_storage_offline:-0}" != 1 ]; then
        echo 'External build storage unavailable; using one internal build slot' >&2
      fi
      pool_storage_offline=1
    fi
  fi
  if [ -n "${FENNEC_DEV_STORAGE_DIR:-}" ]; then
    pool_storage_dir=$FENNEC_DEV_STORAGE_DIR
  fi
  if [ -n "${FENNEC_DEV_BUILD_DIR:-}" ]; then pool_slots=1; fi
}

pool_lock_path() {
  if [ "$1" = 1 ]; then printf '%s/build.lock\n' "$pool_lock_dir"; else printf '%s/build-%s.lock\n' "$pool_lock_dir" "$1"; fi
}

pool_event() {
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$(date +%s)" "$1" "${pool_slot:-0}" "$(( $(date +%s) - pool_started ))" "$$" "${tag:-ci}" "${sha:-${want:-unknown}}" >> "$pool_dir/pool.tsv"
}

pool_disk_free_kib() {
  # Reclaiming may remove the storage directory itself (for example the
  # internal CI target directory). Measure its nearest existing parent so free
  # space never reads as 0 and the build slot wait cannot hang until timeout.
  pool_free_path=${pool_storage_dir:-$pool_dir}
  while [ ! -e "$pool_free_path" ] && [ "$pool_free_path" != / ] && [ "$pool_free_path" != . ]; do
    pool_free_path=$(dirname "$pool_free_path")
  done
  df -Pk "$pool_free_path" | awk 'NR==2 {print $4}'
}

pool_format_gib() {
  awk -v kib="${1:-0}" 'BEGIN { printf "%.1f GiB", kib / 1048576 }'
}

pool_path_mtime() {
  if stat -f %m "$1" >/dev/null 2>&1; then
    find "$1" -maxdepth 4 -exec stat -f %m {} + 2>/dev/null | sort -n | tail -n 1
  else
    find "$1" -maxdepth 4 -exec stat -c %Y {} + 2>/dev/null | sort -n | tail -n 1
  fi
}

pool_user_compiler_busy() {
  uid=$(id -u)
  pgrep -u "$uid" -x cargo >/dev/null 2>&1 ||
    pgrep -u "$uid" -x rustc >/dev/null 2>&1 ||
    pgrep -u "$uid" -x xcodebuild >/dev/null 2>&1 ||
    pgrep -u "$uid" -x swift-frontend >/dev/null 2>&1
}

pool_reclaim_candidates() {
  if [ -n "${FENNEC_DEV_RECLAIM_CANDIDATES:-}" ]; then
    printf '%s\n' "$FENNEC_DEV_RECLAIM_CANDIDATES" | tr ':' '\n'
    return 0
  fi
  # Old compiled batch tool snapshots beyond the newest 5.
  if [ -d "$pool_dir/tools" ]; then
    ls -dt "$pool_dir/tools"/* 2>/dev/null | tail -n +6
  fi
  # Old .xcresult bundles on the build storage path and internal CI cache.
  for path in "${pool_storage_dir:-$pool_dir}"/*.xcresult \
    "$HOME"/.cache/fennec-ci-internal/ios/*.xcresult; do
    [ -e "$path" ] && printf '%s\n' "$path"
  done
  # Inactive build-exec snapshots (skip symlinks, batch runtime, and live locks).
  for path in "$HOME"/.cache/fennec/build/*; do
    [ -d "$path" ] || continue
    [ ! -L "$path" ] || continue
    base=$(basename "$path")
    case "$base" in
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
  # Regenerable CI cargo targets and iOS DerivedData when no compiler is running.
  if ! pool_user_compiler_busy; then
    for path in "$HOME"/.cache/fennec-ci-internal/*/target \
      "$HOME"/.cache/fennec-ci-internal/ios/DerivedData; do
      [ -n "${CARGO_TARGET_DIR:-}" ] && [ "$path" = "$CARGO_TARGET_DIR" ] && continue
      [ -e "$path" ] && printf '%s\n' "$path"
    done
  fi
  # Xcode DerivedData and iOS validation run directories when xcodebuild is idle.
  if ! pgrep -u "$(id -u)" -x xcodebuild >/dev/null 2>&1; then
    for path in "${FENNEC_IOS_VALIDATION_ROOT:-$HOME/Library/Developer/FennecValidation}"/run.*; do
      [ -d "$path" ] && [ ! -L "$path" ] && printf '%s\n' "$path"
    done
    for path in "$HOME"/Library/Developer/Xcode/DerivedData/*; do
      [ -e "$path" ] || continue
      case "$(basename "$path")" in *.noindex|SDK*) continue ;; esac
      printf '%s\n' "$path"
    done
  fi
  # Local Go build cache (skip symlinks to external shared caches) when go is idle.
  if ! pgrep -u "$(id -u)" -x go >/dev/null 2>&1; then
    go_cache=${GOCACHE:-$HOME/Library/Caches/go-build}
    if [ -d "$go_cache" ] && [ ! -L "$go_cache" ]; then
      printf '%s\n' "$go_cache"
    fi
  fi
}

pool_reclaim_disk() {
  [ "${FENNEC_DEV_AUTO_RECLAIM:-1}" = 1 ] || return 0
  reclaim_now=$(date +%s)
  reclaim_cooldown=${FENNEC_DEV_RECLAIM_COOLDOWN:-60}
  if [ -n "${pool_last_reclaim_at:-}" ] && [ $((reclaim_now - pool_last_reclaim_at)) -lt "$reclaim_cooldown" ]; then
    return 0
  fi
  pool_last_reclaim_at=$reclaim_now
  reclaim_storage=${pool_storage_dir:-$pool_dir}
  reclaim_min_age=${FENNEC_DEV_RECLAIM_MIN_AGE_SECONDS:-3600}
  reclaim_headroom=${FENNEC_DEV_RECLAIM_HEADROOM_KIB:-2097152}
  reclaim_target=$((pool_required_free + reclaim_headroom))
  reclaim_lock="$pool_dir/disk-reclaim.lock"
  (
    exec 6>>"$reclaim_lock"
    perl -MFcntl=:flock -e 'open(my $handle, ">&=", 6) or die "$!"; flock($handle, LOCK_EX | LOCK_NB) or exit 1' || exit 0
    before=$(pool_disk_free_kib)
    [ "${before:-0}" -lt "$pool_required_free" ] || exit 0
    printf '[%s] macOS build pool disk low on %s: %s (%s KiB) free, %s (%s KiB) required; reclaiming oldest build products\n' \
      "$(date +%T)" "$reclaim_storage" "$(pool_format_gib "$before")" "$before" "$(pool_format_gib "$pool_required_free")" "$pool_required_free" >&2
    reclaim_list=$(mktemp)
    trap 'rm -f "$reclaim_list"' EXIT
    pool_reclaim_candidates | while IFS= read -r path; do
      [ -n "$path" ] && [ -e "$path" ] || continue
      used=$(pool_path_mtime "$path")
      [ -n "$used" ] || continue
      [ $((reclaim_now - used)) -ge "$reclaim_min_age" ] || continue
      printf '%s\t%s\n' "$used" "$path"
    done | sort -n > "$reclaim_list"
    removed=0
    log_path=${FENNEC_DISK_GUARD_LOG:-$pool_lock_dir/disk-guard.jsonl}
    while IFS="$(printf '\t')" read -r used path; do
      cur=$(pool_disk_free_kib)
      [ "${cur:-0}" -lt "$reclaim_target" ] || break
      size=$(du -sk "$path" 2>/dev/null | awk '{print $1}')
      rm -rf "$path" || continue
      after=$(pool_disk_free_kib)
      removed=$((removed + 1))
      delta_kib=$((after - cur))
      [ "$delta_kib" -ge 0 ] || delta_kib=0
      printf '[%s] macOS build pool reclaimed %s (%s MiB, now %s free)\n' \
        "$(date +%T)" "$path" "$((delta_kib / 1024))" "$(pool_format_gib "$after")" >&2
      at=$(date +%Y-%m-%dT%H:%M:%S%z | sed 's/\(..\)$/:\1/')
      escaped=$(printf '%s' "$path" | sed 's/\\/\\\\/g; s/"/\\"/g')
      printf '{"schema":1,"at":"%s","source":"build-pool","path":"%s","last_used":%s,"size_kib":%s,"free_before_kib":%s,"free_after_kib":%s,"min_gib":%s}\n' \
        "$at" "$escaped" "$used" "${size:-0}" "$cur" "$after" "$((pool_required_free / 1048576))" >> "$log_path" 2>/dev/null || true
    done < "$reclaim_list"
    if [ "$removed" -gt 0 ]; then
      final=$(pool_disk_free_kib)
      freed_mib=$(((final - before) / 1024))
      [ "$freed_mib" -ge 0 ] || freed_mib=0
      pool_event disk-reclaimed
      printf '[%s] macOS build pool auto-reclaim removed %s item(s), freed %s MiB (now %s free)\n' \
        "$(date +%T)" "$removed" "$freed_mib" "$(pool_format_gib "$final")" >&2
    fi
  )
}

pool_has_room() {
  pool_disk_blocked=0
  pool_free=$(pool_disk_free_kib)
  pool_required_free=${FENNEC_DEV_MIN_FREE_KIB:-}
  if [ -z "$pool_required_free" ]; then
    case "${tag:-}" in
      ci-platform) pool_required_free=10485760 ;;
      ci-package) pool_required_free=20971520 ;;
      *) pool_required_free=31457280 ;;
    esac
  fi
  pool_reason_key="disk:${pool_storage_dir:-$pool_dir}:${pool_required_free}"
  pool_reason="disk: $(pool_format_gib "${pool_free:-0}") (${pool_free:-unknown} KiB) free on ${pool_storage_dir:-$pool_dir}, $(pool_format_gib "$pool_required_free") ($pool_required_free KiB) required"
  if [ "${pool_free:-0}" -lt "$pool_required_free" ]; then
    pool_disk_blocked=1
    return 1
  fi
  pool_memory_free=$(memory_pressure -Q | awk '/System-wide memory free percentage:/ {gsub(/%/, "", $NF); print $NF}')
  pool_reason_key="memory"
  pool_reason="memory: ${pool_memory_free:-unknown}% available, ${FENNEC_DEV_MIN_MEMORY_PERCENT:-20}% required"
  [ "${pool_memory_free:-0}" -ge "${FENNEC_DEV_MIN_MEMORY_PERCENT:-20}" ] || return 1
  if [ "${FENNEC_DEV_PERSONAL_MAC:-0}" = 1 ]; then
    pool_idle=$(top -l 2 -n 0 -s 1 | awk '/CPU usage:/ {idle=$(NF-1)} END {sub(/%/, "", idle); print int(idle)}')
    pool_reason_key="cpu"
    pool_reason="personal Mac CPU: ${pool_idle:-unknown}% idle, 70% required"
    [ "${pool_idle:-0}" -ge 70 ] || return 1
  fi
  pool_reason_key="slots"
  pool_reason='all build slots occupied'
}

pool_owner_alive() {
  [ "${RUNNER_ENVIRONMENT:-}" != self-hosted ] || {
    [ "$pool_parent" -gt 1 ] && kill -0 "$pool_parent" 2>/dev/null
  }
}

pool_acquire() {
  pool_init
  pool_event requested
  while :; do
    pool_resolve_storage
    if ! pool_owner_alive; then
      pool_event orphaned
      echo 'CI step parent exited; abandoning its pending build slot request' >&2
      return 75
    fi
    if ! pool_has_room && [ "${pool_disk_blocked:-0}" = 1 ]; then
      pool_reclaim_disk
    fi
    if pool_has_room; then
      pool_slot=1
      case "${tag:-}" in
        ci-*) pool_slot=$pool_slots ;;
      esac
      pool_last_slot=$pool_slots
      if [ -n "${FENNEC_DEV_SLOT_ONLY:-}" ]; then
        case "$FENNEC_DEV_SLOT_ONLY" in 1|2|3|4|5) ;; *) return 2 ;; esac
        [ "$FENNEC_DEV_SLOT_ONLY" -le "$pool_slots" ] || return 2
        pool_slot=$FENNEC_DEV_SLOT_ONLY
        pool_last_slot=$pool_slot
      fi
      while [ "$pool_slot" -le "$pool_last_slot" ]; do
        pool_lock=$(pool_lock_path "$pool_slot")
        exec 9>>"$pool_lock"
        if perl -MFcntl=:flock -e 'open(my $handle, ">&=", 9) or die "$!"; flock($handle, LOCK_EX | LOCK_NB) or exit 1'; then
          pool_wait=$(( $(date +%s) - pool_started ))
          build_dir=$pool_base
          [ "$pool_slot" = 1 ] || build_dir="$pool_base-$pool_slot"
          printf 'pid %s, %s, %s, slot %s, since %s\n' "$$" "${tag:-ci}" "${want:-unknown}" "$pool_slot" "$(date '+%F %T')" > "$pool_dir/slot-$pool_slot.owner"
          pool_event acquired
          printf '[%s] build slot %s/%s held (waited %ss), directory %s\n' "$(date +%T)" "$pool_slot" "$pool_slots" "$pool_wait" "$build_dir"
          export FENNEC_DEV_SLOT="$pool_slot"
          export CARGO_BUILD_JOBS=${CARGO_BUILD_JOBS:-4}
          export GOMAXPROCS=${GOMAXPROCS:-4}
          return 0
        fi
        exec 9>&-
        pool_slot=$((pool_slot + 1))
      done
    fi
    pool_slot=0
    pool_wait_now=$(date +%s)
    pool_wait_key=${pool_reason_key:-${pool_reason:-resource pressure}}
    if [ "${pool_last_reason_key:-}" != "$pool_wait_key" ] || [ $((pool_wait_now - ${pool_last_log_at:-0})) -ge 60 ]; then
      pool_last_reason_key=$pool_wait_key
      pool_last_log_at=$pool_wait_now
      printf '[%s] waiting for macOS build slot: %s\n' "$(date +%T)" "${pool_reason:-resource pressure}" >&2
      if [ "$pool_wait_key" = slots ]; then
        for pool_owner_slot in $(seq 1 "$pool_slots"); do
          pool_owner_file="$pool_dir/slot-$pool_owner_slot.owner"
          if [ -f "$pool_owner_file" ]; then
            printf 'slot %s last recorded owner (may be stale): ' "$pool_owner_slot" >&2
            cat "$pool_owner_file" >&2
          fi
          if command -v lsof >/dev/null 2>&1; then
            perl -e 'alarm 2; exec @ARGV or die "$!"' lsof -nP -w "$(pool_lock_path "$pool_owner_slot")" >&2 || true
          fi
        done
      fi
    fi
    if [ "$(( $(date +%s) - pool_started ))" -ge "${FENNEC_DEV_LOCK_TIMEOUT:-5400}" ]; then
      pool_event deferred
      echo 'No macOS build slot with enough disk, memory and CPU headroom' >&2
      return 75
    fi
    sleep 2
  done
}

pool_seed() {
  [ "$pool_slot" != 1 ] || return 0
  [ ! -e "$build_dir/desktop/target" ] || return 0
  if [ ! -d "$pool_base/desktop/target" ]; then
    [ "${FENNEC_DEV_REQUIRE_CLONE:-0}" != 1 ] || return 75
    return 0
  fi
  (
    exec 7>>"$(pool_lock_path 1)"
    pool_seed_started=$(date +%s)
    until perl -MFcntl=:flock -e 'open(my $handle, ">&=", 7) or die "$!"; flock($handle, LOCK_EX | LOCK_NB) or exit 1'; do
      [ "${FENNEC_DEV_REQUIRE_CLONE:-0}" = 1 ] || exit 0
      [ "$(( $(date +%s) - pool_seed_started ))" -lt 600 ] || exit 75
      sleep 2
    done
    pool_clone="$build_dir/desktop/target.clone-$$"
    trap 'rm -rf "$pool_clone"' EXIT
    if cp -cRp "$pool_base/desktop/target" "$pool_clone"; then
      mv "$pool_clone" "$build_dir/desktop/target"
    else
      [ "${FENNEC_DEV_REQUIRE_CLONE:-0}" != 1 ] || exit 75
      echo 'APFS cache clone unavailable; this slot will populate its own cache' >&2
    fi
  )
}

pool_install_lock() {
  if [ "${FENNEC_DEV_IMMUTABLE_ARTIFACT:-0}" != 1 ] && [ "$pool_slot" != 1 ]; then
    exec 7>>"$(pool_lock_path 1)"
    perl -MFcntl=:flock -e 'open(my $handle, ">&=", 7) or die "$!"; flock($handle, LOCK_EX) or die "$!"'
  fi
  exec 8>>"$pool_dir/install.lock"
  perl -MFcntl=:flock -e 'open(my $handle, ">&=", 8) or die "$!"; flock($handle, LOCK_EX) or die "$!"'
}
