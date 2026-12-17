package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDiscoveryEvidence(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	os.MkdirAll(bin, 0700)
	os.WriteFile(filepath.Join(bin, "pi"), []byte("test"), 0700)
	os.WriteFile(filepath.Join(bin, "grok"), []byte("unrelated"), 0700)
	os.MkdirAll(filepath.Join(home, ".kimi", "skills"), 0700)
	found := discoverAt(home, []string{bin}, nil)
	if len(found) != 1 || found[0].ID != "pi" {
		t.Fatalf("false positives: %+v", found)
	}
	// ~/.kimi is the legacy Python kimi-cli, another product: not evidence.
	os.WriteFile(filepath.Join(home, ".kimi/config.toml"), []byte(""), 0600)
	if found = discoverAt(home, []string{bin}, nil); len(found) != 1 {
		t.Fatalf("legacy kimi-cli taken for Kimi Code: %+v", found)
	}
	os.MkdirAll(filepath.Join(home, ".kimi-code"), 0700)
	os.WriteFile(filepath.Join(home, ".kimi-code/config.toml"), []byte(""), 0600)
	found = discoverAt(home, []string{bin}, nil)
	if len(found) != 2 || found[1].ID != "kimi" {
		t.Fatalf("missing config evidence: %+v", found)
	}
}

func TestDiscoverSetsLocalLocation(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	os.MkdirAll(bin, 0700)
	os.WriteFile(filepath.Join(bin, "pi"), []byte("test"), 0700)
	found := discoverAt(home, []string{bin}, nil)
	if len(found) != 1 || found[0].Location != "local" {
		t.Fatalf("discoverAt = %+v, want location local", found)
	}
	raw, err := json.Marshal(found)
	if err != nil || !strings.Contains(string(raw), `"location":"local"`) {
		t.Fatalf("json = %s, err = %v", raw, err)
	}
	for _, entry := range panelList(found, nil) {
		if entry.Location != "local" {
			t.Fatalf("panel entry %s location = %q, want local", entry.ID, entry.Location)
		}
	}
}

func TestCloudCatalogDoesNotDependOnInstallation(t *testing.T) {
	expected := []string{"claude", "agy", "codex", "pi", "kimi", "zcode", "opencode", "grok", "cursor"}
	empty := PanelCatalog(nil)
	if len(empty) != len(expected) {
		t.Fatal(empty)
	}
	for i, id := range expected {
		if empty[i].ID != id || empty[i].Installed || empty[i].Evidence != "" {
			t.Fatal("placeholder claims installation", empty[i])
		}
	}
	present := PanelCatalog([]Agent{{ID: "codex", Installed: true, Name: "Codex", Evidence: "executable"}, {ID: "kimi", Installed: true, Name: "Kimi Code", Evidence: "configuration"}})
	if len(present) != len(expected) || present[2].ID != "codex" || !present[2].Installed || !present[4].Installed || present[4].ID != "kimi" {
		t.Fatal("missing or duplicate catalog entries", present)
	}
	if got := discoverAt(t.TempDir(), nil, nil); len(got) != 0 {
		t.Fatal("placeholders contaminated real discovery", got)
	}
}

func TestCleanMacKeepsCloudAgentEntryPoints(t *testing.T) {
	home := t.TempDir()
	discovered := discoverAt(home, nil, nil)
	if len(discovered) != 0 {
		t.Fatal("clean fixture contains installed agents")
	}
	panel := PanelCatalog(discovered)
	byID := map[string]Agent{}
	for _, entry := range panel {
		byID[entry.ID] = entry
	}
	for _, id := range CloudAgentIDs() {
		entry, ok := byID[id]
		if !ok || !entry.Cloud || entry.Installed || entry.Evidence != "" {
			t.Fatalf("cloud entry %s unavailable or pretends to be installed: %+v", id, entry)
		}
	}
}

func TestPanelListOrdersCodexDesktopFirst(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "ChatGPT.app/Contents/Resources/codex-cli"), 0700)
	panel := panelList(nil, []string{root})
	order := []string{}
	for _, entry := range panel[:6] {
		order = append(order, entry.ID)
	}
	if strings.Join(order, ",") != "codex-desktop,codex,claude,agy,pi,kimi" || !panel[0].Installed || !panel[0].Cloud {
		t.Fatal(order, panel[0])
	}
	if absent := panelList(nil, []string{t.TempDir()}); absent[0].ID != CodexDesktopID || absent[0].Installed {
		t.Fatal(absent[0])
	}
	for _, entry := range PanelCatalog(nil) {
		if entry.ID == CodexDesktopID {
			t.Fatal("desktop application leaked into runtime catalog")
		}
	}
}

func TestCatalogExcludesUnsupportedAgents(t *testing.T) {
	home, apps := t.TempDir(), t.TempDir()
	bin := filepath.Join(home, "bin")
	write := func(path, data string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(apps, "Claude.app/Contents/Info.plist"), "plist", 0600)
	write(filepath.Join(apps, "Claude.app/Contents/MacOS/Claude"), "app", 0700)
	for _, name := range []string{"devin", "gemini", "copilot", "inkwell"} {
		write(filepath.Join(bin, name), "bin", 0700)
	}
	discovered := discoverAt(home, []string{bin}, []string{apps})
	if len(discovered) != 0 {
		t.Fatalf("unsupported agents discovered: %+v", discovered)
	}
	panel := panelList([]Agent{
		{ID: "claude-desktop", Installed: true, Evidence: "application"},
		{ID: "devin", Installed: true, Evidence: "executable"},
		{ID: "gemini", Installed: true, Evidence: "executable"},
		{ID: "copilot", Installed: true, Evidence: "executable"},
		{ID: "inkwell", Installed: true, Evidence: "executable"},
	}, []string{apps})
	for _, entry := range panel {
		if !entry.Cloud {
			t.Fatalf("unsupported entry in panel: %+v", entry)
		}
		switch entry.ID {
		case "claude-desktop", "devin", "gemini", "copilot", "inkwell":
			t.Fatalf("removed agent leaked into panel: %+v", entry)
		}
	}
}

// FEN-27: Codex Desktop writes ~/.codex/config.toml, so with the app installed
// that file alone must not show Codex CLI as installed on this Mac.
func TestCodexConfigFromDesktopIsNotTheCLI(t *testing.T) {
	home, apps := t.TempDir(), t.TempDir()
	config := filepath.Join(home, ".codex/config.toml")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, nil, 0600); err != nil {
		t.Fatal(err)
	}
	codex := func() bool {
		for _, item := range discoverAt(home, nil, []string{apps}) {
			if item.ID == "codex" {
				return true
			}
		}
		return false
	}
	if !codex() {
		t.Fatal("config without Codex Desktop should still count")
	}
	if err := os.MkdirAll(filepath.Join(apps, "Codex.app/Contents/Resources/codex-cli"), 0700); err != nil {
		t.Fatal(err)
	}
	if codex() {
		t.Fatal("Codex Desktop's config counted as Codex CLI")
	}
}

// FEN-1226: Claude Desktop writes ~/.claude/settings.json and bundles its own
// binaries under Claude.app and ~/Library/Application Support/Claude. None of
// those may count as an installed Claude Code CLI; only a real CLI executable
// (e.g. on PATH or in ~/.claude/local/claude) counts.
func TestClaudeDesktopIsNotClaudeCLI(t *testing.T) {
	home, apps := t.TempDir(), t.TempDir()
	write := func(path, data string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	// Claude Desktop app bundle, Application Support data/binary, and ~/.claude/settings.json.
	write(filepath.Join(apps, "Claude.app/Contents/Info.plist"), "plist", 0600)
	write(filepath.Join(apps, "Claude.app/Contents/MacOS/Claude"), "#!/bin/sh\n", 0755)
	appBundleBin := filepath.Join(apps, "Claude.app/Contents/Resources/claude")
	write(appBundleBin, "#!/bin/sh\n", 0755)
	appSupportBin := filepath.Join(home, "Library/Application Support/Claude/claude-code/2.1.0/claude")
	write(appSupportBin, "#!/bin/sh\n", 0755)
	write(filepath.Join(home, ".claude/settings.json"), "{}", 0600)

	// Even if Claude Desktop directories are on PATH or symlinked from ~/.local/bin/claude,
	// none of them count as Claude Code CLI.
	localBin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(localBin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(appSupportBin, filepath.Join(localBin, "claude")); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		localBin,
		filepath.Dir(appBundleBin),
		filepath.Dir(appSupportBin),
	}
	if found := discoverAt(home, paths, []string{apps}); len(found) != 0 {
		t.Fatalf("Claude Desktop artifacts misdetected as Claude CLI: %+v", found)
	}
	for _, entry := range panelList(discoverAt(home, paths, []string{apps}), []string{apps}) {
		if entry.ID == "claude" && (entry.Installed || entry.Evidence != "") {
			t.Fatalf("Claude Desktop made panel claim Claude Code is installed: %+v", entry)
		}
	}

	// Installing the real Claude Code CLI under ~/.claude/local/claude must be detected.
	localClaudeDir := filepath.Join(home, ".claude/local")
	write(filepath.Join(localClaudeDir, "claude"), "#!/bin/sh\n", 0755)
	hasLocalDir := false
	for _, dir := range searchPaths(home) {
		if dir == localClaudeDir {
			hasLocalDir = true
			break
		}
	}
	if !hasLocalDir {
		t.Fatalf("searchPaths(%q) missing %q", home, localClaudeDir)
	}
	found := discoverAt(home, []string{localClaudeDir}, []string{apps})
	if len(found) != 1 || found[0].ID != "claude" || !found[0].Installed || found[0].Evidence != "executable" {
		t.Fatalf("real ~/.claude/local/claude not detected: %+v", found)
	}
}

// The menu-bar panel inverts agent icons in the dark theme unless the file
// name carries "-color" (panel.css), so a full-color brand mark under any
// other name renders in its inverse colors (FEN-766: Antigravity).
func TestColorAgentIconsAreNamedColor(t *testing.T) {
	brandColor := regexp.MustCompile(`(?i)(?:fill|stop-color|stroke)="(#[0-9a-f]{3,8})"`)
	for _, d := range append(catalog, definition{icon: "chatgpt.svg"}) {
		raw, err := os.ReadFile(filepath.Join("..", "..", "native", "macos", "UI", "icons", d.icon))
		if err != nil {
			t.Fatal(err)
		}
		colored := false
		for _, match := range brandColor.FindAllStringSubmatch(string(raw), -1) {
			switch strings.ToLower(match[1]) {
			case "#000", "#000000", "#fff", "#ffffff":
			default:
				colored = true
			}
		}
		if named := strings.Contains(d.icon, "-color"); colored != named {
			t.Errorf("%s: full color %v, but named -color %v", d.icon, colored, named)
		}
	}
}
