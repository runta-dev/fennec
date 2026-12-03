package installation

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInstalledBundleIdentity(t *testing.T) {
	for _, changed := range []string{"", "Contents/MacOS/fen", "Contents/MacOS/Fennec", "Contents/Resources/control-build-id", "Contents/Resources/data", "Contents/MacOS/fennec-desktop"} {
		t.Run(changed, func(t *testing.T) {
			root := t.TempDir()
			source, installed := filepath.Join(root, "source.app"), filepath.Join(root, "installed.app")
			for _, bundle := range []string{source, installed} {
				for _, name := range []string{"Contents/MacOS/fen", "Contents/MacOS/Fennec", "Contents/Resources/control-build-id", "Contents/Resources/data"} {
					path := filepath.Join(bundle, name)
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("same"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if changed != "" {
				if err := os.WriteFile(filepath.Join(installed, changed), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			command := exec.Command("sh", "-c", `. "$1"; installed_bundle_identical "$2" "$3"`, "identity", "../../scripts/macos-install-identity.sh", source, installed)
			output, err := command.CombinedOutput()
			if (err == nil) != (changed == "") {
				t.Fatalf("changed=%q: %v: %s", changed, err, output)
			}
		})
	}
}
