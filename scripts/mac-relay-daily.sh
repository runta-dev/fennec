#!/bin/bash
set -euo pipefail
umask 077
export TZ=Asia/Singapore

host=${FENNEC_RELAY_HOST:-Shiqis-MacBook-Pro.local}
device=${FENNEC_RELAY_DEVICE:-5d4282fd9e41e0dc1f42f5ee126e6eb7}
reporter=${FENNEC_RELAY_REPORTER:-$HOME/.local/fennec/bin/fennec-server}
if [[ -z "${FENNEC_RELAY_REPORTER:-}" && ! -x "$reporter" ]]; then
  reporter="$HOME/.local/fennec/bin/fennec-terminal"
fi
cloud=${FENNEC_RELAY_CLOUD_LOG:-$HOME/.local/fennec/relay-$device/log}
end=${FENNEC_RELAY_END:-$(date -Iseconds)}
root=${FENNEC_RELAY_EVIDENCE:-$HOME/.local/state/fennec/mac-relay-reports}
mkdir -p "$root"
evidence=$(mktemp -d "$root/sample-XXXXXXXX")
command -v jq >/dev/null
command -v gzip >/dev/null
failure=collection_failed
finish() {
  status=$?
  if [ "$status" -ne 0 ]; then
    echo "mac-relay-daily: $failure (evidence: $evidence)" >&2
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
ssh_args=(-o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=10 -o ServerAliveCountMax=3)
failure=mac_collection_failed
timeout 120 ssh "${ssh_args[@]}" "$host" bash -s -- "$device" "${dates[@]}" > "$evidence/mac.log.gz" 2> "$evidence/mac.stderr" <<'REMOTE'
set -euo pipefail
expected=$1
shift
[ "$(cat "$HOME/.config/fennec/ssh/device_id")" = "$expected" ]
files=()
for day in "$@"; do
  path="$HOME/.config/fennec/logs/fennec-$day.log"
  if [ -f "$path" ]; then
    files+=("$path")
  fi
done
[ "${#files[@]}" -gt 0 ]
cat "${files[@]}" | gzip -c
REMOTE
failure=mac_collection_corrupt
[ -s "$evidence/mac.log.gz" ]
gzip -t "$evidence/mac.log.gz" 2>> "$evidence/mac.stderr"
gzip -dc "$evidence/mac.log.gz" > "$evidence/mac.log.tmp" 2>> "$evidence/mac.stderr"
[ -s "$evidence/mac.log.tmp" ]
mv "$evidence/mac.log.tmp" "$evidence/mac.log"
failure=power_collection_failed
timeout 120 ssh "${ssh_args[@]}" "$host" bash -s > "$evidence/power.log.gz" 2> "$evidence/power.stderr" <<'POWER'
set -euo pipefail
# Keep the real export header and first/last timestamped entries when retained
# history has no sleep/wake events so the reporter can verify retained span
# without fabricating Sleep/Wake state.
pmset -g log | LC_ALL=C awk '
  /^PM ASL data store:/ { print; next }
  /^[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} [+-][0-9]{4}[[:space:]]/ {
    if (!seen_first) { seen_first = 1; print; last_printed = NR; next }
    if ($4 == "Sleep" || $4 == "Wake" || $4 == "DarkWake") { print; last_printed = NR; next }
    last = $0; last_nr = NR
  }
  END { if (last != "" && last_nr != last_printed) print last }
' | gzip -c
POWER
failure=power_collection_corrupt
[ -s "$evidence/power.log.gz" ]
gzip -t "$evidence/power.log.gz" 2>> "$evidence/power.stderr"
gzip -dc "$evidence/power.log.gz" > "$evidence/power.log.tmp" 2>> "$evidence/power.stderr"
[ -s "$evidence/power.log.tmp" ]
mv "$evidence/power.log.tmp" "$evidence/power.log"
failure=cloud_collection_failed
cloud_sources=()
if [ -s "$cloud.1" ]; then
  cloud_sources+=("$cloud.1")
fi
if [ -s "$cloud" ]; then
  cloud_sources+=("$cloud")
fi
[ "${#cloud_sources[@]}" -gt 0 ]
read -r first_cloud _ < "${cloud_sources[0]}"
cloud_start=$(date -d "$first_cloud" +%s)
if [ "$cloud_start" -gt "$((end_epoch - 86400))" ]; then
  failure=cloud_history_incomplete
  exit 75
fi
start_utc=$(date -u -d "@$((end_epoch - 86400 - 300))" +%Y-%m-%dT%H:%M:%S)
end_utc=$(date -u -d "@$((end_epoch + 300))" +%Y-%m-%dT%H:%M:%S)
LC_ALL=C awk -v s="$start_utc" -v e="$end_utc" '
  {
    ts = substr($1, 1, 19)
    if (ts >= s && ts <= e) print
  }
' "${cloud_sources[@]}" > "$evidence/cloud.log"
failure=report_failed
cloud_for_report="$evidence/cloud.log"
if [ "$(wc -c < "$evidence/cloud.log")" -gt 209715200 ]; then
  grep -E 'dropped: no Mac bridge within|mac relay dial retry|mac relay dial failed:|mac relay reconnect wait:|mac relay reconnected| started: bridge ' "$evidence/cloud.log" > "$evidence/cloud.filtered.log" || true
  cloud_for_report="$evidence/cloud.filtered.log"
fi
"$reporter" mac-relay-report --device "$device" --mac-log "$evidence/mac.log" \
  --cloud-log "$cloud_for_report" --power-log "$evidence/power.log" \
  --window 24h --end "$end" > "$evidence/raw.json" 2> "$evidence/report.stderr"
jq -ce --arg evidence "$evidence" --arg host "$host" '
  . + {status:(if .coverage_complete then "known" else "unknown" end),
       reconnections:(if .coverage_complete then
         (.observed_online_reconnections + .observed_offline_reconnections + .observed_unknown_reconnections)
         else null end), evidence:$evidence,mac_host:$host}
' "$evidence/raw.json" > "$evidence/report.json"
cat "$evidence/report.json"
