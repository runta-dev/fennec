package board

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A done thread's completion time stays the instant it was marked done,
// however many later notes or repeated Mark done calls touch it.
func TestPropertyCompletionTimeSurvivesLaterWrites(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store, project, request := runningRequest(t)
		at := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
		store.Now = func() time.Time {
			at = at.Add(time.Duration(1+r.Intn(600)) * time.Second)
			return at
		}
		if _, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "Report", proptest.Pick(r, Resolved, NeedsYou, Failed)); err != nil {
			t.Fatal(err)
		}
		done, err := store.Change(project.ID, request.Number, Resolved)
		if err != nil {
			t.Fatal(err)
		}
		want := done.CompletionTime()
		for step := 0; step < 1+r.Intn(4); step++ {
			if r.Intn(2) == 0 {
				_, err = store.Change(project.ID, request.Number, Resolved)
			} else {
				_, err = store.Reply(project.ID, request.Number, "fennec", "", "Note "+proptest.Word(r, 8))
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := store.Request(project.ID, request.Number)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != Resolved || !got.CompletionTime().Equal(want) {
				t.Fatalf("step %d: %s completed at %v, marked done at %v", step, got.Status, got.CompletionTime(), want)
			}
		}
	})
}

// Mark done stamps the completion time and the board update with the same
// instant, even when the clock moves between readings.
func TestPropertyMarkDoneUsesOneInstant(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store, project, request := runningRequest(t)
		at := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
		store.Now = func() time.Time {
			at = at.Add(time.Duration(1+r.Intn(5000)) * time.Millisecond)
			return at
		}
		outcome := proptest.Pick(r, Resolved, NeedsYou, Failed)
		if _, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "Report "+proptest.Word(r, 8), outcome); err != nil {
			t.Fatal(err)
		}
		done, err := store.Change(project.ID, request.Number, Resolved)
		if err != nil {
			t.Fatal(err)
		}
		if !done.CompletionTime().Equal(done.Updated) {
			t.Fatalf("after %s: completed %v, updated %v", outcome, done.CompletionTime(), done.Updated)
		}
	})
}
