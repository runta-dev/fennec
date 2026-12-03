#!/bin/sh
set -eu
device_file="$HOME/.config/fennec/ssh/device_id"
cloud_log=${FENNEC_RELAY_CLOUD_LOG:-}
if [ ! -s "$device_file" ] || [ -z "$cloud_log" ] || [ ! -f "$cloud_log" ]; then
  echo 'Missing paired device or matching cloud relay log; collect real observations first.' >&2
  exit 75
fi
pmset -g log > "$FENNEC_ACCEPTANCE_OUTPUT/power.log"
"$FENNEC_ACCEPTANCE_APP/Contents/MacOS/fen" mac-relay-report \
  --device "$(cat "$device_file")" \
  --mac-log "$HOME/.config/fennec/logs/fennec-*.log" \
  --cloud-log "$cloud_log" \
  --power-log "$FENNEC_ACCEPTANCE_OUTPUT/power.log" \
  --window 2h > "$FENNEC_ACCEPTANCE_OUTPUT/relay-report.json"
if ! grep -q '"coverage_complete":true' "$FENNEC_ACCEPTANCE_OUTPUT/relay-report.json"; then
  echo 'Two hours of complete relay evidence are not available; inspect the report.' >&2
  exit 75
fi
grep -q '"online_reconnections":0' "$FENNEC_ACCEPTANCE_OUTPUT/relay-report.json"
