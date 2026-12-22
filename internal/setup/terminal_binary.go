package setup

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fennec/internal/commandstream"
	"fennec/internal/updater"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

func InstallTerminalBinary(ctx context.Context, client *ssh.Client, artifacts string) (err error) {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return installTerminalBinary(ctx, artifacts, func(ctx context.Context) (*commandstream.Session, error) {
		return commandstream.NewSession(ctx, client)
	}, true, updater.BundleVersion(updater.BundlePath(executable)))
}

func PrewarmTerminalBinary(ctx context.Context, artifacts string, open func(context.Context) (*commandstream.Session, error), releaseVersion ...string) error {
	version := ""
	if len(releaseVersion) == 1 {
		version = releaseVersion[0]
	}
	return installTerminalBinary(ctx, artifacts, open, false, version)
}

func installTerminalBinary(ctx context.Context, artifacts string, open func(context.Context) (*commandstream.Session, error), activate bool, releaseVersion string) (err error) {
	started, mode, sent, resident := time.Now(), "check", 0, false
	defer func() {
		log.Printf("terminal service install: %s, %d bytes sent (resident stream %t) in %d ms, err=%v", mode, sent, resident, time.Since(started).Milliseconds(), err)
	}()
	run := func(command string, stdin []byte) ([]byte, error) {
		session, err := open(ctx)
		if err != nil {
			return nil, err
		}
		defer session.Close()
		if len(stdin) > 0 {
			sent, resident = len(stdin), session.Resident()
		}
		stop := context.AfterFunc(ctx, func() { session.Close() })
		defer stop()
		if stdin != nil {
			session.Stdin = bytes.NewReader(stdin)
		}
		stderr := &setupOutput{}
		session.Stderr = stderr
		out, err := session.Output(command)
		if err != nil {
			if tail := strings.TrimSpace(stderr.String()); tail != "" {
				return out, fmt.Errorf("%w: %s", err, tail)
			}
		}
		return out, err
	}
	architecture, err := run("uname -m", nil)
	if err != nil {
		return err
	}
	arch := map[string]string{"x86_64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[strings.TrimSpace(string(architecture))]
	if arch == "" {
		return fmt.Errorf("unsupported terminal service architecture")
	}
	data, err := os.ReadFile(filepath.Join(artifacts, "fennec-server-linux-"+arch))
	if err != nil {
		return fmt.Errorf("bundled Go terminal service unavailable: %w", err)
	}
	if len(data) > 32<<20 || len(data) < 4 || !bytes.Equal(data[:4], []byte{0x7f, 'E', 'L', 'F'}) {
		return fmt.Errorf("invalid terminal service artifact")
	}
	digest := sha256.Sum256(data)
	version := hex.EncodeToString(digest[:])
	cachedVersion := ""
	if directory := terminalCacheDir(); directory != "" {
		if cached, err := readTerminalCache(directory, arch); err == nil {
			cachedVersion = fmt.Sprintf("%x", sha256.Sum256(cached))
		}
	}
	checkScript := fmt.Sprintf(`set -eu
root="$HOME/.local/fennec/terminal/%s"
bin="$root/fennec-server"
if [ -x "$bin" ] && printf '%%s  %%s\n' '%s' "$bin" | sha256sum -c - >/dev/null 2>&1; then
 if %t; then
`+activateServerLinks+` fi
 printf 'already_installed\n'
else
 rm -f "$bin" "$root"/.upload-*
 current=$(readlink "$HOME/.local/fennec/bin/fennec-server" 2>/dev/null || readlink "$HOME/.local/fennec/bin/fennec-terminal" 2>/dev/null || true)
 cached_dir="$HOME/.local/fennec/terminal/%s"
 cached="$cached_dir/fennec-server"
 [ -x "$cached" ] || cached="$cached_dir/fennec-terminal"
 if [ -x "$cached" ] && printf '%%s  %%s\n' '%s' "$cached" | sha256sum -c - >/dev/null 2>&1; then
  current="$cached"
 fi
 printf 'current=%%s\n' "$(basename "$(dirname "$current")")"
fi
`, version, version, activate, cachedVersion, cachedVersion)
	chk, chkErr := run(checkScript, nil)
	if chkErr == nil && strings.Contains(string(chk), "already_installed") {
		mode = "already installed"
		if cachedTerminalBinary(arch, version) == nil {
			rememberTerminalBinary(arch, data)
		}
		return nil
	}
	current := ""
	for _, line := range strings.Split(string(chk), "\n") {
		if value, ok := strings.CutPrefix(line, "current="); ok {
			current = strings.TrimSpace(value)
		}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	suffix := hex.EncodeToString(nonce[:])
	// installScript stages the binary produced by decode, verifies it and
	// switches the stable link to it.
	installScript := func(decode string) string {
		return fmt.Sprintf(installTemplate, version, suffix, decode, version, activate)
	}
	if download := terminalDownloadCommand(releaseVersion, arch); download != "" {
		mode = "download"
		if _, err := run(installScript(download), nil); err == nil {
			log.Printf("terminal service download verified: source=runfennec.com version=%s arch=%s sha256=%s", releaseVersion, arch, version)
			rememberTerminalBinary(arch, data)
			return nil
		} else if ctx.Err() != nil {
			return ctx.Err()
		} else {
			log.Printf("terminal service download unavailable; falling back to upload: %v", err)
		}
	}
	if old := cachedTerminalBinary(arch, current); old != nil && current != version {
		if patch, err := EncodeTerminalPatch(old, data); err == nil && len(patch) < len(data)/2 {
			mode = "patch"
			decode := fmt.Sprintf(`previous_dir="$HOME/.local/fennec/terminal/%s"
previous="$previous_dir/fennec-server"
[ -x "$previous" ] || previous="$previous_dir/fennec-terminal"
"$previous" apply-patch "$previous"`, current)
			if _, err := run(installScript(decode), patch); err == nil {
				rememberTerminalBinary(arch, data)
				return nil
			}
			// An older cloud binary without apply-patch, or a damaged one: send it whole.
		}
	}
	mode = "whole"
	var compressed bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
	if _, err := gz.Write(data); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if _, err := run(installScript("gzip -dc"), compressed.Bytes()); err != nil {
		return fmt.Errorf("terminal service upload verification failed: %w", err)
	}
	rememberTerminalBinary(arch, data)
	return nil
}

var terminalReleaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-nightly\.[0-9]{8}\.[0-9a-f]{12})?$`)

func terminalDownloadCommand(version, arch string) string {
	if !terminalReleaseVersion.MatchString(version) || (arch != "amd64" && arch != "arm64") {
		return ""
	}
	return fmt.Sprintf(`curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --connect-timeout 5 --max-time 30 --speed-limit 1024 --speed-time 5 'https://runfennec.com/download/fennec/v%s/fennec-server-linux-%s.gz' -o "$staged.gz" && gzip -dc "$staged.gz"`, version, arch)
}

// Older phones and existing agent hooks still invoke fennec-terminal.
// Each link points directly to the verified build so older clients can
// also recover its digest from the target directory.
const activateServerLinks = `bin_dir="$HOME/.local/fennec/bin"
mkdir -p "$bin_dir"
chmod 700 "$bin_dir"
for name in fennec-server fennec-terminal; do
 if [ "$(readlink "$bin_dir/$name" 2>/dev/null || true)" != "$bin" ]; then
  tmp_link="$bin_dir/.terminal-ready-$$"
  rm -f "$tmp_link"
  ln -s "$bin" "$tmp_link"
  mv -f "$tmp_link" "$bin_dir/$name"
 fi
done
entry="$HOME/.local/bin/fennec-escalate"
if [ ! -e "$entry" ] || [ -L "$entry" ]; then mkdir -p "$HOME/.local/bin"; ln -sfn "$bin_dir/fennec-server" "$entry"; fi
`

const installTemplate = `set -eu
umask 077
root="$HOME/.local/fennec/terminal/%s"
bin_dir="$HOME/.local/fennec/bin"
mkdir -p "$root" "$bin_dir"
chmod 700 "$root" "$bin_dir"
rm -f "$root"/.upload-* "$bin_dir"/.terminal-*
staged="$root/.upload-%s"
trap 'rm -f "$staged" "$staged.gz"' EXIT
%s > "$staged"
printf '%%s  %%s\n' '%s' "$staged" | sha256sum -c - >/dev/null
chmod 700 "$staged"
mv -f "$staged" "$root/fennec-server"
rm -f "$staged.gz"
trap - EXIT
if %t; then
bin="$root/fennec-server"
` + activateServerLinks + `fi
`
