#!/bin/sh
set -eu
cd "${FENNEC_BATCH_CHECKOUT:-/root/repos/runta-dev/fennec-batch-runtime}"
git diff --quiet
git diff --cached --quiet
git fetch --quiet origin main
git checkout --quiet --detach origin/main
exec /root/.local/fennec/bin/fennec-terminal build-exec --platform macos --wait 5m -- \
  env GOMAXPROCS=2 GOFLAGS=-p=2 FENNEC_BUILD_DESKTOP=1 sh scripts/run-macos-batch.sh
