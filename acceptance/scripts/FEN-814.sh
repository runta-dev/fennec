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
shot="$output/desktop-roadmap.png"
FENNEC_TEST_MODE=1 FENNEC_DESKTOP_PREVIEW="$root/acceptance/fixtures/FEN-814.json" \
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
capture column-width:460
capture side-tab:agenda
sleep 2
if [ "$theme" = dark ]; then capture language:zh-CN; else capture language:en-US; fi
capture "theme:$theme"
if [ -z "${FENNEC_ACCEPTANCE_IOS_XCTESTRUN:-}" ] || [ -z "${FENNEC_ACCEPTANCE_IOS_DEVICE:-}" ]; then
  echo 'Provide the same-batch prebuilt iOS xctestrun and isolated simulator UDID; no per-thread build is performed.' >&2
  exit 75
fi
case "$theme" in
  light) scenario=testEnglishRoadmapSectionsAndOrder ;;
  dark) scenario=testChineseRoadmapSectionsAndOrder ;;
  *) exit 1 ;;
esac
xcodebuild test-without-building -xctestrun "$FENNEC_ACCEPTANCE_IOS_XCTESTRUN" \
  -destination "platform=iOS Simulator,id=$FENNEC_ACCEPTANCE_IOS_DEVICE" \
  -parallel-testing-enabled NO \
  -only-testing:"FennecUITests/RoadmapUITests/$scenario" \
  -resultBundlePath "$output/ios.xcresult" > "$output/ios.log" 2>&1
xcrun xcresulttool export attachments --path "$output/ios.xcresult" --output-path "$output/ios-attachments"
python3 - "$output" "$theme" <<'PY'
import json, pathlib, shutil, sys
output = pathlib.Path(sys.argv[1])
attachments = output / 'ios-attachments'
manifest = json.loads((attachments / 'manifest.json').read_text())
matches = []
def visit(value):
    if isinstance(value, dict):
        if value.get('suggestedHumanReadableName', '').startswith('ios-roadmap-' + sys.argv[2]):
            matches.append(value['exportedFileName'])
        for child in value.values():
            visit(child)
    elif isinstance(value, list):
        for child in value:
            visit(child)
visit(manifest)
if len(matches) != 1:
    raise SystemExit('Expected exactly one named native iOS Roadmap screenshot')
shutil.copyfile(attachments / matches[0], output / 'ios-roadmap.png')
PY
