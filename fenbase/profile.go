package fenbase

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"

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
	config := map[string]any{"mcpServers": map[string]any{"fenbase": map[string]any{"type": "http", "url": endpoint, "headers": map[string]string{"Authorization": "Bearer " + token}}}}
	switch id {
	case "codex", "codex-desktop":
		command = append(command, "-c", "features.shell_tool=false", "-c", "features.unified_exec=false", "-c", `web_search="disabled"`, "-c", "mcp_servers.fenbase.url="+strconv.Quote(endpoint), "-c", `mcp_servers.fenbase.bearer_token_env_var="FENBASE_SESSION_TOKEN"`, "-c", `mcp_servers.fenbase.default_tools_approval_mode="approve"`)
	case "claude":
		if err := privateConfig(home, "fenbase-mcp.json", payload(config)); err != nil {
			return nil, err
		}
		command = append(command, "--tools", "", "--allowedTools", "mcp__fenbase__*", "--strict-mcp-config", "--mcp-config", filepath.Join(home, "fenbase-mcp.json"))
	case "pi":
		config["mcpServers"].(map[string]any)["fenbase"].(map[string]any)["exposure"] = "direct"
		if err := privateConfig(home, ".pi/agent/mcp.json", payload(config)); err != nil {
			return nil, err
		}
		command = append(command, "--no-builtin-tools", "--no-extensions", "-e", "builtin:mcp", "--tools", "mcp__fenbase__*", "--session", filepath.Join(home, "trajectory.jsonl"))
	case "opencode":
		name := "opencode/opencode.json"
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
		current["permission"] = map[string]string{"*": "deny", "fenbase_*": "allow"}
		if err = privateConfig(home, name, payload(current)); err != nil {
			return nil, err
		}
	}
	return command, nil
}
