package cli

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

func sameRoutes(a, b board.Routing) bool {
	if a.Device != b.Device || a.LeaseAt != b.LeaseAt || len(a.Locations) != len(b.Locations) {
		return false
	}
	for agent, location := range a.Locations {
		if b.Locations[agent] != location {
			return false
		}
	}
	return true
}

// A peer device that does not hold routing, while the holder's lease is fresh
// or peers already published locations on an unowned board, publishes nothing.
func TestPropertyPeerDeviceKeepsOthersRoutes(t *testing.T) {
	allowBoardRoutingPublish(t)
	now := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
	home := t.TempDir()
	store := board.Store{Home: home, Role: "local", Now: func() time.Time { return now }}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		existing := board.Routing{Locations: map[string]string{}}
		for agent := range board.Agents {
			if r.Intn(2) == 0 {
				existing.Locations[agent] = proptest.Pick(r, "local", "cloud")
			}
		}
		if r.Intn(3) == 0 {
			if len(existing.Locations) == 0 {
				existing.Locations["claude"] = "local"
			}
		} else {
			existing.Device = "owner-" + proptest.Word(r, 6)
			existing.LeaseAt = now.Add(-time.Duration(r.Intn(int(board.RoutingLeaseStale/time.Second))) * time.Second).Format(time.RFC3339)
		}
		if err := store.SetRouting(existing); err != nil {
			t.Fatal(err)
		}
		selected := map[string]bool{}
		for agent := range board.Agents {
			selected[agent] = r.Intn(2) == 0
		}
		s := &daemonServices{home: home, selected: selected, config: brokerConfiguration{RuntimeID: "rt-peer", Device: "peer-" + proptest.Word(r, 6)}}
		if err := publishBoardRouting(s, store); err != nil {
			t.Fatal(err)
		}
		if got := store.Routing(); !sameRoutes(existing, got) {
			t.Fatalf("peer rewrote %+v into %+v", existing, got)
		}
	})
}

// A client without a device id never claims primary or rewrites routing,
// whatever the board already holds and even under a forced takeover.
func TestPropertyEmptyDeviceNeverClaimsRouting(t *testing.T) {
	allowBoardRoutingPublish(t)
	now := time.Date(2026, 12, 3, 3, 0, 0, 0, time.UTC)
	home := t.TempDir()
	store := board.Store{Home: home, Role: "local", Now: func() time.Time { return now }}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		existing := board.Routing{Device: proptest.Pick(r, "", "", "1234abcd")}
		if r.Intn(2) == 0 {
			existing.LeaseAt = now.Add(-time.Duration(r.Intn(600)) * time.Second).Format(time.RFC3339)
		}
		if r.Intn(2) == 0 {
			existing.Locations = map[string]string{"claude": proptest.Pick(r, "cloud", "local", "")}
		}
		if err := store.SetRouting(existing); err != nil {
			t.Fatal(err)
		}
		if mayClaimBoardPrimary(home, store, "") {
			t.Fatalf("empty device may claim primary on %+v", existing)
		}
		force := r.Intn(2) == 0
		s := &daemonServices{home: home, selected: map[string]bool{"claude": true}, config: brokerConfiguration{RuntimeID: "rt-empty"}, routingClaim: force}
		if err := publishBoardRouting(s, store); err != nil {
			t.Fatal(err)
		}
		if got := store.Routing(); !sameRoutes(existing, got) {
			t.Fatalf("empty device rewrote %+v into %+v (force=%t)", existing, got, force)
		}
	})
}
