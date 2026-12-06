package board

import (
	"maps"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Publishing routing adds a journal event exactly when its device, lease,
// takeover flag or locations differ from what routing.json already holds; a
// nil location map equals an empty one.
func TestPropertySetRoutingJournalsOnlyChanges(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store := Store{Home: t.TempDir(), Role: "local"}
		events := func() int {
			out, err := store.Sync(Exchange{})
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, event := range out.Events {
				if event.Object == "routing.json" {
					n++
				}
			}
			return n
		}
		generate := func() Routing {
			routing := Routing{Device: proptest.Pick(r, "1234abcd", "feed5678"), LeaseAt: proptest.Pick(r, "", "2026-12-03T03:00:00Z")}
			if r.Intn(2) == 0 {
				routing.Locations = map[string]string{}
			}
			for _, agent := range []string{"claude", "codex"} {
				if r.Intn(3) == 0 {
					if routing.Locations == nil {
						routing.Locations = map[string]string{}
					}
					routing.Locations[agent] = proptest.Pick(r, "cloud", "local")
				}
			}
			return routing
		}
		var previous *Routing
		want := 0
		for step := 0; step < 3+r.Intn(8); step++ {
			routing := generate()
			if previous != nil && r.Intn(2) == 0 {
				routing = Routing{Device: previous.Device, LeaseAt: previous.LeaseAt, Takeover: previous.Takeover, Locations: maps.Clone(previous.Locations)}
				if len(routing.Locations) == 0 && r.Intn(2) == 0 {
					if routing.Locations == nil {
						routing.Locations = map[string]string{}
					} else {
						routing.Locations = nil
					}
				}
			}
			if previous == nil || routing.Device != previous.Device || routing.LeaseAt != previous.LeaseAt || routing.Takeover != previous.Takeover || !maps.Equal(routing.Locations, previous.Locations) {
				want++
			}
			if err := store.SetRouting(routing); err != nil {
				t.Fatal(err)
			}
			if got := events(); got != want {
				t.Fatalf("step %d (%+v): %d routing events, want %d", step, routing, got, want)
			}
			previous = &routing
		}
	})
}
