#!/bin/bash
set -euo pipefail
record=${1:?successful build JSON file required}
tools=${2:?batch-built tools directory required}
output=${3:?new host evidence directory required}
source_repo=${FENNEC_DEV_SOURCE_REPO:-$HOME/repos/runta-dev/fennec}
slot_tool="$HOME/.local/bin/fennec-test-slot"
# Not a FEN-<n> key: the batch pipeline is a standing service, and the slot
# sweep reclaims thread holders whose thread has no running session (FEN-829).
# Stale-heartbeat reclaim still applies; every slot command renews it.
holder=${FENNEC_BATCH_HOLDER:-batch-acceptance}
jq -e '.schema == 1 and (.event == "finish" or .event == "reuse") and .exit_code == 0 and .preempted == false and ((.failure_reason // "") == "") and .desktop == true' "$record" >/dev/null
sha=$(jq -r .source_sha "$record")
identity=$(jq -r .build_id "$record")
app=$(jq -r .artifact "$record")
case "$sha" in *[!0-9a-f]*|'') exit 2 ;; esac
[ "${#sha}" = 40 ]
case "$identity" in *[!A-Za-z0-9_.-]*|'') exit 2 ;; esac
[ -x "$tools/batch-acceptance" ]
[ ! -e "$output" ]
codesign --verify --deep --strict "$app"
artifact=$(dirname "$app")
[ "$(cat "$artifact/commit")" = "$sha" ]
mkdir -p "$(dirname "$output")"
stage=$(mktemp -d "$(dirname "$output")/.acceptance-XXXXXXXX")
slot=
cleanup() {
  if [ -n "$slot" ]; then "$slot_tool" release "$slot" --holder "$holder" || true; fi
  rm -rf "$stage"
}
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
FENNEC_TEST_VM_CPUS=2 FENNEC_TEST_VM_MEMORY=6144 "$slot_tool" acquire --holder "$holder" --slot vm --timeout 60 > "$stage/lease"
slot=$(sed -n 's/^SLOT=//p' "$stage/lease")
case "$slot" in vm1|vm2) ;; *) exit 1 ;; esac
remote="/Users/admin/fennec-batch-$identity"
mkdir -p "$stage/checkout" "$stage/tools"
git -C "$stage/checkout" init -q
git -C "$stage/checkout" fetch -q --depth 1 "$source_repo" "$sha"
git -C "$stage/checkout" checkout -q --detach FETCH_HEAD
cp "$tools/batch-acceptance" "$stage/tools/"
cp "$(xcrun -f git)" "$stage/tools/git"
cp "$record" "$stage/build.json"
tar -C "$stage" -cf - checkout tools build.json | "$slot_tool" ssh "$slot" "mkdir -p '$remote'; tar -C '$remote' -xf -"
tar -C "$artifact" -cf - . | "$slot_tool" ssh "$slot" "mkdir -p '$remote/artifact'; tar -C '$remote/artifact' -xf -; codesign --verify --deep --strict '$remote/artifact/Fennec.app'"
"$slot_tool" copy-app "$slot" "$app"
"$slot_tool" ssh "$slot" 'codesign --verify --deep --strict /Applications/Fennec.app'
"$slot_tool" open-app "$slot"
"$slot_tool" ssh "$slot" 'for attempt in $(seq 1 20); do pgrep -f "^/Applications/Fennec.app/Contents/MacOS/Fennec" >/dev/null && exit 0; sleep 0.5; done; exit 1'
jq -n --arg identity "$identity" --arg sha "$sha" --arg machine "jarvis-$slot" \
  --arg time "$(TZ=Asia/Singapore date '+%Y-%m-%dT%H:%M:%S+08:00')" --arg remote "$remote" \
  '{build_id:$identity,source_sha:$sha,machine:$machine,isolation:"test-vm",installed_at:$time,app:"/Applications/Fennec.app",probe:["sh",($remote+"/checkout/acceptance/scripts/installed-source.sh"),($remote+"/artifact")]}' > "$stage/installed.json"
"$slot_tool" scp-to "$slot" "$stage/installed.json" "$remote/installed.json"
result=0
"$slot_tool" ssh "$slot" "PATH='$remote/tools':\$PATH FENNEC_TEST_MODE=1 '$remote/tools/batch-acceptance' --build '$remote/build.json' --installed '$remote/installed.json' --repo '$remote/checkout' --output '$remote/evidence'" || result=$?
mkdir -p "$output"
cp "$record" "$output/build.json"
cp "$stage/installed.json" "$output/installed.json"
"$slot_tool" scp-from "$slot" "$remote/evidence" "$output/evidence" || result=1
exit "$result"
