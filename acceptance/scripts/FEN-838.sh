#!/bin/bash
set -eu
app=${FENNEC_ACCEPTANCE_APP:?}
output=${FENNEC_ACCEPTANCE_OUTPUT:?}
fen="$app/Contents/MacOS/fen"
if [ "$(uname -s)" != Darwin ] || [ ! -x "$fen" ]; then
  echo 'The installed macOS batch app is required.' >&2
  exit 75
fi
mkdir -p "$output"
project=${FENNEC_ACCEPTANCE_PROJECT:-starter}
number=${FENNEC_ACCEPTANCE_NUMBER:-2}
if ! status=$("$fen" session status --project "$project" --number "$number" --json 2>"$output/status-error.log"); then
  echo 'The isolated QA account and completed Pi thread are required.' >&2
  exit 75
fi
printf '%s\n' "$status" > "$output/thread.json"
printf '%s' "$status" | grep -q '"status":"review"'
printf '%s' "$status" | grep -q '"state":"resolved"'
printf '%s' "$status" | grep -q 'QA-838 Pi queue lifecycle passed'
"$fen" --version > "$output/version.txt"
echo 'The installed client reads the completed cloud Pi thread with its result.'
