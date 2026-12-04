#!/bin/bash
ios_validation_root="${FENNEC_IOS_VALIDATION_ROOT:-$HOME/Library/Developer/FennecValidation}"
mkdir -p "$ios_validation_root"
ios_validation_root=$(cd "$ios_validation_root" && pwd -P)
ios_validation_disk=$(df -P "$ios_validation_root" | awk 'END {print $1}')
if [ "$(diskutil info -plist "$ios_validation_disk" | plutil -extract Internal raw -)" != true ]; then
  echo "iOS validation requires an internal disk: $ios_validation_root" >&2
  return 1
fi
ios_validation_probe=$(mktemp "$ios_validation_root/.access.XXXXXXXX")
rm "$ios_validation_probe"
