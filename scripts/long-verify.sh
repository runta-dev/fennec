#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="/opt/homebrew/bin:/usr/local/go/bin:$PATH"
binary=$(mktemp "${TMPDIR:-/tmp}/fennec-long-verify.XXXXXXXX")
managed=0
cleanup() {
  result=$?
  rm -f "$binary"
  if [ "$managed" = 0 ]; then
    printf '\nLONG_VERIFY_COMPLETE {"event":"completed","exit_code":%s,"reason":"launcher-error"}\n' "$result"
  fi
}
trap cleanup EXIT
printf 'LONG_VERIFY phase=startup step=launcher\n'
perl -e 'alarm 120; exec @ARGV' go build -o "$binary" ./cmd/long-verify
managed=1
"$binary" "$@" &
child=$!
trap 'kill -TERM "$child" 2>/dev/null || true' TERM
trap 'kill -INT "$child" 2>/dev/null || true' INT
set +e
wait "$child"
result=$?
if kill -0 "$child" 2>/dev/null; then wait "$child"; result=$?; fi
exit "$result"
