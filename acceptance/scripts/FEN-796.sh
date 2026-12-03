#!/bin/bash
set -euo pipefail
probe=${FENNEC_SOUND_PROBE_BIN:-$HOME/.cache/fen796-validation/sound-probe-v2}
if [ ! -x "$probe" ]; then
  echo 'The batch-built isolated sound probe is required (FENNEC_SOUND_PROBE_BIN).'
  exit 75
fi
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
app=${FENNEC_ACCEPTANCE_APP:?}
mkdir -p "$output"
root=$(mktemp -d "$output/sound-home.XXXXXX")
shot="$output/settings.png"
label="fen796-acceptance-$$"
"$probe" "$root" > "$output/probe.log" 2>&1 &
probe_pid=$!
cleanup() {
  launchctl remove "$label" 2>/dev/null || true
  kill "$probe_pid" 2>/dev/null || true
  wait "$probe_pid" 2>/dev/null || true
}
trap cleanup EXIT
for attempt in $(seq 1 30); do
  test ! -S "$root/.config/fennec/ipc/control.sock" || break
  sleep 1
done
test -S "$root/.config/fennec/ipc/control.sock" || exit 75
printf '[]' > "$root/messages.json"
prefs="$root/.config/fennec/desktop-settings.json"
show() {
  printf '%s\n' "$1" > "$shot.request"
  sleep 3
}
launch() {
  launchctl submit -l "$label" -o "$output/app.log" -e "$output/app.err" -- /usr/bin/env HOME="$root" FENNEC_TEST_MODE=1 FENNEC_LANGUAGE=zh-CN FENNEC_DESKTOP_SHOT_BACKGROUND=1 FENNEC_DESKTOP_SHOT_SOUND=1 FENNEC_DESKTOP_SHOT="$shot" FENNEC_HC=/usr/bin/false FENNEC_LOCAL_HC=/usr/bin/false "$app/Contents/MacOS/fennec-desktop"
  show app-settings
}
played() {
  perl -pe 's/\e\[[0-9;]*m//g' "$output/app.log" "$output/app.err" > "$output/playback.log"
  grep 'notification sound played' "$output/playback.log" | grep -Eq "message_id=$1([^0-9]|$)"
}
await_playback() {
  for attempt in $(seq 1 20); do
    if played "$1"; then return 0; fi
    sleep 1
  done
  tail -20 "$output/playback.log"
  return 1
}
messages() {
  case "$1" in
    1) printf '[{"id":1,"author":"owner","agent":true,"notify":true,"body":"Sound enabled"}]' ;;
    2) printf '[{"id":1,"author":"owner","agent":true,"notify":true,"body":"Sound enabled"},{"id":2,"author":"owner","agent":true,"notify":true,"body":"Sound muted"}]' ;;
    3) printf '[{"id":1,"author":"owner","agent":true,"notify":true,"body":"Sound enabled"},{"id":2,"author":"owner","agent":true,"notify":true,"body":"Sound muted"},{"id":3,"author":"owner","agent":true,"notify":true,"body":"Sound reenabled"}]' ;;
  esac > "$root/messages.next"
  mv "$root/messages.next" "$root/messages.json"
}
launch
grep -q '"notification_sounds":true' "$prefs"
if [ "${FENNEC_ACCEPTANCE_THEME:-dark}" = light ]; then show click:965,301; fi
show click:1012,253
grep -q '"notification_sounds":false' "$prefs"
launchctl remove "$label"
launch
grep -q '"notification_sounds":false' "$prefs"
show click:966,253
grep -q '"notification_sounds":true' "$prefs"
show main:fen796
messages 1
await_playback 1
show app-settings
show click:1012,253
grep -q '"notification_sounds":false' "$prefs"
show app-settings
cp "$shot" "$output/message-sound-off.png"
messages 2
sleep 5
if played 2; then exit 1; fi
show click:966,253
grep -q '"notification_sounds":true' "$prefs"
show app-settings
cp "$shot" "$output/message-sound-on.png"
sleep 3
if played 2; then exit 1; fi
messages 3
await_playback 3
shasum -a 256 "$app/Contents/Resources/fennec-message.wav" > "$output/sound.sha256"
grep -q e7d494dd843b718570f3ed64216605919f652090b3e693d5e9bd33c04a428a89 "$output/sound.sha256"
echo 'Sand Step notify playback, mute, persistence, and reenable passed.'
