//go:build linux

package fenbase

import (
	"fennec/internal/agentservice"
	"fennec/internal/servicescope"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// installCodexPackage lays out what agents.install leaves in a service home:
// a bin symlink to the npm package's script, and the platform binary beside it.
func installCodexPackage(t *testing.T, home string) string {
	t.Helper()
	root := filepath.Join(home, ".local/fennec/agent-versions/codex-latest/lib/node_modules/@openai/codex")
	script := filepath.Join(root, "bin/codex.js")
	platform := filepath.Join(root, "node_modules/@openai/codex-linux-x64")
	native := filepath.Join(platform, "vendor/x86_64-unknown-linux-musl/bin/codex")
	for _, directory := range []string{filepath.Dir(script), filepath.Dir(native), filepath.Join(home, ".local/fennec/agents/bin")} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(script, []byte("#!/usr/bin/env node\n"), 0700); err != nil {
		t.Fatal(err)
	}
	// The test binary stands in for the native executable: it is a real ELF file.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(native, data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(platform, "package.json"), []byte(`{"version":"1.2.3"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(script, filepath.Join(home, ".local/fennec/agents/bin/codex")); err != nil {
		t.Fatal(err)
	}
	return native
}

func TestLaunchProfileComesFromTheInstalledAgent(t *testing.T) {
	server := &Server{}
	if _, err := server.launchProfile(t.TempDir(), "codex"); err == nil {
		t.Fatal("a workspace without the agent received a launch profile")
	}
	home := t.TempDir()
	native := installCodexPackage(t, home)
	config, err := server.launchProfile(home, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{native, "app-server", "--listen", "stdio://"}; !slices.Equal(config.Command, want) {
		t.Fatalf("command = %q, want %q", config.Command, want)
	}
	if !config.RemoteToolsOnly || config.Version != "1.2.3" || !slices.Contains(config.NetworkAllow, "chatgpt.com:443") {
		t.Fatalf("profile = %+v", config)
	}
	if want := []string{filepath.Dir(filepath.Dir(native))}; !slices.Equal(config.ReadOnly, want) {
		t.Fatalf("read-only mounts = %q, want only the platform package %q", config.ReadOnly, want)
	}
	if desktop, err := server.launchProfile(home, "codex-desktop"); err != nil || desktop.Command[0] != native {
		t.Fatalf("codex-desktop profile = %+v, %v", desktop, err)
	}
	// Unknown agents still need the operator.
	binary := filepath.Join(home, ".local/fennec/agents/bin/unknown-agent")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := server.launchProfile(home, "unknown-agent"); err == nil {
		t.Fatal("unknown agent received an automatic launch profile")
	}
	// The operator's profile wins over the installed agent.
	server.Config.Harnesses = map[string]HarnessConfig{"codex": {Command: []string{"/opt/codex", "app-server"}}}
	if config, err = server.launchProfile(home, "codex"); err != nil || config.Command[0] != "/opt/codex" {
		t.Fatalf("operator profile = %+v, %v", config, err)
	}
}

func TestLaunchProfileSupportsAllInstalledAgents(t *testing.T) {
	home := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	elfData, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	writeELF := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, elfData, 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	linkBin := func(name, target string) {
		t.Helper()
		binDir := filepath.Join(home, ".local/fennec/agents/bin")
		if err := os.MkdirAll(binDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(binDir, name)); err != nil {
			t.Fatal(err)
		}
	}

	// Shared node runtime
	node := filepath.Join(home, ".local/fennec/node/bin/node")
	writeELF(node)

	// Native ELF agents: claude, agy, grok, opencode
	claudeBin := filepath.Join(home, ".local/fennec/agent-versions/claude-latest/lib/node_modules/@anthropic-ai/claude-code/bin/claude.exe")
	writeELF(claudeBin)
	writeFile(filepath.Join(filepath.Dir(filepath.Dir(claudeBin)), "package.json"), `{"version":"2.1.0"}`, 0600)
	linkBin("claude", claudeBin)

	agyBin := filepath.Join(home, ".local/fennec/agent-versions/agy.1/antigravity")
	writeELF(agyBin)
	linkBin("agy", agyBin)

	grokBin := filepath.Join(home, ".local/fennec/agent-versions/grok.1/grok")
	writeELF(grokBin)
	linkBin("grok", grokBin)

	opencodeBin := filepath.Join(home, ".local/fennec/agent-versions/opencode-latest/lib/node_modules/@opencode/cli/bin/opencode.exe")
	writeELF(opencodeBin)
	writeFile(filepath.Join(filepath.Dir(filepath.Dir(opencodeBin)), "package.json"), `{"version":"2.4.0"}`, 0600)
	linkBin("opencode", opencodeBin)

	// Node script agents: kimi, pi
	kimiScript := filepath.Join(home, ".local/fennec/agent-versions/kimi-latest/lib/node_modules/@moonshot-ai/kimi-code/dist/main.mjs")
	writeFile(kimiScript, "#!/usr/bin/env node\n", 0700)
	writeFile(filepath.Join(filepath.Dir(filepath.Dir(kimiScript)), "package.json"), `{"version":"2.8.0"}`, 0600)
	linkBin("kimi", kimiScript)

	piScript := filepath.Join(home, ".local/fennec/agent-versions/pi-latest/lib/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js")
	writeFile(piScript, "#!/usr/bin/env node\n", 0700)
	writeFile(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(piScript))), "package.json"), `{"version":"1.6.1"}`, 0600)
	linkBin("pi", piScript)

	// Cursor CLI bundled node + index.js
	cursorDir := filepath.Join(home, ".local/fennec/agent-versions/cursor-agent.1/package")
	cursorWrapper := filepath.Join(cursorDir, "cursor-agent")
	cursorNode := filepath.Join(cursorDir, "node")
	cursorIndex := filepath.Join(cursorDir, "index.js")
	writeFile(cursorWrapper, "#!/usr/bin/env bash\n", 0700)
	writeELF(cursorNode)
	writeFile(cursorIndex, "// cursor\n", 0600)
	linkBin("cursor-agent", cursorWrapper)

	// ZCode shell wrapper
	zcodeStage := filepath.Join(home, ".local/fennec/agent-versions/zcode.1")
	zcodeNode := filepath.Join(zcodeStage, "tools/node_modules/.bin/node")
	zcodeScript := filepath.Join(zcodeStage, "source/apps/zcode-cli/packages/cli/dist/zcode.cjs")
	zcodeWrapper := filepath.Join(zcodeStage, "zcode")
	writeELF(zcodeNode)
	writeFile(zcodeScript, "// zcode\n", 0600)
	writeFile(zcodeWrapper, "#!/bin/sh\nexec \""+zcodeNode+"\" \""+zcodeScript+"\" \"$@\"\n", 0700)
	linkBin("zcode", zcodeWrapper)

	server := &Server{}
	cases := []struct {
		id      string
		wantCmd []string
	}{
		{"claude", []string{claudeBin, "--print", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}},
		{"agy", []string{agyBin, "acp"}},
		{"grok", []string{grokBin, "agent", "--no-leader", "stdio"}},
		{"opencode", []string{opencodeBin, "acp"}},
		{"kimi", []string{node, kimiScript, "acp"}},
		{"pi", []string{node, piScript, "--mode", "rpc"}},
		{"cursor", []string{cursorNode, "--disable-sigusr1", cursorIndex, "acp"}},
		{"zcode", []string{zcodeNode, zcodeScript, "app-server", "--stdio"}},
	}
	for _, tc := range cases {
		cfg, err := server.launchProfile(home, tc.id)
		if err != nil {
			t.Fatalf("%s: launchProfile failed: %v", tc.id, err)
		}
		if !slices.Equal(cfg.Command, tc.wantCmd) {
			t.Fatalf("%s: command = %q, want %q", tc.id, cfg.Command, tc.wantCmd)
		}
		if !cfg.RemoteToolsOnly || len(cfg.NetworkAllow) == 0 || len(cfg.ReadOnly) == 0 {
			t.Fatalf("%s: incomplete profile %+v", tc.id, cfg)
		}
	}
}

func TestActiveProfileEnablesAnImportedAccountOnce(t *testing.T) {
	scope, err := servicescope.Open(t.TempDir(), "user", "workspace")
	if err != nil {
		t.Fatal(err)
	}
	service := agentservice.Service{Scope: scope}
	profile, err := activeProfile(service, "codex")
	if err != nil || profile.Revision != 0 {
		t.Fatalf("signed-out profile = %+v, %v", profile, err)
	}
	auth := filepath.Join(scope.Home, ".local/fennec/native/codex/auth.json")
	if err := os.MkdirAll(filepath.Dir(auth), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(auth, []byte(`{"tokens":{"access_token":"header.payload.signature","refresh_token":"refresh-token-value","account_id":"account"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	account, err := service.Account("codex")
	if err != nil {
		t.Fatal(err)
	}
	if account.Status != "signed_in" {
		t.Skipf("fixture is not a signed-in Codex account (%s)", account.Status)
	}
	profile, err = activeProfile(service, "codex")
	if err != nil || profile.Revision != 1 || profile.Mode != "native" {
		t.Fatalf("imported profile = %+v, %v", profile, err)
	}
	if again, err := activeProfile(service, "codex"); err != nil || again.Revision != 1 {
		t.Fatalf("second start changed the profile: %+v, %v", again, err)
	}
}
