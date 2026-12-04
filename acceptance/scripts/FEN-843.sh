#!/bin/bash
set -eu
app=${FENNEC_ACCEPTANCE_APP:?}
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
root=$(cd "$(dirname "$0")/../.." && pwd)
if [ "$(uname -s)" != Darwin ] || [ ! -x "$app/Contents/MacOS/Fennec" ]; then
  echo 'The installed macOS batch app is required.' >&2
  exit 75
fi
mkdir -p "$output"
home=$(mktemp -d "$output/home.XXXXXX")
HOME="$home" FENNEC_TEST_MODE=1 FENNEC_MENUBAR_BENCH="$output/result.json" \
  FENNEC_MENUBAR_BENCH_SOURCE="${FENNEC_ACCEPTANCE_SHA:?}" \
  FENNEC_MENUBAR_SCENARIO="$root/acceptance/fixtures/FEN-843.json" \
  "$app/Contents/MacOS/Fennec" > "$output/menubar.log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
wait "$pid"
if [ ! -s "$output/result.json" ]; then exit 75; fi
if grep -q '"failure"' "$output/result.json"; then cat "$output/result.json"; exit 1; fi
for name in tabs account providers settings machines-zh; do
  if [ ! -s "$output/$name.png" ]; then exit 75; fi
done
