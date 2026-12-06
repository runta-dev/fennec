package agent

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// Codex CLI is discovered from a real codex executable, or from its config
// file only when no Codex Desktop app could have written that file; other
// agents' configuration evidence is unaffected.
func TestPropertyDiscoveryCountsCodexConfigOnlyWithoutDesktop(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home, apps, bin := t.TempDir(), t.TempDir(), t.TempDir()
		write := func(path, data string, mode os.FileMode) {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(data), mode); err != nil {
				t.Fatal(err)
			}
		}
		binary := proptest.Pick(r, "none", "cli", "launcher", "plain-file")
		switch binary {
		case "cli":
			write(filepath.Join(bin, "codex"), "#!/bin/sh\n", 0755)
		case "launcher":
			write(filepath.Join(bin, "codex"), "#!/bin/sh\n# Fennec managed launcher v1\n", 0755)
		case "plain-file":
			write(filepath.Join(bin, "codex"), "#!/bin/sh\n", 0644)
		}
		config := r.Intn(4) != 0
		if config {
			write(filepath.Join(home, ".codex/config.toml"), proptest.Word(r, 20), 0600)
		}
		claudeConfig := r.Intn(2) == 0
		if claudeConfig {
			write(filepath.Join(home, ".claude/settings.json"), "{}", 0600)
		}
		app := proptest.Pick(r, "", "ChatGPT.app", "Codex.app")
		desktop := app != "" && r.Intn(4) != 0
		if app != "" {
			resources := filepath.Join(apps, app, "Contents/Resources")
			if desktop {
				resources = filepath.Join(resources, "codex-cli")
			}
			if err := os.MkdirAll(resources, 0700); err != nil {
				t.Fatal(err)
			}
		}
		found := map[string]string{}
		for _, item := range discoverAt(home, []string{bin}, []string{filepath.Join(apps, "missing"), apps}) {
			found[item.ID] = item.Evidence
		}
		want := ""
		switch {
		case binary == "cli":
			want = "executable"
		case config && !desktop:
			want = "configuration"
		}
		if found["codex"] != want {
			t.Fatalf("binary %s, config %v, app %q with CLI resources %v: codex evidence %q, want %q", binary, config, app, desktop, found["codex"], want)
		}
		if claudeConfig != (found["claude"] == "configuration") {
			t.Fatalf("claude config %v, discovered %q", claudeConfig, found["claude"])
		}
	})
}
