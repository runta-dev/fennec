package wrapped

import (
	"os"
	"path/filepath"

	"fennec/internal/agylog"
)

// AgentNames are the names "fen wrapped" uses for each agent in the
// terminal, in Agents order.
var AgentNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "cursor": "Cursor", "grok": "Grok", "pi": "Pi", "kimi": "Kimi Code", "agy": "Antigravity"}

// detectRoots are the folders, under each agent home, that hold the logs
// its collector reads.
var detectRoots = map[string][]string{
	"claude": {"projects", "transcripts"},
	"codex":  {"sessions", "archived_sessions"},
	"grok":   {"sessions"},
	"pi":     {"sessions"},
	"kimi":   {"sessions"},
}

// gatewayHomes are the agents' default folders under home.
var gatewayHomes = map[string]string{"claude": ".claude", "codex": ".codex", "grok": ".grok", "pi": ".pi/agent", "kimi": ".kimi-code"}

// Detect lists, in Agents order, the agents with a history folder on this
// computer, before anything is read. It only checks that paths exist: it
// opens and reads no file, transcript, database or setting. The one listing
// is the folder names (names only) under Fennec's own
// ~/.local/fennec/native-logins, where each sign-in keeps its agent homes.
// It covers every place a collector reads, so an agent it misses has
// nothing to collect; an agent it finds may still have no activity in the
// chosen year.
func Detect(home string) []string {
	var found []string
	for _, agent := range Agents {
		if detected(home, agent) {
			found = append(found, agent)
		}
	}
	return found
}

func detected(home, agent string) bool {
	switch agent {
	case "cursor":
		for _, store := range cursorStores {
			if info, err := os.Stat(filepath.Join(home, store)); err == nil && info.Mode().IsRegular() {
				return true
			}
		}
		for _, dir := range detectCursorHomes(home) {
			if isDir(filepath.Join(dir, "chats")) {
				return true
			}
		}
		return false
	case "agy":
		return isDir(filepath.Join(agylog.Dir(home), "brain"))
	}
	for _, dir := range detectHomes(home, agent) {
		for _, root := range detectRoots[agent] {
			if isDir(filepath.Join(dir, root)) {
				return true
			}
		}
	}
	return false
}

// detectHomes is every folder runtime.AgentHomes may return for agent,
// found without reading Fennec's settings: the default folder, Fennec's
// native folder, each native sign-in's folder, and $CLAUDE_CONFIG_DIR.
func detectHomes(home, agent string) []string {
	homes := []string{filepath.Join(home, gatewayHomes[agent]), filepath.Join(home, ".local/fennec/native", agent)}
	logins, _ := os.ReadDir(filepath.Join(home, ".local/fennec/native-logins"))
	for _, login := range logins {
		if login.IsDir() {
			homes = append(homes, filepath.Join(home, ".local/fennec/native-logins", login.Name(), agent))
		}
	}
	if agent == "claude" {
		if dir := claudeConfigDir(); dir != "" {
			homes = append(homes, dir)
		}
	}
	return homes
}

func detectCursorHomes(home string) []string {
	var homes []string
	base := home
	if base == "" {
		if h, err := os.UserHomeDir(); err == nil {
			base = h
		}
	}
	if dir := cursorConfigDir(); dir != "" {
		homes = append(homes, dir)
	} else if base != "" {
		homes = append(homes, filepath.Join(base, ".cursor"))
	}
	if base != "" {
		homes = append(homes, filepath.Join(base, ".local/fennec/native/cursor"))
		logins, _ := os.ReadDir(filepath.Join(base, ".local/fennec/native-logins"))
		for _, login := range logins {
			if login.IsDir() {
				homes = append(homes, filepath.Join(base, ".local/fennec/native-logins", login.Name(), "cursor"))
			}
		}
	}
	return homes
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
