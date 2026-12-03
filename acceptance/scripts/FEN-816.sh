#!/bin/sh
set -eu
if [ -z "${FENNEC_BATCH_ACCEPTANCE_BIN:-}" ] || [ -z "${FENNEC_PRIOR_BATCH_EVIDENCE:-}" ]; then
  echo 'Provide the batch-built acceptance binary and completed real batch evidence; bootstrap remains blocked.' >&2
  exit 75
fi
"$FENNEC_BATCH_ACCEPTANCE_BIN" --mode audit --output "$FENNEC_PRIOR_BATCH_EVIDENCE" > "$FENNEC_ACCEPTANCE_OUTPUT/metrics.json"
test -s "$FENNEC_ACCEPTANCE_OUTPUT/metrics.json"
