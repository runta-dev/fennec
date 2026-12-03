#!/bin/sh
cache_root="$HOME/.cache/fennec-ci"
cache_probe=$(mktemp "$cache_root/.access-XXXXXXXX" 2>/dev/null) || cache_probe=
if [ -n "$cache_probe" ]; then
  rm -f "$cache_probe"
else
  cache_root="$HOME/.cache/fennec-ci-internal"
  export FENNEC_DEV_SLOTS=1
  mkdir -p "$cache_root"
  printf '%s\n' 'External CI cache is unavailable to this process; using internal storage with one slot.' >&2
fi
