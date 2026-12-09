#!/bin/bash
# Builds the standalone fen CLI archives that ship with every stable release:
#
#   fen-<version>-<os>-<arch>.tar.gz    bin/fen for linux/darwin x
#                                       amd64/arm64, and share/fennec/ with
#                                       the Linux terminal service fen
#                                       installs on the cloud computer
#   fen-<version>-notarization.json     Apple's verdict on the darwin binaries
#   fen-<version>-SHA256SUMS            digests of the archives
#
# website/public/install.sh installs these; /download/fen/latest/<os>-<arch>
# serves the newest stable one (website/deploy/worker.js).
#
# Windows is not built: the daemon `fen` starts relies on Unix process groups,
# flock, O_NOFOLLOW and Unix sockets, and the credential file is checked by
# Unix permission bits, so a Windows binary does not compile (FEN-540).
#
# The darwin binaries are signed with Developer ID (hardened runtime, secure
# timestamp) and notarized. A bare Mach-O cannot be stapled; Gatekeeper finds
# its ticket online, and binaries fetched with curl carry no quarantine flag.
#
# usage: package-fen-cli.sh [--unsigned] [--source DIR] [--out DIR]
# Environment:
#   FENNEC_VERSION            x.y.z (required)
#   Signing, either reused from package-release-macos.sh:
#     FENNEC_SIGN_IDENTITY, FENNEC_SIGN_KEYCHAIN, FEN_CLI_NOTARY_KEY (a .p8
#     path), APPLE_NOTARY_KEY_ID, APPLE_NOTARY_ISSUER_ID
#   or set up here from the errand apple-release secrets:
#     APPLE_CERTIFICATE_BASE64, APPLE_CERTIFICATE_PASSWORD,
#     APPLE_NOTARY_KEY_BASE64, APPLE_NOTARY_KEY_ID, APPLE_NOTARY_ISSUER_ID
# --unsigned builds every archive without signing (any OS; for tests and
# package-release-macos.sh --dry-run). It is never published.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
source_dir="$here/.."
out_dir=release
signed=1
while [[ $# -gt 0 ]]; do
  case "$1" in
    --unsigned) signed=0 ;;
    --source) source_dir="$2"; shift ;;
    --out) out_dir="$2"; shift ;;
    *) echo 'usage: package-fen-cli.sh [--unsigned] [--source DIR] [--out DIR]' >&2; exit 2 ;;
  esac
  shift
done
version="${FENNEC_VERSION:-}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'FENNEC_VERSION must be a stable x.y.z version' >&2; exit 1; }
targets=(linux-amd64 linux-arm64 darwin-amd64 darwin-arm64)
mkdir -p "$out_dir"
out_dir="$(cd "$out_dir" && pwd)"
source_dir="$(cd "$source_dir" && pwd)"
work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/fen-cli.XXXXXX")
keychain=""
original_keychains=()
cleanup() {
  if [[ -n "$keychain" ]]; then
    security list-keychains -d user -s "${original_keychains[@]}" >/dev/null 2>&1 || true
    security delete-keychain "$keychain" >/dev/null 2>&1 || true
  fi
  rm -rf "$work"
}
trap cleanup EXIT
umask 022

if [[ $signed == 1 ]]; then
  [[ "$(uname -s)" == Darwin ]] || { echo 'Signing needs macOS; use --unsigned elsewhere' >&2; exit 1; }
  for name in APPLE_NOTARY_KEY_ID APPLE_NOTARY_ISSUER_ID; do
    [[ -n "${!name:-}" ]] || { echo "Missing $name" >&2; exit 1; }
  done
  identity="${FENNEC_SIGN_IDENTITY:-}"
  sign_keychain="${FENNEC_SIGN_KEYCHAIN:-}"
  notary_key="${FEN_CLI_NOTARY_KEY:-}"
  if [[ -z "$identity" ]]; then
    for name in APPLE_CERTIFICATE_BASE64 APPLE_CERTIFICATE_PASSWORD APPLE_NOTARY_KEY_BASE64; do
      [[ -n "${!name:-}" ]] || { echo "Missing $name" >&2; exit 1; }
    done
    while IFS= read -r entry; do
      entry="${entry#*\"}"; entry="${entry%\"*}"
      [[ -z "$entry" ]] || original_keychains+=("$entry")
    done < <(security list-keychains -d user)
    (umask 077
      printf '%s' "$APPLE_CERTIFICATE_BASE64" | base64 --decode > "$work/certificate.p12"
      printf '%s' "$APPLE_NOTARY_KEY_BASE64" | base64 --decode > "$work/notary.p8")
    notary_key="$work/notary.p8"
    password=$(openssl rand -hex 24)
    keychain="$work/signing.keychain-db"
    security create-keychain -p "$password" "$keychain"
    security set-keychain-settings -lut 21600 "$keychain"
    security unlock-keychain -p "$password" "$keychain"
    security import "$work/certificate.p12" -k "$keychain" -P "$APPLE_CERTIFICATE_PASSWORD" -T /usr/bin/codesign -T /usr/bin/security >/dev/null
    rm -f "$work/certificate.p12"
    security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$password" "$keychain" >/dev/null
    security list-keychains -d user -s "$keychain" "${original_keychains[@]}"
    identity=$(security find-identity -v -p codesigning "$keychain" | awk '/"Developer ID Application:/{print $2;exit}')
    [[ "$identity" =~ ^[0-9A-Fa-f]{40}$ ]] || { echo 'Developer ID Application identity missing' >&2; exit 1; }
    sign_keychain="$keychain"
  fi
  [[ -n "$sign_keychain" && -s "$notary_key" ]] || { echo 'FENNEC_SIGN_KEYCHAIN and FEN_CLI_NOTARY_KEY are required with FENNEC_SIGN_IDENTITY' >&2; exit 1; }
fi

# The cloud computer runs Fennec's Linux terminal service, which fen uploads
# while preparing it; every archive carries both architectures, as the app's
# Resources do, in share/fennec beside bin/fen (FEN-540).
mkdir -p "$work/share/fennec"
for arch in amd64 arm64; do
  (cd "$source_dir" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w -X fennec/internal/updater.BuildVersion=$version" -o "$work/share/fennec/fennec-terminal-linux-$arch" ./cmd/fennec-terminal)
done
for target in "${targets[@]}"; do
  os="${target%-*}" arch="${target#*-}"
  mkdir -p "$work/$target"
  # No cgo, and nodynamic keeps the WebP encoder from loading libwebp through
  # purego (which links Linux builds against glibc's loader): the Linux
  # binaries are static and run on glibc and musl (Alpine) alike.
  (cd "$source_dir" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -tags nodynamic -ldflags="-s -w -X fennec/internal/updater.BuildVersion=$version" -o "$work/$target/fen" ./cmd/fen)
done

if [[ $signed == 1 ]]; then
  for target in darwin-amd64 darwin-arm64; do
    codesign --force --options runtime --timestamp --identifier com.runta.fen --keychain "$sign_keychain" --sign "$identity" "$work/$target/fen"
    codesign --verify --strict --verbose=2 "$work/$target/fen"
    codesign -dvv "$work/$target/fen" 2>&1 | grep -q '^Authority=Developer ID Application:' || { echo "$target is not Developer ID signed" >&2; exit 1; }
  done
  mkdir "$work/notarize"
  cp "$work/darwin-amd64/fen" "$work/notarize/fen-darwin-amd64"
  cp "$work/darwin-arm64/fen" "$work/notarize/fen-darwin-arm64"
  ditto -c -k "$work/notarize" "$work/notarize.zip"
  report="$out_dir/fen-$version-notarization.json"
  for attempt in 1 2 3; do
    xcrun notarytool submit "$work/notarize.zip" --key "$notary_key" --key-id "$APPLE_NOTARY_KEY_ID" --issuer "$APPLE_NOTARY_ISSUER_ID" --wait --timeout 30m --output-format json > "$report" && break
    [[ $attempt == 3 ]] && { echo "notarytool submit failed $attempt times" >&2; exit 1; }
    echo "notarytool submit failed (attempt $attempt), retrying in $((attempt * 10))s" >&2
    sleep $((attempt * 10))
  done
  [[ "$(plutil -extract status raw -o - "$report")" == Accepted ]] || { echo 'Apple notarization of fen was not accepted' >&2; cat "$report" >&2; exit 1; }
  # The ticket is online only: ask Apple's service, as Gatekeeper would.
  for target in darwin-amd64 darwin-arm64; do
    for attempt in 1 2 3 4 5 6; do
      codesign --verify --strict -R=notarized --check-notarization "$work/$target/fen" && break
      [[ $attempt == 6 ]] && { echo "$target has no notarization ticket" >&2; exit 1; }
      sleep 20
    done
  done
fi

archives=()
for target in "${targets[@]}"; do
  archive="fen-$version-$target.tar.gz"
  mkdir -p "$work/stage-$target/bin" "$work/stage-$target/share/fennec"
  install -m 0755 "$work/$target/fen" "$work/stage-$target/bin/fen"
  install -m 0755 "$work/share/fennec/"fennec-terminal-linux-* "$work/stage-$target/share/fennec/"
  # COPYFILE_DISABLE keeps macOS tar from adding AppleDouble files.
  COPYFILE_DISABLE=1 tar -C "$work/stage-$target" -czf "$out_dir/$archive" bin share
  archives+=("$archive")
done
(cd "$out_dir" && if command -v sha256sum >/dev/null; then sha256sum "${archives[@]}"; else shasum -a 256 "${archives[@]}"; fi > "fen-$version-SHA256SUMS")
# Read the archives back: each holds one executable fen of the right platform.
for target in "${targets[@]}"; do
  mkdir "$work/check-$target"
  tar -C "$work/check-$target" -xzf "$out_dir/fen-$version-$target.tar.gz"
  [[ -x "$work/check-$target/bin/fen" && -x "$work/check-$target/share/fennec/fennec-terminal-linux-amd64" && -x "$work/check-$target/share/fennec/fennec-terminal-linux-arm64" ]] || { echo "Bad archive for $target" >&2; exit 1; }
  if [[ $signed == 1 && $target == darwin-* ]]; then codesign --verify --strict "$work/check-$target/bin/fen"; fi
done
host="$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')"
if [[ -x "$work/check-$host/bin/fen" ]]; then
  usage=$("$work/check-$host/bin/fen" --help 2>&1 || true)
  [[ "$usage" == *'fen login'* ]] || { echo "fen from the $host archive does not run" >&2; exit 1; }
fi
ls -l "$out_dir"/fen-"$version"-*
