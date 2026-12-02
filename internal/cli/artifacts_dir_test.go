package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArtifactsDirFindsBundleOrStandaloneLayout(t *testing.T) {
	root := t.TempDir()
	put := func(dir string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "fennec-terminal-linux-amd64"), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	app := filepath.Join(root, "Fennec.app", "Contents", "MacOS", "fen")
	if got, want := artifactsDir(app), filepath.Join(root, "Fennec.app", "Contents", "MacOS", "..", "Resources"); got != want {
		t.Fatalf("missing artifacts: got %s, want the bundle path %s", got, want)
	}
	cliBin := filepath.Join(root, "local", "bin", "fen")
	put(filepath.Join(root, "local", "share", "fennec"))
	if got, want := artifactsDir(cliBin), filepath.Join(root, "local", "bin", "..", "share", "fennec"); got != want {
		t.Fatalf("standalone: got %s, want %s", got, want)
	}
	put(filepath.Join(root, "Fennec.app", "Contents", "Resources"))
	if got, want := artifactsDir(app), filepath.Join(root, "Fennec.app", "Contents", "MacOS", "..", "Resources"); got != want {
		t.Fatalf("bundle: got %s, want %s", got, want)
	}
}
