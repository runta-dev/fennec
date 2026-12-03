#!/bin/bash
set -Eeuo pipefail
repo=runta-dev/fennec
builder=runta-dev/errand
state="${FENNEC_NIGHTLY_STATE:-$HOME/.local/state/fennec-nightly}"
mkdir -p "$state"
version=pending
build_url=none
result=failure
detail='Release did not finish. Inspect journalctl -u fennec-nightly.service on the cloud computer.'
report() {
  status=$?
  trap - EXIT
  if [[ $status != 0 ]]; then result=failure; fi
  printf '%s: %s\n%s\n' "$result" "$version" "$detail"
  gh workflow run nightly-status.yml -R "$repo" --ref main \
    -f "result=$result" -f "version=$version" -f "detail=$detail Build: $build_url" || exit 1
  exit "$status"
}
trap report EXIT
trap 'detail="Failed at line $LINENO. Inspect journalctl -u fennec-nightly.service on the cloud computer."' ERR
missing=()
for tool in gh jq curl flock sha256sum awk; do
  command -v "$tool" >/dev/null || missing+=("$tool")
done
if (( ${#missing[@]} )); then
  detail="Missing required tools on the cloud computer: ${missing[*]}. Install them (see deploy/nightly/README.md) and rerun fennec-nightly.service."
  exit 1
fi
exec 9>"$state/lock"
if flock -n -E 75 9; then
  :
else
  status=$?
  if [[ "$status" == 75 ]]; then trap - EXIT; exit 0; fi
  detail='Failed to acquire the nightly publication lock.'
  exit "$status"
fi
source_sha=$(gh api "repos/$repo/commits/main" -q .sha)
if [[ -f "$state/success-sha" && "$(cat "$state/success-sha")" == "$source_sha" ]]; then
  version="$source_sha"
  result=skipped
  detail='main has no new commits since the last verified nightly.'
  exit 0
fi
base=$(gh api "repos/$repo/releases/latest" -q .tag_name)
[[ "$base" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
version="${base#v}-nightly.$(TZ=Asia/Singapore date +%Y%m%d).${source_sha:0:12}"
tag="v$version"
work="$state/$version"
mkdir -p "$work"
title="Fennec $version from $source_sha"
stable_before=$(gh api "repos/$repo/releases/latest" -q .tag_name)
public_before=$(curl -fsS -o /dev/null -w '%{redirect_url}' https://runfennec.com/download/fennec/latest)
releases=$(gh api "repos/$repo/releases?per_page=100")
existing=$(jq -r --arg tag "$tag" '.[] | select(.tag_name == $tag) | .tag_name' <<< "$releases")
draft=$(jq -r --arg tag "$tag" '.[] | select(.tag_name == $tag) | .draft' <<< "$releases")
if [[ "$draft" == true ]]; then
  jq -e --arg tag "$tag" --arg sha "$source_sha" '.[] | select(.tag_name == $tag) | .target_commitish == $sha and .prerelease == true' <<< "$releases"
fi
if [[ -z "$existing" || "$draft" == true ]]; then
  # GitHub's head_sha and branch filters omit queued runs, so a Check still waiting
  # for a runner looks missing. Search the unfiltered list and give it time to appear.
  checks=
  for attempt in $(seq "${FENNEC_NIGHTLY_CHECK_ATTEMPTS:-60}"); do
    checks=$(gh run list -R "$repo" -w ci.yml --limit 200 --json databaseId,headSha,event \
      -q ".[] | select(.headSha == \"$source_sha\" and .event == \"push\") | .databaseId" | head -1)
    [[ -n "$checks" ]] && break
    sleep "${FENNEC_NIGHTLY_CHECK_INTERVAL:-30}"
  done
  if [[ -z "$checks" ]]; then
    detail="No Check (ci.yml) run found for main commit $source_sha. Inspect journalctl -u fennec-nightly.service on the cloud computer."
    exit 1
  fi
  build_url="https://github.com/$repo/actions/runs/$checks"
  gh run watch "$checks" -R "$repo" --exit-status --interval 30
  run=$(gh run list -R "$builder" -w fennec-release.yml --limit 100 --json databaseId,displayTitle,conclusion -q ".[] | select(.displayTitle == \"$title\" and .conclusion != \"failure\" and .conclusion != \"cancelled\") | .databaseId" | head -1)
  if [[ -z "$run" ]]; then
    gh workflow run fennec-release.yml -R "$builder" -f "source_sha=$source_sha" -f "version=$version"
    for attempt in {1..30}; do
      run=$(gh run list -R "$builder" -w fennec-release.yml --limit 30 --json databaseId,displayTitle -q ".[] | select(.displayTitle == \"$title\") | .databaseId" | head -1)
      [[ -n "$run" ]] && break
      sleep 10
    done
  fi
  [[ -n "$run" ]]
  build_url="https://github.com/$builder/actions/runs/$run"
  gh run watch "$run" -R "$builder" --exit-status --interval 30
  artifacts=$(mktemp -d "$work/artifacts.XXXXXX")
  gh run download "$run" -R "$builder" -n "fennec-macos-arm64-$source_sha" -D "$artifacts"
  cp "$artifacts"/* "$work/"
  rm -rf "$artifacts"
  (cd "$work" && sha256sum -c SHA256SUMS)
  jq -e --arg sha "$source_sha" --arg version "$version" '.source_sha == $sha and .version == $version and .notarized == true' "$work/provenance.json"
  for kind in app dmg; do jq -e '.status == "Accepted"' "$work/notarization-$kind.json"; done
  printf 'Nightly from main %s.\n\nBuilt, Developer ID signed, notarized, stapled and verified by the release pipeline.\n\n## Known limits\n\nApple Silicon only. Nightly builds are experimental. There is no in-app nightly channel selector; install manually.\n' "$source_sha" > "$work/notes.md"
  assets=("$work"/*.dmg "$work"/*.zip "$work"/*-components.json "$work"/notarization-*.json "$work/provenance.json" "$work/SHA256SUMS")
  for binary in "$work"/fennec-terminal-linux-*.gz; do
    [[ ! -f "$binary" ]] || assets+=("$binary")
  done
  if [[ "$draft" == true ]]; then
    gh release upload "$tag" -R "$repo" --clobber "${assets[@]}"
    gh release edit "$tag" -R "$repo" --draft=false --prerelease --latest=false --notes-file "$work/notes.md"
  else
    gh release create "$tag" -R "$repo" --target "$source_sha" --prerelease --latest=false \
      --title "Fennec $version" --notes-file "$work/notes.md" "${assets[@]}"
  fi
else
  gh release download "$tag" -R "$repo" -p SHA256SUMS -p provenance.json -D "$work" --clobber
  jq -e --arg sha "$source_sha" '.source_sha == $sha and .notarized == true' "$work/provenance.json"
  gh workflow run release-r2.yml -R "$repo" --ref main -f "tag=$tag" -f latest=false
fi
for attempt in {1..60}; do
  location=$(curl -fsS -o /dev/null -w '%{redirect_url}' https://runfennec.com/download/fennec/nightly || true)
  [[ "$location" == "https://runfennec.com/download/fennec/v$version/Fennec-$version-macos-arm64.dmg" ]] && break
  echo "Waiting for the public nightly download ($attempt/60)"
  sleep 15
done
[[ "$location" == "https://runfennec.com/download/fennec/v$version/Fennec-$version-macos-arm64.dmg" ]]
mkdir -p "$work/download"
curl -fL --retry 3 "$location" -o "$work/download/Fennec-$version-macos-arm64.dmg"
awk -v name="Fennec-$version-macos-arm64.dmg" '$2 == name' "$work/SHA256SUMS" > "$work/download/dmg.sha256"
(cd "$work/download" && sha256sum -c dmg.sha256)
[[ "$(gh api "repos/$repo/releases/latest" -q .tag_name)" == "$stable_before" ]]
[[ "$(curl -fsS -o /dev/null -w '%{redirect_url}' https://runfennec.com/download/fennec/latest)" == "$public_before" ]]
rm -f "$work"/*.zip "$work"/*.dmg "$work/download"/*.dmg
printf '%s\n' "$source_sha" > "$state/success-sha.tmp"
mv "$state/success-sha.tmp" "$state/success-sha"
result=success
detail="Published and downloaded https://runfennec.com/download/fennec/nightly; SHA256 verified. Stable release and download unchanged. Source: $source_sha."
