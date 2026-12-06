package board

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// However often a running request stalls and its agent resumes, a resumed
// agent makes it running again and a late reply always lands.
func TestPropertyStalledRunResumesAndAcceptsLateReply(t *testing.T) {
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		store, p, req := runningRequest(t)
		for i := 0; i < 1+r.Intn(3); i++ {
			got, err := store.Stall(p.ID, req.Number, "calm-fox")
			if err != nil || !got.Stalled() {
				t.Fatalf("stall %d: %s %v", i, got.Status, err)
			}
			if r.Intn(3) == 0 {
				break
			}
			got, err = store.ConfirmStarted(p.ID, req.Number, "calm-fox")
			if err != nil || got.Status != Working || got.Runs[len(got.Runs)-1].State != "running" {
				t.Fatalf("resume %d: %s %v", i, got.Status, err)
			}
		}
		outcome, want := Resolved, Review
		if r.Intn(2) == 0 {
			outcome, want = NeedsYou, NeedsYou
		}
		got, err := store.Complete(p.ID, req.Number, "calm-fox", "claude", proptest.Word(r, 12), outcome)
		if err != nil || got.Status != want || got.Failure != "" {
			t.Fatalf("late %s reply: %s %q %v", outcome, got.Status, got.Failure, err)
		}
	})
}
