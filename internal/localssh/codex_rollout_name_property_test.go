package localssh

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// A thread's rollout is found under the Codex home whether it is plain or
// zstd-compressed and whether it is named after the thread or as a child of
// another thread, and another thread's rollouts never match.
func TestPropertyCodexRolloutLookupFindsEveryStoredForm(t *testing.T) {
	uuid := func(r *rand.Rand) string {
		return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", r.Uint32(), r.Intn(1<<16), r.Intn(1<<16), r.Intn(1<<16), r.Int63n(1<<48))
	}
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		id, other := uuid(r), uuid(r)
		stamp := fmt.Sprintf("rollout-2026-%02d-%02dT10-11-12", 1+r.Intn(12), 1+r.Intn(28))
		extension := proptest.Pick(r, ".jsonl", ".jsonl.zst")
		name := stamp + "-" + id + extension
		if r.Intn(2) == 0 {
			name = stamp + "-" + other + "_" + id + extension
		}
		root := proptest.Pick(r, "sessions", "archived_sessions")
		dir := filepath.Join(home, root, "2026", fmt.Sprintf("%02d", 1+r.Intn(12)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for range r.Intn(3) {
			decoy := stamp + "-" + uuid(r) + proptest.Pick(r, ".jsonl", ".jsonl.zst")
			if err := os.WriteFile(filepath.Join(dir, decoy), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if found, err := FindCodexRollout(home, id); err != nil || found != path {
			t.Fatalf("rollout %s: found %q, %v", name, found, err)
		}
		if IsCodexRolloutName(name, other) {
			t.Fatalf("rollout %s matched thread %s", name, other)
		}
	})
}
