package cli

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"fennec/internal/proptest"
)

func writeRemovalCleanupFixture(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Every cleanup forgets what the last preparation recorded about the cloud
// computer and leaves every other configuration file untouched.
func TestPropertyRemovalCleanupForgetsPreparationState(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("removal cleanup talks to launchd and ChatGPT on macOS")
	}
	preparation := []string{"prepared-runtime.json", "installed-runtime.json", "preparation.json", "preparation-cache-status.json", "route-results.json"}
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		config := filepath.Join(home, ".config/fennec")
		var written []string
		for _, name := range preparation {
			if r.Intn(4) != 0 {
				writeRemovalCleanupFixture(t, filepath.Join(config, name), proptest.Text(r, 40))
				written = append(written, name)
			}
		}
		kept := map[string]string{}
		for range 1 + r.Intn(4) {
			path := filepath.Join(config, proptest.Pick(r, "", "accounts/")+"keep-"+proptest.Word(r, 8)+".json")
			kept[path] = proptest.Text(r, 40)
			writeRemovalCleanupFixture(t, path, kept[path])
		}
		performRemovalCleanup(context.Background(), home, filepath.Join(home, ".Trash/Fennec.app"), nil, false, nil)
		for _, name := range written {
			if _, err := os.Lstat(filepath.Join(config, name)); !os.IsNotExist(err) {
				t.Fatalf("%s survived the cleanup (%v)", name, err)
			}
		}
		for path, data := range kept {
			if got, err := os.ReadFile(path); err != nil || string(got) != data {
				t.Fatalf("%s changed: %q %v", path, got, err)
			}
		}
	})
}

// Removing the application removes all of Fennec's configuration, so a
// reinstall starts fresh, while logs and other applications' files stay.
func TestPropertyRemovalCleanupRemovesConfigurationWithTheApp(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("removal cleanup talks to launchd, defaults and ChatGPT on macOS")
	}
	configuration := []string{".config/fennec", ".local/share/fennec", "Library/Caches/com.runta.fennec", "Library/WebKit/com.runta.fennec", "Library/HTTPStorages/com.runta.fennec", "Library/Application Support/com.runta.fennec", "Library/Saved Application State/com.runta.fennec.savedState"}
	keptDirs := []string{"Library/Logs/Fennec", ".config/other", "Library/Caches/com.example.other", "Library/Application Support/Other"}
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		var removed []string
		for _, dir := range configuration {
			if r.Intn(3) != 0 {
				writeRemovalCleanupFixture(t, filepath.Join(home, dir, proptest.Word(r, 6), "data-"+proptest.Word(r, 6)), proptest.Text(r, 30))
				removed = append(removed, dir)
			}
		}
		if r.Intn(2) == 0 {
			writeRemovalCleanupFixture(t, filepath.Join(home, "Library/Preferences/com.runta.fennec.plist"), "<plist/>")
			removed = append(removed, "Library/Preferences/com.runta.fennec.plist")
		}
		kept := map[string]string{}
		for _, dir := range keptDirs {
			path := filepath.Join(home, dir, "data-"+proptest.Word(r, 6))
			kept[path] = proptest.Text(r, 30)
			writeRemovalCleanupFixture(t, path, kept[path])
		}
		performRemovalCleanup(context.Background(), home, filepath.Join(home, ".Trash/Fennec.app"), nil, true, nil)
		for _, path := range removed {
			if _, err := os.Lstat(filepath.Join(home, path)); !os.IsNotExist(err) {
				t.Fatalf("%s survived removing the application (%v)", path, err)
			}
		}
		for path, data := range kept {
			if got, err := os.ReadFile(path); err != nil || string(got) != data {
				t.Fatalf("%s changed: %q %v", path, got, err)
			}
		}
	})
}
