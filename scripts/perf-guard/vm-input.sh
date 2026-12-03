#!/usr/bin/env bash
set -euo pipefail
export PATH=/opt/homebrew/bin:/usr/local/go/bin:$PATH
app=$1
fixture=$2
runner=$3
source_sha=$4
output=$5
slot_tool="$HOME/.local/bin/fennec-test-slot"
work=$(mktemp -d /tmp/perf-input.XXXXXX)
chmod 700 "$work"
holder="perf-input-$$"
slot=""
cleanup() {
  rc=$?
  # A failure before the end (e.g. guest never ready) must still show why.
  if [ "$rc" -ne 0 ] && [ -s "$work/desktop.log" ]; then echo "--- guest desktop.log"; cat "$work/desktop.log"; fi
  if [ -n "$slot" ]; then "$slot_tool" release "$slot" --holder "$holder" >/dev/null; fi
  rm -rf "$work"
}
trap cleanup EXIT
# Both Tart VMs are shared with agents' own test runs (fennec-test-slot), which
# often hold them for tens of minutes. A 60 s wait left the nightly with no
# input metric whenever both were busy (FEN-681). --priority keeps new agent
# leases off both VMs while this waits, so it gets the next one to free up;
# stale holders are reclaimed by fennec-test-slot. The timeout is the fallback.
"$slot_tool" acquire --holder "$holder" --slot vm --priority --timeout "${PERF_INPUT_SLOT_TIMEOUT:-3600}" >"$work/slot.env"
source "$work/slot.env"
slot=$SLOT
# acquire leaves the VNC password out of its output (FEN-686); info has it.
"$slot_tool" info "$slot" >"$work/slot.env"
source "$work/slot.env"
"$slot_tool" copy-app "$slot" "$app" >/dev/null
guest_work=/tmp/perf-input
"$slot_tool" ssh "$slot" "umask 077; mkdir -p $guest_work"
"$slot_tool" scp-to "$slot" "$fixture" "$guest_work/fixture.json"
"$slot_tool" scp-to "$slot" "$runner" "$guest_work/perf-guard"
"$slot_tool" ssh "$slot" "chmod 700 $guest_work/perf-guard; $guest_work/perf-guard desktop -binary /Applications/Fennec.app/Contents/MacOS/fennec-desktop -fixture $guest_work/fixture.json -dir $guest_work/run -out $guest_work/desktop.json -source $source_sha -only input -input-ready $guest_work/ready" >"$work/desktop.log" 2>&1 &
desktop_pid=$!
"$slot_tool" ssh "$slot" "for attempt in \$(seq 1 90); do test ! -f $guest_work/ready || exit 0; sleep 1; done; cat $guest_work/run/desktop.log; exit 1"
"$slot_tool" scp-from "$slot" "$guest_work/run/shot.png.input-region.json" "$work/region.json"
sleep 30
"$slot_tool" ssh "$slot" 'sw_vers; sysctl hw.model hw.ncpu hw.memsize; uptime' >"$work/guest.txt"
shasum -a 256 "$app/Contents/MacOS/fennec-desktop" >>"$work/guest.txt"
rc=0
PERF_GUARD_VNC_PASSWORD="$VNC_PASS" "$runner" input -vnc "$VNC_ADDR" -region "$work/region.json" -guest-info "$work/guest.txt" -source "$source_sha" -out "$output" || rc=$?
if [ "$rc" -ne 0 ]; then "$slot_tool" screenshot "$slot" "$output.screen.png" >/dev/null || true; fi
"$slot_tool" ssh "$slot" "touch $guest_work/ready.done"
wait "$desktop_pid" || rc=$?
exit "$rc"
