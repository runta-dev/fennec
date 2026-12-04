#!/bin/sh
set -eu
repo=$(CDPATH= cd -- "$(dirname -- "$0")/../../../.." && pwd)
exec node "$repo/scripts/browser-keepalive.mjs" --service metronome "$@"
