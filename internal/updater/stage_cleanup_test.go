package updater

import (
	"fennec/internal/installation"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanOldStagingPrunesUpdateBackups(t *testing.T) {
	parent := t.TempDir()
	bundle := filepath.Join(parent, "Fennec.app")
	if err := os.MkdirAll(filepath.Join(bundle, "Contents"), 0755); err != nil {
		t.Fatal(err)
	}
	autoupdate := filepath.Join(parent, ".fennec-autoupdate")
	if err := os.MkdirAll(filepath.Join(autoupdate, "staged-payload"), 0755); err != nil {
		t.Fatal(err)
	}

	stale := filepath.Join(parent, ".fennec-update-stale")
	exe := filepath.Join(stale, "Fennec.app", "Contents/MacOS/fen")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	for _, p := range []string{exe, filepath.Dir(exe), filepath.Join(stale, "Fennec.app", "Contents"), filepath.Join(stale, "Fennec.app"), stale} {
		_ = os.Chtimes(p, old, old)
	}

	used := filepath.Join(parent, ".fennec-update-used")
	usedExe := filepath.Join(used, "Fennec.app", "Contents/MacOS/fen")
	if err := os.MkdirAll(filepath.Dir(usedExe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usedExe, []byte("mapped"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{usedExe, filepath.Dir(usedExe), filepath.Join(used, "Fennec.app", "Contents"), filepath.Join(used, "Fennec.app"), used} {
		_ = os.Chtimes(p, old, old)
	}

	fresh := filepath.Join(parent, ".fennec-update-fresh")
	freshExe := filepath.Join(fresh, "incoming.app", "Contents/MacOS/fen")
	if err := os.MkdirAll(filepath.Dir(freshExe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshExe, []byte("incoming"), 0755); err != nil {
		t.Fatal(err)
	}

	prev := installation.RunningExecutables
	installation.RunningExecutables = func() []string {
		return []string{usedExe, "/usr/bin/zsh"}
	}
	t.Cleanup(func() { installation.RunningExecutables = prev })

	CleanOldStaging(bundle)

	if _, err := os.Stat(autoupdate); !os.IsNotExist(err) {
		t.Fatal("leftover .fennec-autoupdate was kept")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale .fennec-update-* backup was kept")
	}
	if _, err := os.Stat(used); err != nil {
		t.Fatal("in-use backup was removed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("recently written staging was removed")
	}
	if _, err := os.Stat(bundle); err != nil {
		t.Fatal("live app was touched")
	}
}
