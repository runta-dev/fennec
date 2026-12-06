package launcher

import (
	"math/rand"
	"path/filepath"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// With a minimal process PATH, an agent CLI installed only in a known
// install dir is still found and runs with a PATH holding that dir; one on
// the process PATH runs with the environment untouched.
func TestPropertyAgentResolutionFallsBackToKnownInstallDirs(t *testing.T) {
	known := []string{".local/bin", ".npm-global/bin", ".bun/bin", ".cursor/bin", ".volta/bin"}
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		home, shims, self := fakeHome(t)
		agent := proptest.Pick(r, "claude", "codex")
		where := r.Intn(3)
		var want, onPath string
		if where != 2 {
			want = script(t, filepath.Join(home, proptest.Pick(r, known...), agent), "exit 0\n")
		}
		if where == 1 {
			bin := filepath.Join(t.TempDir(), "bin-"+proptest.Word(r, 6))
			onPath = script(t, filepath.Join(bin, agent), "exit 0\n")
			t.Setenv("PATH", bin+":"+minimalPath)
		}
		resolved, err := ResolveOriginalFallback(proptest.Pick(r, CallerExecLocal, CallerRunAgent), agent, home, shims, self)
		switch where {
		case 0:
			if err != nil || resolved.Original != want || !slices.Contains(filepath.SplitList(resolved.ChildPath), filepath.Dir(want)) {
				t.Fatalf("%s in %s: %+v %v", agent, filepath.Dir(want), resolved, err)
			}
		case 1:
			if err != nil || resolved.Original != onPath || resolved.ChildPath != "" {
				t.Fatalf("%s on the process PATH: %+v %v", agent, resolved, err)
			}
		default:
			if err == nil {
				t.Fatalf("missing %s resolved to %+v", agent, resolved)
			}
		}
	})
}
