#!/bin/sh
# Cloud side of installed batch acceptance (fennec-macos-acceptance.timer):
# admits scripts/run-macos-acceptance.sh on Jarvis through build-exec, from its
# own clean checkout so it never races the packaging service's checkout.
set -eu
cd "${FENNEC_ACCEPTANCE_CHECKOUT:-/root/repos/runta-dev/fennec-acceptance-runtime}"
git diff --quiet
git diff --cached --quiet
git fetch --quiet origin main
git checkout --quiet --detach origin/main
# The packaging service bootstraps this terminal from main; it supports
# --worker, which keeps the run on the machine that holds the build log.
terminal="$HOME/.cache/fennec-batch-runtime/fennec-terminal"
if [ ! -x "$terminal" ]; then
  echo "packaging service has not bootstrapped its terminal yet" >&2
  exit 75
fi
exec "$terminal" build-exec --platform macos --worker shiqis-jarvis --wait 5m -- \
  env GOMAXPROCS=2 GOFLAGS=-p=2 sh scripts/run-macos-acceptance.sh
