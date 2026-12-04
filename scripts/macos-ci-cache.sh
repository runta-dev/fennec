#!/bin/sh
cache_root="$HOME/.cache/fennec-ci"
# The cache may be on an external disk that macOS privacy rules keep from
# the runner. Sometimes that fails at once, sometimes open() just blocks (a
# Desktop step sat here for 3 hours, FEN-828), so the probe gets 10 s.
cache_probe=$(perl -e 'alarm 10; exec @ARGV' mktemp "$cache_root/.access-XXXXXXXX" 2>/dev/null) || cache_probe=
if [ -n "$cache_probe" ]; then
  rm -f "$cache_probe"
else
  cache_root="$HOME/.cache/fennec-ci-internal"
  mkdir -p "$cache_root"
  printf '%s\n' 'External CI cache is unavailable to this process; using internal storage with one slot.' >&2
fi
