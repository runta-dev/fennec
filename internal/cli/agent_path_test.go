package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/agentpath"
	"fennec/internal/launcher"
)

// With the process PATH minimal, Cursor's `agent` in a known install dir is
// still found through the fallback, and the line goes to agent-path.log.
func TestCursorAliasCommandFindsAgentOutsideTheProcessPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	versions := filepath.Join(home, ".local/share/cursor-agent/versions/1")
	bin := filepath.Join(home, ".local/bin")
	os.MkdirAll(versions, 0700)
	os.MkdirAll(bin, 0700)
	os.WriteFile(filepath.Join(versions, "cursor-agent"), []byte("#!/bin/sh\nexit 0\n"), 0700)
	os.Symlink(filepath.Join(versions, "cursor-agent"), filepath.Join(bin, "agent"))
	t.Setenv("PATH", "/usr/bin:/bin")

	if name, err := cursorAliasCommand(home, nil); err != nil || name != "cursor-agent" {
		t.Fatal(name, err)
	}
	data, err := os.ReadFile(agentpath.LogPath(home))
	if err != nil || !strings.Contains(string(data), `"caller":"cursor-alias"`) || !strings.Contains(string(data), filepath.Join(bin, "agent")) {
		t.Fatalf("log %q, %v", data, err)
	}
	// A normal launch writes nothing.
	os.Remove(agentpath.LogPath(home))
	t.Setenv("PATH", bin)
	if _, err := cursorAliasCommand(home, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(agentpath.LogPath(home)); err == nil {
		t.Fatal("the process PATH was enough but a log line was written")
	}
}

func TestRunAgentOriginalFindsTheCLIOutsideTheProcessPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	self, _ := os.Executable()
	if _, err := resolveRunAgentOriginal("codex", home, self); err == nil || !strings.Contains(err.Error(), "original codex executable not found outside Fennec shims") {
		t.Fatalf("got %v", err)
	}
	codex := filepath.Join(home, ".local/bin/codex")
	os.MkdirAll(filepath.Dir(codex), 0700)
	os.WriteFile(codex, []byte("#!/bin/sh\nexit 0\n"), 0700)
	got, err := resolveRunAgentOriginal("codex", home, self)
	if err != nil || got != codex {
		t.Fatalf("got %q, %v", got, err)
	}
	data, _ := os.ReadFile(agentpath.LogPath(home))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"not_found":true`) || !strings.Contains(lines[1], `"caller":"`+launcher.CallerRunAgent+`"`) || !strings.Contains(lines[1], codex) {
		t.Fatalf("log %q", data)
	}
}
