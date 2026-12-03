#!/bin/sh
set -eu
cd "${FENNEC_BATCH_CHECKOUT:-/root/repos/runta-dev/fennec-batch-runtime}"
git diff --quiet
git diff --cached --quiet
git fetch --quiet origin main
git checkout --quiet --detach origin/main
runtime="$HOME/.cache/fennec-batch-runtime"
mkdir -p "$runtime"
revision=$(git rev-parse HEAD)
if [ "$(cat "$runtime/source" 2>/dev/null || true)" != "$revision" ] || [ ! -x "$runtime/fennec-terminal" ]; then
  /root/.local/fennec/bin/fennec-terminal build-exec --platform linux --wait 5m -- \
    env GOMAXPROCS=2 GOFLAGS=-p=2 /usr/local/go/bin/go build -o "$runtime/fennec-terminal.new" ./cmd/fennec-terminal
  mv "$runtime/fennec-terminal.new" "$runtime/fennec-terminal"
  printf '%s\n' "$revision" > "$runtime/source"
fi
exec "$runtime/fennec-terminal" build-exec --platform macos --worker shiqis-jarvis --wait 5m -- \
  env GOMAXPROCS=2 GOFLAGS=-p=2 FENNEC_BUILD_DESKTOP=1 sh scripts/run-macos-batch.sh
