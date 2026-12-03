#!/bin/bash
# FEN-793: Desktop defaults to dark; saved Appearance choices are kept.
# Each case launches the installed Desktop (not preview mode, which ignores
# saved preferences) in a background window with its own temporary HOME and no
# daemon, then asserts the mean luminance of its own rendered frames.
set -eu
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
theme=${FENNEC_ACCEPTANCE_THEME:?}
app=${FENNEC_ACCEPTANCE_APP:?}
desktop="$app/Contents/MacOS/fennec-desktop"
if [ ! -x "$desktop" ] || [ "$(uname -s)" != Darwin ] || ! command -v sips > /dev/null; then
  echo 'The installed macOS batch app and sips are required.' >&2
  exit 75
fi
mkdir -p "$output"
pid=
stop() {
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  pid=
}
trap stop EXIT
launch() {
  home=$(mktemp -d "$output/home-$1.XXXXXX")
  mkdir -p "$home/.config/fennec"
  if [ -n "$2" ]; then printf '%s\n' "$2" > "$home/.config/fennec/settings.json"; fi
  shot="$output/frame-$1.png"
  env -u FENNEC_DESKTOP_PREVIEW -u FENNEC_PREVIEW_THEME HOME="$home" FENNEC_TEST_MODE=1 \
    FENNEC_DESKTOP_SHOT="$shot" FENNEC_DESKTOP_SHOT_BACKGROUND=1 FENNEC_REDUCE_MOTION=1 \
    FENNEC_HC=/usr/bin/false FENNEC_LOCAL_HC=/usr/bin/false \
    "$desktop" > "$output/desktop-$1.log" 2>&1 &
  pid=$!
}
capture() {
  rm -f "$shot"
  printf '%s\n' "$1" > "$shot.request"
  for attempt in $(seq 1 150); do
    kill -0 "$pid" 2>/dev/null || { echo "Desktop exited before capturing $2." >&2; exit 1; }
    if [ ! -e "$shot.request" ] && [ -s "$shot" ]; then cp "$shot" "$output/$2"; return 0; fi
    sleep 0.2
  done
  echo "Desktop did not answer the capture of $2." >&2
  exit 75
}
# Mean BT.709 luma (0-255) of a PNG, read through an uncompressed BMP.
luma() {
  sips -s format bmp "$1" --out "$1.bmp" > /dev/null
  perl -e '
    open F, "<:raw", $ARGV[0] or die; local $/; $d = <F>;
    ($off) = unpack "V", substr($d, 10, 4); ($w, $h) = unpack "l<l<", substr($d, 18, 8);
    ($bpp) = unpack "v", substr($d, 28, 2); ($comp) = unpack "V", substr($d, 30, 4);
    @m = $comp == 3 ? unpack("V3", substr($d, 54, 12)) : (0xff0000, 0xff00, 0xff);
    sub sh { my $m = shift; my $s = 0; $s++ until !$m or ($m >> $s) & 1; $s }
    @s = map { sh($_) } @m; $b = $bpp / 8; $row = int(($w * $bpp + 31) / 32) * 4; $h = abs $h;
    for ($y = 0; $y < $h; $y += 5) { for ($x = 0; $x < $w; $x += 5) {
      $p = $off + $y * $row + $x * $b;
      if ($b == 3) { ($B, $G, $R) = unpack "C3", substr($d, $p, 3) }
      else { $v = unpack "V", substr($d, $p, 4); ($R, $G, $B) = map { ($v & $m[$_]) >> $s[$_] } 0 .. 2 }
      $sum += 0.2126 * $R + 0.7152 * $G + 0.0722 * $B; $n++ } }
    die "no pixels\n" unless $n; printf "%d\n", $sum / $n;' "$1.bmp"
}
expect() {
  value=$(luma "$output/$2")
  echo "$2 $1 luma=$value" >> "$output/luma.txt"
  if [ "$1" = dark ] && [ "$value" -ge 110 ]; then echo "$2 is not dark (luma $value)." >&2; exit 1; fi
  if [ "$1" = light ] && [ "$value" -le 150 ]; then echo "$2 is not light (luma $value)." >&2; exit 1; fi
  return 0
}
: > "$output/luma.txt"

# 1. A brand-new configuration: no settings file at all.
launch fresh ''
capture '' fresh.png
capture app-settings fresh-settings.png
stop
expect dark fresh.png
expect dark fresh-settings.png

# 2. The defaults a new daemon writes: the menu bar's system theme, not yet chosen.
launch initialized '{"theme":"system","theme_set":false,"language":"system","initialized":false}'
capture app-settings initialized.png
stop
expect dark initialized.png

# 3. An explicit saved choice for this run's theme wins over the dark default.
launch saved "{\"theme\":\"$theme\",\"theme_set\":true,\"language\":\"system\",\"initialized\":true}"
capture app-settings saved.png
stop
expect "$theme" saved.png

# 4. A settings file from before FEN-793 (no theme_set) keeps its saved light theme.
launch legacy '{"theme":"light","language":"en-US","initialized":true}'
capture app-settings legacy-light.png
stop
expect light legacy-light.png

rm -f "$output"/frame-*.png "$output"/*.bmp
echo "FEN-793 passed: new and initialized configs are dark; saved $theme and legacy light are kept."
