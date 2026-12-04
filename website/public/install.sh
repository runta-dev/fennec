#!/bin/sh
# Installs the fen CLI (Fennec) from the latest stable release.
#
#   curl -fsSL https://runfennec.com/install.sh | sh
#
# Picks the build for this OS and CPU (Linux or macOS, amd64 or arm64),
# checks it against the release's SHA256SUMS and puts `fen` in ~/.local/bin.
# No sudo and no Go needed. Nightly builds are never installed.
#
# Environment:
#   FEN_INSTALL_DIR   where to put fen (default: $HOME/.local/bin)
#   FEN_VERSION       a specific stable version, e.g. 0.5.28 (default: latest)
#   FEN_DOWNLOAD_URL  download root (default: https://runfennec.com/download/fen)
set -eu

base="${FEN_DOWNLOAD_URL:-https://runfennec.com/download/fen}"
dir="${FEN_INSTALL_DIR:-${HOME:?HOME is not set}/.local/bin}"

fail() { echo "fen install: $*" >&2; exit 1; }

command -v curl >/dev/null 2>&1 || fail "curl is required"
command -v tar >/dev/null 2>&1 || fail "tar is required"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail "unsupported system $(uname -s); fen runs on Linux and macOS" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64 | armv8*) arch=arm64 ;;
  *) fail "unsupported CPU $(uname -m); fen is built for amd64 and arm64" ;;
esac
# A shell running under Rosetta reports x86_64 on an Apple Silicon Mac.
if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null || true)" = 1 ]; then
  arch=arm64
fi

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
  fail "sha256sum or shasum is required to verify the download"
fi

tmp="$(mktemp -d 2>/dev/null || mktemp -d -t fen)"
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' INT TERM

# Downloads retry twice: curl waits out a 429's retry-after (the download
# rate limit, FEN-876) and other transient failures before giving up.
retry="--retry 2"

# Resolve the version once, then fetch everything from that version, so a
# release published mid-install cannot mix files from two versions.
version="${FEN_VERSION:-}"
version="${version#v}"
if [ -z "$version" ]; then
  url="$(curl -fsSL $retry -o /dev/null -w '%{url_effective}' "$base/latest/checksums")" ||
    fail "could not reach $base/latest/checksums"
  version="$(printf '%s\n' "$url" | sed -n 's#.*/v\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)/[^/]*$#\1#p')"
  [ -n "$version" ] || fail "could not tell the latest version from $url"
fi
printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || fail "not a stable version: $version"

archive="fen-$version-$os-$arch.tar.gz"
sums="fen-$version-SHA256SUMS"
echo "Downloading fen $version for $os/$arch"
curl -fsSL $retry -o "$tmp/$sums" "$base/v$version/$sums" || fail "could not download $sums"
# A progress bar only when a person watches; agents capture plain output.
progress=-s
[ -t 2 ] && progress=--progress-bar
curl -fSL $retry "$progress" -o "$tmp/$archive" "$base/v$version/$archive" || fail "could not download $archive"

expected="$(awk -v f="$archive" '$2 == f || $2 == "*" f { print $1; exit }' "$tmp/$sums")"
[ -n "$expected" ] || fail "$archive is not listed in $sums"
actual="$(sha256 "$tmp/$archive")"
[ "$actual" = "$expected" ] || fail "checksum mismatch for $archive (expected $expected, got $actual)"
echo "Verified SHA256 $actual"

mkdir "$tmp/x"
tar -xzf "$tmp/$archive" -C "$tmp/x" || fail "could not unpack $archive"
# 0.5.28 archives hold a bare fen; later ones bin/fen and share/fennec.
if [ ! -f "$tmp/x/bin/fen" ] && [ -f "$tmp/x/fen" ]; then
  mkdir -p "$tmp/x/bin" && mv "$tmp/x/fen" "$tmp/x/bin/fen"
fi
[ -f "$tmp/x/bin/fen" ] || fail "$archive holds no fen binary"
# fen uploads these to the cloud computer; it finds them in ../share/fennec.
share="$dir/../share/fennec"
mkdir -p "$dir" "$share"
for f in "$tmp/x/share/fennec/"*; do
  [ -f "$f" ] || continue
  name="$(basename "$f")"
  cp "$f" "$share/.$name.$$" && chmod 755 "$share/.$name.$$" && mv -f "$share/.$name.$$" "$share/$name"
done
# Stage next to the target, then rename: a running fen is never half-written.
cp "$tmp/x/bin/fen" "$dir/.fen.$$"
chmod 755 "$dir/.fen.$$"
mv -f "$dir/.fen.$$" "$dir/fen"
echo "Installed fen $version to $dir/fen"

case ":${PATH:-}:" in
  *":$dir:"*) ;;
  *)
    echo
    echo "$dir is not in your PATH. For this shell run:"
    echo "  export PATH=\"$dir:\$PATH\""
    echo "and add that line to your shell profile (~/.zshrc, ~/.bashrc) to keep it."
    ;;
esac
echo
echo "Next: fen login"
