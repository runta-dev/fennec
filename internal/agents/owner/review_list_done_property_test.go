package owner

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// A review list keeps the item of every listed thread that is in review or
// already done, in the order listed, and drops only threads in other states.
func TestPropertyReviewListKeepsDoneThreads(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		s, p := setup(t)
		sessions := []string{"calm-fox", "bold-owl", "wise-elk", "keen-cat"}
		var items []map[string]any
		var want []int
		for i := range 1 + r.Intn(len(sessions)) {
			var n int
			state := proptest.Pick(r, board.Working, board.NeedsYou, board.Review, board.Resolved)
			if state == board.Working {
				q, err := s.CreateRequest(p.ID, "jordanlee", fmt.Sprintf("Thread %d", i), "body")
				if err != nil {
					t.Fatal(err)
				}
				n = q.Number
			} else {
				outcome := board.Resolved
				if state == board.NeedsYou {
					outcome = board.NeedsYou
				}
				ref := finish(t, s, p, fmt.Sprintf("Thread %d", i), sessions[i], "Done in abc123.", outcome)
				fmt.Sscanf(ref, p.Key+"-%d", &n)
				if state == board.Resolved {
					if _, err := s.Change(p.ID, n, board.Resolved); err != nil {
						t.Fatal(err)
					}
				}
			}
			if q, err := s.Request(p.ID, n); err != nil || q.Status != state {
				t.Fatalf("thread %d is %q, want %q: %v", n, q.Status, state, err)
			}
			ref := fmt.Sprintf("%s-%d", p.Key, n)
			items = append(items, map[string]any{"ref": ref, "text": "**" + ref + "** item"})
			if state == board.Review || state == board.Resolved {
				want = append(want, n)
			}
		}
		m, out := post(t, Tools{Store: s, Project: p.ID, Reviews: &Reviews{}}, map[string]any{"text": "Ready for review:", "items": items})
		if !slices.Equal(m.Reviews, want) {
			t.Fatalf("items %v: reviews %v, want %v (tool said %q)", items, m.Reviews, want, out)
		}
	})
}
