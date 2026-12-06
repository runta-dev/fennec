package agentpath

import (
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// The augmented PATH keeps the usable process PATH entries first and in
// order, adds every existing known install dir, and never holds a relative,
// world-writable, Downloads or duplicate entry.
func TestPropertyAugmentedPathAddsKnownInstallDirs(t *testing.T) {
	known := []string{".local/bin", ".npm-global/bin", ".bun/bin", ".cursor/bin", ".volta/bin"}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		mkdir := func(path string, mode os.FileMode) string {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			return path
		}
		var installed []string
		for _, rel := range known {
			if r.Intn(2) == 0 {
				installed = append(installed, mkdir(filepath.Join(home, rel), 0o755))
			}
		}
		other := t.TempDir()
		usable := mkdir(filepath.Join(other, "usable-"+proptest.Word(r, 6)), 0o755)
		writable := mkdir(filepath.Join(other, "writable"), 0o777)
		downloads := mkdir(filepath.Join(home, "Downloads", "bin"), 0o755)
		missing := filepath.Join(other, "missing-"+proptest.Word(r, 6))
		var entries, wantFirst []string
		for range r.Intn(8) {
			entry := proptest.Pick(r, usable, usable+"/", writable, downloads, missing, "", "relative/bin", ".")
			if r.Intn(4) == 0 && len(installed) > 0 {
				entry = proptest.Pick(r, installed...)
			}
			entries = append(entries, entry)
			clean := filepath.Clean(entry)
			if filepath.IsAbs(entry) && entry != writable && entry != downloads && !slices.Contains(wantFirst, clean) {
				wantFirst = append(wantFirst, clean)
			}
		}
		processPath := strings.Join(entries, string(os.PathListSeparator))
		path, _ := New(home, func(key string) string {
			if key == "PATH" {
				return processPath
			}
			return ""
		}).Path()
		want := wantFirst
		for _, dir := range installed {
			if !slices.Contains(want, dir) {
				want = append(want, dir)
			}
		}
		if got := filepath.SplitList(path); !slices.Equal(got, want) {
			t.Fatalf("PATH %q from %q with installed %q, want %q", path, processPath, installed, want)
		}
	})
}
