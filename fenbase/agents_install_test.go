package fenbase

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPanelInstalledAgentsUseScopedExecutables(t *testing.T) {
	home := t.TempDir()
	binary := filepath.Join(home, ".local/fennec/agents/bin/codex")
	if err := os.MkdirAll(filepath.Dir(binary), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	server := &Server{}
	installed := func(home string) bool {
		for _, item := range server.installedAgents(home) {
			if item.ID == "codex" {
				return item.Installed
			}
		}
		return false
	}
	if installed(home) {
		t.Fatal("nonexecutable counted as installed")
	}
	if err := os.Chmod(binary, 0700); err != nil {
		t.Fatal(err)
	}
	if !installed(home) {
		t.Fatal("installed scoped executable missing")
	}
	if installed(t.TempDir()) {
		t.Fatal("installation leaked across workspaces")
	}
	if _, err := server.installPanelAgent(home, payload(map[string]string{"agent": "../../shell"})); err == nil {
		t.Fatal("unsafe installer accepted")
	}
}
