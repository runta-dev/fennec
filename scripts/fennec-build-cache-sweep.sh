#!/bin/sh
set -eu

if [ "${1:-}" != --worker ]; then
  exec "${FENNEC_CACHE_SWEEP_GUARD:-$HOME/.local/bin/fennec-cache-sweep-guard}" \
    -timeout "${FENNEC_CACHE_SWEEP_TIMEOUT:-2m}" -- /bin/sh "$0" --worker
fi

state_dir=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
lock_dir=${FENNEC_DEV_LOCK_DIR:-$(cat "$state_dir/lock-dir" 2>/dev/null || printf '%s' "$state_dir")}
build_base=${FENNEC_DEV_BUILD_DIR:-$HOME/repos/runta-dev/fennec-build}
slots=${FENNEC_DEV_SLOTS:-$(cat "$state_dir/slots" 2>/dev/null || printf 3)}
case "$slots" in 1|2|3|4|5) ;; *) exit 2 ;; esac
mkdir -p "$lock_dir"

safe_path() {
  remaining_path=$1
  case "$remaining_path" in /*) ;; *) return 1 ;; esac
  case "$remaining_path/" in /Volumes/*|*/../*|*/./*) return 1 ;; esac
  remaining_path=${remaining_path#/}
  check_path=
  while [ -n "$remaining_path" ]; do
    component=${remaining_path%%/*}
    check_path="$check_path/$component"
    [ ! -L "$check_path" ] || return 1
    case "$remaining_path" in
      */*) remaining_path=${remaining_path#*/} ;;
      *) remaining_path= ;;
    esac
  done
}

slot=1
while [ "$slot" -le "$slots" ]; do
  build_dir=$build_base
  lock_file="$lock_dir/build.lock"
  if [ "$slot" != 1 ]; then
    build_dir="$build_base-$slot"
    lock_file="$lock_dir/build-$slot.lock"
  fi
  (
    if ! safe_path "$build_dir"; then
      printf 'cache sweep slot=%s skipped: external or symlink path %s\n' "$slot" "$build_dir"
      exit 0
    fi
    exec 9>>"$lock_file"
    if ! perl -MFcntl=:flock -e 'open(my $handle, ">&=", 9) or die "$!"; flock($handle, LOCK_EX | LOCK_NB) or exit 1'; then
      printf 'cache sweep slot=%s skipped: lock busy\n' "$slot"
      exit 0
    fi
    printf 'cache sweep slot=%s acquired lock=%s\n' "$slot" "$lock_file"
    for profile in debug release; do
      for section in deps incremental build .fingerprint; do
        directory="$build_dir/desktop/target/$profile/$section"
        if ! safe_path "$directory"; then
          printf 'cache sweep skipped unsafe path %s\n' "$directory"
          continue
        fi
        [ -d "$directory" ] || continue
        printf 'cache sweep slot=%s path=%s\n' "$slot" "$directory"
        find -P "$directory" -xdev -type f -atime +3 -delete
        find -P "$directory" -xdev -depth -type d -empty -delete
      done
    done
    printf 'cache sweep slot=%s released\n' "$slot"
  )
  slot=$((slot + 1))
done
printf 'cache sweep finished; shared CI caches are managed separately\n'
