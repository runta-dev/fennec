#!/bin/sh
set -eu
. scripts/macos-install-identity.sh
app=${FENNEC_ACCEPTANCE_APP:?}
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
codesign --verify --deep --strict "$app"
copy="$output/identity.app"
trap 'rm -rf "$copy"' EXIT
ditto "$app" "$copy"
installed_bundle_identical "$app" "$copy"
printf 'changed\n' > "$copy/Contents/Resources/FEN-834-identity-probe"
if installed_bundle_identical "$app" "$copy"; then
  echo 'Changed resources incorrectly qualify for a no-op installation.' >&2
  exit 1
fi
printf '%s\n' 'Installed bundle identity checks passed; production 24-hour observation is separate.'
