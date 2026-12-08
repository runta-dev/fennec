package installation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func stagingDir(t *testing.T, parent, name, bundle string, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	exe := filepath.Join(dir, bundle, "Contents/MacOS/fen")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(exe, []byte("fen"), 0755)
	at := time.Now().Add(-age)
	for _, p := range []string{exe, filepath.Dir(exe), filepath.Join(dir, bundle, "Contents"), filepath.Join(dir, bundle), dir} {
		os.Chtimes(p, at, at)
	}
	return dir
}

// Previous bundles kept by updates are removed once nothing runs from them;
// one a process still executes from, and one being written now, stay.
func TestPruneStagingRemovesUnusedBackups(t *testing.T) {
	parent := t.TempDir()
	os.MkdirAll(filepath.Join(parent, "Fennec.app"), 0755)
	stale := stagingDir(t, parent, ".fennec-update-1", "Fennec.app", 48*time.Hour)
	interrupted := stagingDir(t, parent, ".fennec-update-2", "incoming.app", 72*time.Hour)
	used := stagingDir(t, parent, ".fennec-update-3", "Fennec.app", 48*time.Hour)
	fresh := stagingDir(t, parent, ".fennec-update-4", "incoming.app", time.Minute)
	old := RunningExecutables
	RunningExecutables = func() []string { return []string{filepath.Join(used, "Fennec.app/Contents/MacOS/fen"), "/usr/bin/zsh"} }
	defer func() { RunningExecutables = old }()

	removed := PruneStaging(parent)
	if len(removed) != 2 {
		t.Fatalf("removed %v", removed)
	}
	for dir, want := range map[string]bool{stale: false, interrupted: false, used: true, fresh: true} {
		if _, err := os.Stat(dir); (err == nil) != want {
			t.Errorf("%s present=%v, want %v", filepath.Base(dir), err == nil, want)
		}
	}
	if _, err := os.Stat(filepath.Join(parent, "Fennec.app")); err != nil {
		t.Fatal("the installed bundle was touched")
	}
}

// Only an incoming.app written just now is an update under way; one an
// interrupted install left days ago is not (it blocked every Trash cleanup).
func TestUpdateInProgressIgnoresAbandonedIncoming(t *testing.T) {
	parent := t.TempDir()
	stagingDir(t, parent, ".fennec-update-1", "incoming.app", 72*time.Hour)
	stagingDir(t, parent, ".fennec-update-2", "Fennec.app", time.Minute)
	if UpdateInProgress(parent) {
		t.Fatal("an abandoned incoming.app counted as an update under way")
	}
	stagingDir(t, parent, ".fennec-update-3", "incoming.app", time.Minute)
	if !UpdateInProgress(parent) {
		t.Fatal("an update under way was not seen")
	}
}

// A prepared update waiting for the user to click Restart must not be deleted
// by the hourly PruneStaging sweep even after stagingActive has elapsed. Once
// applied, its retained backup directory becomes eligible for pruning again.
func TestPruneStagingPreservesActivePreparedUpdate(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(t.TempDir(), "source.app")
	dest := filepath.Join(parent, "Fennec.app")
	bundle(t, source, "com.runta.fennec", "new")
	bundle(t, dest, "com.runta.fennec", "old")
	stale := stagingDir(t, parent, ".fennec-update-stale", "Fennec.app", 2*time.Hour)

	old := RunningExecutables
	RunningExecutables = func() []string { return nil }
	defer func() { RunningExecutables = old }()

	prepared, err := Prepare(context.Background(), source, dest, true, operations())
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()

	// Age the active prepared work directory past stagingActive so PruneStaging
	// would remove it if it were not tracked.
	aged := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{prepared.incoming, prepared.work} {
		if err := os.Chtimes(p, aged, aged); err != nil {
			t.Fatal(err)
		}
	}

	removed := PruneStaging(parent)
	if len(removed) != 1 || removed[0] != stale {
		t.Fatalf("removed %v, want only [%s]", removed, stale)
	}
	if _, err := os.Stat(prepared.incoming); err != nil {
		t.Fatalf("active prepared incoming.app was pruned: %v", err)
	}

	result, err := prepared.Apply(context.Background())
	if err != nil {
		t.Fatalf("Apply after PruneStaging failed: %v", err)
	}
	if contents(t, dest) != "new" {
		t.Fatalf("installed contents = %q, want new", contents(t, dest))
	}

	// After Apply, the backup directory is no longer an active prepared update
	// and must be pruned once aged and unused.
	// recentlyWritten looks two levels down (Fennec.app/Contents), so age the
	// whole backup tree, not only the bundle and its directory.
	backupDir := filepath.Dir(result.Backup)
	if err := filepath.WalkDir(backupDir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, aged, aged)
	}); err != nil {
		t.Fatal(err)
	}
	removed = PruneStaging(parent)
	if len(removed) != 1 || removed[0] != backupDir {
		t.Fatalf("post-apply removed %v, want [%s]", removed, backupDir)
	}
}
