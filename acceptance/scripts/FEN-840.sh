#!/bin/bash
set -euo pipefail
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
theme=${FENNEC_ACCEPTANCE_THEME:?}
app=${FENNEC_ACCEPTANCE_APP:?}
root=$(cd "$(dirname "$0")/../.." && pwd)
desktop="$app/Contents/MacOS/fennec-desktop"
if [ ! -x "$desktop" ] || [ "$(uname -s)" != Darwin ]; then
  echo 'The installed macOS batch app is required.' >&2
  exit 75
fi
fixture="$root/acceptance/fixtures/FEN-840.json"
mkdir -p "$output"
shot="$output/capture.png"
FENNEC_TEST_MODE=1 FENNEC_DESKTOP_PREVIEW="$fixture" \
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
capture column-width:520
capture side-tab:agenda
capture language:zh-CN
capture "theme:$theme"
capture agenda-open:0
capture side-scroll:0
cp "$shot" "$output/roadmap-okr.png"
index=$(jq -r '.responses["/v1/projects/fennec/agenda"].body' "$fixture" | awk '
  NR == 1 && $0 == "---" { front = 1; next }
  front && $0 == "---" { front = 0; next }
  front || $0 ~ /^[[:space:]]*$/ || $0 == "# Agenda" { next }
  initiatives && $0 ~ /^- \[/ { print blocks; exit }
  $0 == "## 进行中" { initiatives = 1 }
  { blocks++ }
')
if [ -z "$index" ]; then
  echo 'No top-level Initiative found in the real Fennec AGENDA.' >&2
  exit 1
fi
capture "agenda-open:$index"
capture "side-scroll:${FENNEC_ACCEPTANCE_SCROLL:-1050}"
cp "$shot" "$output/roadmap-initiatives.png"
for image in roadmap-okr.png roadmap-initiatives.png; do
  test -s "$output/$image"
done
