package owner

import (
	"math/rand"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// A batch of threads entering review records exactly one review_list event,
// however many times a reused owner session renders the same turn again.
func TestPropertyReviewListRecordedOncePerBatch(t *testing.T) {
	proptest.Run(t, 6, func(t *testing.T, r *rand.Rand) {
		s, p := setup(t)
		runner := Runner{Store: s}
		events := enterReview(t, s, p, ReviewCap+r.Intn(8-ReviewCap))
		c := mustMain(t, s, p)
		runner.firstPromptIn(p.ID, c, events)
		reuses := r.Intn(4)
		for i := 0; i < reuses; i++ {
			runner.nextPrompt(p.ID, &ownerSession{}, c, events, "")
		}
		f, err := s.Ingestions(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		reviews := 0
		for _, e := range f.Events {
			if e.Kind == board.IngestionReview {
				reviews++
			}
		}
		if reviews != 1 {
			t.Fatalf("%d threads in review and %d reused prompts recorded %d review events", len(events), reuses, reviews)
		}
	})
}
