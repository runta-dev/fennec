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
		data, err := os.ReadFile(filepath.Join(artifacts, "fennec-server-linux-"+arch))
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
bin="$HOME/.local/fennec/terminal/$digest/fennec-server"
test -x "$bin"
printf '%%s  %%s\n' "$digest" "$bin" | sha256sum -c - >/dev/null
"$HOME/.local/bin/herdr-core" server status >/dev/null 2>&1
`+activateServerLinks+`exec "$bin" serve --protocol=%d
`, digests["amd64"], digests["arm64"], protocol), nil
}
