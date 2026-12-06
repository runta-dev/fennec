package board

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Anchoring the review items of a channel whose project was deleted finds
// nothing to anchor and reports no error, whatever the channel holds.
func TestPropertyAnchorSkipsChannelOfDeletedProject(t *testing.T) {
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		if _, err := store.CreateProject(Project{Name: "Keep"}); err != nil {
			t.Fatal(err)
		}
		gone, err := store.CreateProject(Project{Name: "Gone"})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 1+r.Intn(4); i++ {
			if _, err := store.PostMain(gone.ID, "person", proptest.Word(r, 8), false); err != nil {
				t.Fatal(err)
			}
			if r.Intn(2) == 0 {
				if _, err := store.PostMainReply(gone.ID, MainReply{Text: proptest.Word(r, 10)}); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := store.DeleteProject(gone.ID); err != nil {
			t.Fatal(err)
		}
		if n, err := store.AnchorMainItems(gone.ID); n != 0 || err != nil {
			t.Fatalf("anchoring a deleted project's channel: %d, %v", n, err)
		}
	})
}
