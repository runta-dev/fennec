package board

import (
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A thread's linked rows are exactly the other requests that mention it, once
// each, with one source per text of theirs that names it; what it mentions
// itself is no row.
func TestPropertyThreadListsOnlyRequestsMentioningIt(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		s := testStore(t)
		p, err := s.CreateProject(Project{Name: "Delivery", Key: "DEL"})
		if err != nil {
			t.Fatal(err)
		}
		count := 2 + r.Intn(4)
		// sources[from][to] counts the texts of from that name to.
		sources := map[int]map[int]int{}
		text := func(from int) string {
			body := proptest.Pick(r, "Notes", "- waiting on", "See")
			named := map[int]bool{}
			for range r.Intn(3) {
				to := 1 + r.Intn(count+1)
				body += fmt.Sprintf(" DEL-%d%s", to, proptest.Pick(r, "", ",", " again"))
				named[to] = true
			}
			for to := range named {
				if to != from && to <= count {
					sources[from][to]++
				}
			}
			return body
		}
		for n := 1; n <= count; n++ {
			sources[n] = map[int]int{}
			if _, err := s.CreateRequest(p.ID, "me", text(n), text(n)); err != nil {
				t.Fatal(err)
			}
			for range r.Intn(3) {
				if _, err := s.Reply(p.ID, n, "me", "", text(n)); err != nil {
					t.Fatal(err)
				}
			}
		}
		for n := 1; n <= count; n++ {
			want := map[int]int{}
			for from := 1; from <= count; from++ {
				if c := sources[from][n]; c > 0 {
					want[from] = c
				}
			}
			related, err := s.Related(p.ID, n)
			if err != nil {
				t.Fatal(err)
			}
			got := map[int]int{}
			for _, row := range related {
				if _, twice := got[row.Number]; twice || !row.Incoming || row.Kind != "mention" {
					t.Fatalf("DEL-%d: bad row %+v among %+v", n, row, related)
				}
				got[row.Number] = len(row.Mentions)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("DEL-%d rows %v (number: sources), want %v", n, got, want)
			}
		}
	})
}
