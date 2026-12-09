#!/usr/bin/env bash
# Manage up to 3 concurrent macOS real-machine test slots on Jarvis:
#   vm1    - ephemeral Tart macOS VM cloned from fennec-base (CoW)
#   vm2    - ephemeral Tart macOS VM cloned from fennec-base (CoW)
#   jarvis - Jarvis host fennecqa Screen Sharing session
set -euo pipefail

export PATH="/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
umask 077

BASE_VM="${FENNEC_TART_BASE_VM:-fennec-base}"
STATE_DIR="$HOME/.local/state/fennec-test-slots"
SSH_KEY="$HOME/.ssh/fennec_tart_ed25519"
VNC_HELPER="$HOME/.local/bin/fennec-vm-vnc"
VM_USER="admin"
PERSISTENT_VM="fennec-patrol"
PERSISTENT_LOCK="$STATE_DIR/patrol.lock"
SSH_OPTS=(-i "$SSH_KEY" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=5 -o BatchMode=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=4)
# A lease is stale after this long without a heartbeat (FEN-681). Every command
# that uses a slot renews it; long holds without such commands must run
# `heartbeat <slot> --holder <ID>`.
STALE_AFTER="${FENNEC_TEST_SLOT_STALE_AFTER:-7200}"
PRIORITY_DIR="$STATE_DIR/priority"
RECLAIM_LOG="$STATE_DIR/reclaim.log"

mkdir -p "$STATE_DIR"

now_sg() {
  TZ="Asia/Singapore" date "+%Y-%m-%d %H:%M:%S (UTC+8)"
}

lock_dir() {
  echo "$STATE_DIR/$1.lock"
}

meta_file() {
  echo "$STATE_DIR/$1.lock/meta.env"
}

now_epoch() {
  date +%s
}

mtime_epoch() {
  stat -c %Y "$1" 2>/dev/null || stat -f %m "$1" 2>/dev/null || echo 0
}

fmt_dur() {
  local s="$1"
  if [ "$s" -lt 0 ]; then s=0; fi
  if [ "$s" -ge 3600 ]; then
    printf '%dh%02dm' $((s / 3600)) $((s % 3600 / 60))
  else
    printf '%dm' $((s / 60))
  fi
}

# lease_line <slot>: "slot<TAB>holder<TAB>acquired_epoch<TAB>heartbeat_epoch<TAB>acquired_at"
# for a held slot. Leases written before FEN-681 have no ACQUIRED_EPOCH; their
# meta.env mtime is the acquire time. The heartbeat is never older than the acquire.
lease_line() {
  local slot="$1" ld mf
  ld=$(lock_dir "$slot")
  mf="$ld/meta.env"
  [ -d "$ld" ] || return 1
  (
    HOLDER="" ACQUIRED_AT="" ACQUIRED_EPOCH=""
    # shellcheck disable=SC1090
    if [ -f "$mf" ]; then source "$mf"; fi
    acq="${ACQUIRED_EPOCH:-}"
    if [ -z "$acq" ]; then
      if [ -f "$mf" ]; then acq=$(mtime_epoch "$mf"); else acq=$(mtime_epoch "$ld"); fi
    fi
    beat="$acq"
    b=$(cat "$ld/heartbeat" 2>/dev/null || true)
    case "$b" in ''|*[!0-9]*) ;; *) if [ "$b" -gt "$beat" ]; then beat="$b"; fi ;; esac
    printf '%s\t%s\t%s\t%s\t%s\n' "$slot" "${HOLDER:-?}" "$acq" "$beat" "${ACQUIRED_AT:-?}"
  )
}

# stale_reason <slot>: prints why the holder of a held slot is stale, or fails
# when it is live. A slot still booting (no meta.env yet) is never stale.
stale_reason() {
  local slot="$1" line holder acq beat idle
  [ -f "$(meta_file "$slot")" ] || return 1
  line=$(lease_line "$slot") || return 1
  IFS=$'\t' read -r _ holder acq beat _ <<<"$line"
  idle=$(( $(now_epoch) - beat ))
  if [ "$idle" -gt "$STALE_AFTER" ]; then
    echo "no heartbeat for $(fmt_dur "$idle") (limit $(fmt_dur "$STALE_AFTER"))"
    return 0
  fi
  if is_vm_slot "$slot"; then
    local pid
    pid=$(sed -n 's/^TART_PID=//p' "$(meta_file "$slot")")
    if [ -n "$pid" ] && ! kill -0 "$pid" 2>/dev/null; then
      echo "its VM process $pid exited"
      return 0
    fi
  fi
  return 1
}

touch_heartbeat() {
  local ld
  ld=$(lock_dir "$1")
  if [ -d "$ld" ]; then now_epoch > "$ld/heartbeat" 2>/dev/null || true; fi
}

# drop_lease <slot>: stop the slot's VM (keeping fennec-patrol's disk) and free it.
drop_lease() {
  local slot="$1" ld
  ld=$(lock_dir "$slot")
  local TART_PID="" VM_NAME="" meta=""
  if [ -f "$(meta_file "$slot")" ]; then
    meta=$(cat "$(meta_file "$slot")")
    # shellcheck disable=SC1090
    source "$(meta_file "$slot")"
  fi
  # Without meta.env a lease is "still booting" to stale_reason, so a
  # concurrent acquire does not mistake this release for a dead VM.
  rm -f "$(meta_file "$slot")"
  if is_vm_slot "$slot"; then
    if ! cleanup_vm "${VM_NAME:-$(vm_name_for_slot "$slot")}" "$TART_PID"; then
      if [ -n "$meta" ]; then printf '%s\n' "$meta" > "$(meta_file "$slot")"; fi
      return 1
    fi
    if [ "$VM_NAME" = "$PERSISTENT_VM" ]; then rm -rf "$PERSISTENT_LOCK"; fi
  fi
  rm -rf "$ld"
}

# reclaim_slot <slot> stale|ended [holder acquired_epoch reason]
#   stale: take back the slot when stale_reason still holds.
#   ended: take back the lease <holder>/<acquired_epoch> because its thread's
#          session is no longer running (decided by the cloud sweeper, which
#          can read the board). A changed lease is left alone.
# Every reclaim is appended to reclaim.log with the holder and how long it held.
reclaim_slot() {
  local slot="$1" kind="$2" want_holder="${3:-}" want_acq="${4:-}" reason="${5:-}"
  local guard="$STATE_DIR/$slot.reclaiming"
  if [ -d "$guard" ] && [ $(( $(now_epoch) - $(mtime_epoch "$guard") )) -gt 600 ]; then rmdir "$guard" 2>/dev/null || true; fi
  mkdir "$guard" 2>/dev/null || return 1
  local line holder acq beat acquired_at rc=1
  if line=$(lease_line "$slot"); then
    IFS=$'\t' read -r _ holder acq beat acquired_at <<<"$line"
    if [ "$kind" = stale ]; then
      reason=$(stale_reason "$slot") || reason=""
    elif [ "$holder" != "$want_holder" ] || [ "$acq" != "$want_acq" ]; then
      reason=""
    fi
    if [ -n "$reason" ]; then
      local now msg
      now=$(now_epoch)
      msg="$(now_sg) reclaimed $slot from $holder: $reason; held $(fmt_dur $((now - acq))) since $acquired_at, last heartbeat $(fmt_dur $((now - beat))) ago"
      printf '%s\n' "$msg" >> "$RECLAIM_LOG"
      echo "$msg" >&2
      if drop_lease "$slot"; then rc=0; fi
    fi
  fi
  rmdir "$guard" 2>/dev/null || true
  return "$rc"
}

# priority_blocks <slot>: true while a live --priority acquire (the nightly
# perf-guard) is waiting for <slot>, so no ordinary acquire may take it.
priority_blocks() {
  local f
  for f in "$PRIORITY_DIR"/*.env; do
    [ -f "$f" ] || continue
    local PRIO_PID="" PRIO_SLOTS=""
    # shellcheck disable=SC1090
    source "$f"
    if [ -z "$PRIO_PID" ] || ! ps -p "$PRIO_PID" >/dev/null 2>&1; then
      rm -f "$f"
      continue
    fi
    case " $PRIO_SLOTS " in *" $1 "*) return 0 ;; esac
  done
  return 1
}

is_vm_slot() {
  [ "$1" = "vm1" ] || [ "$1" = "vm2" ]
}

vm_name_for_slot() {
  echo "fennec-$1"
}

usage() {
  cat <<'EOF'
Usage: fennec-test-slot <command> [options]

Commands:
  status
      Show all 3 slots (vm1, vm2, jarvis), holders, VM IPs/VNC, and disk free space.

  acquire --holder <ID> [--slot any|vm|vm1|vm2|jarvis] [--timeout <sec>] [--persistent] [--priority]
      Atomically acquire a free slot. For vm1/vm2, clones fennec-base (APFS CoW),
      boots headless with --vnc-experimental, waits for IP + SSH + VNC, and prints
      KEY=VALUE metadata. Default --slot is "any" (tries vm1, vm2, jarvis).
      --persistent leases fennec-patrol through a VM slot. Its disk and keychain
      survive release. Never reset, clone, or sign out of this inspection VM.
      --priority (nightly perf-guard only): while it waits, no other acquire may
      take its candidate slots, so it gets the next one that frees up.
      Every acquire first reclaims stale holders (see reclaim-stale).

  heartbeat <slot> [--holder <ID>]
      Renew the lease. Every command that uses a slot (ssh, scp-*, copy-app,
      open-app, screenshot, input, info) renews it too. A lease with no
      heartbeat for 2 h (FENNEC_TEST_SLOT_STALE_AFTER) is reclaimed.

  reclaim-stale
      Reclaim every slot whose holder is stale: no heartbeat for 2 h, or its
      VM process exited. Each reclaim is logged to reclaim.log.

  reclaim <slot> --holder <ID> --acquired <epoch> --reason <text>
      Reclaim that exact lease (used by the cloud sweeper when the holder's
      thread no longer has a running session). Logged to reclaim.log.

  holders
      Print "slot holder acquired_epoch heartbeat_epoch acquired_at" (tab-separated).

  release <slot> [--holder <ID>] [--force]
      Release a slot. For vm1/vm2, stops and deletes the ephemeral VM so disk
      space is reclaimed immediately.

  info <slot>
      Print KEY=VALUE metadata for a currently held slot.

  ssh <slot> [command...]
      Run SSH command in a held VM slot (vm1 or vm2).

  copy-app <slot> <local_Fennec.app> [remote_dest]
      Persistent patrol accepts only notarized stable Fennec releases.
      Copy a macOS .app bundle into /Applications/Fennec.app (or remote_dest)
      inside a held VM slot, preserving symlinks and signatures.

  open-app <slot> [app_path]
      Launch an app inside the VM GUI session (default /Applications/Fennec.app).

  screenshot <slot> <local_out.png>
      Capture a 1920x1080 PNG screenshot of a held VM slot directly via Tart VNC.

  click|dclick|rclick|move <slot> <x> <y>
  type <slot> <text...>
  key <slot> <combo>
      Send remote pointer/keyboard input to a held VM slot over Tart VNC.
      Combos: Alt_L is Command (key vm1 Alt_L+k = ⌘K), Meta_L/Option is Option
      (key vm1 Meta_L+Up = ⌥↑), plus Shift, Control, arrows, Return, Tab, Esc,
      BackSpace, Delete, F1-F12, one character or a hex keysym. Page_Up,
      Page_Down, Home and End (which VNC drops) are posted inside the guest
      instead, alone or with those modifiers (key vm1 Shift+End).

  scp-to <slot> <local_path> <remote_path>
      Disabled on persistent patrol; use copy-app for stable release updates.
  scp-from <slot> <remote_path> <local_path>
      Copy files to/from a held VM slot.
EOF
}

cmd_status() {
  printf "%-8s %-8s %-14s %-28s %-10s %-18s %s\n" "SLOT" "STATE" "HOLDER" "ACQUIRED_AT" "HEARTBEAT" "VNC_ADDR" "DETAIL"
  for s in vm1 vm2 jarvis; do
    local ld
    ld=$(lock_dir "$s")
    if [ ! -d "$ld" ]; then
      printf "%-8s %-8s %-14s %-28s %-10s %-18s %s\n" "$s" "free" "-" "-" "-" "-" "-"
      continue
    fi
    local line beat beat_age="?"
    if line=$(lease_line "$s"); then
      IFS=$'\t' read -r _ _ _ beat _ <<<"$line"
      beat_age="$(fmt_dur $(( $(now_epoch) - beat ))) ago"
    fi
    local HOLDER="" ACQUIRED_AT="" TART_PID="" VM_IP="" VNC_ADDR=""
    if [ -f "$(meta_file "$s")" ]; then
      # shellcheck disable=SC1090
      source "$(meta_file "$s")"
    fi
    local state="busy"
    local detail=""
    if [ ! -f "$(meta_file "$s")" ]; then
      state="booting"
      detail="acquire in progress"
    elif is_vm_slot "$s"; then
      detail="ip=${VM_IP:-?} pid=${TART_PID:-?}"
    else
      detail="host fennecqa"
    fi
    local why
    if why=$(stale_reason "$s"); then
      state="stale"
      detail="$detail; reclaimable: $why"
    fi
    printf "%-8s %-8s %-14s %-28s %-10s %-18s %s\n" \
      "$s" "$state" "${HOLDER:-?}" "${ACQUIRED_AT:-?}" "$beat_age" "${VNC_ADDR:-?}" "$detail"
  done
  local f
  for f in "$PRIORITY_DIR"/*.env; do
    [ -f "$f" ] || continue
    local PRIO_PID="" PRIO_SLOTS="" PRIO_HOLDER="" PRIO_SINCE=""
    # shellcheck disable=SC1090
    source "$f"
    if [ -n "$PRIO_PID" ] && ps -p "$PRIO_PID" >/dev/null 2>&1; then
      echo "priority: $PRIO_HOLDER waiting for $PRIO_SLOTS since $PRIO_SINCE; no other acquire may take them"
    fi
  done
  if [ -s "$RECLAIM_LOG" ]; then
    echo ""
    echo "Recent reclaims ($RECLAIM_LOG):"
    tail -n 5 "$RECLAIM_LOG"
  fi
  echo ""
  df -h /System/Volumes/Data | awk 'NR==1 || NR==2'
}

cleanup_vm() {
  local vm_name="$1"
  local pid="${2:-}"
  if [ "$vm_name" = "$PERSISTENT_VM" ]; then
    tart stop --timeout 30 "$vm_name" >/dev/null 2>&1 || return 1
    return 0
  fi
  if tart list -q 2>/dev/null | grep -x "$vm_name" >/dev/null; then
    tart stop --timeout 15 "$vm_name" >/dev/null 2>&1 || true
  fi
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    sleep 2
    kill -9 "$pid" 2>/dev/null || true
  fi
  if tart list -q 2>/dev/null | grep -x "$vm_name" >/dev/null; then
    tart delete "$vm_name" >/dev/null 2>&1 || true
  fi
}

boot_vm_slot() {
  local slot="$1"
  local holder="$2"
  local vm_name
  vm_name=$(vm_name_for_slot "$slot")
  if [ "${persistent:-0}" = 1 ]; then vm_name="$PERSISTENT_VM"; fi
  local log_file="$STATE_DIR/$slot.tart.log"

  if ! tart list -q 2>/dev/null | grep -x "$BASE_VM" >/dev/null; then
    echo "ERROR: base VM '$BASE_VM' does not exist" >&2
    return 1
  fi

  if [ "${persistent:-0}" = 1 ]; then
    if ! tart list -q | grep -x "$vm_name" >/dev/null; then
      TART_NO_AUTO_PRUNE=1 tart clone "$BASE_VM" "$vm_name" >/dev/null || return 1
    fi
  else
    cleanup_vm "$vm_name"
    TART_NO_AUTO_PRUNE=1 tart clone "$BASE_VM" "$vm_name" >/dev/null
    if [ -n "${FENNEC_TEST_VM_CPUS:-}" ] && [ -n "${FENNEC_TEST_VM_MEMORY:-}" ]; then
      tart set "$vm_name" --cpu "$FENNEC_TEST_VM_CPUS" --memory "$FENNEC_TEST_VM_MEMORY" || return 1
    fi
  fi

  : > "$log_file"
  # --no-graphics: without it Tart opens a Screen Sharing window on the VNC URL
  # at every boot, and `tart stop` leaves that window behind, so dead viewer
  # windows pile up on Jarvis's console (FEN-1261). Tart then logs "VNC server
  # is running at vnc://…", which the parser below still matches.
  nohup tart run --vnc-experimental --no-graphics --no-audio "$vm_name" >"$log_file" 2>&1 </dev/null &
  local tart_pid=$!

  local ip="" vnc_url="" vnc_pass="" vnc_port=""
  local deadline=$((SECONDS + 120))
  while [ "$SECONDS" -lt "$deadline" ]; do
    if ! kill -0 "$tart_pid" 2>/dev/null; then
      echo "ERROR: tart exited early for $vm_name (see $log_file)" >&2
      tail -n 20 "$log_file" | sed -E 's#vnc://[^[:space:]]+#<private VNC endpoint>#g' >&2 || true
      cleanup_vm "$vm_name" "$tart_pid"
      return 1
    fi
    if [ -z "$vnc_url" ]; then
      local line
      line=$(grep -Eo 'vnc://:[^@]+@127\.0\.0\.1:[0-9]+' "$log_file" 2>/dev/null | head -n1 || true)
      if [ -n "$line" ]; then
        vnc_url="$line"
        vnc_pass="${line#vnc://:}"
        vnc_pass="${vnc_pass%%@*}"
        vnc_port="${line##*:}"
      fi
    fi
    if [ -z "$ip" ]; then
      ip=$(tart ip --wait 2 "$vm_name" 2>/dev/null || true)
    fi
    if [ -n "$ip" ] && [ -n "$vnc_port" ]; then
      if ssh "${SSH_OPTS[@]}" "$VM_USER@$ip" "true" >/dev/null 2>&1; then
        break
      fi
    fi
    sleep 2
  done

  if [ -z "$ip" ] || [ -z "$vnc_port" ] || ! ssh "${SSH_OPTS[@]}" "$VM_USER@$ip" "true" >/dev/null 2>&1; then
    echo "ERROR: timed out waiting for $vm_name readiness (ip=${ip:-none}, vnc_port=${vnc_port:-none})" >&2
    tail -n 20 "$log_file" | sed -E 's#vnc://[^[:space:]]+#<private VNC endpoint>#g' >&2 || true
    cleanup_vm "$vm_name" "$tart_pid"
    return 1
  fi

  # Mark the guest as an isolated test environment so Fennec never publishes
  # shared routing or claims primary execution on a user's board (FEN-697).
  ssh "${SSH_OPTS[@]}" "$VM_USER@$ip" "mkdir -p ~/.config/fennec && chmod 700 ~/.config/fennec && printf '1\n' > ~/.config/fennec/test-mode && chmod 600 ~/.config/fennec/test-mode" >/dev/null 2>&1 || true
  if [ "$vm_name" = "$PERSISTENT_VM" ]; then
    ssh "${SSH_OPTS[@]}" "$VM_USER@$ip" "sudo mkdir -p '/Library/Application Support/Fennec' && sudo touch '/Library/Application Support/Fennec/patrol-machine'" || return 1
  fi

  local acquired_at
  acquired_at=$(now_sg)
  cat > "$(meta_file "$slot")" <<EOF
SLOT=$slot
HOLDER=$holder
ACQUIRED_AT="$acquired_at"
ACQUIRED_EPOCH=$(now_epoch)
TART_PID=$tart_pid
VM_NAME=$vm_name
VM_IP=$ip
SSH_USER=$VM_USER
SSH_KEY=$SSH_KEY
VNC_ADDR=127.0.0.1:$vnc_port
VNC_PORT=$vnc_port
VNC_PASS=$vnc_pass
VNC_URL=$vnc_url
LOG_FILE=$log_file
EOF
  chmod 600 "$(meta_file "$slot")"
  sed '/^VNC_PASS=/d; /^VNC_URL=/d' "$(meta_file "$slot")"
}

cmd_acquire() {
  local holder=""
  local want="any"
  local timeout=0
  local persistent=0
  local priority=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --holder) holder="${2:-}"; shift 2 ;;
      --slot) want="${2:-}"; shift 2 ;;
      --timeout) timeout="${2:-0}"; shift 2 ;;
      --persistent) persistent=1; shift ;;
      --priority) priority=1; shift ;;
      *) echo "Unknown option: $1" >&2; exit 2 ;;
    esac
  done
  if [ -z "$holder" ]; then
    echo "ERROR: --holder <ID> is required (e.g. --holder FEN-602)" >&2
    exit 2
  fi

  local candidates=()
  case "$want" in
    any) candidates=(vm1 vm2 jarvis) ;;
    vm) candidates=(vm1 vm2) ;;
    vm1|vm2|jarvis) candidates=("$want") ;;
    *) echo "ERROR: invalid --slot '$want' (use any|vm|vm1|vm2|jarvis)" >&2; exit 2 ;;
  esac
  if [ "$persistent" = 1 ]; then
    if [ "$want" = jarvis ]; then echo 'Persistent mode requires a VM slot' >&2; exit 2; fi
    if [ "$want" = any ]; then candidates=(vm1 vm2); fi
    # Wait for the patrol lease like any slot (--timeout), reclaiming stale VM
    # leases meanwhile: reclaiming the patrol VM's slot frees this lock too.
    local pdeadline=$((SECONDS + timeout))
    until mkdir "$PERSISTENT_LOCK" 2>/dev/null; do
      for s in vm1 vm2; do
        if [ -d "$(lock_dir "$s")" ] && stale_reason "$s" >/dev/null; then
          reclaim_slot "$s" stale || true
        fi
      done
      if [ "$SECONDS" -ge "$pdeadline" ]; then
        echo 'The persistent inspection VM is already leased; do not reset it.' >&2
        exit 1
      fi
      sleep 5
    done
    printf '%s\n' "$holder" > "$PERSISTENT_LOCK/holder"
  fi

  # A --priority acquire registers itself while it waits; ordinary acquires
  # then leave its candidate slots alone, so it gets the next one to free up.
  local prio_file=""
  if [ "$priority" = 1 ]; then
    mkdir -p "$PRIORITY_DIR"
    prio_file="$PRIORITY_DIR/$$.env"
    printf 'PRIO_PID=%s\nPRIO_HOLDER=%q\nPRIO_SLOTS="%s"\nPRIO_SINCE="%s"\n' \
      "$$" "$holder" "${candidates[*]}" "$(now_sg)" > "$prio_file"
    # shellcheck disable=SC2064
    trap "rm -f '$prio_file'" EXIT
  fi

  local deadline=$((SECONDS + timeout))
  local claimed=""
  local blocked=0
  while true; do
    blocked=0
    for s in "${candidates[@]}"; do
      if [ -d "$(lock_dir "$s")" ] && stale_reason "$s" >/dev/null; then
        reclaim_slot "$s" stale || true
      fi
      if [ "$priority" != 1 ] && priority_blocks "$s"; then
        blocked=1
        continue
      fi
      if mkdir "$(lock_dir "$s")" 2>/dev/null; then
        claimed="$s"
        break
      fi
    done
    if [ -n "$claimed" ]; then
      break
    fi
    if [ "$SECONDS" -ge "$deadline" ]; then
      if [ "$persistent" = 1 ]; then rm -rf "$PERSISTENT_LOCK"; fi
      if [ "$blocked" = 1 ]; then
        echo "ERROR: no slot available for --slot=$want; a priority request (nightly perf-guard) is waiting for the next free VM" >&2
      else
        echo "ERROR: no free slot available for --slot=$want" >&2
      fi
      cmd_status >&2
      exit 1
    fi
    sleep 2
  done
  if [ -n "$prio_file" ]; then rm -f "$prio_file"; fi

  if is_vm_slot "$claimed"; then
    if ! boot_vm_slot "$claimed" "$holder"; then
      if grep -q 'Failed to get current host key' "$STATE_DIR/$claimed.tart.log" 2>/dev/null; then
        echo 'HINT: Virtualization.framework could not read the host key: no one is logged in to the Jarvis console since its last reboot (locked login keychain). A console login on Jarvis is needed before any VM can boot.' >&2
      fi
      if [ "$persistent" != 1 ]; then
        rm -rf "$(lock_dir "$claimed")"
      elif ! tart list 2>/dev/null | awk -v n="$PERSISTENT_VM" '$2 == n { print $NF }' | grep -qx running; then
        # The patrol VM never came up: free the slot and the persistent lease,
        # or every later patrol waits on a lease nobody holds (FEN-965).
        rm -rf "$(lock_dir "$claimed")" "$PERSISTENT_LOCK"
      fi
      exit 1
    fi
  else
    local acquired_at
    acquired_at=$(now_sg)
    cat > "$(meta_file "$claimed")" <<EOF
SLOT=jarvis
HOLDER=$holder
ACQUIRED_AT="$acquired_at"
ACQUIRED_EPOCH=$(now_epoch)
VNC_ADDR=127.0.0.1:5900
VNC_USER=fennecqa
EOF
    chmod 600 "$(meta_file "$claimed")"
    cat "$(meta_file "$claimed")"
  fi
}

cmd_release() {
  local slot="${1:-}"
  shift || true
  local holder=""
  local force=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --holder) holder="${2:-}"; shift 2 ;;
      --force) force=1; shift ;;
      *) echo "Unknown option: $1" >&2; exit 2 ;;
    esac
  done
  if [ -z "$slot" ]; then
    echo "ERROR: slot required (vm1|vm2|jarvis)" >&2
    exit 2
  fi
  local ld
  ld=$(lock_dir "$slot")
  if [ ! -d "$ld" ]; then
    echo "Slot $slot is already free."
    return 0
  fi
  local HOLDER=""
  if [ -f "$(meta_file "$slot")" ]; then
    HOLDER=$(sed -n 's/^HOLDER=//p' "$(meta_file "$slot")")
  fi
  if [ "$force" -eq 0 ] && [ -n "$holder" ] && [ -n "$HOLDER" ] && [ "$holder" != "$HOLDER" ]; then
    echo "ERROR: slot $slot is held by '$HOLDER', not '$holder' (use --force to override)" >&2
    exit 1
  fi
  drop_lease "$slot" || return 1
  echo "Released slot $slot (was held by ${HOLDER:-unknown})."
}

# heartbeat <slot> [--holder <ID>]: renew the lease. Fails when the slot is no
# longer held by <ID> (for example after a reclaim; see reclaim.log).
cmd_heartbeat() {
  local slot="${1:-}"
  shift || true
  local holder=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --holder) holder="${2:-}"; shift 2 ;;
      *) echo "Unknown option: $1" >&2; exit 2 ;;
    esac
  done
  local mf
  mf=$(meta_file "$slot")
  if [ ! -f "$mf" ]; then
    echo "ERROR: slot $slot is not held (reclaimed? see $RECLAIM_LOG)" >&2
    exit 1
  fi
  local current
  current=$(sed -n 's/^HOLDER=//p' "$mf")
  if [ -n "$holder" ] && [ "$holder" != "$current" ]; then
    echo "ERROR: slot $slot is held by '$current', not '$holder' (reclaimed? see $RECLAIM_LOG)" >&2
    exit 1
  fi
  touch_heartbeat "$slot"
}

# holders: one lease_line per held slot, for the cloud sweeper.
cmd_holders() {
  local s
  for s in vm1 vm2 jarvis; do
    lease_line "$s" || true
  done
}

# reclaim <slot> --holder <ID> --acquired <epoch> --reason <text>: take back a
# lease whose thread's session is no longer running (the cloud sweeper decides).
cmd_reclaim() {
  local slot="${1:-}"
  shift || true
  local holder="" acquired="" reason=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --holder) holder="${2:-}"; shift 2 ;;
      --acquired) acquired="${2:-}"; shift 2 ;;
      --reason) reason="${2:-}"; shift 2 ;;
      *) echo "Unknown option: $1" >&2; exit 2 ;;
    esac
  done
  if [ -z "$slot" ] || [ -z "$holder" ] || [ -z "$acquired" ] || [ -z "$reason" ]; then
    echo "ERROR: reclaim needs <slot> --holder --acquired --reason" >&2
    exit 2
  fi
  if ! reclaim_slot "$slot" ended "$holder" "$acquired" "$reason"; then
    echo "Slot $slot was not reclaimed (lease changed or already free)." >&2
    exit 1
  fi
}

# reclaim-stale: take back every slot whose holder is stale (see stale_reason).
cmd_reclaim_stale() {
  local s
  for s in vm1 vm2 jarvis; do
    if [ -d "$(lock_dir "$s")" ] && stale_reason "$s" >/dev/null; then
      reclaim_slot "$s" stale || true
    fi
  done
}

load_vm_slot() {
  local slot="$1"
  if ! is_vm_slot "$slot"; then
    echo "ERROR: '$slot' is not a VM slot (use vm1 or vm2)" >&2
    exit 2
  fi
  local mf
  mf=$(meta_file "$slot")
  if [ ! -f "$mf" ]; then
    echo "ERROR: slot $slot is not currently held" >&2
    exit 1
  fi
  # shellcheck disable=SC1090
  source "$mf"
  touch_heartbeat "$slot"
  if [ -z "${VM_IP:-}" ]; then
    echo "ERROR: no VM_IP recorded for $slot" >&2
    exit 1
  fi
}

cmd_info() {
  local slot="${1:-}"
  local mf
  mf=$(meta_file "$slot")
  if [ ! -f "$mf" ]; then
    echo "ERROR: slot $slot is free" >&2
    exit 1
  fi
  touch_heartbeat "$slot"
  cat "$mf"
}

cmd_ssh() {
  local slot="${1:-}"
  shift || true
  load_vm_slot "$slot"
  exec ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "$@"
}

cmd_scp_to() {
  local slot="${1:-}" src="${2:-}" dst="${3:-}"
  load_vm_slot "$slot"
  if [ "${VM_NAME:-}" = "$PERSISTENT_VM" ]; then
    patrol_install_error "scp-to cannot verify bundles, archives or executable payloads."
  fi
  exec scp "${SSH_OPTS[@]}" -r "$src" "$VM_USER@$VM_IP:$dst"
}

patrol_install_error() {
  echo "ERROR: fennec-patrol preserves the hourly inspection login; development/batch packages can break its keychain access. $* Use copy-app with a notarized stable release from runfennec.com, or acquire --holder FEN-<request> --slot vm WITHOUT --persistent for disposable vm1/vm2 build acceptance." >&2
  exit 1
}

require_patrol_release() {
  [ "${VM_NAME:-}" = "$PERSISTENT_VM" ] || return 0
  local version
  version=$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' "$1/Contents/Info.plist" 2>/dev/null) || patrol_install_error "Missing release version."
  [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || patrol_install_error "Version '$version' is not stable."
  codesign --verify --deep --strict -R='anchor apple generic and identifier "com.runta.fennec" and certificate leaf[subject.OU] = "4J499G24H7" and certificate leaf[field.1.2.840.113635.100.6.1.13] exists' "$1" >/dev/null 2>&1 || patrol_install_error "Invalid Fennec Developer ID signature."
  spctl --assess --type execute "$1" >/dev/null 2>&1 || patrol_install_error "Release is not accepted by Gatekeeper."
}

cmd_scp_from() {
  local slot="${1:-}" src="${2:-}" dst="${3:-}"
  load_vm_slot "$slot"
  exec scp "${SSH_OPTS[@]}" -r "$VM_USER@$VM_IP:$src" "$dst"
}

cmd_copy_app() {
  local slot="${1:-}" app_path="${2:-}" dest="${3:-/Applications/Fennec.app}"
  load_vm_slot "$slot"
  if [ ! -d "$app_path" ]; then
    echo "ERROR: app bundle not found: $app_path" >&2
    exit 1
  fi
  require_patrol_release "$app_path"
  if [ "${VM_NAME:-}" = "$PERSISTENT_VM" ] && [ "$dest" != /Applications/Fennec.app ]; then
    patrol_install_error "Stable updates must target /Applications/Fennec.app."
  fi
  local parent base
  parent=$(dirname "$app_path")
  base=$(basename "$app_path")
  # FEN-1129: Fennec opens at login, and its running daemon kept the old `fen`
  # busy: tar failed with "Write failed: Input/output error", the trailing
  # `|| true` hid it, and a truncated bundle was reported as installed. Quit
  # the app and its daemon first, and fail when the copy fails.
  ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "osascript -e 'tell application id \"com.runta.fennec\" to quit' >/dev/null 2>&1; launchctl bootout gui/\$(id -u)/com.runta.fennec.daemon >/dev/null 2>&1; sleep 2; pkill -f '$dest/Contents/' >/dev/null 2>&1; sleep 1; true"
  ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "sudo rm -rf '$dest' && sudo mkdir -p '$(dirname "$dest")'"
  if ! tar -C "$parent" -cf - "$base" | ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" \
    "sudo tar -C '$(dirname "$dest")' -xf - && if [ '$(basename "$dest")' != '$base' ]; then sudo mv '$(dirname "$dest")/$base' '$dest'; fi"; then
    echo "ERROR: copying $app_path to $slot:$dest failed; the installed app is incomplete." >&2
    exit 1
  fi
  ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "sudo xattr -dr com.apple.quarantine '$dest' 2>/dev/null; true"
  if [ "${VM_NAME:-}" = "$PERSISTENT_VM" ] && ! ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "codesign --verify --deep --strict '$dest'"; then
    echo "ERROR: $slot:$dest fails signature verification after the copy." >&2
    exit 1
  fi
  echo "Installed $app_path -> $slot:$dest"
}

cmd_open_app() {
  local slot="${1:-}" app="${2:-/Applications/Fennec.app}"
  load_vm_slot "$slot"
  if [ "${VM_NAME:-}" = "$PERSISTENT_VM" ] && [ "$app" != /Applications/Fennec.app ]; then
    patrol_install_error "Only the installed stable app may be launched."
  fi
  ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "mkdir -p ~/.config/fennec && chmod 700 ~/.config/fennec && printf '1\n' > ~/.config/fennec/test-mode && chmod 600 ~/.config/fennec/test-mode; launchctl setenv FENNEC_TEST_MODE 1 2>/dev/null || true; open '$app'"
}

# Tart's VNC server drops Page Up/Down, Home and End (FEN-1090), so `key` posts a
# combo containing one of them inside the guest as a CGEvent at the HID tap
# instead, the same way a real keyboard would deliver it. Modifier names keep
# their VNC meaning: Alt_* is Command, Meta_*/Option is Option.
GUEST_KEY_JS='ObjC.import("CoreGraphics");
function run(argv) {
  const code = Number(argv[0]);
  const MOD = { cmd: [55, 0x100000], opt: [58, 0x80000], shift: [56, 0x20000], ctrl: [59, 0x40000] };
  const mods = argv.slice(1);
  let flags = 0;
  const post = (k, down) => { const e = $.CGEventCreateKeyboardEvent(null, k, down); $.CGEventSetFlags(e, flags); $.CGEventPost($.kCGHIDEventTap, e); delay(0.02); };
  for (const m of mods) { flags |= MOD[m][1]; post(MOD[m][0], true); }
  post(code, true); post(code, false);
  for (const m of mods.slice().reverse()) { flags &= ~MOD[m][1]; post(MOD[m][0], false); }
}'

guest_keycode() {
  case "$1" in
    Page_Up|Prior|PgUp|0xff55|0xFF55) echo 116 ;;
    Page_Down|Next|PgDn|0xff56|0xFF56) echo 121 ;;
    Home|0xff50|0xFF50) echo 115 ;;
    End|0xff57|0xFF57) echo 119 ;;
    *) return 1 ;;
  esac
}

guest_modifier() {
  case "$1" in
    Alt_L|Alt_R|Cmd|Command|Cmd_R) echo cmd ;;
    Meta_L|Meta_R|Option|Option_L|Option_R|Opt) echo opt ;;
    Shift|Shift_L|Shift_R) echo shift ;;
    Control|Control_L|Control_R|Ctrl) echo ctrl ;;
    *) return 1 ;;
  esac
}

# guest_key_args <combo>: prints "<keycode> [cmd|opt|shift|ctrl ...]" when the combo
# has one of the dropped keys; exit 1 when it has none (send it over VNC), 2 on a bad combo.
guest_key_args() {
  local combo="$1" part code="" mods="" m
  local IFS='+'
  for part in $combo; do
    if m=$(guest_keycode "$part"); then
      [ -z "$code" ] || { echo "ERROR: $combo: only one of Page_Up/Page_Down/Home/End per combo" >&2; return 2; }
      code=$m
    fi
  done
  [ -n "$code" ] || return 1
  for part in $combo; do
    guest_keycode "$part" >/dev/null && continue
    m=$(guest_modifier "$part") || { echo "ERROR: $combo: $part cannot be combined with Page_Up/Page_Down/Home/End (only Alt_L, Meta_L/Option, Shift, Control)" >&2; return 2; }
    mods="$mods $m"
  done
  echo "$code$mods"
}

cmd_vnc() {
  local action="$1"
  local slot="${2:-}"
  shift 2 || true
  load_vm_slot "$slot"
  if [ "$action" = key ] && [ -n "${1:-}" ]; then
    local guest_args rc=0
    guest_args=$(guest_key_args "$1") || rc=$?
    [ "$rc" -le 1 ] || exit "$rc"
    if [ "$rc" -eq 0 ]; then
      exec ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "osascript -l JavaScript - $guest_args" <<<"$GUEST_KEY_JS"
    fi
  fi
  if [ -z "${VNC_PORT:-}" ] || [ -z "${VNC_PASS:-}" ]; then
    echo "ERROR: no VNC_PORT/VNC_PASS recorded for $slot" >&2
    exit 1
  fi
  exec "$VNC_HELPER" "$action" 127.0.0.1 "$VNC_PORT" "$VNC_PASS" "$@"
}

case "${1:-}" in
  status) shift; cmd_status "$@" ;;
  acquire) shift; cmd_acquire "$@" ;;
  release) shift; cmd_release "$@" ;;
  heartbeat) shift; cmd_heartbeat "$@" ;;
  holders) shift; cmd_holders "$@" ;;
  reclaim) shift; cmd_reclaim "$@" ;;
  reclaim-stale) shift; cmd_reclaim_stale "$@" ;;
  info) shift; cmd_info "$@" ;;
  ssh) shift; cmd_ssh "$@" ;;
  scp-to) shift; cmd_scp_to "$@" ;;
  scp-from) shift; cmd_scp_from "$@" ;;
  copy-app) shift; cmd_copy_app "$@" ;;
  open-app) shift; cmd_open_app "$@" ;;
  screenshot|click|dclick|rclick|move|type|key) cmd_vnc "$@" ;;
  -h|--help|"") usage ;;
  *) echo "Unknown command: $1" >&2; usage >&2; exit 2 ;;
esac
