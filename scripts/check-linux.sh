#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export FENNEC_TEST_MODE=1
make check
make test
make test-owner-performance
make test-board-performance
make build
make check-ui
timeout 5m make test-connector
