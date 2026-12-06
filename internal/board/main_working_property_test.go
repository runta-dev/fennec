package board

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// The channel shows the owner agent working from a take that asks for it
// until a reply that has seen every taken message, and nothing else turns it
// on or off.
func TestPropertyReplyThatSawEverythingStopsWorking(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		last, handled, working := 0, 0, false
		for step := 0; step < 3+r.Intn(8); step++ {
			switch r.Intn(3) {
			case 0:
				m, err := store.PostMain("p1", "person", proptest.Word(r, 8), false)
				if err != nil {
					t.Fatal(err)
				}
				last = m.ID
			case 1:
				ask := r.Intn(2) == 0
				taken, err := store.TakeMainThrough("p1", last, ask)
				if err != nil {
					t.Fatal(err)
				}
				if len(taken) > 0 {
					handled = taken[len(taken)-1].ID
					working = working || ask
				}
			default:
				seen := 0
				if handled > 0 {
					seen = r.Intn(handled + 1)
				}
				if _, err := store.PostMainReply("p1", MainReply{Text: proptest.Word(r, 10), Seen: seen}); err != nil {
					t.Fatal(err)
				}
				if seen > 0 && seen >= handled {
					working = false
				}
			}
			c, err := store.Main("p1")
			if err != nil {
				t.Fatal(err)
			}
			if c.Working != working {
				t.Fatalf("step %d: working %v, want %v (handled %d)", step, c.Working, working, handled)
			}
		}
	})
}
