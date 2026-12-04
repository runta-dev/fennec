#!/bin/sh
set -eu
if [ "${FENNEC_TEST_MODE:-}" != 1 ] || [ -z "${FENNEC_QA_WORKER_ID:-}" ]; then
  echo 'An independent FEN-839 QA app and an explicitly selected disposable worker are required.' >&2
  exit 75
fi
fen="${FENNEC_ACCEPTANCE_APP:?}/Contents/MacOS/fen"
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
command -v jq >/dev/null || exit 75
account=$("$fen" control account.profile | jq -r '.user_id')
case "$account" in
  56e32462-86af-4abe-ba5b-cf3c1f0518a3|aff90cee-fcda-4ee9-be28-0fb079eea57e) ;;
  *) echo 'The installed app is not using a FEN-839 Integration QA account.' >&2; exit 75 ;;
esac
"$fen" control tailnet.status > "$output/tailnet-before.json"
jq -e --arg id "$FENNEC_QA_WORKER_ID" '[.devices[] | select(.id == $id and .computer != null)] | length == 1' "$output/tailnet-before.json" >/dev/null
request=$(jq -cn --arg id "$FENNEC_QA_WORKER_ID" '{id:$id}')
printf '%s' "$request" | "$fen" control tailnet.remove > "$output/removal.json"
"$fen" control tailnet.status > "$output/tailnet-after.json"
jq -e --arg id "$FENNEC_QA_WORKER_ID" '[.devices[] | select(.id == $id and .computer != null)] | length == 0' "$output/tailnet-after.json" >/dev/null
echo 'Installed worker removal confirmed remote revocation and removed the local connection record.'
