#!/bin/bash
set -euo pipefail
app="$1"
version="$2"
[[ -d "$app" ]]
app=$(cd "$app" && pwd)
go run ./cmd/check-bundle-permissions "$app"
[[ "$(/usr/libexec/PlistBuddy -c 'Print CFBundleIdentifier' "$app/Contents/Info.plist")" == com.runta.fennec ]]
[[ "$(/usr/libexec/PlistBuddy -c 'Print CFBundlePackageType' "$app/Contents/Info.plist")" == APPL ]]
[[ "$(/usr/libexec/PlistBuddy -c 'Print LSMinimumSystemVersion' "$app/Contents/Info.plist")" == 13.0 ]]
[[ "$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' "$app/Contents/Info.plist")" == "$version" ]]
# Fennec Terminal (FENNEC_BUILD_DESKTOP=1) is all or nothing; releases set
# FENNEC_REQUIRE_DESKTOP=1 so a bundle without it cannot ship.
if [[ "${FENNEC_REQUIRE_DESKTOP:-0}" == 1 && ! -e "$app/Contents/MacOS/fennec-desktop" ]]; then
  echo 'Fennec Terminal (Contents/MacOS/fennec-desktop) is missing' >&2; exit 1
fi
if [[ -e "$app/Contents/MacOS/fennec-desktop" ]]; then
  [[ -x "$app/Contents/MacOS/hc" && -x "$app/Contents/Resources/fennec-hc" && -x "$app/Contents/Resources/fennec-hc-local" ]]
  for binary in fennec-desktop hc; do
    lipo -archs "$app/Contents/MacOS/$binary" | grep -qw arm64
    codesign --verify --strict "$app/Contents/MacOS/$binary"
  done
else
  [[ ! -e "$app/Contents/MacOS/hc" && ! -e "$app/Contents/Resources/fennec-hc" && ! -e "$app/Contents/Resources/fennec-hc-local" ]]
fi
for binary in Fennec fennec-daemon fennec-credentials fennec-clipboard; do
  [[ -x "$app/Contents/MacOS/$binary" ]]
  lipo -archs "$app/Contents/MacOS/$binary" | grep -qw arm64
  codesign --verify --strict "$app/Contents/MacOS/$binary"
  minimum=$(xcrun vtool -show-build "$app/Contents/MacOS/$binary" | awk '$1 == "minos" || $1 == "version" {print $2;exit}')
  awk -v version="$minimum" 'BEGIN { n=split(version,v,"."); exit !(n>=2 && (v[1]<13 || (v[1]==13 && v[2]==0))) }' || { echo "$binary requires macOS $minimum; expected macOS 13.0 or earlier" >&2; exit 1; }
done
for arch in amd64 arm64; do
  [[ -s "$app/Contents/Resources/fennec-terminal-linux-$arch" ]]
  file "$app/Contents/Resources/fennec-terminal-linux-$arch" | grep -q ELF
done
[[ -s "$app/Contents/Resources/UI/index.html" ]]
[[ -s "$app/Contents/Resources/UI/translations.json" ]]
[[ -s "$app/Contents/Resources/UI/locale-data.js" ]]
[[ -s "$app/Contents/Resources/control-build-id" ]]
for notice in THIRD_PARTY_NOTICES.md magpie-MIT.txt; do
  [[ -s "$app/Contents/Resources/licenses/$notice" ]]
done
# Fennec CUA and Chromium ship separately, never inside Fennec.app.
[[ ! -e "$app/Contents/Helpers" && ! -e "$app/Contents/MacOS/fennec-cua" ]]
# Test/preview pages and Go embed sources must not ship inside Resources/UI.
[[ ! -e "$app/Contents/Resources/UI/wrapped-dialog-preview.html" && ! -e "$app/Contents/Resources/UI/browser_assets.go" ]]
# Release bundles must not carry internal QA/benchmark harnesses (FEN-912).
if [[ "${FENNEC_RELEASE:-0}" == 1 ]]; then
  if strings "$app/Contents/MacOS/Fennec" | grep -qE 'FENNEC_MENUBAR_BENCH|MenubarBenchDelegate'; then
    echo 'Release Fennec binary unexpectedly contains MenubarBench harness' >&2; exit 1
  fi
  if [[ -e "$app/Contents/MacOS/fennec-desktop" ]]; then
    if strings "$app/Contents/MacOS/fennec-desktop" | grep -qE '/tmp/fennec-desktop-bench|FEN-87 fullscreen|pasteboardWithUniqueName|FENNEC_PREVIEW_SIZE'; then
      echo 'Release fennec-desktop binary unexpectedly contains QA/bench harness' >&2; exit 1
    fi
  fi
fi
# components.json (read by incremental updates) must describe this bundle.
go run ./cmd/release-components verify -app "$app"
codesign --verify --deep --strict "$app"
# Verify designated requirement stability and single-identity signing across all
# bundled executables so macOS TCC / Keychain / Login Items recognize updates as
# the same application and mixed-signature bundles cannot ship (FEN-531, FEN-575).
app_sig=$(codesign -dvv "$app" 2>&1)
printf '%s\n' "$app_sig" | grep -q '^Identifier=com\.runta\.fennec$' || {
  echo "Unexpected code-signing identifier for $app: $app_sig" >&2; exit 1
}
if ! printf '%s\n' "$app_sig" | grep -q '^Signature=adhoc$'; then
  app_dr=$(codesign -dr - "$app" 2>&1)
  printf '%s\n' "$app_dr" | grep -Fq 'identifier "com.runta.fennec"' || {
    echo "Unexpected designated requirement for $app: $app_dr" >&2; exit 1
  }
  app_team=$(printf '%s\n' "$app_sig" | awk -F= '/^TeamIdentifier=/{print $2; exit}')
  app_authority=$(printf '%s\n' "$app_sig" | awk -F= '/^Authority=/{print $2; exit}')
  expected_team="${FENNEC_EXPECTED_TEAM_ID:-4J499G24H7}"
  if [[ "$app_authority" == "Developer ID Application:"* ]]; then
    [[ "$app_team" == "$expected_team" ]] || {
      echo "Unexpected Developer ID TeamIdentifier=$app_team (expected $expected_team)" >&2; exit 1
    }
    printf '%s\n' "$app_dr" | grep -Fq "certificate leaf[subject.OU] = \"$expected_team\"" || {
      echo "Designated requirement missing stable TeamIdentifier $expected_team: $app_dr" >&2; exit 1
    }
  fi
  cert_work=$(mktemp -d "${TMPDIR:-/tmp}/fennec-verify-certs.XXXXXX")
  trap 'rm -rf "$cert_work"' EXIT
  leaf_sha() {
    local target="$1" prefix="$cert_work/cert"
    rm -f "$prefix"*
    codesign -d --extract-certificates="$prefix" "$target" >/dev/null 2>&1
    [[ -s "${prefix}0" ]] || return 1
    shasum -a 256 "${prefix}0" | awk '{print $1}'
  }
  app_leaf=$(leaf_sha "$app")
  check_bins=(Fennec fen fennec-credentials fennec-clipboard)
  if [[ -e "$app/Contents/MacOS/fennec-desktop" ]]; then
    check_bins+=(fennec-desktop hc)
  fi
  for binary in "${check_bins[@]}"; do
    bin_path="$app/Contents/MacOS/$binary"
    bin_team=$(codesign -dvv "$bin_path" 2>&1 | awk -F= '/^TeamIdentifier=/{print $2; exit}')
    bin_leaf=$(leaf_sha "$bin_path")
    [[ "$bin_team" == "$app_team" && "$bin_leaf" == "$app_leaf" ]] || {
      echo "Signing identity mismatch for $binary (team=$bin_team leaf=$bin_leaf; expected team=$app_team leaf=$app_leaf)" >&2; exit 1
    }
  done
  rm -rf "$cert_work"
  trap - EXIT
fi
"$app/Contents/MacOS/fennec-daemon" help >/dev/null
"$app/Contents/MacOS/fen" install --check | jq -e '(.source | ascii_downcase | endswith(".app")) and (.application | ascii_downcase | endswith(".app")) and (.required | type == "boolean")' >/dev/null
printf 'Verified Fennec %s (arm64)\n' "$version"
