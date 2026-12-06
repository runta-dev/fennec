package board

import (
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// The starter project picks among exactly the known agents ready on the
// cloud computer, once each and in their order, all switched on; with none
// it keeps Claude Code.
func TestPropertyStarterProjectUsesEveryReadyAgent(t *testing.T) {
	names := []string{"claude", "codex", "pi", "opencode", "kimi", "zcode", "cursor", "grok", "agy", "nope", "Claude", ""}
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		var ready, want []string
		for range r.Intn(7) {
			name := proptest.Pick(r, names...)
			ready = append(ready, name)
			if Agents[name] && !slices.Contains(want, name) {
				want = append(want, name)
			}
		}
		s := testStore(t)
		if added, err := s.AddStarterProject("My tasks", "", ready...); err != nil || !added {
			t.Fatal(added, err)
		}
		p, err := s.Project(StarterProjectID)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) == 0 {
			if !slices.Equal(p.Pool(), []string{"claude"}) {
				t.Fatalf("ready %q: pool %v, want claude", ready, p.Pool())
			}
			return
		}
		if !slices.Equal(p.Pool(), want) || p.DefaultAgent() != want[0] || len(p.Workers) != len(want) {
			t.Fatalf("ready %q: pool %v default %q workers %+v, want %v", ready, p.Pool(), p.DefaultAgent(), p.Workers, want)
		}
		for i, w := range p.Workers {
			if w.Agent != want[i] || !w.On {
				t.Fatalf("ready %q: worker %d is %+v", ready, i, w)
			}
		}
	})
}
