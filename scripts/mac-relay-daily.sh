#!/bin/bash
set -euo pipefail
umask 077
export TZ=Asia/Singapore

host=${FENNEC_RELAY_HOST:-Shiqis-MacBook-Pro.local}
device=${FENNEC_RELAY_DEVICE:-5d4282fd9e41e0dc1f42f5ee126e6eb7}
reporter=${FENNEC_RELAY_REPORTER:-$HOME/.local/fennec/bin/fennec-terminal}
cloud=${FENNEC_RELAY_CLOUD_LOG:-$HOME/.local/fennec/relay-$device/log}
end=${FENNEC_RELAY_END:-$(date -Iseconds)}
root=${FENNEC_RELAY_EVIDENCE:-$HOME/.local/state/fennec/mac-relay-reports}
mkdir -p "$root"
evidence=$(mktemp -d "$root/sample-XXXXXXXX")
command -v jq >/dev/null
failure=collection_failed
finish() {
  status=$?
  if [ "$status" -ne 0 ]; then
    jq -cn --arg device "$device" --arg end "$end" --arg evidence "$evidence" --arg error "$failure" \
      '{device:$device,window_end:$end,window:"24h",status:"unknown",reconnections:null,coverage_complete:false,outages:[],outage_reason_counts:{},error:$error,evidence:$evidence}'
  fi
}
trap finish EXIT
case "$device" in ''|*[!a-zA-Z0-9_-]*) exit 1 ;; esac
case "$host" in ''|-*|*[!a-zA-Z0-9_.@-]*) exit 1 ;; esac
end_epoch=$(date -d "$end" +%s)
if [ "$end_epoch" -gt "$(date +%s)" ]; then
  failure=window_not_finished
  exit 75
fi
dates=()
for offset in 172800 86400 0; do
  dates+=("$(date -d "@$((end_epoch - offset))" +%F)")
done
ssh_args=(-C -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=10 -o ServerAliveCountMax=2)
failure=mac_collection_failed
timeout 120 ssh "${ssh_args[@]}" "$host" sh -s -- "$device" "${dates[@]}" > "$evidence/mac.log" 2> "$evidence/mac.stderr" <<'REMOTE'
set -eu
expected=$1
shift
[ "$(cat "$HOME/.config/fennec/ssh/device_id")" = "$expected" ]
found=0
for day do
  path="$HOME/.config/fennec/logs/fennec-$day.log"
  if [ -f "$path" ]; then
    cat "$path"
    found=1
  fi
done
[ "$found" = 1 ]
REMOTE
failure=power_collection_failed
timeout 120 ssh "${ssh_args[@]}" "$host" bash -s > "$evidence/power.log" 2> "$evidence/power.stderr" <<'POWER'
set -euo pipefail
pmset -g log | LC_ALL=C awk '$4 == "Sleep" || $4 == "Wake" || $4 == "DarkWake"'
POWER
[ -s "$evidence/power.log" ]
failure=cloud_collection_failed
cp "$cloud" "$evidence/cloud.log"
read -r first_cloud _ < "$evidence/cloud.log"
cloud_start=$(date -d "$first_cloud" +%s)
if [ "$cloud_start" -gt "$((end_epoch - 86400))" ]; then
  failure=cloud_history_incomplete
  exit 75
fi
failure=report_failed
"$reporter" mac-relay-report --device "$device" --mac-log "$evidence/mac.log" \
  --cloud-log "$evidence/cloud.log" --power-log "$evidence/power.log" \
  --window 24h --end "$end" > "$evidence/raw.json" 2> "$evidence/report.stderr"
jq -ce --arg evidence "$evidence" --arg host "$host" '
  . + {status:(if .coverage_complete then "known" else "unknown" end),
       reconnections:(if .coverage_complete then
         (.observed_online_reconnections + .observed_offline_reconnections + .observed_unknown_reconnections)
         else null end), evidence:$evidence,mac_host:$host}
' "$evidence/raw.json" > "$evidence/report.json"
cat "$evidence/report.json"
