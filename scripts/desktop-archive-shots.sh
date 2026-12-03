#!/bin/bash
set -euo pipefail
binary="$1"
output="$2"
fixture="$3"
mkdir -p "$output"
label="fennec-archive-shots-$$"
trap 'launchctl remove "$label" >/dev/null 2>&1 || true' EXIT
for theme in dark light; do
  for language in en-US zh-CN; do
    shot="$output/frame.png"
    rm -f "$shot" "$shot.request"
    launchctl submit -l "$label" -o "$output/$theme-$language.log" -e "$output/$theme-$language.err" -- /usr/bin/env FENNEC_TEST_MODE=1 FENNEC_DESKTOP_PREVIEW="$fixture" FENNEC_PREVIEW_THEME="$theme" FENNEC_LANGUAGE="$language" FENNEC_PREVIEW_SIZE=1200x760 FENNEC_DESKTOP_SHOT_BACKGROUND=1 FENNEC_DESKTOP_SHOT="$shot" "$binary"
    for state in default hover expanded expanded-hover; do
      rm -f "$shot"
      case "$state" in
        default) request=main:fennec ;;
        hover) request=hover:260,684 ;;
        expanded) request=click:260,684 ;;
        expanded-hover) request=hover:260,622 ;;
      esac
      printf '%s\n' "$request" > "$shot.request"
      for attempt in $(seq 1 60); do
        [ -s "$shot" ] && break
        sleep 1
      done
      test -s "$shot"
      cp "$shot" "$output/$theme-$language-$state.png"
    done
    launchctl remove "$label"
  done
done
rm -f "$output/frame.png"
