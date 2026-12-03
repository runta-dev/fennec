#!/bin/sh

artifact_acquire() {
  artifact_root=${FENNEC_DEV_ARTIFACT_DIR:-$(dirname "$pool_base")/.fennec-build-artifacts}
  artifact_key="$sha-desktop$desktop"
  artifact_dir="$artifact_root/$artifact_key"
  mkdir -p "$artifact_root"
  exec 6>>"$pool_dir/artifact-$artifact_key.lock"
  perl -MFcntl=:flock -e 'open(my $handle, ">&=", 6) or die "$!"; flock($handle, LOCK_EX) or die "$!"'
}

artifact_publish() {
  artifact_stage="$artifact_dir.staging-$$"
  mkdir -p "$artifact_stage"
  if ! cp -cRp "$app" "$artifact_stage/Fennec.app" 2>/dev/null; then
    rm -rf "$artifact_stage/Fennec.app"
    cp -Rp "$app" "$artifact_stage/Fennec.app" || return $?
  fi
  printf '%s\n' "$sha" > "$artifact_stage/commit"
  mv "$artifact_stage" "$artifact_dir"
}

artifact_release() {
  exec 6>&-
}
