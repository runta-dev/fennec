package board

import (
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Once the owner Mac has published routing to the cloud board, whatever
// other devices replicate, the board keeps the owner's device and exactly
// the routes the owner last set.
func TestPropertyCloudRoutingFollowsOnlyItsOwner(t *testing.T) {
	agents := []string{"agy", "claude", "codex"}
	routes := func(r *rand.Rand) map[string]string {
		out := map[string]string{}
		for _, agent := range agents {
			out[agent] = proptest.Pick(r, "cloud", "local")
		}
		return out
	}
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		cloud := Store{Home: t.TempDir(), Role: "cloud"}
		owner := Store{Home: t.TempDir(), Role: "local"}
		want := routes(r)
		if err := owner.SetRouting(Routing{Device: "macbook-primary", Locations: want}); err != nil {
			t.Fatal(err)
		}
		seen := map[string]map[string]uint64{}
		push := func(from Store) {
			t.Helper()
			out, err := from.Sync(Exchange{Seen: seen[from.Home]})
			if err != nil {
				t.Fatal(err)
			}
			reply, err := cloud.Sync(out)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := from.Sync(reply); err != nil {
				t.Fatal(err)
			}
			seen[from.Home] = reply.Seen
		}
		push(owner)
		var others []Store
		for range 1 + r.Intn(3) {
			others = append(others, Store{Home: t.TempDir(), Role: "local"})
		}
		for step := range 1 + r.Intn(5) {
			if r.Intn(3) == 0 {
				want = routes(r)
				if err := owner.SetRouting(Routing{Device: "macbook-primary", Locations: want}); err != nil {
					t.Fatal(err)
				}
				push(owner)
			} else {
				other := proptest.Pick(r, others...)
				device := proptest.Pick(r, "grok-bot-vm-test", "fennecqa-"+proptest.Word(r, 6), "", "macbook-"+fmt.Sprint(step))
				if err := other.SetRouting(Routing{Device: device, Locations: routes(r)}); err != nil {
					t.Fatal(err)
				}
				push(other)
			}
			got := cloud.Routing()
			if got.Device != "macbook-primary" {
				t.Fatalf("step %d: routing device %q", step, got.Device)
			}
			for _, agent := range agents {
				if got.Locations[agent] != want[agent] {
					t.Fatalf("step %d: %s routed %q, owner set %q", step, agent, got.Locations[agent], want[agent])
				}
			}
		}
	})
}
