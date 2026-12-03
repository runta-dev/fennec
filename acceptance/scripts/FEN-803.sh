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
shot="$output/frame.png"
FENNEC_TEST_MODE=1 FENNEC_DESKTOP_PREVIEW="$root/acceptance/fixtures/FEN-803.json" \
  FENNEC_DESKTOP_SHOT="$shot" FENNEC_DESKTOP_SHOT_BACKGROUND=1 \
  FENNEC_PREVIEW_THEME="$theme" FENNEC_PREVIEW_SIZE=1440x900 FENNEC_REDUCE_MOTION=1 \
  "$desktop" > "$output/desktop.log" 2>&1 &
preview_pid=$!
trap 'kill "$preview_pid" 2>/dev/null || true' EXIT
capture() {
  rm -f "$shot"
  printf '%s\n' "$1" > "$shot.request"
  for attempt in $(seq 1 100); do
    kill -0 "$preview_pid" 2>/dev/null || return 1
    if [ ! -e "$shot.request" ] && [ -s "$shot" ]; then return 0; fi
    sleep 0.2
  done
  return 75
}
capture main:fennec
capture column-width:460
for item in sessions:threads agenda:roadmap ingestions:monitors usage:usages; do
  tab=${item%%:*}
  name=${item#*:}
  capture "side-tab:$tab"
  capture side-scroll:0
  cp "$shot" "$output/$name-before.png"
  capture side-scroll:120
  cp "$shot" "$output/$name-after.png"
done
