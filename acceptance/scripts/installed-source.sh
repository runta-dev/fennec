#!/bin/sh
set -eu
artifact=${1:?signed artifact directory required}
installed=${FENNEC_ACCEPTANCE_APP:?installed app required}
codesign --verify --deep --strict "$artifact/Fennec.app" >&2
codesign --verify --deep --strict "$installed" >&2
artifact_hash=$(codesign -d --verbose=4 "$artifact/Fennec.app" 2>&1 | sed -n 's/^CDHash=//p')
installed_hash=$(codesign -d --verbose=4 "$installed" 2>&1 | sed -n 's/^CDHash=//p')
[ -n "$artifact_hash" ] && [ "$artifact_hash" = "$installed_hash" ]
cmp "$artifact/Fennec.app/Contents/Resources/control-build-id" "$installed/Contents/Resources/control-build-id" >&2
source_sha=$(cat "$artifact/commit")
[ "${#source_sha}" = 40 ]
case "$source_sha" in *[!0-9a-f]*) exit 1 ;; esac
printf '%s\n' "$source_sha"
