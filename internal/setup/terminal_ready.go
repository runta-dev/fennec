package setup

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

func InstalledTerminalCommand(artifacts string, protocol int) (string, error) {
	digests := make(map[string]string)
	for _, arch := range []string{"amd64", "arm64"} {
		data, err := os.ReadFile(filepath.Join(artifacts, "fennec-terminal-linux-"+arch))
		if err != nil {
			return "", err
		}
		digests[arch] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return fmt.Sprintf(`set -eu
case "$(uname -m)" in
 x86_64) digest=%s ;;
 aarch64|arm64) digest=%s ;;
 *) exit 69 ;;
esac
bin="$HOME/.local/fennec/terminal/$digest/fennec-terminal"
test -x "$bin"
printf '%%s  %%s\n' "$digest" "$bin" | sha256sum -c - >/dev/null
"$HOME/.local/bin/herdr-core" server status >/dev/null 2>&1
# Switch the stable link before serve starts: serve's first board connection
# restarts fennec-threads.service at whatever the link resolves to (FEN-656).
bin_dir="$HOME/.local/fennec/bin"
mkdir -p "$bin_dir"
chmod 700 "$bin_dir"
if [ "$(readlink "$bin_dir/fennec-terminal" 2>/dev/null || true)" != "$bin" ]; then
 tmp_link="$bin_dir/.terminal-ready-$$"
 rm -f "$tmp_link"
 ln -s "$bin" "$tmp_link"
 mv -f "$tmp_link" "$bin_dir/fennec-terminal"
fi
entry="$HOME/.local/bin/fennec-escalate"
if [ ! -e "$entry" ] || [ -L "$entry" ]; then mkdir -p "$HOME/.local/bin"; ln -sfn "$bin_dir/fennec-terminal" "$entry"; fi
exec "$bin" serve --protocol=%d
`, digests["amd64"], digests["arm64"], protocol), nil
}
