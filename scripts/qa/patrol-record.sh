#!/usr/bin/env bash
set -euo pipefail
exec "${FENNEC_PATROL_METRICS_BIN:-$HOME/.local/libexec/fennec-patrol-metrics}" record "$@"
