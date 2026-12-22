#!/bin/bash
# Copies a published GitHub release of runta-dev/fennec into the R2 bucket
# the website serves downloads from (website/deploy/worker.js):
#
#   <product>/v<version>/<file>   the release files, checked against SHA256SUMS
#   <product>/latest.json         {product, version, tag, files} for /download/<product>/latest
#
# Tags v<version> are the Fennec app (product "fennec": the DMG and full ZIP,
# SHA256SUMS and provenance.json; update components stay on GitHub, which
# the updater reads). A stable v<version> release that carries the fen CLI
# archives (scripts/package-fen-cli.sh) also fills product "fen":
# fen/v<version>/fen-<version>-<os>-<arch>.tar.gz, fen-<version>-SHA256SUMS,
# and fen/latest.json for /download/fen/latest/<os>-<arch>. Nightly never
# touches product "fen". Tags fennec-cua-v<version> are Fennec Computer Use
# (product "computer-use": the disk image and every archive).
#
# usage: sync-release-r2.sh TAG [--no-latest]
# Needs gh, and either R2's S3 credentials (R2_ACCESS_KEY_ID,
# R2_SECRET_ACCESS_KEY and CLOUDFLARE_ACCOUNT_ID; an R2 API token limited to
# the bucket, used with the aws CLI, as CI does) or wrangler logged in to the
# Runta account. A bucket-scoped token's API token value is refused by the
# Cloudflare REST API wrangler uses; only its S3 credentials work.
# Environment: FENNEC_R2_BUCKET (default fennec-releases), WRANGLER (default "npx -y wrangler@4").
set -euo pipefail
tag="${1:-}"
set_latest=1
[[ "${2:-}" == --no-latest ]] && set_latest=0
[[ -n "$tag" ]] || { echo 'usage: sync-release-r2.sh TAG [--no-latest]' >&2; exit 2; }
bucket="${FENNEC_R2_BUCKET:-fennec-releases}"
wrangler="${WRANGLER:-npx -y wrangler@4}"
repo=runta-dev/fennec
case "$tag" in
  fennec-cua-v*) product=computer-use; version="${tag#fennec-cua-v}"
    full="fennec-cua-$version-macos-arm64.tar.gz"; core="fennec-cua-$version-macos-arm64-core.tar.gz"
    files=("$full" "$full.sha256" "$core" "$core.sha256" SHA256SUMS provenance.json)
    # 0.1.0 shipped archives only; later releases lead with the disk image.
    dmg="FennecCUA-$version-macos-arm64.dmg"
    if gh release view "$tag" -R runta-dev/fennec --json assets -q '.assets[].name' | grep -qx "$dmg"; then files=("$dmg" "${files[@]}"); else dmg=""; fi
    latest_files=$(jq -n --arg dmg "$dmg" --arg full "$full" --arg core "$core" '{full:$full, core:$core, checksums:"SHA256SUMS"} + (if $dmg == "" then {} else {dmg:$dmg} end)') ;;
  v*) product=fennec; version="${tag#v}"
    dmg="Fennec-$version-macos-arm64.dmg"; zip="Fennec-$version-macos-arm64.zip"
    files=("$dmg" "$zip" SHA256SUMS provenance.json)
    latest_files=$(jq -n --arg dmg "$dmg" --arg zip "$zip" '{dmg:$dmg, zip:$zip, checksums:"SHA256SUMS"}') ;;
  *) echo "Unknown tag $tag" >&2; exit 2 ;;
esac
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-nightly\.[0-9]{8}\.[0-9a-f]{12})?$ ]] || { echo "Bad version in $tag" >&2; exit 2; }
channel=latest
if [[ "$version" == *-nightly.* ]]; then
  [[ "$product" == fennec ]] || { echo 'Nightly is only supported for Fennec' >&2; exit 2; }
  test "$(gh release view "$tag" -R "$repo" --json isPrerelease -q .isPrerelease)" = true || { echo 'Nightly must be a prerelease' >&2; exit 1; }
  channel=nightly
  set_latest=1
elif [[ $set_latest == 1 ]]; then
  test "$(gh release view "$tag" -R "$repo" --json isPrerelease -q .isPrerelease)" = false || { echo 'A prerelease cannot become latest' >&2; exit 1; }
fi
test "$(gh release view "$tag" -R "$repo" --json isDraft -q .isDraft)" = false || { echo "$tag is a draft" >&2; exit 1; }

work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/fennec-r2.XXXXXX")
trap 'rm -rf "$work"' EXIT
args=()
for f in "${files[@]}"; do args+=(-p "$f"); done
gh release download "$tag" -R "$repo" -D "$work" "${args[@]}"
cd "$work"
if [[ "$product" == fennec ]]; then
  # Historical releases keep their original artifact names and checksums.
  for name in fennec-server fennec-terminal; do
    if grep -Eq "  $name-linux-(amd64|arm64)\.gz$" SHA256SUMS; then
      files+=("$name-linux-amd64.gz" "$name-linux-arm64.gz")
      gh release download "$tag" -R "$repo" -D "$work" --clobber -p "$name-linux-amd64.gz" -p "$name-linux-arm64.gz"
    fi
  done
fi
for f in "${files[@]}"; do [[ -s "$f" ]] || { echo "Missing $f in $tag" >&2; exit 1; }; done
# Every downloaded file SHA256SUMS lists must match it.
grep -E "  ($(printf '%s|' "${files[@]}" | sed 's/\./\\./g; s/|$//'))$" SHA256SUMS > checked.sums
shasum -a 256 -c checked.sums
for f in "${files[@]}"; do
  [[ "$f" == SHA256SUMS || "$f" == provenance.json || "$f" == *.sha256 ]] || grep -q "  $f$" checked.sums || { echo "$f is not in SHA256SUMS" >&2; exit 1; }
done

# put KEY FILE CONTENT_TYPE [CACHE_CONTROL]
put() {
  if [[ -n "${R2_ACCESS_KEY_ID:-}" ]]; then
    [[ -n "${R2_SECRET_ACCESS_KEY:-}" && -n "${CLOUDFLARE_ACCOUNT_ID:-}" ]] || { echo 'R2_SECRET_ACCESS_KEY and CLOUDFLARE_ACCOUNT_ID are required with R2_ACCESS_KEY_ID' >&2; exit 1; }
    AWS_ACCESS_KEY_ID="$R2_ACCESS_KEY_ID" AWS_SECRET_ACCESS_KEY="$R2_SECRET_ACCESS_KEY" AWS_DEFAULT_REGION=auto \
      aws s3 cp "$2" "s3://$bucket/$1" --endpoint-url "https://$CLOUDFLARE_ACCOUNT_ID.r2.cloudflarestorage.com" \
      --content-type "$3" ${4:+--cache-control "$4"} --only-show-errors
  else
    $wrangler r2 object put "$bucket/$1" --file "$2" --content-type "$3" ${4:+--cache-control "$4"} --remote >/dev/null
  fi
}
type_of() {
  case "$1" in
    *.dmg) echo application/x-apple-diskimage ;;
    *.zip) echo application/zip ;;
    *.gz) echo application/gzip ;;
    *.json) echo application/json ;;
    *) echo text/plain ;;
  esac
}
for f in "${files[@]}"; do
  echo "uploading $product/v$version/$f"
  put "$product/v$version/$f" "$f" "$(type_of "$f")"
done
if [[ $set_latest == 1 ]]; then
  jq -n --arg product "$product" --arg version "$version" --arg tag "$tag" --argjson files "$latest_files" \
    '{product:$product, version:$version, tag:$tag, files:$files}' > latest.json
  put "$product/$channel.json" latest.json application/json no-store
  echo "$product/$channel.json -> $version"
fi

# The standalone fen CLI: stable Fennec releases only.
[[ "$product" == fennec && "$channel" == latest ]] || exit 0
fen_sums="fen-$version-SHA256SUMS"
if ! gh release view "$tag" -R "$repo" --json assets -q '.assets[].name' | grep -qx "$fen_sums"; then
  echo "$tag has no fen CLI archives"
  exit 0
fi
fen_targets=(linux-amd64 linux-arm64 darwin-amd64 darwin-arm64)
fen_files=("$fen_sums")
for target in "${fen_targets[@]}"; do fen_files+=("fen-$version-$target.tar.gz"); done
mkdir fen
args=()
for f in "${fen_files[@]}"; do args+=(-p "$f"); done
gh release download "$tag" -R "$repo" -D fen "${args[@]}"
cd fen
for f in "${fen_files[@]}"; do [[ -s "$f" ]] || { echo "Missing $f in $tag" >&2; exit 1; }; done
for f in "${fen_files[@]:1}"; do grep -q "  $f$" "$fen_sums" || { echo "$f is not in $fen_sums" >&2; exit 1; }; done
shasum -a 256 -c "$fen_sums"
for f in "${fen_files[@]}"; do
  echo "uploading fen/v$version/$f"
  put "fen/v$version/$f" "$f" "$(type_of "$f")"
done
if [[ $set_latest == 1 ]]; then
  jq -n --arg version "$version" --arg tag "$tag" --arg sums "$fen_sums" '{product:"fen", version:$version, tag:$tag,
    files:({checksums:$sums} + ([$ARGS.positional[] | {key:., value:("fen-" + $version + "-" + . + ".tar.gz")}] | from_entries))}' \
    --args "${fen_targets[@]}" > latest.json
  put fen/latest.json latest.json application/json no-store
  echo "fen/latest.json -> $version"
fi
