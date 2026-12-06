package cli

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// The terminal service binaries come from the app bundle's Resources when
// they are there, otherwise from a standalone install's share/fennec when they
// are there, and default to the bundle path.
func TestPropertyArtifactsDirPrefersTheLayoutHoldingTheBinaries(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		root := t.TempDir()
		prefix := root
		for range 1 + r.Intn(3) {
			prefix = filepath.Join(prefix, proptest.Word(r, 8))
		}
		executable := filepath.Join(prefix, proptest.Pick(r, "bin", "MacOS"), proptest.Pick(r, "fen", "fennec"))
		bundle := filepath.Join(filepath.Dir(executable), "..", "Resources")
		standalone := filepath.Join(filepath.Dir(executable), "..", "share", "fennec")
		inBundle, inStandalone := r.Intn(2) == 0, r.Intn(2) == 0
		for _, layout := range []struct {
			dir     string
			present bool
		}{{bundle, inBundle}, {standalone, inStandalone}} {
			if err := os.MkdirAll(layout.dir, 0o755); err != nil {
				t.Fatal(err)
			}
			name := "fennec-terminal-linux-amd64"
			if !layout.present {
				name = proptest.Pick(r, "fennec-terminal-linux-arm64", "README")
			}
			if err := os.WriteFile(filepath.Join(layout.dir, name), []byte("x"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		want := bundle
		if !inBundle && inStandalone {
			want = standalone
		}
		if got := artifactsDir(executable); got != want {
			t.Fatalf("bundle=%v standalone=%v: got %s, want %s", inBundle, inStandalone, got, want)
		}
	})
}
