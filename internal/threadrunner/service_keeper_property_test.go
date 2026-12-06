package threadrunner

import (
	"context"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// Across any sequence of deploys that move the stable binary link and
// service restarts that fail, the runner service is ensured exactly when the
// link names a binary that has not been ensured successfully yet.
func TestPropertyServiceKeeperEnsuresEveryNewBinaryOnce(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		link := filepath.Join(home, ".local/fennec/bin/fennec-terminal")
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			t.Fatal(err)
		}
		point := func(version string) string {
			target := filepath.Join(home, ".local/fennec/terminal", version, "fennec-terminal")
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, nil, 0o700); err != nil {
				t.Fatal(err)
			}
			os.Remove(link)
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			resolved, err := filepath.EvalSymlinks(target)
			if err != nil {
				t.Fatal(err)
			}
			return resolved
		}
		var calls int
		fail := false
		keeper := ServiceKeeper{ensure: func(context.Context, string) error {
			calls++
			if fail {
				return errors.New("systemctl failed")
			}
			return nil
		}}
		current := point("v0")
		ensured := ""
		for step := range 2 + r.Intn(12) {
			if r.Intn(3) == 0 {
				current = point(proptest.Pick(r, "v0", "v1", "v2", "v3"))
			}
			fail = r.Intn(4) == 0
			before := calls
			err := keeper.Ensure(context.Background(), home)
			wantCall := current != ensured
			if (calls > before) != wantCall {
				t.Fatalf("step %d: link %s, last ensured %q: ensure called=%v", step, current, ensured, calls > before)
			}
			if wantCall && fail != (err != nil) || !wantCall && err != nil {
				t.Fatalf("step %d: fail=%v err=%v", step, fail, err)
			}
			if wantCall && !fail {
				ensured = current
			}
		}
	})
}
