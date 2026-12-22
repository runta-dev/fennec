package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSessionDirectoryBelongsToUser(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "agy"} {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			request := LocalLaunch{ID: "sunny-spicy", Agent: agent, Device: "1234abcd", LocalDirectory: "/"}
			cwd, err := prepareSessionDirectory(home, request)
			if err != nil {
				t.Fatal(err)
			}
			if cwd != filepath.Join(home, ".fen", request.ID) {
				t.Fatal(cwd)
			}
			for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
				path := filepath.Join(cwd, name)
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("generated %s", name)
				}
				if err := os.WriteFile(path, []byte("personal instructions"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := prepareSessionDirectory(home, request); err != nil {
					t.Fatal(err)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "personal instructions" {
					t.Fatalf("changed %s", name)
				}
			}
		})
	}
}

func TestSessionDirectoryRejectsSymlink(t *testing.T) {
	home := t.TempDir()
	os.Mkdir(filepath.Join(home, ".fen"), 0700)
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(home, ".fen/sunny-spicy"))
	_, err := prepareSessionDirectory(home, LocalLaunch{ID: "sunny-spicy", Agent: "codex", Device: "1234abcd", LocalDirectory: "/local"})
	if err == nil {
		t.Fatal("session directory symlink accepted")
	}
	if _, err := os.Stat(filepath.Join(outside, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("wrote outside session directory")
	}
}
