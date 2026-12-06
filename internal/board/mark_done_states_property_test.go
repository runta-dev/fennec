package board

import (
	"errors"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Mark done closes a request that waits on the person, is in review, failed
// or could not be confirmed, reclaiming its session, and refuses one still
// working.
func TestPropertyMarkDoneClosesEveryStoppedRequest(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		s := Store{Home: t.TempDir(), RunID: RunIDs()}
		p, err := s.CreateProject(Project{Name: "Mark done"})
		if err != nil {
			t.Fatal(err)
		}
		states := []string{Working, Unknown, Failed, Review, NeedsYou}
		r.Shuffle(len(states), func(i, j int) { states[i], states[j] = states[j], states[i] })
		for _, want := range states {
			q, err := s.CreateRequest(p.ID, "me", "Question "+want, "")
			if err != nil {
				t.Fatal(err)
			}
			switch want {
			case Unknown:
				q, err = s.FailInput(p.ID, q.Number, q.Session)
			case Failed:
				q, err = s.Reconcile(p.ID, q.Number, q.Session, proptest.Pick(r, "not_started", "finished"))
			case Review:
				q, err = s.Complete(p.ID, q.Number, q.Session, q.Agent, "Done.", Resolved)
			case NeedsYou:
				q, err = s.Complete(p.ID, q.Number, q.Session, q.Agent, "Which one?", NeedsYou)
			}
			if err != nil || q.Status != want {
				t.Fatalf("request is %q, want %q: %v", q.Status, want, err)
			}
			got, err := s.Change(p.ID, q.Number, Resolved)
			if want == Working {
				if !errors.Is(err, ErrConflict) {
					t.Fatalf("marked a working request done: %+v %v", got, err)
				}
				continue
			}
			if err != nil || got.Status != Resolved || !got.Reclaim {
				t.Fatalf("marking a %s request done: %+v %v", want, got, err)
			}
		}
	})
}
