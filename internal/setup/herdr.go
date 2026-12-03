package setup

import "fennec/internal/toolpath"

// Herdr Core owns every remote terminal. Pin the official release manifest's
// checksums; never replace a user's recognized different Core version, but
// self-heal truncated/corrupted binaries and stale socket/lock/pid state.
const HerdrSetupScript = `set -eu
` + toolpath.ShellExport + `
base="$HOME/.local/fennec"
bin_dir="$HOME/.local/bin"
herdr_bin="$bin_dir/herdr-core"
state_dir="${XDG_STATE_HOME:-$HOME/.local/state}/herdr-core/default"
mkdir -p "$base" "$bin_dir"

clean_stale_herdr_state() {
 if [ -d "$state_dir" ]; then
  rm -f "$state_dir"/*.sock "$state_dir"/*.pid "$state_dir/core.lock"
 fi
}

ensure_herdr_running() {
 if ! "$herdr_bin" server status >/dev/null 2>&1; then
  if ! "$herdr_bin" server start >/dev/null 2>&1; then
   clean_stale_herdr_state
   "$herdr_bin" server start >/dev/null
  fi
 fi
 if ! "$herdr_bin" ls --json >/dev/null 2>&1; then
  "$herdr_bin" server stop >/dev/null 2>&1 || true
  clean_stale_herdr_state
  "$herdr_bin" server start >/dev/null
  "$herdr_bin" ls --json >/dev/null
 fi
}

need_install=1
if [ -e "$herdr_bin" ] || [ -L "$herdr_bin" ]; then
 actual=""
 if [ -x "$herdr_bin" ]; then
  actual=$("$herdr_bin" --version 2>/dev/null || true)
 fi
 case "$actual" in
  'hc 0.1.18')
   if ensure_herdr_running; then
    need_install=0
   else
    rm -f "$herdr_bin"
    clean_stale_herdr_state
   fi
   ;;
  'hc '*)
   echo 'existing Herdr Core version requires compatibility review' >&2
   exit 69
   ;;
  *)
   # Corrupted, truncated, or non-executable binary from an interrupted setup.
   rm -f "$herdr_bin"
   clean_stale_herdr_state
   ;;
 esac
fi

if [ "$need_install" -eq 0 ]; then
 exit 0
fi

case "$(uname -m)" in
 x86_64) arch=x86_64; sum=5b2f97cb4b2a9d7a6b2cc5942628203ed9fbb7cc0c2b4b09ad8a6f5648e246b7 ;;
 aarch64|arm64) arch=aarch64; sum=cf33393cf950bb763734dc3e16610ab9daf8492391a4ef0de56026cd7f752853 ;;
 *) exit 69 ;;
esac

rm -rf "$base"/herdr-download.* "$bin_dir"/.herdr-core.tmp.*
work=$(mktemp -d "$base/herdr-download.XXXXXX")
staged="$bin_dir/.herdr-core.tmp.$$"
trap 'rm -rf "$work" "$staged"' EXIT
curl --fail --silent --show-error --location --max-time 180 "https://releases.herdr.dev/core/0.1.18/herdr-core-linux-$arch.tar.gz" -o "$work/core.tar.gz"
printf '%s  %s\n' "$sum" "$work/core.tar.gz" | sha256sum -c -
tar -xzf "$work/core.tar.gz" -C "$work"
test "$("$work/herdr-core" --version)" = 'hc 0.1.18'
chmod 755 "$work/herdr-core"
cp "$work/herdr-core" "$staged"
chmod 755 "$staged"
mv -f "$staged" "$herdr_bin"
trap 'rm -rf "$work"' EXIT
if [ ! -e "$bin_dir/hc" ]; then ln -sfn herdr-core "$bin_dir/hc"; fi
` + toolpath.ShellExport + `
if ! "$herdr_bin" server status >/dev/null 2>&1; then
 clean_stale_herdr_state
fi
ensure_herdr_running
`
