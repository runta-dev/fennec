package installation

import (
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Only a staging directory with an incoming.app written in the last ten
// minutes is an update in progress, and pruning removes exactly the staging
// directories that are neither recent nor executed from.
func TestPropertyStagingPruneAndUpdateDetectionFollowRecencyAndUse(t *testing.T) {
	saved := RunningExecutables
	t.Cleanup(func() { RunningExecutables = saved })
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		parent := t.TempDir()
		var running, wantRemoved []string
		wantUpdate := false
		for i := range 1 + r.Intn(4) {
			dir := filepath.Join(parent, ".fennec-update-"+proptest.Word(r, 6)+string(rune('a'+i)))
			incoming := r.Intn(2) == 0
			bundle := "Fennec.app"
			if incoming {
				bundle = "incoming.app"
			}
			executable := filepath.Join(dir, bundle, "Contents", "MacOS", "fen")
			if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(executable, []byte("fixture"), 0o755); err != nil {
				t.Fatal(err)
			}
			age := time.Duration(1+r.Intn(8)) * time.Minute
			recent := r.Intn(2) == 0
			if !recent {
				age = time.Duration(11+r.Intn(60*24*30)) * time.Minute
			}
			stamp := time.Now().Add(-age)
			var paths []string
			filepath.WalkDir(dir, func(path string, _ fs.DirEntry, _ error) error {
				paths = append(paths, path)
				return nil
			})
			for _, path := range slices.Backward(paths) {
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			inUse := r.Intn(3) == 0
			if inUse {
				running = append(running, executable)
			}
			wantUpdate = wantUpdate || incoming && recent
			if !recent && !inUse {
				wantRemoved = append(wantRemoved, dir)
			}
		}
		other := filepath.Join(parent, "Other.app")
		if err := os.MkdirAll(other, 0o755); err != nil {
			t.Fatal(err)
		}
		RunningExecutables = func() []string { return running }
		if got := UpdateInProgress(parent); got != wantUpdate {
			t.Fatalf("UpdateInProgress = %v, want %v", got, wantUpdate)
		}
		removed := PruneStaging(parent)
		slices.Sort(removed)
		slices.Sort(wantRemoved)
		if !slices.Equal(removed, wantRemoved) {
			t.Fatalf("pruned %q, want %q", removed, wantRemoved)
		}
		for _, dir := range removed {
			if _, err := os.Lstat(dir); !os.IsNotExist(err) {
				t.Fatalf("%s still present", dir)
			}
		}
		if _, err := os.Stat(other); err != nil {
			t.Fatalf("unrelated bundle touched: %v", err)
		}
	})
}
