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

pool_has_room() {
  pool_free=$(df -Pk "${pool_storage_dir:-$pool_dir}" | awk 'NR==2 {print $4}')
  pool_required_free=${FENNEC_DEV_MIN_FREE_KIB:-}
  if [ -z "$pool_required_free" ]; then
    case "${tag:-}" in
      ci-platform) pool_required_free=10485760 ;;
      ci-package) pool_required_free=20971520 ;;
      *) pool_required_free=31457280 ;;
    esac
  fi
  pool_reason="disk: ${pool_free:-unknown} KiB free, $pool_required_free KiB required"
  [ "${pool_free:-0}" -ge "$pool_required_free" ] || return 1
  pool_memory_free=$(memory_pressure -Q | awk '/System-wide memory free percentage:/ {gsub(/%/, "", $NF); print $NF}')
  pool_reason="memory: ${pool_memory_free:-unknown}% available, ${FENNEC_DEV_MIN_MEMORY_PERCENT:-20}% required"
  [ "${pool_memory_free:-0}" -ge "${FENNEC_DEV_MIN_MEMORY_PERCENT:-20}" ] || return 1
  if [ "${FENNEC_DEV_PERSONAL_MAC:-0}" = 1 ]; then
    pool_idle=$(top -l 2 -n 0 -s 1 | awk '/CPU usage:/ {idle=$(NF-1)} END {sub(/%/, "", idle); print int(idle)}')
    pool_reason="personal Mac CPU: ${pool_idle:-unknown}% idle, 70% required"
    [ "${pool_idle:-0}" -ge 70 ] || return 1
  fi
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
    if [ "${pool_last_reason:-}" != "${pool_reason:-resource pressure}" ]; then
      pool_last_reason=${pool_reason:-resource pressure}
      printf '[%s] waiting for macOS build slot: %s\n' "$(date +%T)" "$pool_last_reason" >&2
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
