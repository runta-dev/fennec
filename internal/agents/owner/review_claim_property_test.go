package owner

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// A post carries Mark done only for threads whose review event was handed to
// its run: the ones it names, or with none named all of them when the
// run was started for events alone; a thread its text merely mentions never.
func TestPropertyPostCarriesOnlyReviewsItReports(t *testing.T) {
	proptest.Run(t, 3, func(t *testing.T, r *rand.Rand) {
		for _, person := range []bool{false, true} {
			for _, named := range []bool{false, true} {
				s, p := setup(t)
				titles := []string{"Scroll button", "Input corners", "Image radius"}[:1+r.Intn(3)]
				events := reviewEvents(t, s, p, titles...)
				reviews := &Reviews{}
				var handed []int
				for i, e := range events {
					if i == 0 || r.Intn(2) == 0 {
						reviews.Add([]board.MainMessage{e})
						handed = append(handed, e.Event.Number)
					}
				}
				if person {
					m, err := s.PostMain(p.ID, "jordanlee", "what is left to review?", false)
					if err != nil {
						t.Fatal(err)
					}
					reviews.Add([]board.MainMessage{m})
				}
				ref := func(n int) string { return fmt.Sprintf("%s-%d", p.Key, n) }
				args := map[string]any{"text": "Status:"}
				for _, e := range events {
					if r.Intn(2) == 0 {
						args["text"] = args["text"].(string) + " " + ref(e.Event.Number) + " may be related."
					}
				}
				var want []int
				if named {
					refs := []string{}
					for _, e := range events {
						if r.Intn(2) == 0 {
							refs = append(refs, ref(e.Event.Number))
							if slices.Contains(handed, e.Event.Number) {
								want = append(want, e.Event.Number)
							}
						}
					}
					args["review"] = refs
				} else if !person {
					want = handed
				}
				m, out := post(t, Tools{Store: s, Project: p.ID, Reviews: reviews}, args)
				if !slices.Equal(m.Reviews, want) {
					t.Fatalf("person %v, handed %v, post %v: reviews %v, want %v (tool said %q)", person, handed, args, m.Reviews, want, out)
				}
			}
		}
	})
}
