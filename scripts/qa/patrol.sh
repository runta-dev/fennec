#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "$0")"
patrol_state="${FENNEC_TRIGGER_STATE:-.}"
mkdir -p "$patrol_state"
patrol_binary="$patrol_state/fennec-patrol"
if [ ! -x "$patrol_binary" ] || [ patrol.go -nt "$patrol_binary" ]; then
  go build -o "$patrol_binary.next" patrol.go
  chmod 700 "$patrol_binary.next"
  mv "$patrol_binary.next" "$patrol_binary"
fi
exec "$patrol_binary" "$@"
