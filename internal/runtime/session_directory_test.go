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

func TestRetireOnlyGeneratedInstructions(t *testing.T) {
	const original = "# Fennec\n- This Mac SSH alias: \"test\"\nGenerated fixture\n"
	const link = "@AGENTS.md\n"
	templates := sessionTemplates{instructionSignature("/sample", original): true}
	for _, tc := range []struct {
		name, agents, claude            string
		symlink, moveAgents, moveClaude bool
	}{
		{"generated pair", original, link, false, true, true},
		{"different computer", "# Fennec\n- This Mac SSH alias: \"second\"\nGenerated fixture\n", link, false, true, true},
		{"user postscript", original + "Personal rules\n", link, false, false, false},
		{"custom Claude", original, link + "Personal rules\n", false, true, false},
		{"external instructions", original, link, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cwd := t.TempDir()
			for name, text := range map[string]string{"AGENTS.md": tc.agents, "CLAUDE.md": tc.claude} {
				path := filepath.Join(cwd, name)
				if tc.symlink && name == "AGENTS.md" {
					external := filepath.Join(t.TempDir(), name)
					if err := os.Symlink(external, path); err != nil {
						t.Fatal(err)
					}
					path = external
				}
				if err := os.WriteFile(path, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := templates.retire(cwd); err != nil {
					t.Fatal(err)
				}
			}
			backups, err := filepath.Glob(filepath.Join(cwd, ".fennec-retired-*"))
			if err != nil || tc.moveAgents && len(backups) != 1 || !tc.moveAgents && len(backups) != 0 {
				t.Fatalf("unexpected backups %v: %v", backups, err)
			}
			check := func(name, want string, moved bool) {
				t.Helper()
				path := filepath.Join(cwd, name)
				if moved {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Fatalf("%s still active: %v", name, err)
					}
					path = filepath.Join(backups[0], name+".bak")
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != want {
					t.Fatalf("%s was not preserved: %v", name, err)
				}
			}
			check("AGENTS.md", tc.agents, tc.moveAgents)
			check("CLAUDE.md", tc.claude, tc.moveClaude)
		})
	}
}
