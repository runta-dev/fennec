#!/bin/bash
# FEN-790: the installed updater must try runfennec.com (R2) first and use the
# GitHub API only as a fallback. A local proxy rejects every request, so nothing
# leaves the VM; the daemon log and proxy log show the order of the attempts.
set -eu
app=${FENNEC_ACCEPTANCE_APP:?}
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
fen="$app/Contents/MacOS/fen"
if [ "$(uname -s)" != Darwin ] || [ ! -x "$fen" ]; then
  echo 'The installed macOS batch app is required.' >&2
  exit 75
fi
if ! python3 -c 'pass' >/dev/null 2>&1; then
  echo 'python3 is required for the local deny-all proxy.' >&2
  exit 75
fi
mkdir -p "$output"
work=$(mktemp -d /tmp/f790.XXXXXX)
home="$work/h"
mkdir -p "$home" "$work/bin"
proxy_pid=""
daemon_pid=""
cleanup() {
  if [ -n "$daemon_pid" ]; then kill "$daemon_pid" 2>/dev/null || true; fi
  if [ -n "$proxy_pid" ]; then kill "$proxy_pid" 2>/dev/null || true; fi
  cp -R "$home/.config/fennec/logs" "$output/daemon-logs" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

cat > "$work/bin/proxy.py" <<'PY'
import socket, sys, threading
log = open(sys.argv[1], 'a', buffering=1)
server = socket.socket()
server.bind(('127.0.0.1', 0))
server.listen(64)
with open(sys.argv[2], 'w') as port_file:
    port_file.write(str(server.getsockname()[1]))
def deny(conn):
    try:
        conn.settimeout(10)
        data = b''
        while b'\r\n\r\n' not in data and len(data) < 65536:
            chunk = conn.recv(4096)
            if not chunk:
                break
            data += chunk
        log.write(data.split(b'\r\n', 1)[0].decode('ascii', 'replace') + '\n')
        conn.sendall(b'HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n')
    except OSError:
        pass
    finally:
        conn.close()
while True:
    conn, _ = server.accept()
    threading.Thread(target=deny, args=(conn,), daemon=True).start()
PY
proxy_log="$output/proxy.log"
: > "$proxy_log"
python3 -I "$work/bin/proxy.py" "$proxy_log" "$work/port" &
proxy_pid=$!
for attempt in $(seq 1 50); do
  [ -s "$work/port" ] && break
  sleep 0.1
done
if [ ! -s "$work/port" ]; then
  echo 'The local proxy did not start.' >&2
  exit 75
fi
proxy="http://127.0.0.1:$(cat "$work/port")"

# Isolated daemon: private HOME, file credentials (no Keychain, no account),
# no custom feed, and all HTTP(S) forced through the deny-all proxy.
env -u FENNEC_UPDATE_FEED -u FENNEC_UPDATE_CURRENT_VERSION -u NO_PROXY -u no_proxy \
  HOME="$home" FENNEC_TEST_MODE=1 FENNEC_CREDENTIALS_FILE="$home/credentials" \
  HTTPS_PROXY="$proxy" https_proxy="$proxy" HTTP_PROXY="$proxy" http_proxy="$proxy" \
  "$fen" control-daemon > "$output/daemon.out" 2>&1 &
daemon_pid=$!

line=""
for attempt in $(seq 1 90); do
  line=$(cat "$home"/.config/fennec/logs/*.log 2>/dev/null | grep -m 1 'update check: ' || true)
  [ -n "$line" ] && break
  if ! kill -0 "$daemon_pid" 2>/dev/null; then
    echo 'The installed control daemon exited; see daemon.out.' >&2
    exit 1
  fi
  sleep 1
done
printf '%s\n' "$line" > "$output/update-check.log"
if [ -z "$line" ]; then
  echo 'The isolated daemon ran no update check in 90 seconds (VM reports offline?).' >&2
  exit 75
fi
case "$line" in
  *'update check: R2 update feed: '*'https://runfennec.com/download/fennec/latest.json'*'; fallback update feed: '*'https://api.github.com/repos/runta-dev/fennec/releases/latest'*) ;;
  *)
    echo "Update check did not try R2 first with GitHub as fallback: $line" >&2
    exit 1
    ;;
esac
grep -q '^CONNECT runfennec.com:443 ' "$proxy_log"
grep -q '^CONNECT api.github.com:443 ' "$proxy_log"
echo 'R2 feed tried first; GitHub used only after R2 failed.'
