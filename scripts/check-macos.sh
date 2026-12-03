#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export PATH="$PATH:/opt/homebrew/bin:$HOME/.cargo/bin"
export FENNEC_TEST_MODE=1
test "$(uname -sm)" = 'Darwin arm64'
mode=${1:?usage: check-macos.sh package|platform|desktop}
case "$mode" in package|platform|desktop) ;; *) exit 2 ;; esac
if [ "$mode" = desktop ] && [ "${RUNNER_ENVIRONMENT:-}" = self-hosted ]; then
  cache_root="$HOME/.cache/fennec-ci"
  if [ -L "$cache_root" ] && [ ! -d "$cache_root" ]; then
    cache_root="$HOME/.cache/fennec-ci-internal"
    export FENNEC_DEV_SLOTS=1
  fi
  export CARGO_TARGET_DIR="$cache_root/${RUNNER_NAME:?}/target"
  mkdir -p "$CARGO_TARGET_DIR"
  export FENNEC_DEV_STORAGE_DIR="$CARGO_TARGET_DIR"
fi
if [ "${RUNNER_ENVIRONMENT:-}" != github-hosted ]; then
  . ./scripts/macos-build-pool.sh
  tag="ci-$mode"
  sha=$(git rev-parse HEAD)
  pool_acquire
  trap 'result=$?; pool_event "finished:$result"' EXIT
fi
case "$mode" in
  package)
    export FENNEC_SIGN_IDENTITY=- FENNEC_VERSION=0.2.0 FENNEC_BUILD_DESKTOP=0
    scratch=$(mktemp -d)
    trap 'result=$?; rm -rf "$scratch"; if [ -n "${pool_slot:-}" ]; then pool_event "finished:$result"; fi' EXIT
    go -C cua test -race ./cmd/cua-package
    MACOSX_DEPLOYMENT_TARGET=13.0 go build -trimpath -o "$scratch/fennec-daemon" .
    FENNEC_DAEMON_BINARY="$scratch/fennec-daemon" ./scripts/build-macos.sh
    ./scripts/verify-macos-package.sh build/Fennec.app 0.2.0
    ;;
  platform)
    go test -count=1 \
      ./internal/account ./internal/control ./internal/controlplane \
      ./internal/terminalinput ./internal/terminalnotice ./internal/sessionid \
      ./internal/terminalstream ./internal/connectivity ./internal/filewatch \
      ./internal/installation ./internal/sshcarrier ./internal/terminalstate \
      ./internal/updater ./internal/launcher ./internal/wrapped \
      -run 'Liveness|CopyScript|IntroConsent|StageLabel|LoadingCopy|DesktopOptIn'
    go test -count=1 ./internal/cli -run 'Wrapped(Open|Runner|AskConsent|Status)'
    go test -race -count=1 ./internal/cli -run '^TestMagpieCredential'
    go test -race -count=1 ./internal/setup -run '^TestKimi|^TestGateway'
    go test -race -count=1 ./internal/cloudops -run '^TestModelSwitchSyncsCatalogBeforeVerification$'
    node scripts/tests/agents-wrapped.cjs
    ;;
  desktop)
    export ZIG="${ZIG:-$HOME/.local/opt/zig-aarch64-macos-0.16.0/zig}"
    export PATH="$(dirname "$ZIG"):$PATH"
    "$ZIG" version
    cd desktop
    cargo test --workspace --locked
    ;;
esac
