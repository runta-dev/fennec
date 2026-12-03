#!/bin/sh
# FEN-789: the shared main batch package is a complete, correctly signed app
# whose control build ID matches its own fen binary, and whose CLI runs.
set -eu
app=${FENNEC_ACCEPTANCE_APP:?}
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
if [ "$(uname -s)" != Darwin ] || [ ! -d "$app" ]; then
  echo 'The installed macOS batch app is required.' >&2
  exit 75
fi
codesign --verify --deep --strict "$app"
codesign -dvv "$app" 2>&1 | grep -q '^Authority=Fennec Local Development$'
for executable in Fennec fen fennec-credentials fennec-clipboard fennec-desktop; do
  [ -x "$app/Contents/MacOS/$executable" ] || { echo "missing $executable" >&2; exit 1; }
  codesign --verify --strict "$app/Contents/MacOS/$executable"
done
expected=$(shasum -a 256 "$app/Contents/MacOS/fen" | cut -d ' ' -f 1)
[ "$(cat "$app/Contents/Resources/control-build-id")" = "$expected" ]
FENNEC_TEST_MODE=1 HOME="$output/home" "$app/Contents/MacOS/fen" version > "$output/version.txt"
test -s "$output/version.txt"
