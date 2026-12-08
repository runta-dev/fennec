#!/bin/sh
set -eu
# Application contents are public software, even when the release caller uses
# umask 077 to protect its signing material outside the bundle.
umask 022
cd "$(dirname "$0")/.."
app="${FENNEC_BUILD_DIR:-$PWD/build}/Fennec.app"
identity="${FENNEC_SIGN_IDENTITY:-Fennec Local Development}"
deployment_target=13.0
swift_target="$(uname -m)-apple-macos$deployment_target"
sign_keychain="${FENNEC_SIGN_KEYCHAIN:-$HOME/Library/Keychains/login.keychain-db}"
# Optional unlock password file for a dedicated signing keychain. Such a
# keychain auto-locks after its idle timeout (5 min on Jarvis), and a batch can
# wait longer than that for a build slot or the release compile, so unlock it
# right before each codesign (FEN-1195: errSecInternalComponent).
sign_keychain_password_file="${FENNEC_SIGN_KEYCHAIN_PASSWORD_FILE:-}"
# One build timestamp shared by bundle metadata and every version label.
build_stamp=$(TZ=Asia/Singapore date +%m%d%H%M | sed 's/^0*//')
# Local builds say so in their version; release packaging passes FENNEC_RELEASE=1.
dev_suffix=-dev
qa_build="${FENNEC_QA:-1}"
if [ "${FENNEC_RELEASE:-0}" = 1 ]; then
  dev_suffix=
  qa_build=0
fi
app_version="${FENNEC_VERSION:-0.3.$build_stamp$dev_suffix}"
build_number="${FENNEC_BUILD_NUMBER:-1}"
printf '%s\n' "$app_version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-dev|-nightly\.[0-9]{8}\.[0-9a-f]{12})?$' || { echo 'Invalid FENNEC_VERSION' >&2; exit 1; }
printf '%s\n' "$build_number" | grep -Eq '^[0-9]+$' || { echo 'Invalid FENNEC_BUILD_NUMBER' >&2; exit 1; }
if [ "${FENNEC_RELEASE:-0}" = 1 ] && [ "$identity" = - ]; then
  echo "Release builds require FENNEC_SIGN_IDENTITY (Developer ID Application)." >&2
  exit 1
fi
if [ "$identity" != - ]; then
  # Resolve to one valid identity before touching an existing application.
  identity=$(security find-identity "$sign_keychain" | go run ./cmd/signing-identity "$identity")
fi
sign_artifact() {
  artifact="$1"
  shift
  if [ "$identity" = - ]; then
    codesign --force --sign - "$@" "$artifact"
  else
    if [ -n "$sign_keychain_password_file" ]; then
      security unlock-keychain -p "$(cat "$sign_keychain_password_file")" "$sign_keychain"
    fi
    codesign --force --options runtime --timestamp --keychain "$sign_keychain" --sign "$identity" "$@" "$artifact"
  fi
}
# Always build the daemon from the same source snapshot as the native shell.
# Alternatively accept an explicit cross-built artifact from the dev machine.
mkdir -p "$app/Contents/MacOS"
helper_cache="$PWD/build/credential-helper-cache"
helper_source=$(shasum -a 256 native/macos/CredentialHelper.swift | cut -d ' ' -f 1)
helper_key=$(printf '%s' "$identity:$helper_source:$swift_target" | shasum -a 256 | cut -d ' ' -f 1)
helper="$helper_cache/$helper_key/fennec-credentials"
if [ ! -f "$helper" ]; then
  mkdir -p "$helper_cache/$helper_key"
  swiftc -target "$swift_target" native/macos/CredentialHelper.swift -o "$helper" -framework Security
  sign_artifact "$helper"
fi
codesign --verify --strict "$helper"
cp "$helper" "$app/Contents/MacOS/fennec-credentials"
swiftc -target "$swift_target" native/macos/ClipboardHelper.swift -o "$app/Contents/MacOS/fennec-clipboard" -framework AppKit
sign_artifact "$app/Contents/MacOS/fennec-clipboard"
mkdir -p "$app/Contents/Resources"
go run ./cmd/fennec-terminal protocol-version > "$app/Contents/Resources/terminal-protocol-version"
for remote_arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH="$remote_arch" go build -buildvcs=false -trimpath -ldflags="-s -w -X fennec/internal/updater.BuildVersion=$app_version" -o "$app/Contents/Resources/fennec-terminal-linux-$remote_arch" ./cmd/fennec-terminal
done
if [ -n "${FENNEC_DAEMON_BINARY:-}" ]; then
  test -f "$FENNEC_DAEMON_BINARY"
  cp "$FENNEC_DAEMON_BINARY" "$app/Contents/MacOS/fen"
elif [ -f "$app/Contents/MacOS/fennec-daemon" ]; then
  echo "Set FENNEC_DAEMON_BINARY to a freshly cross-built daemon; refusing silent reuse." >&2
  exit 1
else
  echo "FENNEC_DAEMON_BINARY is required to package a complete application." >&2
  exit 1
fi
ln -sfn fen "$app/Contents/MacOS/fennec-daemon"
# Removed UI features must not survive in a reused staging bundle.
rm -rf "$app/Contents/Resources/UI"
mkdir -p "$app/Contents/Resources/UI"
cp -R native/macos/UI/. "$app/Contents/Resources/UI/"
rm -f "$app/Contents/Resources/UI/wrapped-dialog-preview.html" "$app/Contents/Resources/UI/browser_assets.go"
english_source="$(dirname "$app")/FennecEnglish.swift"
go run ./cmd/build-locales native/macos/UI/translations.json "$app/Contents/Resources/UI/locale-data.js" "$english_source"
if [ "$qa_build" = 1 ]; then
  swiftc -DFENNEC_QA -target "$swift_target" native/macos/Fennec.swift native/macos/MenubarBench.swift native/macos/ControlClient.swift native/macos/PlatformAdapter.swift native/macos/TerminalPTY.swift native/macos/DesktopWindow.swift native/macos/PopupPlacement.swift native/macos/Localization.swift native/macos/LicenseWindow.swift native/macos/HostMetrics.swift native/macos/HangWatch.swift "$english_source" -o "$app/Contents/MacOS/Fennec" -framework AppKit -framework WebKit -framework Security -framework SystemConfiguration
else
  swiftc -target "$swift_target" native/macos/Fennec.swift native/macos/ControlClient.swift native/macos/PlatformAdapter.swift native/macos/TerminalPTY.swift native/macos/DesktopWindow.swift native/macos/PopupPlacement.swift native/macos/Localization.swift native/macos/LicenseWindow.swift native/macos/HostMetrics.swift native/macos/HangWatch.swift "$english_source" -o "$app/Contents/MacOS/Fennec" -framework AppKit -framework WebKit -framework Security -framework SystemConfiguration
fi
cp native/macos/AppIcon.icns "$app/Contents/Resources/AppIcon.icns"
# FEN-804: Assets.car is native/macos/AppIcon.icon compiled by actool (Xcode 26+),
# with the iOS dark icon as its dark appearance. macOS 26+ reads it through
# CFBundleIconName, so Finder, Launchpad and a pinned Dock item follow the system
# appearance; older macOS keeps CFBundleIconFile's AppIcon.icns.
cp native/macos/Assets.car "$app/Contents/Resources/Assets.car"
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.runta.fennec</string>
<key>CFBundleName</key><string>Fennec</string>
<key>CFBundleURLTypes</key><array><dict><key>CFBundleURLName</key><string>com.runta.fennec.billing</string><key>CFBundleURLSchemes</key><array><string>fennec</string></array><key>CFBundleTypeRole</key><string>Viewer</string></dict></array>
<key>CFBundleIconFile</key><string>AppIcon</string>
<key>CFBundleIconName</key><string>AppIcon</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSMinimumSystemVersion</key><string>$deployment_target</string>
<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
<key>CFBundleExecutable</key><string>Fennec</string>
<key>CFBundleVersion</key><string>$build_number</string>
<key>CFBundleShortVersionString</key><string>$app_version</string>
<key>LSUIElement</key><true/>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
rm -rf "$app/Contents/Resources/licenses"
mkdir -p "$app/Contents/Resources/licenses"
cp docs/licenses/magpie-MIT.txt docs/licenses/codex-Apache-2.0.txt docs/licenses/klauspost-compress-LICENSE.txt THIRD_PARTY_NOTICES.md "$app/Contents/Resources/licenses/"
cp docs/licenses/webp-MIT.txt docs/licenses/libwebp-BSD.txt docs/licenses/purego-Apache-2.0.txt docs/licenses/chai2010-webp-BSD.txt "$app/Contents/Resources/licenses/"
cp docs/licenses/syntect-MIT.txt "$app/Contents/Resources/licenses/"
# The Fennec Terminal window: native on GPUI, with herdr-app's terminal core
# (desktop/, Apache-2.0, see desktop/UPSTREAM.md). Building it needs Rust,
# Zig 0.16 and two submodules (desktop/README.md), so it is opt-in:
# FENNEC_BUILD_DESKTOP=1. Without it the bundle carries no Fennec Terminal and
# the setting that opens it stays hidden; a reused staging bundle must not keep
# an earlier build's window binaries or shims.
if [ "${FENNEC_BUILD_DESKTOP:-0}" = 1 ]; then
  git submodule update --init --depth 1 desktop/vendor/ghostty
  git submodule update --init --recursive --depth 1 desktop/vendor/herdr-core
  if [ "$qa_build" = 1 ]; then
    (cd desktop && PATH="$HOME/.cargo/bin:$HOME/.local/bin:$PATH" cargo build --release --locked --features qa)
  else
    (cd desktop && PATH="$HOME/.cargo/bin:$HOME/.local/bin:$PATH" cargo build --release --locked)
  fi
  # herdr-core for the window's local shell tabs (Fennec's own instance, HC_SESSION=fennec).
  (cd desktop/vendor/herdr-core && PATH="$HOME/.cargo/bin:$HOME/.local/bin:$PATH" cargo build --release --locked -p herdr-core)
  cp desktop/vendor/herdr-core/target/release/herdr-core "$app/Contents/MacOS/hc"
  # One herdr-core release everywhere (FEN-930): the bundled core must be the
  # one desktop/distribution/core-version pins, which the cloud installs too.
  core_pin=$(tr -d '[:space:]' < desktop/distribution/core-version)
  bundled_core=$("$app/Contents/MacOS/hc" --version)
  if [ "$bundled_core" != "hc $core_pin" ]; then
    echo "bundled herdr-core is '$bundled_core' but desktop/distribution/core-version pins $core_pin; move the submodule and the pin together" >&2
    exit 1
  fi
  sign_artifact "$app/Contents/MacOS/hc"
  install -m 755 desktop/fennec-hc-local "$app/Contents/Resources/fennec-hc-local"
  cp desktop/target/release/fennec-desktop "$app/Contents/MacOS/fennec-desktop"
  sign_artifact "$app/Contents/MacOS/fennec-desktop"
  install -m 755 desktop/fennec-hc "$app/Contents/Resources/fennec-hc"
  cp internal/desktopactivity/assets/task-done.wav "$app/Contents/Resources/fennec-task-done.wav"
  rm -f "$app/Contents/Resources/fennec-message.wav"
  rm -f "$app/Contents/Resources/fennec-done.mp3"
  cp desktop/LICENSE "$app/Contents/Resources/licenses/herdr-app-Apache-2.0.txt"
  cp desktop/licenses/LobeHub-icons.txt "$app/Contents/Resources/licenses/LobeHub-icons-MIT.txt"
  cp desktop/THIRD-PARTY-NOTICES "$app/Contents/Resources/licenses/herdr-app-THIRD-PARTY-NOTICES.txt"
  cp desktop/vendor/herdr-core/LICENSE "$app/Contents/Resources/licenses/herdr-core-Apache-2.0.txt"
else
  for old_desktop_artifact in "$app/Contents/MacOS/fennec-desktop" "$app/Contents/MacOS/hc" "$app/Contents/Resources/fennec-hc" "$app/Contents/Resources/fennec-hc-local" \
    "$app/Contents/Resources/fennec-done.mp3" "$app/Contents/Resources/fennec-message.wav" "$app/Contents/Resources/fennec-task-done.wav" \
    "$app/Contents/Resources/licenses/herdr-app-Apache-2.0.txt" "$app/Contents/Resources/licenses/LobeHub-icons-MIT.txt" \
    "$app/Contents/Resources/licenses/herdr-app-THIRD-PARTY-NOTICES.txt" "$app/Contents/Resources/licenses/herdr-core-Apache-2.0.txt"; do
    if [ -e "$old_desktop_artifact" ]; then rm "$old_desktop_artifact"; fi
  done
fi
rm -rf "$app/Contents/Helpers"
rm -f "$app/Contents/Resources/components.json"
/bin/chmod -R -P a+rX,go-w "$app"
if [ -f "$app/Contents/MacOS/fennec-daemon" ]; then
  # Keep the stable helper byte-identical: the daemon satisfies the same
  # certificate+identifier requirement already used for the native shell.
  sign_artifact "$app/Contents/MacOS/fen" --identifier com.runta.fennec
fi
shasum -a 256 "$app/Contents/MacOS/fen" | cut -d ' ' -f 1 > "$app/Contents/Resources/control-build-id"
# Keep lock descriptors closed as defense in depth: FEN-1092 found an hc server
# started by describe-control holding a build slot for two days. FEN-1095 makes
# description read-only; still do not pass build locks to the contract checker.
# Descriptors: 6 artifact, 7/8 pool and install, 9 build slot.
go run ./cmd/check-control-contract "$app" native/macos/Fennec.swift native/macos/ControlClient.swift native/macos/DesktopWindow.swift 6>&- 7>&- 8>&- 9>&-
sign_artifact "$app"
printf '%s\n' "$app"
