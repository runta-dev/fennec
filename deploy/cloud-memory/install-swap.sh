#!/usr/bin/env bash
set -euo pipefail

test "$(id -u)" = 0
test "$(uname -s)" = Linux
test -d /run/systemd/system
exec 9>/run/fennec-swap-install.lock
flock -n 9

if [ "$(wc -l < /proc/swaps)" -gt 1 ]; then
  echo 'Swap is already active; existing configuration retained.'
  exit 0
fi

directory=/var/lib/fennec
swapfile=$directory/swapfile
install -d -m 0700 "$directory"
test ! -L "$swapfile"
if [ ! -e "$swapfile" ]; then
  available=$(df -B1 --output=avail "$directory" | tail -n 1)
  if [ "$available" -lt 8589934592 ]; then
    echo 'At least 8 GiB free disk is required to reserve 4 GiB of swap.' >&2
    exit 1
  fi
  temporary=$(mktemp "$directory/swapfile.XXXXXX")
  trap 'rm -f "$temporary"' EXIT
  chmod 0600 "$temporary"
  fallocate -l 4G "$temporary"
  mkswap "$temporary"
  mv "$temporary" "$swapfile"
  trap - EXIT
else
  test "$(blkid -p -s TYPE -o value "$swapfile")" = swap
  chmod 0600 "$swapfile"
fi

cat > /etc/systemd/system/var-lib-fennec-swapfile.swap <<'UNIT'
[Unit]
Description=Fennec cloud memory burst buffer

[Swap]
What=/var/lib/fennec/swapfile

[Install]
WantedBy=swap.target
UNIT
systemctl daemon-reload
systemctl enable --now var-lib-fennec-swapfile.swap
swapon --show --bytes
