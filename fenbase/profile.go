package fenbase

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func privateConfig(home, name string, data []byte) error {
	if err := safeRelative(name); err != nil {
		return err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	file, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

func wireHarnessTools(id, home, endpoint, token string, command []string) ([]string, error) {
	return wireHarnessToolsEnvironment(id, home, endpoint, token, command, nil)
}

func wireHarnessToolsEnvironment(id, home, endpoint, token string, command, environment []string) ([]string, error) {
	configPath := func(key, fallback, file string) (string, error) {
		directory := filepath.Join(home, fallback)
		for _, entry := range environment {
			if value, ok := strings.CutPrefix(entry, key+"="); ok {
				directory = value
			}
		}
		name, err := filepath.Rel(home, filepath.Join(directory, file))
		if err != nil || safeRelative(name) != nil {
			return "", errors.New("agent configuration must stay in session home")
		}
		return name, nil
	}
	config := map[string]any{"mcpServers": map[string]any{"fenbase": map[string]any{"type": "http", "url": endpoint, "headers": map[string]string{"Authorization": "Bearer " + token}}}}
	switch id {
	case "codex", "codex-desktop":
		command = append(command, "-c", `web_search="disabled"`, "-c", "developer_instructions="+strconv.Quote(MachineGuidance), "-c", "mcp_servers.fenbase.url="+strconv.Quote(endpoint), "-c", `mcp_servers.fenbase.bearer_token_env_var="FENBASE_SESSION_TOKEN"`, "-c", `mcp_servers.fenbase.default_tools_approval_mode="approve"`, "-c", "mcp_servers.fenbase.tool_timeout_sec=3600")
	case "claude":
		if err := privateConfig(home, "fenbase-mcp.json", payload(config)); err != nil {
			return nil, err
		}
		command = append(command, "--tools", "Bash,Read,Write,Edit,Glob,Grep", "--allowedTools", "Bash,Read,Write,Edit,Glob,Grep,mcp__fenbase__*", "--strict-mcp-config", "--mcp-config", filepath.Join(home, "fenbase-mcp.json"), "--append-system-prompt", MachineGuidance)
	case "pi":
		config["mcpServers"].(map[string]any)["fenbase"].(map[string]any)["exposure"] = "direct"
		name, err := configPath("PI_CODING_AGENT_DIR", ".pi/agent", "mcp.json")
		if err != nil {
			return nil, err
		}
		if err := privateConfig(home, name, payload(config)); err != nil {
			return nil, err
		}
		command = append(command, "--no-extensions", "-e", "builtin:mcp", "--tools", "bash,read,write,edit,grep,find,ls,mcp__fenbase__*", "--append-system-prompt", MachineGuidance, "--session", filepath.Join(home, "trajectory.jsonl"))
	case "opencode":
		name, pathErr := configPath("XDG_CONFIG_HOME", "", "opencode/opencode.json")
		if pathErr != nil {
			return nil, pathErr
		}
		current := map[string]any{}
		data, err := readFile(home, name, 0, MaxFileBytes)
		if err == nil {
			if err = json.Unmarshal(data, &current); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		current["mcp"] = map[string]any{"fenbase": map[string]any{"type": "remote", "url": endpoint, "headers": map[string]string{"Authorization": "Bearer " + token}}}
		current["permission"] = map[string]string{"*": "deny", "bash": "allow", "read": "allow", "edit": "allow", "write": "allow", "list": "allow", "glob": "allow", "grep": "allow", "fenbase_*": "allow"}
		if err = privateConfig(home, "fenbase-machines.md", []byte(MachineGuidance)); err != nil {
			return nil, err
		}
		current["instructions"] = []string{filepath.Join(home, "fenbase-machines.md")}
		if err = privateConfig(home, name, payload(current)); err != nil {
			return nil, err
		}
	}
	return command, nil
}
