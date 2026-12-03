#!/bin/bash
# FEN-792: cloud computer preparation downloads the version-pinned Linux
# terminal service from runfennec.com and verifies it against the bundled
# binary's SHA-256, uploading from the Mac only as a fallback. The local part
# checks the installed bundle; the download itself needs a real cloud computer.
set -eu
app=${FENNEC_ACCEPTANCE_APP:?}
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
fen="$app/Contents/MacOS/fen"
if [ "$(uname -s)" != Darwin ] || [ ! -x "$fen" ]; then
  echo 'The installed macOS batch app is required.' >&2
  exit 75
fi
mkdir -p "$output"
for arch in amd64 arm64; do
  artifact="$app/Contents/Resources/fennec-terminal-linux-$arch"
  if [ "$(head -c 4 "$artifact" | od -An -tx1 | tr -d ' \n')" != 7f454c46 ]; then
    echo "Bundled terminal service is missing or not ELF: $artifact" >&2
    exit 1
  fi
  shasum -a 256 "$artifact" >> "$output/bundled-sha256.txt"
done
grep -a -q -F "https://runfennec.com/download/fennec/v%s/fennec-terminal-linux-%s.gz" "$fen"
grep -a -q -F "terminal service download verified: source=runfennec.com" "$fen"
grep -a -q -F "terminal service download unavailable; falling back to upload" "$fen"
version=$("$fen" --version)
printf '%s\n' "$version" > "$output/version.txt"

log=${FENNEC_ACCEPTANCE_CLOUD_LOG:-}
if [ -z "$log" ] || [ ! -f "$log" ]; then
  echo 'Real cloud computer preparation log required (FENNEC_ACCEPTANCE_CLOUD_LOG); bundle checks passed.' >&2
  exit 75
fi
cp "$log" "$output/prepare.log"
grep -q -F "terminal service download verified: source=runfennec.com version=$version " "$log"
grep -q -E 'terminal service install: download, 0 bytes sent' "$log"
echo "Cloud preparation downloaded fennec-terminal $version from runfennec.com; 0 bytes uploaded."
