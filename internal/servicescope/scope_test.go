package servicescope

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNamespacesAndLegacyPaths(t *testing.T) {
	root := t.TempDir()
	first, err := Open(root, "alice", "shared")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(root, "bob", "shared")
	if err != nil {
		t.Fatal(err)
	}
	other, err := Open(root, "alice", "other")
	if err != nil {
		t.Fatal(err)
	}
	if first.Home == second.Home || first.Home == other.Home || first.Storage != second.Storage || first.Storage == other.Storage {
		t.Fatal("incorrect namespace ownership")
	}
	legacy := Default(root)
	if legacy.Home != root || legacy.Storage != filepath.Join(root, ".fen") {
		t.Fatal("legacy paths moved")
	}
	if _, err := Open(root, "../alice", "shared"); err == nil {
		t.Fatal("traversal accepted")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "users", "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root, "escape", "shared"); err == nil {
		t.Fatal("symlink accepted")
	}
}
