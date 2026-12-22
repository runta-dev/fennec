package runtime

import (
	"os"
	"path/filepath"

	"fennec/internal/setup"
)

// AgentHomes lists every store an agent may have written conversations to on
// this computer, the one in use first. Turning Magpie off or on, or signing
// the agent in, switches stores and leaves the earlier conversations behind.
func AgentHomes(home, agent string) []string {
	var homes []string
	seen := map[string]bool{}
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		if info, err := os.Lstat(dir); err == nil && info.IsDir() {
			homes = append(homes, dir)
		}
	}
	switch agent {
	case "claude", "codex", "pi", "kimi", "opencode", "cursor", "grok":
	default:
		return nil
	}
	add(cloudAgentHome(home, agent))
	add(gatewayAgentHome(home, agent))
	add(nativeAgentHome(filepath.Join(home, ".local/fennec/native"), agent))
	logins, _ := os.ReadDir(filepath.Join(home, ".local/fennec/native-logins"))
	for _, login := range logins {
		if login.IsDir() {
			add(nativeAgentHome(filepath.Join(home, ".local/fennec/native-logins", login.Name()), agent))
		}
	}
	return homes
}

// cloudAgentHome is where the cloud agent keeps conversations: the isolated
// native configuration, or the default directory under the gateway.
func cloudAgentHome(home, agent string) string {
	native := setup.NativeAgent(home, agent)
	if native {
		switch agent {
		case "claude", "codex", "pi", "kimi", "opencode", "cursor", "grok":
		default:
			return ""
		}
		root, _, err := setup.NativeAccountRoot(home, agent)
		if err != nil {
			return ""
		}
		return nativeAgentHome(root, agent)
	}
	return gatewayAgentHome(home, agent)
}

// nativeAgentHome is the agent's conversations under a native account root.
func nativeAgentHome(root, agent string) string {
	root = filepath.Join(root, agent)
	if agent == "opencode" {
		return filepath.Join(root, "data")
	}
	return root
}

// gatewayAgentHome is the agent's default directory under the gateway.
func gatewayAgentHome(home, agent string) string {
	switch agent {
	case "claude":
		return filepath.Join(home, ".claude")
	case "codex":
		return filepath.Join(home, ".codex")
	case "pi":
		return filepath.Join(home, ".pi/agent")
	case "kimi":
		return filepath.Join(home, ".kimi-code")
	case "grok":
		return filepath.Join(home, ".grok")
	case "opencode":
		return filepath.Join(home, ".local/share")
	}
	return ""
}
