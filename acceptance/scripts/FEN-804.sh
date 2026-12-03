#!/bin/bash
# FEN-804: the Dock icon follows the Fennec theme.
# Asserts that the installed bundle ships the static dark-capable icon and that
# the installed binary embeds both runtime Dock icons. The live Dock tile is only
# captured: an external process cannot read applicationIconImage, so the Dock
# screenshots are left for human review.
set -eu
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
theme=${FENNEC_ACCEPTANCE_THEME:?}
app=${FENNEC_ACCEPTANCE_APP:?}
root=$(cd "$(dirname "$0")/../.." && pwd)
desktop="$app/Contents/MacOS/fennec-desktop"
resources="$app/Contents/Resources"
if [ ! -x "$desktop" ] || [ "$(uname -s)" != Darwin ]; then
  echo 'The installed macOS batch app is required.' >&2
  exit 75
fi
mkdir -p "$output"

# Static icon: Assets.car from AppIcon.icon (dark appearance) plus the icns fallback.
fail() { echo "$1" >&2; exit 1; }
icon_name=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIconName' "$app/Contents/Info.plist" 2>/dev/null || true)
[ "$icon_name" = AppIcon ] || fail 'Info.plist lacks CFBundleIconName AppIcon.'
[ -s "$resources/AppIcon.icns" ] || fail 'AppIcon.icns fallback is missing.'
[ -s "$resources/Assets.car" ] || fail 'Assets.car is missing.'
[ "$(shasum -a 256 < "$resources/Assets.car")" = "$(shasum -a 256 < "$root/native/macos/Assets.car")" ] ||
  fail 'Installed Assets.car differs from native/macos/Assets.car.'
# Runtime icons: both PNGs set as applicationIconImage are embedded unchanged.
perl -e '
  sub slurp { open my $f, "<:raw", $_[0] or die "$_[0]: $!\n"; local $/; <$f> }
  my $bin = slurp(shift);
  for (@ARGV) { index($bin, slurp($_)) >= 0 or die "$_ is not embedded in fennec-desktop\n" }
' "$desktop" "$root/desktop/assets/dock-icon-dark.png" "$root/desktop/assets/dock-icon-light.png"
echo 'Bundle and binary icon checks passed.' > "$output/checks.txt"

pid=
stop() {
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  pid=
}
trap stop EXIT
# Launch with its own HOME and saved settings, wait for its first frame, then
# capture the whole screen so the Dock tile is included.
dock() {
  home=$(mktemp -d "$output/home-$1.XXXXXX")
  mkdir -p "$home/.config/fennec"
  if [ -n "$2" ]; then printf '%s\n' "$2" > "$home/.config/fennec/settings.json"; fi
  shot="$output/frame-$1.png"
  printf '\n' > "$shot.request"
  env -u FENNEC_DESKTOP_PREVIEW -u FENNEC_PREVIEW_THEME HOME="$home" FENNEC_TEST_MODE=1 \
    FENNEC_DESKTOP_SHOT="$shot" FENNEC_DESKTOP_SHOT_BACKGROUND=1 FENNEC_REDUCE_MOTION=1 \
    FENNEC_HC=/usr/bin/false FENNEC_LOCAL_HC=/usr/bin/false \
    "$desktop" > "$output/desktop-$1.log" 2>&1 &
  pid=$!
  for attempt in $(seq 1 150); do
    kill -0 "$pid" 2>/dev/null || { echo "Desktop exited during the $1 case." >&2; exit 1; }
    if [ ! -e "$shot.request" ] && [ -s "$shot" ]; then break; fi
    sleep 0.2
  done
  if [ ! -s "$shot" ]; then echo "Desktop drew no frame in the $1 case." >&2; exit 75; fi
  sleep 2
  if ! screencapture -x "$output/$3" || [ ! -s "$output/$3" ]; then
    echo 'Screen capture of the Dock is unavailable (screen recording permission).' >&2
    exit 75
  fi
  cp "$shot" "$output/window-$1.png"
  stop
}
dock saved "{\"theme\":\"$theme\",\"theme_set\":true,\"language\":\"system\",\"initialized\":true}" dock.png
dock system '{"theme":"system","theme_set":true,"language":"system","initialized":true}' dock-system.png
dock default '' dock-default.png
mv "$output/window-saved.png" "$output/window.png"
rm -f "$output"/frame-*.png "$output"/window-system.png "$output"/window-default.png
appearance=$(defaults read -g AppleInterfaceStyle 2>/dev/null || echo Light)
echo "System appearance during dock-system.png: $appearance" >> "$output/checks.txt"
echo "FEN-804 captured: dock.png ($theme), dock-system.png ($appearance), dock-default.png (expected dark)."
