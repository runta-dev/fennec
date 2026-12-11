#!/bin/sh
# Wait on the Mac for a dev-install-mac.sh log to finish and print its result.
#
#   scripts/dev-install-wait.sh <log> [timeout-seconds, default 1500]
#
# Prints the log's last line and exits 0 once it is INSTALL_OK, SKIP, DEFERRED, FAILED or
# BUILD_ONLY_OK; exits 3 with the last line on timeout. The check runs here, on
# the Mac, so a cloud agent waits with one ssh call instead of polling `tail`
# every 20-30 s: each ssh command goes through the Fennec daemon's relay, and
# agents' polling was most of the idle daemon's CPU (FEN-468). The app restart
# at install drops the relay and this ssh call with it; call again, and it
# answers at once from the finished log:
#
#   until r=$(timeout 1800 ssh <mac> 'cd ~/repos/runta-dev/fennec && scripts/dev-install-wait.sh /tmp/fennec-dev-install-FEN-<n>.log') &&
#     printf '%s\n' "$r" | grep -qE '^(INSTALL_OK|SKIP|FAILED|BUILD_ONLY_OK)'; do sleep 20; done; echo "$r"
set -eu
log=${1:?usage: dev-install-wait.sh <log> [timeout-seconds]}
deadline=$(( $(date +%s) + ${2:-1500} ))
last() { tail -n 1 "$log" 2>/dev/null || true; }
while :; do
  line=$(last)
  case "$line" in
    INSTALL_OK*|SKIP*|DEFERRED*|FAILED*|BUILD_ONLY_OK*) printf '%s\n' "$line"; exit 0 ;;
  esac
  # Yield during pre-restart idle wait or planned daemon restart so the
  # installer and retiring daemon do not wait on the installer's own waiter
  # (FEN-863, FEN-1107).
  if [ -f "$HOME/.config/fennec/ipc/control.sock.restarting" ] ||
    [ -f "${FENNEC_DEV_STATE_DIR:-$HOME/.cache/fennec-dev-install}/install-waiting-idle" ]; then
    exit 75
  fi
  # The install script is gone and the log stopped growing: it ended
  # without a result line (an older script, or it was killed).
  if ! pgrep -f "dev-install-mac.sh" >/dev/null 2>&1 &&
    [ -f "$log" ] && [ $(( $(date +%s) - $(stat -c %Y "$log" 2>/dev/null || stat -f %m "$log") )) -gt 15 ]; then
    printf 'FAILED: the install script ended without a result; last line: %s\n' "$line"
    exit 0
  fi
  if [ "$(date +%s)" -ge "$deadline" ]; then
    printf '%s\n' "$line"
    exit 3
  fi
  sleep 2
done
