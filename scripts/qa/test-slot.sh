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
SSH_OPTS=(-i "$SSH_KEY" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=5 -o BatchMode=yes)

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

  acquire --holder <ID> [--slot any|vm|vm1|vm2|jarvis] [--timeout <sec>] [--persistent]
      Atomically acquire a free slot. For vm1/vm2, clones fennec-base (APFS CoW),
      boots headless with --vnc-experimental, waits for IP + SSH + VNC, and prints
      KEY=VALUE metadata. Default --slot is "any" (tries vm1, vm2, jarvis).
      --persistent leases fennec-patrol through a VM slot. Its disk and keychain
      survive release. Never reset, clone, or sign out of this inspection VM.

  release <slot> [--holder <ID>] [--force]
      Release a slot. For vm1/vm2, stops and deletes the ephemeral VM so disk
      space is reclaimed immediately.

  info <slot>
      Print KEY=VALUE metadata for a currently held slot.

  ssh <slot> [command...]
      Run SSH command in a held VM slot (vm1 or vm2).

  copy-app <slot> <local_Fennec.app> [remote_dest]
      Copy a macOS .app bundle into /Applications/Fennec.app (or remote_dest)
      inside a held VM slot, preserving symlinks and signatures.

  open-app <slot> [app_path]
      Launch an app inside the VM GUI session (default /Applications/Fennec.app).

  screenshot <slot> <local_out.png>
      Capture a 1920x1080 PNG screenshot of a held VM slot directly via Tart VNC.

  click|dclick|rclick|move <slot> <x> <y>
  type <slot> <text...>
  key <slot> <combo>
      Send remote pointer/keyboard input to a held VM slot (e.g. key vm1 Super_L+q).

  scp-to <slot> <local_path> <remote_path>
  scp-from <slot> <remote_path> <local_path>
      Copy files to/from a held VM slot.
EOF
}

cmd_status() {
  printf "%-8s %-8s %-14s %-25s %-18s %s\n" "SLOT" "STATE" "HOLDER" "ACQUIRED_AT" "VNC_ADDR" "DETAIL"
  for s in vm1 vm2 jarvis; do
    local ld
    ld=$(lock_dir "$s")
    if [ ! -d "$ld" ]; then
      printf "%-8s %-8s %-14s %-25s %-18s %s\n" "$s" "free" "-" "-" "-" "-"
      continue
    fi
    local HOLDER="" ACQUIRED_AT="" TART_PID="" VM_IP="" VNC_ADDR=""
    if [ -f "$(meta_file "$s")" ]; then
      # shellcheck disable=SC1090
      source "$(meta_file "$s")"
    fi
    local state="busy"
    local detail=""
    if is_vm_slot "$s"; then
      if [ -n "$TART_PID" ] && kill -0 "$TART_PID" 2>/dev/null; then
        detail="ip=${VM_IP:-?} pid=$TART_PID"
      else
        state="stale"
        detail="tart pid=${TART_PID:-?} dead (release --force)"
      fi
    else
      detail="host fennecqa"
    fi
    printf "%-8s %-8s %-14s %-25s %-18s %s\n" \
      "$s" "$state" "${HOLDER:-?}" "${ACQUIRED_AT:-?}" "${VNC_ADDR:-?}" "$detail"
  done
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
  if tart list -q 2>/dev/null | grep -qx "$vm_name"; then
    tart stop --timeout 15 "$vm_name" >/dev/null 2>&1 || true
  fi
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    sleep 2
    kill -9 "$pid" 2>/dev/null || true
  fi
  if tart list -q 2>/dev/null | grep -qx "$vm_name"; then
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

  if ! tart list -q 2>/dev/null | grep -qx "$BASE_VM"; then
    echo "ERROR: base VM '$BASE_VM' does not exist" >&2
    return 1
  fi

  if [ "${persistent:-0}" = 1 ]; then
    if ! tart list -q | grep -qx "$vm_name"; then
      TART_NO_AUTO_PRUNE=1 tart clone "$BASE_VM" "$vm_name" >/dev/null || return 1
    fi
  else
    cleanup_vm "$vm_name"
    TART_NO_AUTO_PRUNE=1 tart clone "$BASE_VM" "$vm_name" >/dev/null
  fi

  : > "$log_file"
  nohup tart run --vnc-experimental --no-audio "$vm_name" >"$log_file" 2>&1 </dev/null &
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

  local acquired_at
  acquired_at=$(now_sg)
  cat > "$(meta_file "$slot")" <<EOF
SLOT=$slot
HOLDER=$holder
ACQUIRED_AT="$acquired_at"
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
  while [ $# -gt 0 ]; do
    case "$1" in
      --holder) holder="${2:-}"; shift 2 ;;
      --slot) want="${2:-}"; shift 2 ;;
      --timeout) timeout="${2:-0}"; shift 2 ;;
      --persistent) persistent=1; shift ;;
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
    if ! mkdir "$PERSISTENT_LOCK" 2>/dev/null; then
      echo 'The persistent inspection VM is already leased; do not reset it.' >&2
      exit 1
    fi
    printf '%s\n' "$holder" > "$PERSISTENT_LOCK/holder"
  fi

  local deadline=$((SECONDS + timeout))
  local claimed=""
  while true; do
    for s in "${candidates[@]}"; do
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
      echo "ERROR: no free slot available for --slot=$want" >&2
      cmd_status >&2
      exit 1
    fi
    sleep 2
  done

  if is_vm_slot "$claimed"; then
    if ! boot_vm_slot "$claimed" "$holder"; then
      if [ "$persistent" != 1 ]; then rm -rf "$(lock_dir "$claimed")"; fi
      exit 1
    fi
  else
    local acquired_at
    acquired_at=$(now_sg)
    cat > "$(meta_file "$claimed")" <<EOF
SLOT=jarvis
HOLDER=$holder
ACQUIRED_AT="$acquired_at"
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
  local HOLDER="" TART_PID="" VM_NAME=""
  if [ -f "$(meta_file "$slot")" ]; then
    # shellcheck disable=SC1090
    source "$(meta_file "$slot")"
  fi
  if [ "$force" -eq 0 ] && [ -n "$holder" ] && [ -n "$HOLDER" ] && [ "$holder" != "$HOLDER" ]; then
    echo "ERROR: slot $slot is held by '$HOLDER', not '$holder' (use --force to override)" >&2
    exit 1
  fi
  if is_vm_slot "$slot"; then
    cleanup_vm "${VM_NAME:-$(vm_name_for_slot "$slot")}" "$TART_PID" || return 1
    if [ "$VM_NAME" = "$PERSISTENT_VM" ]; then rm -rf "$PERSISTENT_LOCK"; fi
  fi
  rm -rf "$ld"
  echo "Released slot $slot (was held by ${HOLDER:-unknown})."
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
  exec scp "${SSH_OPTS[@]}" -r "$src" "$VM_USER@$VM_IP:$dst"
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
  local parent base
  parent=$(dirname "$app_path")
  base=$(basename "$app_path")
  ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "sudo rm -rf '$dest' && sudo mkdir -p '$(dirname "$dest")'"
  tar -C "$parent" -cf - "$base" | ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" \
    "sudo tar -C '$(dirname "$dest")' -xf - && if [ '$(basename "$dest")' != '$base' ]; then sudo mv '$(dirname "$dest")/$base' '$dest'; fi && sudo xattr -dr com.apple.quarantine '$dest' 2>/dev/null || true"
  echo "Installed $app_path -> $slot:$dest"
}

cmd_open_app() {
  local slot="${1:-}" app="${2:-/Applications/Fennec.app}"
  load_vm_slot "$slot"
  ssh "${SSH_OPTS[@]}" "$VM_USER@$VM_IP" "mkdir -p ~/.config/fennec && chmod 700 ~/.config/fennec && printf '1\n' > ~/.config/fennec/test-mode && chmod 600 ~/.config/fennec/test-mode; launchctl setenv FENNEC_TEST_MODE 1 2>/dev/null || true; open '$app'"
}

cmd_vnc() {
  local action="$1"
  local slot="${2:-}"
  shift 2 || true
  load_vm_slot "$slot"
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
