#!/bin/bash
set -eu
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
theme=${FENNEC_ACCEPTANCE_THEME:?}
app=${FENNEC_ACCEPTANCE_APP:?}
root=$(cd "$(dirname "$0")/../.." && pwd)
desktop="$app/Contents/MacOS/fennec-desktop"
if [ ! -x "$desktop" ] || [ "$(uname -s)" != Darwin ]; then
  echo 'The installed macOS batch app is required.' >&2
  exit 75
fi
mkdir -p "$output"
shot="$output/threads.png"
FENNEC_TEST_MODE=1 FENNEC_DESKTOP_PREVIEW="$root/acceptance/fixtures/FEN-802.json" \
  FENNEC_DESKTOP_SHOT="$shot" FENNEC_DESKTOP_SHOT_BACKGROUND=1 \
  FENNEC_PREVIEW_THEME="$theme" FENNEC_PREVIEW_SIZE=1440x1000 \
  "$desktop" > "$output/desktop.log" 2>&1 &
preview_pid=$!
cleanup() {
  kill "$preview_pid" 2>/dev/null || true
  wait "$preview_pid" 2>/dev/null || true
}
trap cleanup EXIT
capture() {
  rm -f "$shot"
  printf '%s\n' "$1" > "$shot.request"
  for _ in $(seq 1 100); do
    kill -0 "$preview_pid" 2>/dev/null || return 1
    if [ ! -e "$shot.request" ] && [ -s "$shot" ]; then return 0; fi
    sleep 0.2
  done
  return 75
}
capture project:fennec
capture side-tab:sessions
capture language:en-US
capture "theme:$theme"
test -s "$shot"
