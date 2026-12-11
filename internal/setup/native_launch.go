package setup

import (
	"context"
	"encoding/json"
	agents "fennec/internal/agentcmd"
	"fennec/internal/gateway"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type agentMode struct {
	Native bool `json:"native"`
	// NativeAgents bypass Magpie while it serves every other agent.
	NativeAgents []string `json:"native_agents,omitempty"`
}

// ConfigureAgentMode is account-scoped by the verified sandbox owner. Existing
// agent processes retain their own environment when the integration is toggled.
func ConfigureAgentMode(home string, native bool, nativeAgents ...string) error {
	root := filepath.Join(home, ".local/fennec")
	if err := ensureNativeDirectory(home, ".local/fennec"); err != nil {
		return err
	}
	mode := agentMode{Native: native}
	if !native {
		mode.NativeAgents = append([]string(nil), nativeAgents...)
		slices.Sort(mode.NativeAgents)
		mode.NativeAgents = slices.Compact(mode.NativeAgents)
	}
	b, _ := json.Marshal(mode)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return gateway.WithLock(ctx, home, func() error {
		if err := atomicCredential(filepath.Join(root, "agent-mode.json"), b); err != nil {
			return err
		}
		// FEN-902: Fennec depends on Magpie. The owner agent answers only
		// through the cloud computer's Magpie, which serves the native sign-ins
		// it finds (CLAUDE_CONFIG_DIR / CODEX_HOME point at the native roots),
		// so native agents leave the gateway on instead of draining it.
		return gateway.SetEnabledLocked(home, true)
	})
}
func NativeAgentMode(home string) bool {
	mode, ok := readAgentMode(home)
	return !ok || mode.Native
}

// NativeAgent reports whether agent runs on its own account and models: every
// agent does with Magpie off, and Magpie can also be turned off for one agent.
func NativeAgent(home, agent string) bool {
	if agents.NativeOnly(agent) {
		return true
	}
	mode, ok := readAgentMode(home)
	if !ok || mode.Native || slices.Contains(mode.NativeAgents, agent) {
		return true
	}
	if _, configured := readConfiguredMagpieModel(home, agent); configured {
		return false
	}
	account, err := NativeCloudAccount(home, agent)
	return err == nil && account.Status == "signed_in"
}

func readAgentMode(home string) (agentMode, bool) {
	var mode agentMode
	b, e := os.ReadFile(filepath.Join(home, ".local/fennec/agent-mode.json"))
	// No migration file means native mode, not implicit gateway activation.
	return mode, e == nil && json.Unmarshal(b, &mode) == nil
}
func ExecNativeAgent(home, agent string, args []string) error {
	if !map[string]bool{"codex": true, "claude": true, "pi": true, "opencode": true, "kimi": true, "zcode": true, "cursor": true, "grok": true, "agy": true}[agent] {
		return fmt.Errorf("unsupported native agent")
	}
	ensureCloudSearchTools(home)
	binary, err := exec.LookPath(agents.BinaryName(agent))
	if err != nil {
		return fmt.Errorf("native agent binary missing")
	}
	env, err := nativeAgentEnvironment(home, agent)
	if err != nil {
		return err
	}
	return syscall.Exec(binary, append([]string{binary}, args...), env)
}

func nativeAgentEnvironment(home, agent string) ([]string, error) {
	return NativeAgentEnvironmentWithBase(home, agent, os.Environ())
}

func NativeAgentEnvironmentWithBase(home, agent string, inherited []string) ([]string, error) {
	root, _, err := NativeAccountRoot(home, agent)
	if err != nil {
		return nil, err
	}
	var values map[string]string
	data, err := readNativeFile(filepath.Join(root, "env.json"))
	if err != nil {
		return nil, fmt.Errorf("native environment is unavailable")
	}
	if json.Unmarshal(data, &values) != nil {
		return nil, fmt.Errorf("invalid native environment")
	}
	allowed := map[string]bool{}
	for _, key := range nativeEnvKeys {
		allowed[key] = true
	}
	env := []string{}
	for _, entry := range inherited {
		key, _, _ := strings.Cut(entry, "=")
		if !allowed[key] && key != "ZCODE_DATA_BASE_DIR" && key != "ZCODE_CREDENTIALS_FILE" && key != "ZCODE_CREDENTIAL_SECRET" && key != "ZCODE_CREDENTIAL_SECRET_FILE" && !nativeInheritedModelOverride(key) && key != "CODEX_HOME" && key != "CLAUDE_CONFIG_DIR" && key != "PI_CODING_AGENT_DIR" && key != kimiHomeEnv && key != "AGENT_CLI_CREDENTIAL_STORE" && !strings.HasPrefix(key, "CURSOR_") && !strings.HasPrefix(key, "GROK_") && !strings.HasPrefix(key, "OPENCODE_CONFIG") && key != "XDG_CONFIG_HOME" && key != "XDG_DATA_HOME" {
			env = append(env, entry)
		}
	}
	oauth := nativeOAuthIdentity(agent, func(name string) []byte { data, _ := readNativeFile(filepath.Join(root, name)); return data })
	for key, value := range values {
		if !allowed[key] || strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("invalid native environment key")
		}
		if !nativeEnvForAgent(agent, key) || (oauth && nativeOAuthOverride(agent, key)) {
			continue
		}
		env = append(env, key+"="+value)
	}
	switch agent {
	case "zcode":
		values, err := zcodeNativeEnvironment(root)
		if err != nil {
			return nil, err
		}
		env = append(env, values...)
	case "cursor":
		env = append(env, "CURSOR_CONFIG_DIR="+filepath.Join(root, "cursor"), "XDG_CONFIG_HOME="+root, "AGENT_CLI_CREDENTIAL_STORE=file", "CURSOR_DATA_DIR="+filepath.Join(root, "cursor"))
	case "grok":
		env = append(env, "GROK_HOME="+filepath.Join(root, "grok"))
	case "agy":
		// agy reads only $HOME/.gemini; put the Mac's sign-in there.
		if err := installAgyToken(home, root); err != nil {
			return nil, err
		}
	case "codex":
		env = append(env, "CODEX_HOME="+filepath.Join(root, "codex"))
	case "claude":
		env = append(env, "CLAUDE_CONFIG_DIR="+filepath.Join(root, "claude"))
	case "pi":
		env = append(env, "PI_CODING_AGENT_DIR="+filepath.Join(root, "pi"))
	case "kimi":
		env = append(env, kimiHomeEnv+"="+filepath.Join(root, "kimi"))
	case "opencode":
		env = append(env, "XDG_CONFIG_HOME="+filepath.Join(root, "opencode/config"), "XDG_DATA_HOME="+filepath.Join(root, "opencode/data"), "OPENCODE_CONFIG_DIR="+filepath.Join(root, "opencode/config/opencode"))
	}
	// The variable filter above drops GROK_*; restore the pinned-version setting.
	env = append(env, agents.NoUpdateEnvironment(agent)...)
	env = ensureDefaultSystemCerts(env)
	return env, nil
}

// SystemCertificateEnvironment adds the same verified host trust roots used by
// native agents, without inheriting the server operator's credentials.
func SystemCertificateEnvironment(env []string) []string {
	return ensureDefaultSystemCerts(env)
}

func ensureDefaultSystemCerts(env []string) []string {
	has := map[string]bool{}
	for _, entry := range env {
		key, val, ok := strings.Cut(entry, "=")
		if ok && val != "" {
			has[key] = true
		}
	}
	if !has["NODE_EXTRA_CA_CERTS"] {
		if info, err := os.Stat("/usr/local/share/ca-certificates/runta-egress.crt"); err == nil && info.Mode().IsRegular() {
			env = append(env, "NODE_EXTRA_CA_CERTS=/usr/local/share/ca-certificates/runta-egress.crt")
		}
	}
	if !has["SSL_CERT_FILE"] {
		if info, err := os.Stat("/etc/ssl/certs/ca-certificates.crt"); err == nil && info.Mode().IsRegular() {
			env = append(env, "SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt")
		}
	}
	return env
}

// ensureCloudSearchTools exposes an existing system or Pi-bundled fd binary in
// ~/.local/bin/fd so isolated agent homes/PI_CODING_AGENT_DIR find fd on PATH.
func ensureCloudSearchTools(home string) {
	if !filepath.IsAbs(home) {
		return
	}
	localBin := filepath.Join(home, ".local/bin")
	target := filepath.Join(localBin, "fd")
	if info, err := os.Stat(target); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
		return
	}
	if path, err := exec.LookPath("fd"); err == nil && path != "" {
		return
	}
	candidates := []string{}
	if fdfind, err := exec.LookPath("fdfind"); err == nil && fdfind != "" {
		candidates = append(candidates, fdfind)
	}
	candidates = append(candidates, filepath.Join(home, ".pi/agent/bin/fd"))
	for _, candidate := range candidates {
		info, err := os.Lstat(candidate)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
			continue
		}
		if os.MkdirAll(localBin, 0755) != nil {
			return
		}
		tmp := fmt.Sprintf("%s.tmp.%d", target, os.Getpid())
		_ = os.Remove(tmp)
		if os.Symlink(candidate, tmp) == nil {
			if os.Rename(tmp, target) != nil {
				_ = os.Remove(tmp)
			}
		}
		return
	}
}

// NativeAgentEnvironment is the environment ExecNativeAgent would use; the
// cloud codex app-server reuses it so desktop and terminal sessions match.
func NativeAgentEnvironment(home, agent string) ([]string, error) {
	return nativeAgentEnvironment(home, agent)
}
