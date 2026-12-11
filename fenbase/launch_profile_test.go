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
	// Agents without a checked native launch still need the operator.
	binary := filepath.Join(home, ".local/fennec/agents/bin/claude")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := server.launchProfile(home, "claude"); err == nil {
		t.Fatal("unchecked agent received an automatic launch profile")
	}
	// The operator's profile wins over the installed agent.
	server.Config.Harnesses = map[string]HarnessConfig{"codex": {Command: []string{"/opt/codex", "app-server"}}}
	if config, err = server.launchProfile(home, "codex"); err != nil || config.Command[0] != "/opt/codex" {
		t.Fatalf("operator profile = %+v, %v", config, err)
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
