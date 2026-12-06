package placement

import (
	"fmt"
	"math"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
	"fennec/internal/tailnet"
)

// A worker whose load sample is missing or unusable is offline only when
// Tailscale does not see it online; an online one is busy, so a busy cloud
// waits for it instead of treating every worker as gone.
func TestPropertySilentOnlineWorkersAreBusyNotOffline(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		var workers []Worker
		silentOnline := false
		for i := range 1 + r.Intn(5) {
			w := Worker{Alias: fmt.Sprintf("w%d", i), OS: proptest.Pick(r, PlatformLinux, PlatformMacOS), Online: r.Intn(2) == 0, Active: r.Intn(3)}
			switch r.Intn(4) {
			case 0:
				w.Metrics = nil
			case 1:
				w.Metrics = &tailnet.Metrics{CPUCount: 0, MemTotal: 16 * gib}
			case 2:
				w.Metrics = &tailnet.Metrics{CPUCount: 8, MemTotal: 16 * gib, CPUPercent: math.NaN()}
			default:
				w.Metrics = &tailnet.Metrics{CPUCount: 8, MemTotal: 16 * gib, MemUsed: 32 * gib}
			}
			silentOnline = silentOnline || w.Online
			workers = append(workers, w)
		}
		for _, w := range Rank(workers, "") {
			want := "offline"
			if w.Online {
				want = "busy"
			}
			if w.State != want {
				t.Fatalf("silent worker %s online=%v ranked %s, want %s", w.Alias, w.Online, w.State, want)
			}
		}
		plan := Decide(cloudAt(13+uint64(r.Intn(3)), 20+float64(r.Intn(70))), PlatformLinux, workers, Need{Platform: PlatformAny})
		if silentOnline && (plan.Destination != Deferred || plan.Reason != ReasonWorkersBusy) {
			t.Fatalf("busy cloud with a silent online worker: %+v", plan)
		}
		if assigned := AssignThread(workers); (assigned.Alias != "") != silentOnline {
			t.Fatalf("thread assigned to %q with silent online worker present=%v", assigned.Alias, silentOnline)
		}
	})
}
