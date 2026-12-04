#!/usr/bin/env bash
# O4.KR1 hourly patrol pass-rate monitor (FEN-890).
#
# Reads the single-line JSON summary from Jarvis over read-only SSH
# (~/.local/bin/fennec-patrol-pass-rate -> ~/.local/state/fennec-patrol/results.jsonl),
# validates the payload, and prints one Fennec script-trigger JSON fire line only
# when the reading changes. The reading itself (excluding the per-call as_of
# timestamp) is used as the trigger key. Any source failure exits non-zero
# without emitting a reading or updating saved state.
set -euo pipefail

host="${FENNEC_PATROL_HOST:-shiqis-jarvis}"
remote_cmd="${FENNEC_PATROL_RATE_CMD:-~/.local/bin/fennec-patrol-pass-rate}"
ssh_timeout="${FENNEC_PATROL_SSH_TIMEOUT:-15}"
state_dir="${FENNEC_TRIGGER_STATE:-}"

if ! command -v jq >/dev/null 2>&1; then
  echo "patrol-kr-monitor: jq is required" >&2
  exit 1
fi

if [ -n "${FENNEC_PATROL_RATE_FILE:-}" ]; then
  if [ ! -r "$FENNEC_PATROL_RATE_FILE" ]; then
    echo "patrol-kr-monitor: cannot read FENNEC_PATROL_RATE_FILE: $FENNEC_PATROL_RATE_FILE" >&2
    exit 1
  fi
  raw="$(cat "$FENNEC_PATROL_RATE_FILE")"
else
  if ! command -v ssh >/dev/null 2>&1; then
    echo "patrol-kr-monitor: ssh is required" >&2
    exit 1
  fi
  if ! raw="$(ssh \
    -o BatchMode=yes \
    -o ConnectTimeout="$ssh_timeout" \
    -o ServerAliveInterval=10 \
    -o ServerAliveCountMax=2 \
    -o ControlMaster=no \
    -o ControlPath=none \
    -- "$host" "$remote_cmd")"; then
    echo "patrol-kr-monitor: failed to read patrol pass rate from $host" >&2
    exit 1
  fi
fi

if [ -z "$raw" ]; then
  echo "patrol-kr-monitor: empty output from patrol pass-rate source" >&2
  exit 1
fi

payload="$(printf '%s\n' "$raw" | jq -cse '
  def valid_window:
    (type == "object")
    and (.status == "ok" or .status == "no_data")
    and (.pass | type == "number")
    and (.fail | type == "number")
    and (.blocked | type == "number")
    and (.denominator | type == "number")
    and (.covered_scenes | type == "number")
    and (.recorded_scenes | type == "number")
    and (if .status == "ok" then (.denominator > 0 and (.pass_rate | type == "number"))
         else (.denominator == 0 and .pass_rate == null) end);

  def fmt_rate:
    if .status != "ok" then "no_data"
    else
      (((.pass_rate * 1000) | round) / 10) as $pct
      | if ($pct == ($pct | floor)) then "\($pct | floor)%" else "\($pct)%" end
    end;

  if length != 1 then error("expected exactly one JSON object")
  else
    .[0]
    | if (type != "object") then error("expected JSON object")
      elif (.schema != 1) then error("unsupported schema")
      elif (.ledger_missing != false) then error("patrol ledger is missing")
      elif ((.total_scenes | type) != "number" or .total_scenes <= 0) then error("invalid total_scenes")
      elif ((.last_7d | valid_window) | not) then error("invalid last_7d window")
      elif ((.last_24h | valid_window) | not) then error("invalid last_24h window")
      else
        (.last_7d | fmt_rate) as $r7
        | (.last_24h | fmt_rate) as $r24
        | (.latest_completed_at // "none") as $latest
        | "7d=\($r7)(\(.last_7d.pass)/\(.last_7d.denominator),blocked=\(.last_7d.blocked),scenes=\(.last_7d.covered_scenes)/\(.total_scenes),rec=\(.last_7d.recorded_scenes)/\(.total_scenes))|24h=\($r24)(\(.last_24h.pass)/\(.last_24h.denominator),blocked=\(.last_24h.blocked),scenes=\(.last_24h.covered_scenes)/\(.total_scenes),rec=\(.last_24h.recorded_scenes)/\(.total_scenes))|latest=\($latest)" as $key
        | "O4.KR1 patrol pass rate: 7d \($r7) (\(.last_7d.pass)/\(.last_7d.denominator), blocked \(.last_7d.blocked), scenes \(.last_7d.covered_scenes)/\(.total_scenes)), 24h \($r24) (\(.last_24h.pass)/\(.last_24h.denominator), blocked \(.last_24h.blocked), scenes \(.last_24h.covered_scenes)/\(.total_scenes)), latest \($latest)" as $fire
        | {fire: $fire, key: $key, data: .}
      end
  end
')" || {
  echo "patrol-kr-monitor: invalid patrol pass-rate payload" >&2
  exit 1
}

key="$(printf '%s\n' "$payload" | jq -r '.key')"

if [ -n "$state_dir" ]; then
  state_file="$state_dir/last-reading.key"
  if [ -f "$state_file" ] && [ "$(cat "$state_file")" = "$key" ]; then
    exit 0
  fi
  mkdir -p "$state_dir"
  tmp_file="$(mktemp "$state_dir/.last-reading.XXXXXX")"
  printf '%s\n' "$key" > "$tmp_file"
  mv -f "$tmp_file" "$state_file"
fi

printf '%s\n' "$payload"
