#!/bin/sh
set -eu
export PATH="/opt/homebrew/bin:$HOME/.cargo/bin:$PATH"
platform=$(uname -s)
root=$(git rev-parse --show-toplevel)
sha=$(git rev-parse HEAD)
scratch=${FENNEC_CACHE_BENCH_DIR:-$HOME/.cache/fennec-cache-benchmark}
mkdir -p "$scratch"
exec 6>>"$scratch/benchmark.lock"
perl -MFcntl=:flock -e 'open(my $handle, ">&=", 6) or die "$!"; flock($handle, LOCK_EX | LOCK_NB) or exit 1'
tag=cache-benchmark
pool_event() { :; }
if [ "$platform" = Darwin ]; then
  . "$root/scripts/macos-build-pool.sh"
  pool_acquire
fi
trap 'result=$?; pool_event "finished:$result"' EXIT
run_dir="$scratch/$(date +%s)"
mkdir -p "$run_dir"
printf 'source=%s\ntime=%s\nworkload=cargo build --locked -p taffy\n' "$sha" "$(TZ=Asia/Singapore date '+%Y-%m-%d %H:%M:%S (UTC+8)')" > "$run_dir/provenance.txt"
uname -a >> "$run_dir/provenance.txt"
if [ "$platform" = Darwin ]; then sw_vers >> "$run_dir/provenance.txt"; fi
rustc -Vv >> "$run_dir/provenance.txt"
sccache --version >> "$run_dir/provenance.txt"
git -C "$root" worktree add --detach "$run_dir/plain" "$sha"
measure() {
  label=$1
  source_dir=$2
  shift 2
  (
    cd "$source_dir/desktop"
    /usr/bin/time -p env CARGO_BUILD_JOBS=4 CARGO_TARGET_DIR="$source_dir/desktop/target" "$@" cargo build --locked -p taffy
  ) > "$run_dir/$label.log" 2>&1
  du -sk "$source_dir/desktop/target" > "$run_dir/$label-disk.txt"
  tail -6 "$run_dir/$label.log"
}
measure plain-cold "$run_dir/plain" CARGO_INCREMENTAL=0
measure plain-warm "$run_dir/plain" CARGO_INCREMENTAL=0
git -C "$root" worktree add --detach "$run_dir/cloned" "$sha"
df -k "$run_dir" > "$run_dir/clone-before.txt"
if [ "$platform" = Darwin ]; then
  /usr/bin/time -p cp -cRp "$run_dir/plain/desktop/target" "$run_dir/cloned/desktop/target" 2> "$run_dir/clone-time.txt"
  clone_ok=1
else
  clone_ok=0
  if /usr/bin/time -p cp -a --reflink=always "$run_dir/plain/desktop/target" "$run_dir/cloned/desktop/target" 2> "$run_dir/clone-time.txt"; then clone_ok=1; fi
fi
df -k "$run_dir" > "$run_dir/clone-after.txt"
if [ "$clone_ok" = 1 ]; then measure clone-other-path "$run_dir/cloned" CARGO_INCREMENTAL=0; fi
export SCCACHE_DIR="$run_dir/sccache"
export SCCACHE_SERVER_PORT=47891
export SCCACHE_CACHE_SIZE=2G
export SCCACHE_BASEDIRS="$run_dir/cached-a:$run_dir/cached-b"
export SCCACHE_BASEDIRS_VERBATIM_ENV_DEPS=CARGO_MANIFEST_DIR,CARGO_MANIFEST_PATH
mkdir -p "$run_dir/cached-a" "$run_dir/cached-b"
sccache --start-server
trap 'result=$?; sccache --stop-server > "$run_dir/sccache-final.txt" 2>&1 || true; pool_event "finished:$result"' EXIT
git -C "$root" worktree add --detach "$run_dir/cached-a" "$sha"
measure sccache-cold "$run_dir/cached-a" CARGO_INCREMENTAL=0 RUSTC_WRAPPER=sccache "RUSTFLAGS=--remap-path-prefix=$run_dir/cached-a=/fennec"
sccache --show-stats > "$run_dir/sccache-cold-stats.txt"
sccache --zero-stats
git -C "$root" worktree add --detach "$run_dir/cached-b" "$sha"
measure sccache-other-path "$run_dir/cached-b" CARGO_INCREMENTAL=0 RUSTC_WRAPPER=sccache "RUSTFLAGS=--remap-path-prefix=$run_dir/cached-b=/fennec"
sccache --show-stats > "$run_dir/sccache-hot-stats.txt"
du -sk "$run_dir/sccache" > "$run_dir/sccache-disk.txt"
printf 'BENCHMARK_OK %s\n' "$run_dir"
