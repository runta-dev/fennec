package cli

import (
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// Preparation keeps, in catalog order, every cloud agent that is installed
// here, always runs in the cloud, or was selected for takeover, and drops
// the rest unless that would leave nothing.
func TestPropertyPreparedAgentsIncludeTakeoverSelection(t *testing.T) {
	catalog := []string{"claude", "codex", "pi", "kimi", "zcode", "cursor", "grok", "opencode", "agy"}
	cloudOnly := map[string]bool{"cursor": true, "grok": true, "opencode": true, "agy": true}
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		var cloud []string
		for _, id := range catalog {
			if r.Intn(4) > 0 {
				cloud = append(cloud, id)
			}
		}
		installed, selected := map[string]bool{}, map[string]bool{}
		for _, id := range catalog {
			if r.Intn(3) == 0 {
				installed[id] = true
			}
			if r.Intn(3) == 0 {
				selected[id] = true
			}
		}
		if r.Intn(5) == 0 {
			installed = nil
		}
		got := preparedAgentIDs(cloud, installed, selected)
		var want []string
		for _, id := range cloud {
			if len(installed) == 0 || installed[id] || selected[id] || cloudOnly[id] {
				want = append(want, id)
			}
		}
		if len(want) == 0 {
			want = cloud
		}
		if !slices.Equal(got, want) {
			t.Fatalf("cloud %v installed %v selected %v: prepared %v, want %v", cloud, installed, selected, got, want)
		}
	})
}
