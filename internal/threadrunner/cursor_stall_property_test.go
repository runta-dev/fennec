package threadrunner

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// A running Cursor request, which never reports a status, stalls exactly when
// its screen shows it idle for at least StallAfter since its last update; a
// busy screen keeps it working at any age.
func TestPropertyStatuslessCursorRunStallsOnlyWhenIdleLongEnough(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		busy := r.Intn(2) == 0
		agent := &fakeAgent{statusless: true, readable: true, busy: busy}
		if !busy {
			agent.chrome = "Done.\n\n  → Add a follow-up\n"
		}
		s, p, req := runningCursorOnCloud(t, agent)
		elapsed := time.Duration(r.Int63n(int64(3 * StallAfter)))
		at := req.Updated.Add(elapsed)
		s.Now = func() time.Time { return at }
		s.Store.Now = s.Now
		step(t, s)
		got, err := s.Store.Request(p.ID, req.Number)
		if err != nil {
			t.Fatal(err)
		}
		stalled := got.Status == board.NeedsYou && got.Failure == board.StalledFailure && got.Runs[len(got.Runs)-1].State == "stalled"
		if want := !busy && elapsed >= StallAfter; stalled != want {
			t.Fatalf("busy=%v after %s: stalled=%v, want %v (%+v)", busy, elapsed, stalled, want, got)
		}
		if !stalled && got.Status != board.Working {
			t.Fatalf("busy=%v after %s: status %s, want working", busy, elapsed, got.Status)
		}
	})
}
