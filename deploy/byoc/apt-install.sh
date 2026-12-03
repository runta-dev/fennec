#!/bin/sh
# apt-get install with retries. Debian's mirrors sometimes serve a package
# mid-sync ("File has unexpected size ... Mirror sync in progress?"), and apt
# fails the whole install on one bad file; refreshing the lists and fetching
# again a little later gets a consistent copy.
set -eu
attempt=1
until apt-get update && apt-get install -y --no-install-recommends "$@"; do
  if [ "$attempt" -ge 3 ]; then
    exit 1
  fi
  echo "apt-get install failed (attempt $attempt); retrying in $((attempt * 20))s" >&2
  sleep $((attempt * 20))
  attempt=$((attempt + 1))
done
