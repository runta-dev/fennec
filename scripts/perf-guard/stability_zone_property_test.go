package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// An outage counts toward the window exactly when its start instant lies in
// it, whatever time zone the Mac stamped its log in.
func TestPropertyStabilityWindowFollowsLogZone(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		offset := (1 + r.Intn(26*4)) * 15 * 60
		if r.Intn(2) == 0 {
			offset = -offset
		}
		mac := time.FixedZone("mac", offset)
		to := time.Date(2026, 12, 3, 21, 17, 0, 0, time.UTC).Add(time.Duration(r.Intn(86400)) * time.Second)
		from := to.Add(-24 * time.Hour)
		at := to.Add(-36 * time.Hour)
		var lines []string
		want := 0
		for i := 0; i < 20; i++ {
			at = at.Add(time.Duration(60+r.Intn(3*3600)) * time.Second)
			end := at.Add(time.Duration(1+r.Intn(50)) * time.Second)
			lines = append(lines,
				at.In(mac).Format("2006/01/02 15:04:05")+".000000 queue sync failing: sync: context deadline exceeded",
				end.In(mac).Format("2006/01/02 15:04:05")+fmt.Sprintf(".000000 queue sync recovered after %s", end.Sub(at)))
			if !at.Before(from) && !at.After(to) {
				want++
			}
		}
		got := analyzeStabilityLogs(strings.NewReader(strings.Join(lines, "\n")), from, to, mac)
		if got.TotalEpisodes != want {
			t.Fatalf("offset %ds, window %s..%s: %d episodes, want %d", offset, from, to, got.TotalEpisodes, want)
		}
	})
}
