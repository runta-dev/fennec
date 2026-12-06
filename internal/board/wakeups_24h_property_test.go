package board

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// The wakeups header's 24-hour count is the number of wakes in the last 24
// hours, in every timezone, and never exceeds the window's total.
func TestPropertyWakeupsTotal24hCountsLastDay(t *testing.T) {
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		s := Store{Home: t.TempDir()}
		mainDir := s.MainDir("wake")
		now := time.Now()
		want := 0
		for range r.Intn(30) {
			ago := time.Duration(r.Int63n(int64(72 * time.Hour)))
			if ago > 23*time.Hour && ago < 25*time.Hour {
				continue
			}
			if ago < 24*time.Hour {
				want++
			}
			if err := AppendWake(mainDir, WakeRecord{At: now.Add(-ago), Causes: []string{WakeCauseScheduled}}); err != nil {
				t.Fatal(err)
			}
		}
		offset := proptest.Pick(r, 0, -720, 840, 480, -300, r.Intn(1561)-720)
		resp, err := s.Wakeups("wake", offset, time.Time{}, 0, r.Intn(2) == 0)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Total24h != want || resp.Total24h > resp.Total {
			t.Fatalf("offset %d: total_24h=%d total=%d, want %d wakes in the last day", offset, resp.Total24h, resp.Total, want)
		}
	})
}
