package setup

import (
	"strings"

	"fennec/desktop/distribution"
	"fennec/internal/toolpath"
)

// HerdrCoreVersion is the herdr-core (hc) release every Fennec computer runs.
// Its one source is desktop/distribution/core-version, which Desktop and the
// Fennec.app build read too.
var HerdrCoreVersion = distribution.CoreVersion()

// herdrCoreSums are the SHA-256 checksums of the official Linux archives, from
// https://releases.herdr.dev/core/<version>/manifest.json. A version bump must
// add its entry (TestHerdrCorePinHasChecksums).
var herdrCoreSums = map[string]struct{ X86_64, Aarch64 string }{
	"0.1.21": {
		X86_64:  "78424755c10a40dde38a0bdb55c20ac19706e9ae05ed68fc2acf1fcff0d941c1",
		Aarch64: "e844a2bfab48a226097679d076bc83042fe57fccef5387ef802e5b24e78b529a",
	},
}

// HerdrSetupScript installs and starts the pinned Herdr Core, which owns every
// remote terminal. It verifies the release archive's checksum; never replaces a
// user's newer or unrecognized Core, but self-heals truncated/corrupted
// binaries and stale socket/lock/pid state.
//
// An older Core is upgraded in place without ending terminals: the new binary
// is swapped in atomically and `hc server restart` hands the running terminals
// over, because they live in the holder process, not the core. Stale-state
// cleanup (which would orphan a holder) only runs when no core answers.
var HerdrSetupScript = herdrSetupScript(HerdrCoreVersion)

func herdrSetupScript(version string) string {
	sums := herdrCoreSums[version]
	return strings.NewReplacer(
		"{{VERSION}}", version,
		"{{SUM_X86_64}}", sums.X86_64,
		"{{SUM_AARCH64}}", sums.Aarch64,
	).Replace(herdrSetupTemplate)
}

const herdrSetupTemplate = `set -eu
` + toolpath.ShellExport + `
pinned='{{VERSION}}'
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

# version_older A B: A < B for plain X.Y.Z versions. Anything else (a dev or
# pre-release build) is never older, so it is left alone.
version_older() {
 a=$1 b=$2
 for _ in 1 2 3; do
  x=${a%%.*} y=${b%%.*}
  case "$x" in ''|*[!0-9]*) return 1 ;; esac
  case "$y" in ''|*[!0-9]*) return 1 ;; esac
  [ "$x" -lt "$y" ] && return 0
  [ "$x" -gt "$y" ] && return 1
  a=${a#*.} b=${b#*.}
 done
 return 1
}

# running_version: what the running core reports (its binary may be older
# than the one on disk after an upgrade). The top-level version is the last
# "version" key in the status JSON.
running_version() {
 "$herdr_bin" server status --json 2>/dev/null | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'
}

need_install=1
if [ -e "$herdr_bin" ] || [ -L "$herdr_bin" ]; then
 actual=""
 if [ -x "$herdr_bin" ]; then
  actual=$("$herdr_bin" --version 2>/dev/null || true)
 fi
 case "$actual" in
  "hc $pinned")
   if ensure_herdr_running; then
    need_install=0
   else
    rm -f "$herdr_bin"
    clean_stale_herdr_state
   fi
   ;;
  'hc '*)
   if ! version_older "${actual#hc }" "$pinned"; then
    echo "existing Herdr Core version ${actual#hc } (Fennec pins $pinned) requires compatibility review" >&2
    exit 69
   fi
   # Older: install over it below, then restart under the running terminals.
   ;;
  *)
   # Corrupted, truncated, or non-executable binary from an interrupted setup.
   rm -f "$herdr_bin"
   clean_stale_herdr_state
   ;;
 esac
fi

if [ "$need_install" -eq 1 ]; then
 case "$(uname -m)" in
  x86_64) arch=x86_64; sum={{SUM_X86_64}} ;;
  aarch64|arm64) arch=aarch64; sum={{SUM_AARCH64}} ;;
  *) exit 69 ;;
 esac

 rm -rf "$base"/herdr-download.* "$bin_dir"/.herdr-core.tmp.*
 work=$(mktemp -d "$base/herdr-download.XXXXXX")
 staged="$bin_dir/.herdr-core.tmp.$$"
 trap 'rm -rf "$work" "$staged"' EXIT
 curl --fail --silent --show-error --location --max-time 180 "https://releases.herdr.dev/core/$pinned/herdr-core-linux-$arch.tar.gz" -o "$work/core.tar.gz"
 printf '%s  %s\n' "$sum" "$work/core.tar.gz" | sha256sum -c - >/dev/null
 tar -xzf "$work/core.tar.gz" -C "$work"
 test "$("$work/herdr-core" --version)" = "hc $pinned"
 cp "$work/herdr-core" "$staged"
 chmod 755 "$staged"
 # Atomic swap: a running core keeps its old binary until it restarts.
 mv -f "$staged" "$herdr_bin"
 rm -rf "$work"
 trap - EXIT
fi
if [ ! -e "$bin_dir/hc" ]; then ln -sfn herdr-core "$bin_dir/hc"; fi
` + toolpath.ShellExport + `

# A core still running an older binary (just upgraded, or an earlier restart
# failed) restarts onto the new one; the holder keeps every terminal running.
running=$(running_version)
if [ -n "$running" ] && version_older "$running" "$pinned"; then
 "$herdr_bin" server restart >/dev/null
fi

if ! "$herdr_bin" server status >/dev/null 2>&1; then
 clean_stale_herdr_state
fi
ensure_herdr_running
`
