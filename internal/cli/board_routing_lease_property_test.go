package cli

import (
	"maps"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// A device claims board routing exactly when it holds it already, the board
// is empty, the holder's lease is more than two minutes old, or the user
// forced a takeover; a claim always leaves a lease no older than the refresh
// interval, and a refused claim leaves routing as it was.
func TestPropertyBoardRoutingLeaseClaimRules(t *testing.T) {
	agents := []string{"claude", "codex", "pi", "cursor"}
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	proptest.Run(t, 400, func(t *testing.T, r *rand.Rand) {
		testMode := r.Intn(8) == 0
		t.Setenv("FENNEC_TEST_MODE", map[bool]string{true: "1", false: ""}[testMode])
		t.Setenv("FENNEC_ISOLATED_TEST", "")
		t.Setenv("FENNEC_NO_ROUTING_PUBLISH", "")
		now := base.Add(time.Duration(r.Intn(3600)) * time.Second)
		device := proptest.Pick(r, "mac-a", "mac-b", "")
		existing := board.Routing{Device: proptest.Pick(r, "", "mac-a", "mac-b", "mac-c"), Locations: map[string]string{}}
		age := time.Duration(r.Intn(480)-60) * time.Second
		existing.LeaseAt = proptest.Pick(r, "", "not a time", now.Add(-age).Format(time.RFC3339))
		routed := false
		for _, agent := range agents {
			if r.Intn(3) == 0 {
				existing.Locations[agent] = proptest.Pick(r, "local", "cloud", "off")
				routed = routed || existing.Locations[agent] != "off"
			}
		}
		force := r.Intn(6) == 0
		stale := existing.LeaseAt != "" && existing.LeaseAt != "not a time" && age > board.RoutingLeaseStale
		want := !testMode && device != "" && (force || existing.Device == device || existing.Device != "" && stale ||
			existing.Device == "" && !routed)
		before := board.Routing{Device: existing.Device, LeaseAt: existing.LeaseAt, Locations: maps.Clone(existing.Locations)}
		result := applyBoardRouting(existing, device, map[string]bool{}, now, force)
		if !want {
			if result.Device != before.Device || result.LeaseAt != before.LeaseAt || !maps.Equal(result.Locations, before.Locations) || result.Takeover {
				t.Fatalf("refused claim by %q changed %+v into %+v", device, before, result)
			}
			return
		}
		lease, err := time.Parse(time.RFC3339, result.LeaseAt)
		if result.Device != device || err != nil || now.Sub(lease) > board.RoutingLeaseRefresh || result.Takeover != force {
			t.Fatalf("claim by %q at %s of %+v gave %+v", device, now.Format(time.RFC3339), before, result)
		}
		if board.RoutingLeaseExpired(result, now.Add(board.RoutingLeaseStale-board.RoutingLeaseRefresh)) {
			t.Fatalf("fresh claim %+v is already stale for peers", result)
		}
	})
}
