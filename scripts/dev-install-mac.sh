#!/bin/sh
# Build a development Fennec.app from one commit and install it on this Mac.
#
#   scripts/dev-install-mac.sh [--force] [--build-only] [--tag FEN-<n>] [<commit>]
#
# <commit> defaults to origin/main and is resolved before the artifact lock.
# Requests for that source share one signed bundle across build slots.
#
# Every build leases a fixed worktree (fennec-build, fennec-build-2, ...).
# Cargo path dependencies (desktop/vendor/*) fingerprint their absolute path
# and file mtimes, so a fresh worktree per build recompiles all of them,
# ghostty's zig build included; a fixed path rebuilds only what changed.
# Don't set CARGO_TARGET_DIR.
#
# Each slot holds an flock(2) lock; installation has a separate machine lock.
# When the installed build already contains <commit>, it skips installation
# and restart (--force installs anyway). --build-only
# builds and checks the signature but leaves the installed app alone (for
# compile checks on the Mac); the bundle is in ~/repos/runta-dev/fennec-build/build.
#
# Steps: lock, fetch, checkout, build, codesign check, back up (keeping the
# newest 5 backups), install, open, verify. Stopping the app drops the cloud agents' ssh relay, so start this
# detached; the last line of its log is INSTALL_OK, SKIP or FAILED:
#
#   nohup scripts/dev-install-mac.sh --tag FEN-148 <sha> \
#     > /tmp/fennec-dev-install-FEN-148.log 2>&1 < /dev/null &
#
# Wait for it with scripts/dev-install-wait.sh (one ssh call that returns when
# the log is final), not by polling `tail` over ssh: every ssh command runs
# through the Fennec daemon's relay (FEN-468).
set -eu
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/macos-build-pool.sh"
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/macos-build-artifact.sh"
. "$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/macos-install-identity.sh"
# A step that fails under set -e (a compile error, say) would end the log
# without a result line, and dev-install-wait.sh would wait out its timeout.
trap 'rc=$?; if [ "${install_pending_owned:-0}" = 1 ]; then rm -f "$state_dir/install-waiting-idle" "$HOME/.cache/fennec/build-install.pending" 2>/dev/null || true; fi; if [ "${record_active:-0}" = 1 ]; then record_build finish --exit-code "$rc" --failure "build exited before publishing artifact" || true; fi; if [ -n "${pool_slot:-}" ] && [ "${pool_released:-0}" != 1 ]; then pool_event "finished:$rc"; fi; if [ -n "${recorder:-}" ]; then rm -f "$recorder"; fi; if [ "$rc" -eq 75 ]; then echo "DEFERRED: installation will retry without stopping running commands"; elif [ "$rc" -ne 0 ]; then echo "FAILED: exit $rc"; fi' EXIT
trap 'exit 143' TERM
trap 'exit 130' INT

main() {
  force=0
  build_only=0
  tag=dev
  while [ $# -gt 0 ]; do
    case "$1" in
      --force) force=1 ;;
      --build-only) build_only=1 ;;
      --tag) tag=$(printf '%s' "$2" | tr 'A-Z' 'a-z'); shift ;;
      -h|--help) sed -n '2,30p' "$0"; exit 0 ;;
      -*) fail "unknown option $1" ;;
      *) break ;;
    esac
    shift
  done
  want=${1:-origin/main}

  if [ "$build_only" = 0 ] && { [ -e '/Library/Application Support/Fennec/patrol-machine' ] || [ "$(scutil --get ComputerName 2>/dev/null || true)" = 'Fennec Patrol QA' ]; }; then
    fail 'fennec-patrol preserves hourly inspection login; development/batch installs can break keychain access. Install a notarized stable release, or acquire --holder FEN-<request> --slot vm without --persistent for disposable vm1/vm2 acceptance.'
  fi

  export PATH="/opt/homebrew/bin:/usr/local/go/bin:$HOME/go/bin:$HOME/.cargo/bin:$HOME/.local/bin:$PATH"
  source_repo=${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}
  build_dir=${FENNEC_DEV_BUILD_DIR:-$HOME/repos/runta-dev/fennec-build}
  state_dir=${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}
  if [ -z "${FENNEC_SIGN_KEYCHAIN:-}" ] &&
    [ -f "$HOME/Library/Keychains/fennec-macbook-dev.keychain-db" ] &&
    [ -f "$HOME/.config/fennec-signing/macbook-development.password" ]; then
    (
      set +x
      security unlock-keychain -p "$(cat "$HOME/.config/fennec-signing/macbook-development.password")" \
        "$HOME/Library/Keychains/fennec-macbook-dev.keychain-db"
    )
    export FENNEC_SIGN_KEYCHAIN="$HOME/Library/Keychains/fennec-macbook-dev.keychain-db"
  fi
  # The keychain re-locks after 5 idle minutes; build-macos.sh unlocks it again
  # before each codesign, since slot waits and compiles outlast that (FEN-1195).
  if [ -z "${FENNEC_SIGN_KEYCHAIN_PASSWORD_FILE:-}" ] &&
    [ "${FENNEC_SIGN_KEYCHAIN:-}" = "$HOME/Library/Keychains/fennec-macbook-dev.keychain-db" ] &&
    [ -f "$HOME/.config/fennec-signing/macbook-development.password" ]; then
    export FENNEC_SIGN_KEYCHAIN_PASSWORD_FILE="$HOME/.config/fennec-signing/macbook-development.password"
  fi
  zig_version=$(cat "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)/.zig-version")
  if [ -z "${ZIG:-}" ] && [ -x "$HOME/.local/opt/zig-aarch64-macos-$zig_version/zig" ]; then
    export ZIG="$HOME/.local/opt/zig-aarch64-macos-$zig_version/zig"
  fi
  installed_app=/Applications/Fennec.app
  mkdir -p "$state_dir"
  started=$(date +%s)

  pool_init
  # github.com is flaky from Jarvis (FEN-950): the batch's commit is pushed here
  # over SSH by the cloud computer, so a failed fetch only matters when the
  # commit is still unknown (the rev-parse below then fails).
  git -C "$source_repo" fetch --quiet origin || step "git fetch origin failed; using local refs"
  sha=$(git -C "$source_repo" rev-parse --verify "$want^{commit}") || fail "unknown commit $want"
  step "commit $(git -C "$source_repo" log -1 --format='%h %s' "$sha")"

  desktop=${FENNEC_BUILD_DESKTOP:-}
  if [ -z "$desktop" ]; then
    desktop=0
    [ ! -e "$installed_app/Contents/MacOS/fennec-desktop" ] || desktop=1
  fi
  case "$desktop" in 0|1) ;; *) fail 'FENNEC_BUILD_DESKTOP must be 0 or 1' ;; esac
  recorder="$state_dir/dev-build-record-$$"
  (cd "$(dirname -- "$0")/.." && GOMAXPROCS=2 go build -p 1 -o "$recorder" ./cmd/dev-build-record)
  record_started=0
  record_cache=unknown
  record_id=${FENNEC_DEV_BUILD_ID:-$(hostname)-$started-$$}
  case "$tag" in
    fen-[0-9]*)
      case "${tag#fen-}" in
        *[!0-9]*) ;;
        *) "$recorder" --state "$state_dir" --repo "$source_repo" --event request --sha "$sha" --thread "$tag" ;;
      esac ;;
  esac
  artifact_acquire
  app="$artifact_dir/Fennec.app"
  if [ -d "$app" ] && [ "$(cat "$artifact_dir/commit" 2>/dev/null)" = "$sha" ] && check_bundle_signatures "$app"; then
    pool_slot=shared
    pool_wait=0
    pool_released=1
    build_seconds=0
    version=$(defaults read "$app/Contents/Info.plist" CFBundleShortVersionString)
    step "reusing signed build $sha from $app"
    record_cache=reused
    record_build reuse
  else
    # Batch delivery (FEN-847) installs a package built on Jarvis and must
    # never fall back to compiling on the user's MacBook.
    [ "${FENNEC_DEV_REUSE_ONLY:-0}" != 1 ] || fail "no signed package for $sha in $artifact_root; refusing to build here"
    if [ -e "$artifact_dir" ]; then
      mv "$artifact_dir" "$artifact_dir.invalid-$(date +%s)-$$"
    fi
    pool_acquire
    checkout_build_dir
    pool_seed
    record_started=$(date +%s)
    record_cache=cold
    # build-macos.sh builds the Desktop with --release.
    [ ! -d "$build_dir/desktop/target/release/.fingerprint" ] || record_cache=warm
    record_build start
    record_active=1
    build
    check_signature
    artifact_publish
    app="$artifact_dir/Fennec.app"
    record_build finish
    record_active=0
    pool_event 'released:0'
    exec 9>&-
    pool_released=1
  fi
  artifact_release
  rm -f "$recorder"
  export FENNEC_DEV_IMMUTABLE_ARTIFACT=1
  if [ "$build_only" = 1 ]; then
    printf '%s %s %s build-only slot=%s wait=%ss build=%ss\n' "$(date '+%F %T')" "$sha" "$tag" "$pool_slot" "$pool_wait" "$build_seconds" >> "$state_dir/history.log"
    echo "BUILD_ONLY_OK $sha $version (slot $pool_slot, wait ${pool_wait}s, build ${build_seconds}s, bundle $app)"
    exit 0
  fi
  pool_install_lock
  if [ "$force" = 0 ] && installed_bundle_identical "$app" "$installed_app"; then
    check_bundle_signatures "$installed_app"
    printf '%s\n' "$sha" > "$state_dir/installed-commit"
    cat "$installed_app/Contents/Resources/control-build-id" > "$state_dir/installed-build-id"
    echo "SKIP: installed bundle is identical to $sha; preserving running processes"
    exit 0
  fi
  installed_sha=$(cat "$state_dir/installed-commit" 2>/dev/null || true)
  installed_id=$(cat "$state_dir/installed-build-id" 2>/dev/null || true)
  current_id=$(cat "$installed_app/Contents/Resources/control-build-id" 2>/dev/null || true)
  if [ "$force" = 0 ] && [ "$build_only" = 0 ] && [ -n "$installed_sha" ] && [ "$installed_id" = "$current_id" ]; then
    if git -C "$source_repo" merge-base --is-ancestor "$sha" "$installed_sha" 2>/dev/null; then
      check_bundle_signatures "$installed_app"
      echo "SKIP: the installed build ($installed_sha) already contains $sha"
      exit 0
    fi
    if ! git -C "$source_repo" merge-base --is-ancestor "$installed_sha" "$sha" 2>/dev/null; then
      fail "$sha does not contain the installed build $installed_sha; installing it would drop those changes (pass --force to do it anyway)"
    fi
  fi

  wait_builds_idle
  install_app
  verify
  printf '%s\n' "$sha" > "$state_dir/installed-commit"
  cat "$installed_app/Contents/Resources/control-build-id" > "$state_dir/installed-build-id"
  total=$(( $(date +%s) - started ))
  printf '%s %s %s build=%ss total=%ss\n' "$(date '+%F %T')" "$sha" "$tag" "$build_seconds" "$total" >> "$state_dir/history.log"
  echo "INSTALL_OK $sha $version (build ${build_seconds}s, total ${total}s)"
}

step() { printf '[%s] %s\n' "$(date +%T)" "$*"; }
fail() { echo "FAILED: $*" >&2; exit 1; }

record_build() {
  record_event=$1
  shift
  if [ -n "${FENNEC_DEV_PREEMPT_FILE:-}" ] && [ -f "$FENNEC_DEV_PREEMPT_FILE" ]; then
    set -- "$@" --preempted
  fi
  if [ "$desktop" = 1 ]; then set -- "$@" --desktop; fi
  # On finish the recorder attributes rebuilt Rust units to the commits
  # since the slot's previous checkout (fingerprints written during the build).
  if [ "$record_event" = finish ] && [ -n "${build_dir:-}" ] && [ -d "$build_dir" ]; then
    set -- "$@" --build-dir "$build_dir"
  fi
  "$recorder" --state "$state_dir" --repo "$source_repo" --event "$record_event" \
    --sha "$sha" --build-id "$record_id" --started "$record_started" \
    --previous-sha "${build_previous_sha:-}" \
    --cache "$record_cache" --slot "${pool_slot:-pending}" --artifact "${app:-}" "$@"
}

checkout_build_dir() {
  build_previous_sha=
  if [ -e "$build_dir/.git" ]; then
    # A preempted build killed mid-checkout or mid-submodule update can leave
    # stale *.lock files (e.g. modules/.../config.lock) in this slot's private
    # worktree gitdir. The build slot lock is already held exclusively here.
    wt_git_dir=$(git -C "$build_dir" rev-parse --path-format=absolute --git-dir 2>/dev/null || true)
    wt_common_dir=$(git -C "$build_dir" rev-parse --path-format=absolute --git-common-dir 2>/dev/null || true)
    if [ -n "$wt_git_dir" ] && [ -d "$wt_git_dir" ] && [ "$wt_git_dir" != "$wt_common_dir" ]; then
      find "$wt_git_dir" -type f -name '*.lock' -delete 2>/dev/null || true
    fi
    build_previous_sha=$(git -C "$build_dir" rev-parse --verify --quiet HEAD 2>/dev/null || true)
  else
    step "creating the build worktree $build_dir"
    git -C "$source_repo" worktree prune
    git -C "$source_repo" worktree add --detach "$build_dir" "$sha"
    # Recompiling the credential helper changes its Keychain identity, so
    # carry the cached, signed helper over byte for byte.
    if [ -d "$source_repo/build/credential-helper-cache" ]; then
      mkdir -p "$build_dir/build"
      ditto "$source_repo/build/credential-helper-cache" "$build_dir/build/credential-helper-cache"
    fi
  fi
  # --force discards edits someone left in the build worktree. Only files that
  # differ between the two commits are rewritten, so unchanged sources keep
  # their mtimes and cargo keeps their fingerprints.
  git -C "$build_dir" checkout --quiet --detach --force "$sha"
  # build-macos.sh updates the submodules; that is a no-op when their
  # commits didn't change, so the vendored sources keep their mtimes too.
  step "checked out $sha in $build_dir"
}

build() {
  step "building (FENNEC_BUILD_DESKTOP=$desktop)"
  build_started=$(date +%s)
  cd "$build_dir"
  mkdir -p build
  if [ "${FENNEC_DEV_BENCHMARK_TOUCH:-0}" = 1 ]; then
    touch desktop/src/main.rs
  fi
  # A leftover bundle must never pass for a fresh build.
  rm -rf build/Fennec.app
  go build -trimpath -o "$build_dir/build/fennec-daemon" .
  FENNEC_BUILD_DESKTOP=$desktop FENNEC_DAEMON_BINARY="$build_dir/build/fennec-daemon" ./scripts/build-macos.sh
  build_seconds=$(( $(date +%s) - build_started ))
  step "BUILD_OK in ${build_seconds}s"
}

check_bundle_signatures() (
  bundle="$1"
  codesign --verify --deep --strict "$bundle" || fail "codesign --verify failed"
  codesign -dvv "$bundle" 2>&1 | grep -q '^Authority=Fennec Local Development$' ||
    fail "$bundle is not signed by Fennec Local Development"
  certificates=$(mktemp -d)
  trap 'rm -rf "$certificates"' EXIT
  codesign -d --extract-certificates="$certificates/cert" "$bundle" 2>/dev/null || exit 1
  fingerprint=$(shasum -a 1 "$certificates/cert0" | cut -d ' ' -f 1)
  [ -n "$fingerprint" ] || exit 1
  for executable in Fennec fen fennec-credentials fennec-clipboard; do
    codesign --verify --strict -R "=certificate leaf = H\"$fingerprint\"" "$bundle/Contents/MacOS/$executable" ||
      { echo "FAILED: $executable must use the bundle's signing certificate" >&2; exit 1; }
  done
  for executable in fennec-desktop hc; do
    if [ -e "$bundle/Contents/MacOS/$executable" ]; then
      codesign --verify --strict -R "=certificate leaf = H\"$fingerprint\"" "$bundle/Contents/MacOS/$executable" ||
        { echo "FAILED: $executable must use the bundle's signing certificate" >&2; exit 1; }
    fi
  done
)

check_signature() {
  app="$build_dir/build/Fennec.app"
  check_bundle_signatures "$app" || fail "bundle signing identities do not match"
  if [ "$desktop" = 1 ]; then
    [ -x "$app/Contents/MacOS/fennec-desktop" ] || fail "fennec-desktop missing from the bundle"
  fi
  version=$(defaults read "$app/Contents/Info.plist" CFBundleShortVersionString)
  step "signature ok, version $version"
}

# Called only by the install.lock owner, after no-op/downgrade checks.
# Keep the existing install lock and hold this separate exclusive lease through
# verification. Builds hold shared leases; pending prevents writer starvation.
wait_builds_idle() {
  mkdir -p "$HOME/.cache/fennec"
  install_pending_owned=1
  printf '%s\n' "$$" > "$HOME/.cache/fennec/build-install.pending"
  printf '%s\n' "$$" > "$state_dir/install-waiting-idle"
  exec 6>>"$HOME/.cache/fennec/build-install.lock"
  limit=${FENNEC_DEV_BUILD_WAIT_SECONDS:-900}
  case "$limit" in ''|*[!0-9]*) limit=900 ;; esac
  deadline=$(( $(date +%s) + limit ))
  step "pausing new build-exec work; waiting up to ${limit}s for running builds"
  until perl -MFcntl=:flock -e 'open(my $h, ">&=", 6) or die "$!"; flock($h, LOCK_EX|LOCK_NB) or exit 75'; do
    if [ "$(date +%s)" -ge "$deadline" ]; then
      step "deferring installation; running builds retain their leases"
      exit 75
    fi
    sleep 2
  done
}

wait_relay_idle() {
  limit=${FENNEC_DEV_IDLE_WAIT_SECONDS:-120}
  case "$limit" in ''|*[!0-9]*) limit=120 ;; esac
  [ -x "$installed_app/Contents/MacOS/fen" ] || return 0
  idle_marker="$state_dir/install-waiting-idle"
  waited=0
  while :; do
    status_json=$("$installed_app/Contents/MacOS/fen" daemon status 6>&- 2>/dev/null || true)
    active=$(printf '%s' "$status_json" | plutil -extract relay_active_commands raw -o - - 2>/dev/null || true)
    case "$active" in ''|*[!0-9]*) step "deferring installation; relay activity is unknown"; exit 75 ;; esac
    if [ "$active" -eq 0 ]; then
      if [ "$waited" -gt 0 ]; then
        step "relay commands became idle after ${waited}s"
      fi
      break
    fi
    if [ "$waited" -eq 0 ]; then
      printf '%s\n' "$$" > "$idle_marker" 2>/dev/null || true
      step "waiting up to ${limit}s for $active active relay command(s) to finish before restart"
    fi
    if [ "$waited" -ge "$limit" ]; then
      step "deferring installation after ${waited}s wait ($active relay command(s) still active)"
      exit 75
    fi
    sleep 2
    waited=$((waited + 2))
  done
  # Keep pending visible until installation and verification finish.
}

install_app() {
  step "preparing session service while the installed app remains available"
  "$app/Contents/MacOS/fen" prepare-session-update "$app/Contents/Resources" 6>&- 7>&- 8>&- 9>&- ||
    step "session service prewarm unavailable; startup will prepare it"
  if [ -d "$installed_app" ]; then
    backup="/Applications/Fennec.before-$tag-$(date +%m%d).app"
    n=2
    while [ -e "$backup" ]; do
      backup="/Applications/Fennec.before-$tag-$(date +%m%d)-$n.app"
      n=$((n + 1))
    done
    ditto "$installed_app" "$backup"
    step "backed up to $backup"
    # Every install leaves a ~110 MB backup; keep only the newest few
    # (FENNEC_DEV_KEEP_BACKUPS, default 5). Older dev builds can be rebuilt.
    # Order by inode change time: ditto keeps the source bundle's mtime and
    # birth time, so those say when the app was built, not backed up.
    stat -f '%c %N' /Applications/Fennec.before-*.app 2>/dev/null | sort -rn |
      tail -n +$(( ${FENNEC_DEV_KEEP_BACKUPS:-5} + 1 )) | cut -d ' ' -f 2- |
      while IFS= read -r old; do rm -rf "$old"; done
  fi
  wait_relay_idle
  # Only the installed app's own processes: not the iOS Simulator's Fennec, not
  # herdr's hc. A menu-bar app updated in-app runs with extra arguments.
  pids=$(pgrep -f '^/Applications/Fennec.app/Contents/MacOS/(Fennec|fennec-desktop)( |$)' || true)
  if [ -n "$pids" ]; then
    # Mark planned restart before signaling so local IPC clients wait for the
    # replacement daemon even when upgrading from an older binary.
    mkdir -p "$HOME/.config/fennec/ipc" 2>/dev/null || true
    printf 'installer=%s\n' "$$" > "$HOME/.config/fennec/ipc/control.sock.restarting" 2>/dev/null || true
    chmod 600 "$HOME/.config/fennec/ipc/control.sock.restarting" 2>/dev/null || true
    step "stopping $(echo $pids)"
    kill -TERM $pids 2>/dev/null || true
    i=0
    while [ $i -lt 20 ] && pgrep -f '^/Applications/Fennec.app/Contents/MacOS/(Fennec|fennec-desktop)( |$)' >/dev/null; do
      sleep 1
      i=$((i + 1))
    done
  fi
  rm -rf "$installed_app"
  ditto "$app" "$installed_app"
  if [ "${FENNEC_DEV_BACKGROUND:-0}" = 1 ]; then
    open -g "$installed_app" --args --background 6>&- 7>&- 8>&- 9>&-
  else
    open "$installed_app" 6>&- 7>&- 8>&- 9>&-
  fi
  step "installed and opened"
}

verify() {
  check_bundle_signatures "$installed_app" || fail "installed signing identities do not match"
  expected=$(cat "$installed_app/Contents/Resources/control-build-id")
  i=0
  until "$installed_app/Contents/MacOS/fen" daemon status 6>&- 2>/dev/null | grep -q "$expected"; do
    [ $i -lt 90 ] || fail "daemon build_id did not become $expected"
    sleep 2
    i=$((i + 1))
  done
  pgrep -f '^/Applications/Fennec.app/Contents/MacOS/Fennec( |$)' >/dev/null || fail "Fennec is not running"
  i=0
  until startup_ready; do
    [ $i -lt 90 ] || fail "installed daemon did not restore authorization and the Mac relay"
    sleep 2
    i=$((i + 1))
  done
  step "daemon build_id matches, Fennec running, account authorized, relay connected"
}

startup_ready() {
  startup=$("$installed_app/Contents/MacOS/fen" status 6>&- 2>/dev/null) || return 1
  [ "$(printf '%s' "$startup" | plutil -extract account.status raw -o - - 2>/dev/null)" = authorized ] &&
    [ "$(printf '%s' "$startup" | plutil -extract services.connector.stage raw -o - - 2>/dev/null)" = connected ]
}

main "$@"
