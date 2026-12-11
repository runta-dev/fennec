package agent

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Agent struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Cloud     bool   `json:"cloudSupported"`
	Icon      string `json:"icon"`
	Evidence  string `json:"evidence"`
}
type definition struct {
	id, name, icon      string
	bins, configs, apps []string
	cloud               bool
}

// Discovery evidence follows Magpie's executable/config/application approach.
// Config files are stat'ed only; credentials and file contents are never read.
var catalog = []definition{
	// Claude Desktop also writes ~/.claude/settings.json and bundles its own
	// binary under Claude.app / Library/Application Support/Claude, so only a
	// real Claude Code CLI executable counts as installed (FEN-1226).
	{"claude", "Claude Code", "claudecode-color.svg", []string{"claude"}, nil, nil, true},
	// Antigravity CLI keeps its files in ~/.gemini/antigravity-cli; ~/.gemini alone is also Gemini CLI's.
	{"agy", "Antigravity CLI", "antigravity-color.svg", []string{"agy"}, []string{".gemini/antigravity-cli/settings.json"}, nil, true},
	{"codex", "Codex CLI", "codex-color.svg", []string{"codex"}, []string{".codex/config.toml"}, nil, true},
	{"pi", "Pi", "pi.svg", []string{"pi"}, []string{".pi/agent/settings.json"}, nil, true},
	{"kimi", "Kimi Code", "kimi-color.svg", []string{"kimi"}, []string{".kimi-code/config.toml"}, nil, true},
	{"zcode", "ZCode", "zcode-color.svg", []string{"zcode"}, []string{".zcode/v2/provider_config.json"}, nil, true},
	{"opencode", "OpenCode", "opencode.svg", []string{"opencode"}, []string{".config/opencode/opencode.json", ".config/opencode/opencode.jsonc"}, nil, true},
	// 'grok' is also an unrelated program: do not treat PATH alone as evidence.
	{"grok", "Grok Build", "xai.svg", nil, []string{".grok/config.toml", ".grok/auth.json"}, nil, true},
	{"cursor", "Cursor CLI", "cursor.svg", []string{"cursor-agent"}, []string{".cursor/cli-config.json"}, nil, true},
}

func searchPaths(home string) []string {
	paths := filepath.SplitList(os.Getenv("PATH"))
	for _, p := range []string{".local/bin", ".claude/local", ".bun/bin", ".npm-global/bin", ".volta/bin", ".cargo/bin", "Library/pnpm", ".opencode/bin", ".kimi-code/bin", ".grok/bin"} {
		paths = append(paths, filepath.Join(home, p))
	}
	paths = append(paths, "/opt/homebrew/bin", "/usr/local/bin")
	for _, pattern := range []string{".nvm/versions/node/*/bin", ".local/share/fnm/node-versions/*/installation/bin"} {
		matches, _ := filepath.Glob(filepath.Join(home, pattern))
		paths = append(paths, matches...)
	}
	return paths
}
func discoverAt(home string, paths []string, appRoots []string) []Agent {
	result := []Agent{}
	for _, d := range catalog {
		evidence := ""
		if d.id == "grok" && originalExecutable(home, filepath.Join(home, ".grok/bin/grok")) {
			evidence = "executable"
		}
		for _, bin := range d.bins {
			for _, dir := range paths {
				if !filepath.IsAbs(dir) {
					continue
				}
				if originalExecutable(home, filepath.Join(dir, bin)) {
					evidence = "executable"
					break
				}
			}
			if evidence != "" {
				break
			}
		}
		// Codex Desktop writes ~/.codex/config.toml too, so with the app here
		// that file is no sign of the CLI (Magpie's cliShared). Counting it
		// showed Codex CLI on This Mac with no codex to run (FEN-27).
		if evidence == "" && !(d.id == "codex" && codexDesktopInstalled(appRoots)) {
			for _, config := range d.configs {
				if info, err := os.Stat(filepath.Join(home, config)); err == nil && info.Mode().IsRegular() {
					evidence = "configuration"
					break
				}
			}
		}
		if evidence == "" {
			for _, app := range d.apps {
				for _, root := range appRoots {
					if info, err := os.Stat(filepath.Join(root, app, "Contents/Info.plist")); err == nil && info.Mode().IsRegular() && originalExecutable(home, filepath.Join(root, app, "Contents/MacOS", strings.TrimSuffix(app, ".app"))) {
						evidence = "application"
						break
					}
				}
			}
		}
		if evidence != "" {
			result = append(result, Agent{d.id, d.name, true, d.cloud, d.icon, evidence})
		}
	}
	return result
}
func Discover() []Agent {
	home, _ := os.UserHomeDir()
	return discoverAt(home, searchPaths(home), CodexDesktopAppRoots(home))
}

// PanelCatalog keeps supported cloud entry points visible without claiming installation.
func PanelCatalog(discovered []Agent) []Agent {
	byID := map[string]Agent{}
	for _, item := range discovered {
		byID[item.ID] = item
	}
	result := make([]Agent, 0, len(catalog))
	for _, definition := range catalog {
		if item, ok := byID[definition.id]; ok {
			result = append(result, item)
		} else {
			result = append(result, Agent{ID: definition.id, Name: definition.name, Icon: definition.icon, Cloud: definition.cloud})
		}
	}
	return result
}

// These cloud agents are available even when this Mac has no CLI installation.
func CloudAgentIDs() []string {
	return []string{"claude", "agy", "codex", "pi", "kimi", "zcode", "cursor", "grok", "opencode"}
}

// Name is the agent's name as the menu bar's Agents tab shows it, or id for
// an agent outside the catalog.
func Name(id string) string {
	for _, d := range catalog {
		if d.id == id {
			return d.name
		}
	}
	return id
}

// CodexDesktopID is ChatGPT.app's Codex (bundle com.openai.codex). Its codex
// app-server can run on the cloud computer through Fennec's loopback bridge.
// It is a desktop application, never a CLI agent prepared on the runtime.
const CodexDesktopID = "codex-desktop"

var panelOrder = map[string]int{CodexDesktopID: 0, "codex": 1, "claude": 2, "agy": 3, "pi": 4, "kimi": 5}

// PanelList is the Agents tab: Codex Desktop first, then the CLI catalog with
// the cloud-capable agents ordered Codex, Claude Code, Antigravity CLI, Pi, Kimi Code.
func PanelList(discovered []Agent) []Agent {
	home, _ := os.UserHomeDir()
	return panelList(discovered, CodexDesktopAppRoots(home))
}

func panelList(discovered []Agent, appRoots []string) []Agent {
	desktop := Agent{ID: CodexDesktopID, Name: "ChatGPT / Codex Desktop", Icon: "chatgpt.svg", Cloud: true}
	if codexDesktopInstalled(appRoots) {
		desktop.Installed, desktop.Evidence = true, "application"
	}
	result := append([]Agent{desktop}, PanelCatalog(discovered)...)
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Cloud != result[j].Cloud {
			return result[i].Cloud
		}
		return rank(result[i].ID) < rank(result[j].ID)
	})
	return result
}

func rank(id string) int {
	if value, ok := panelOrder[id]; ok {
		return value
	}
	return len(panelOrder)
}

var codexDesktopApps = []string{"ChatGPT.app", "Codex.app"}

// CodexDesktopAppRoots returns the standard macOS application folders searched
// for ChatGPT.app and Codex.app.
func CodexDesktopAppRoots(home string) []string {
	roots := []string{"/Applications"}
	if filepath.IsAbs(home) {
		roots = append(roots, filepath.Join(home, "Applications"))
	}
	return roots
}

// CodexDesktopCLIDirs returns the Contents/Resources/codex-cli directories
// under roots for the desktop apps that bundle Codex.
func CodexDesktopCLIDirs(roots []string) []string {
	dirs := make([]string, 0, len(roots)*len(codexDesktopApps))
	for _, root := range roots {
		if root == "" {
			continue
		}
		for _, name := range codexDesktopApps {
			dirs = append(dirs, filepath.Join(root, name, "Contents", "Resources", "codex-cli"))
		}
	}
	return dirs
}

func codexDesktopInstalled(roots []string) bool {
	for _, dir := range CodexDesktopCLIDirs(roots) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}
