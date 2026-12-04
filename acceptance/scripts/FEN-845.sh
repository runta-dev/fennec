#!/bin/bash
set -eu
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
theme=${FENNEC_ACCEPTANCE_THEME:?}
app=${FENNEC_ACCEPTANCE_APP:?}
root=$(cd "$(dirname "$0")/../.." && pwd)
desktop="$app/Contents/MacOS/fennec-desktop"
if [ ! -x "$desktop" ] || [ "$(uname -s)" != Darwin ] || ! command -v jq >/dev/null; then
  echo 'The installed macOS batch app and jq are required.' >&2
  exit 75
fi
mkdir -p "$output"
jq '.responses["/v1/projects/fennec/ingestions/board-patrol"].ledger |= (.weight = 1 | .level = "" | .held = 0)' \
  "$root/desktop/fixtures/design.json" > "$output/fixture.json"
shot="$output/frame.png"
FENNEC_TEST_MODE=1 FENNEC_DESKTOP_PREVIEW="$output/fixture.json" \
  FENNEC_DESKTOP_SHOT="$shot" FENNEC_DESKTOP_SHOT_BACKGROUND=1 \
  FENNEC_PREVIEW_THEME="$theme" FENNEC_PREVIEW_SIZE=1440x1000 \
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
capture side-tab:ingestions
capture ingestion:board-patrol:health
capture language:en-US
capture "theme:$theme"
cp "$shot" "$output/task-recovery-en.png"
capture language:zh-CN
capture "theme:$theme"
cp "$shot" "$output/task-recovery-zh.png"
