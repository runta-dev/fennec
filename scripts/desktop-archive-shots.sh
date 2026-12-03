#!/bin/bash
set -euo pipefail
binary="$1"
output="$2"
fixture="$3"
layout="${4:-footer}"
mkdir -p "$output"
label="fennec-archive-shots-$$"
trap 'launchctl remove "$label" >/dev/null 2>&1 || true' EXIT
for theme in dark light; do
  for language in en-US zh-CN; do
    shot="$output/frame.png"
    rm -f "$shot" "$shot.request"
    launchctl submit -l "$label" -o "$output/$theme-$language.log" -e "$output/$theme-$language.err" -- /usr/bin/env FENNEC_TEST_MODE=1 FENNEC_DESKTOP_PREVIEW="$fixture" FENNEC_PREVIEW_THEME="$theme" FENNEC_LANGUAGE="$language" FENNEC_PREVIEW_SIZE=900x600 FENNEC_DESKTOP_SHOT_BACKGROUND=1 FENNEC_DESKTOP_SHOT="$shot" "$binary"
    for state in default hover expanded expanded-hover pressed; do
      rm -f "$shot"
      case "$state" in
        default) request=main:fennec ;;
        hover)
          if [ "$layout" = row ]; then request=hover:260,524; else request=hover:254,572; fi ;;
        expanded)
          if [ "$layout" = row ]; then request=click:260,524; else request=click:254,572; fi ;;
        expanded-hover)
          if [ "$layout" = row ]; then request=hover:260,462; else request=hover:254,572; fi ;;
        pressed)
          if [ "$layout" = row ]; then request=press:260,462; else request=press:254,572; fi ;;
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
