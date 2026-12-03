#!/bin/sh
set -eu
state_dir=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
lock_dir=${FENNEC_DEV_LOCK_DIR:-$(cat "$state_dir/lock-dir" 2>/dev/null || printf '%s' "$state_dir")}
mkdir -p "$lock_dir"
exec 7>>"$lock_dir/build.lock"
exec 8>>"$lock_dir/build-2.lock"
exec 9>>"$lock_dir/build-3.lock"
exec 5>>"$lock_dir/build-4.lock"
exec 6>>"$lock_dir/build-5.lock"
perl -MFcntl=:flock -e 'for my $descriptor (5,6,7,8,9) { open(my $handle, ">&=", $descriptor) or die "$!"; flock($handle, LOCK_EX | LOCK_NB) or exit 1; }' || { echo 'Build cache sweep skipped: a slot is active'; exit 0; }
if pgrep -x cargo >/dev/null || pgrep -x rustc >/dev/null; then
  echo 'Build cache sweep skipped: a compiler is active'
  exit 0
fi
build_root=$(cat "$state_dir/external-build-root" 2>/dev/null || printf '%s' "$HOME/repos/runta-dev/fennec-build")
for target in "$build_root/desktop/target" \
  "$build_root-2/desktop/target" \
  "$build_root-3/desktop/target" \
  "$build_root-4/desktop/target" \
  "$build_root-5/desktop/target" \
  "$HOME/repos/runta-dev/fennec-build-internal/desktop/target" \
  "$HOME"/.cache/fennec-ci/*/target; do
  [ -d "$target" ] || continue
  for profile in debug release; do
    for section in deps incremental build .fingerprint; do
      directory="$target/$profile/$section"
      [ -d "$directory" ] || continue
      find "$directory" -type f -atime +3 -delete
      find "$directory" -depth -type d -empty -delete
    done
  done
  du -sh "$target"
done
df -h "$HOME"
