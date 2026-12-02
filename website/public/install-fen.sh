#!/bin/sh
set -eu

REPO="${FENNEC_REPO:-runta-dev/fennec}"
TAG="${FENNEC_CLI_TAG:-fen-cli-latest}"
DEST_DIR="${FENNEC_BIN_DIR:-$HOME/.local/bin}"
DEST="$DEST_DIR/fen"

detect_os() {
  case "$(uname -s)" in
    Linux) echo "linux" ;;
    Darwin) echo "darwin" ;;
    *) return 1 ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    arm64|aarch64) echo "arm64" ;;
    *) return 1 ;;
  esac
}

verify_sha256() {
  file="$1"
  expected="$2"
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$file" | awk '{print $1}')"
  else
    return 0
  fi
  [ "$actual" = "$expected" ]
}

install_prebuilt() {
  os="$(detect_os)" || return 1
  arch="$(detect_arch)" || return 1
  asset="fen-${os}-${arch}"
  base="https://github.com/${REPO}/releases/download/${TAG}"
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT INT TERM

  curl -fsSL "${base}/${asset}" -o "${tmp}/${asset}" || return 1
  if curl -fsSL "${base}/SHA256SUMS" -o "${tmp}/SHA256SUMS" 2>/dev/null; then
    expected="$(awk -v name="$asset" '$2 == name { print $1; exit }' "${tmp}/SHA256SUMS")"
    if [ -n "$expected" ] && ! verify_sha256 "${tmp}/${asset}" "$expected"; then
      echo "fen: checksum mismatch for ${asset}" >&2
      return 1
    fi
  fi

  mkdir -p "$DEST_DIR"
  chmod 0755 "${tmp}/${asset}"
  mv -f "${tmp}/${asset}" "$DEST"
  rm -rf "$tmp"
  trap - EXIT INT TERM
  echo "Installed fen (${os}/${arch}) to ${DEST}"
}

install_from_source() {
  if ! command -v go >/dev/null 2>&1 || ! command -v git >/dev/null 2>&1; then
    echo "fen: prebuilt binary unavailable and go/git not found for source fallback" >&2
    return 1
  fi
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT INT TERM
  git clone --depth 1 "https://github.com/${REPO}.git" "${tmp}/fennec"
  mkdir -p "$DEST_DIR"
  (cd "${tmp}/fennec" && go build -trimpath -o "$DEST" ./cmd/fen)
  chmod 0755 "$DEST"
  rm -rf "$tmp"
  trap - EXIT INT TERM
  echo "Built fen from source to ${DEST}"
}

if install_prebuilt; then
  exit 0
fi

echo "fen: prebuilt binary unavailable; falling back to source build..." >&2
install_from_source
