package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPruneTerminalBinariesProtectsCurrentRunningAndRecent(t *testing.T) {
	home, proc := t.TempDir(), t.TempDir()
	now := time.Now()
	root := filepath.Join(home, ".local/fennec/terminal")
	for _, name := range []string{"a", "b", "c", "d", "e", "x"} {
		directory := filepath.Join(root, strings.Repeat(name, 64))
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "fennec-server"), nil, 0700); err != nil {
			t.Fatal(err)
		}
		if name != "d" {
			if err := os.Chtimes(directory, now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
	}
	bin := filepath.Join(home, ".local/fennec/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, strings.Repeat("a", 64), "fennec-server"), filepath.Join(bin, "fennec-server")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, strings.Repeat("e", 64), "fennec-server"), filepath.Join(bin, "fennec-terminal")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(proc, "123"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, strings.Repeat("b", 64), "fennec-server"), filepath.Join(proc, "123/exe")); err != nil {
		t.Fatal(err)
	}
	if err := pruneTerminalBinaries(home, proc, now); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c", "d", "e", "x"} {
		_, err := os.Stat(filepath.Join(root, strings.Repeat(name, 64)))
		if name == "c" {
			if !os.IsNotExist(err) {
				t.Fatal("obsolete build survived", err)
			}
		} else if err != nil {
			t.Fatal("protected build removed", name, err)
		}
	}
}
