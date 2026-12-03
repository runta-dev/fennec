#!/usr/bin/env bash
set -euo pipefail

if [[ $(id -u) != 0 ]]; then
  exec sudo bash "$0" "$@"
fi

. /etc/os-release
case "$ID" in
  debian|ubuntu) ;;
  *) echo 'This installer requires Debian or Ubuntu.' >&2; exit 1 ;;
esac

export DEBIAN_FRONTEND=noninteractive

# Debian's mirrors sometimes serve a package mid-sync ("File has unexpected
# size ... Mirror sync in progress?"), and apt fails the whole install on one
# bad file; refreshing the lists and fetching again a little later gets a
# consistent copy.
apt_install() {
  local attempt=1
  until apt-get update && apt-get install -y --no-install-recommends "$@"; do
    if (( attempt >= 3 )); then
      return 1
    fi
    echo "apt-get install failed (attempt $attempt); retrying in $((attempt * 20))s" >&2
    sleep $((attempt * 20))
    attempt=$((attempt + 1))
  done
}

apt_install \
  ca-certificates curl libnss3-tools tigervnc-standalone-server xauth dbus-x11 \
  fonts-liberation fonts-noto-cjk openbox

if [[ "$ID" == debian ]]; then
  apt_install chromium chromium-sandbox
elif ! command -v google-chrome-stable >/dev/null; then
  if [[ $(dpkg --print-architecture) != amd64 ]]; then
    echo 'Ubuntu requires an installed Chromium-compatible browser on this architecture.' >&2
    exit 1
  fi
  install -d -m 0755 /etc/apt/keyrings
  curl --fail --silent --show-error --location \
    https://dl.google.com/linux/linux_signing_key.pub \
    -o /etc/apt/keyrings/fennec-google-chrome.asc
  chmod 0644 /etc/apt/keyrings/fennec-google-chrome.asc
  printf '%s\n' 'deb [arch=amd64 signed-by=/etc/apt/keyrings/fennec-google-chrome.asc] https://dl.google.com/linux/chrome/deb/ stable main' \
    > /etc/apt/sources.list.d/fennec-google-chrome.list
  apt_install google-chrome-stable
fi

if ! id fennec-browser >/dev/null 2>&1; then
  useradd --system --create-home --home-dir /var/lib/fennec-browser --shell /usr/sbin/nologin fennec-browser
fi
command -v Xtigervnc >/dev/null
command -v xauth >/dev/null
command -v openbox >/dev/null
echo 'Cloud browser dependencies installed.'
