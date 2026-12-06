package setup

import (
	"math/rand"
	"slices"
	"testing"

	agents "fennec/internal/agentcmd"
	"fennec/internal/proptest"
)

// After any sequence of agent-mode writes, an agent runs natively exactly when
// it is native-only, Magpie is off, or Magpie was turned off for that agent.
func TestPropertyAgentModeNativeForOptedOutAgentsOnly(t *testing.T) {
	ids := []string{"claude", "agy", "codex", "pi", "kimi", "zcode", "cursor", "grok", "opencode"}
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		for step := range 1 + r.Intn(4) {
			native := r.Intn(3) == 0
			var off []string
			for _, id := range ids {
				if r.Intn(3) == 0 {
					off = append(off, id)
				}
			}
			if len(off) > 0 && r.Intn(2) == 0 {
				off = append(off, off[0])
			}
			if err := ConfigureAgentMode(home, native, off...); err != nil {
				t.Fatal(err)
			}
			if got := NativeAgentMode(home); got != native {
				t.Fatalf("step %d: native mode %v, want %v", step, got, native)
			}
			for _, id := range ids {
				want := agents.NativeOnly(id) || native || slices.Contains(off, id)
				if got := NativeAgent(home, id); got != want {
					t.Fatalf("step %d native=%v off=%v: %s native %v, want %v", step, native, off, id, got, want)
				}
			}
		}
	})
}
