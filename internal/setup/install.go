package setup

import (
	"context"
	"fennec/internal/commandstream"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

var exactVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)

// EnsureAgentScript reuses any existing cloud binary. Only a missing binary
// is installed from the publisher's current latest stable release.
func EnsureAgentScript(agent Agent) (string, error) {
	if agent.ID == "zcode" && agent.Version == "latest" {
		return zcodeInstallScript, nil
	}
	if (agent.ID == "cursor" || agent.ID == "grok" || agent.ID == "agy") && agent.Version == "latest" {
		return ensureVendorAgentScript(agent.ID), nil
	}
	pkg, ok := map[string]string{"claude": "@anthropic-ai/claude-code", "codex": "@openai/codex", "pi": "@earendil-works/pi-coding-agent", "opencode": "@opencode/cli", "kimi": "@moonshot-ai/kimi-code"}[agent.ID]
	if !ok || agent.Version != "latest" {
		return "", fmt.Errorf("unsupported agent or install-if-missing request")
	}
	return ensureAgentScript(agent.ID, pkg), nil
}

func ensureAgentScript(id, pkg string) string {
	script := agentInstallScript(id, pkg)
	return `set -eu
export PATH="$HOME/.local/fennec/node/bin:$HOME/.local/fennec/agents/bin:$HOME/.local/bin:$PATH"
if [ -x "$HOME/.local/fennec/agents/bin/` + id + `" ]; then
 mkdir -p "$HOME/.local/bin"
 ln -sfn "$HOME/.local/fennec/agents/bin/` + id + `" "$HOME/.local/bin/` + id + `"
 exit 0
fi
` + script
}

func agentInstallScript(id, pkg string) string {
	return `set -eu
export PATH="$HOME/.local/fennec/node/bin:$HOME/.local/fennec/agents/bin:$HOME/.local/bin:$PATH"
command -v npm >/dev/null || { echo 'Node.js/npm is required in the runtime image' >&2; exit 69; }
umask 077
mkdir -p "$HOME/.local/fennec/agents" "$HOME/.local/bin" "$HOME/.local/fennec/install-locks"
# Lock before checking the active version; another device may have just installed it.
exec 9>"$HOME/.local/fennec/install-locks/` + id + `.lock"
flock -w 180 9 || { echo 'Agent installation is busy; retry preparation' >&2; exit 75; }
binary="$HOME/.local/fennec/agents/bin/` + id + `"
if [ -x "$binary" ]; then
 actual=$("$binary" --version 2>/dev/null) || actual=
 if printf '%s\n' "$actual" | grep -Eq '(^|[[:space:]])v?[0-9]+\.[0-9]+\.[0-9]+'; then
  ln -sfn "$binary" "$HOME/.local/bin/` + id + `"
  exit 0
 fi
fi
# Install in a fresh prefix so npm failure cannot damage the active version.
mkdir -p "$HOME/.local/fennec/agent-versions" "$HOME/.local/fennec/agents/bin"
stage=$(mktemp -d "$HOME/.local/fennec/agent-versions/` + id + `-latest.XXXXXX")
trap 'rm -rf -- "$stage"' EXIT HUP INT TERM
NPM_CONFIG_FETCH_TIMEOUT=60000 NPM_CONFIG_FETCH_RETRIES=2 NPM_CONFIG_FETCH_RETRY_MINTIMEOUT=2000 NPM_CONFIG_FETCH_RETRY_MAXTIMEOUT=10000 npm install --global --no-audit --no-fund --loglevel=error --prefix "$stage" -- ` + pkg + `@latest
actual=$("$stage/bin/` + id + `" --version)
printf '%s\n' "$actual" | grep -Eq '(^|[[:space:]])v?[0-9]+\.[0-9]+\.[0-9]+'
# Keep the verified prefix: existing processes may still use older installations.
trap - EXIT HUP INT TERM
source="$stage/bin/` + id + `"
alias="$HOME/.local/bin/` + id + `"
tmp_bin="$binary.tmp.$$"
rm -f "$tmp_bin"
ln -s "$source" "$tmp_bin"
mv -f "$tmp_bin" "$binary"
tmp_alias="$alias.tmp.$$"
rm -f "$tmp_alias"
ln -s "$binary" "$tmp_alias"
mv -f "$tmp_alias" "$alias"
`
}

// setupOutput retains a bounded diagnostic tail for installer failures only.
type setupOutput struct {
	mu   sync.Mutex
	data []byte
}

func (b *setupOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	b.data = append(b.data, p...)
	if len(b.data) > 4096 {
		b.data = b.data[len(b.data)-4096:]
	}
	return n, nil
}
func (b *setupOutput) String() string { b.mu.Lock(); defer b.mu.Unlock(); return string(b.data) }

// Exec runs a finite setup step and closes the SSH session on cancellation.
func Exec(ctx context.Context, client *ssh.Client, script string) error {
	return execSetup(ctx, client, "sh -s", strings.NewReader(script))
}

// ExecPublicCheck sends a non-secret check in the exec request itself, avoiding
// the extra stdin write/EOF round trip. Credential-bearing scripts must use Exec.
func ExecPublicCheck(ctx context.Context, client *ssh.Client, script string) error {
	return execSetup(ctx, client, "sh -c "+shellQuote(script), nil)
}

func execSetup(ctx context.Context, client *ssh.Client, command string, input io.Reader) error {
	session, err := commandstream.NewSession(ctx, client)
	if err != nil {
		return err
	}
	defer session.Close()
	session.Stdin = input
	diagnostics := &setupOutput{}
	session.Stdout = diagnostics
	session.Stderr = diagnostics
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("%w: %s", err, diagnostics.String())
		}
		return nil
	case <-ctx.Done():
		session.Signal(ssh.SIGTERM)
		session.Close()
		return ctx.Err()
	}
}
