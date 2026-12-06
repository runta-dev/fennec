package board

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A thread lists each other linked request once, with the strongest kind of
// link between them and every place the other request mentions it.
func TestPropertyRelatedShowsEachRequestOnce(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	ref := project.Key + "-1"
	pool := []struct{ title, body string }{
		{"Thread", "Body"},
		{"Second", "Body"},
		{"Third", "Body"},
		{"After " + ref, "Body"},
		{"Fifth", "See " + ref + " for context"},
		{"After " + ref, "See " + ref + " for context"},
		{"Seventh", "Body"},
	}
	mentions := map[int]int{4: 1, 5: 1, 6: 2}
	for _, request := range pool {
		if _, err := store.CreateRequest(project.ID, "person", request.title, request.body); err != nil {
			t.Fatal(err)
		}
	}
	rank := map[string]int{"": 0, "mention": 1, LinkRelated: 2, LinkDuplicate: 3}
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		for i := 0; i < 1+r.Intn(3); i++ {
			from, to := 1, 2+r.Intn(len(pool)-1)
			switch r.Intn(3) {
			case 0:
				// A request's own link to 1 stands for its mentions, so only
				// requests that do not mention 1 link to it.
				if mentions[to] == 0 {
					from, to = to, 1
				}
			case 1:
				from, to = 2+r.Intn(len(pool)-1), 2+r.Intn(len(pool)-1)
			}
			if from == to {
				continue
			}
			if _, err := store.SetLink(project.ID, from, to, proptest.Pick(r, LinkRelated, LinkDuplicate, ""), "person", "", ""); err != nil {
				t.Fatal(err)
			}
		}
		want := map[int]string{}
		for n := range mentions {
			want[n] = "mention"
		}
		for n := 1; n <= len(pool); n++ {
			request, err := store.Request(project.ID, n)
			if err != nil {
				t.Fatal(err)
			}
			for _, link := range request.Links {
				other := 0
				switch {
				case n == 1:
					other = link.Number
				case link.Number == 1:
					other = n
				}
				if other != 0 && rank[link.Kind] > rank[want[other]] {
					want[other] = link.Kind
				}
			}
		}
		rows, err := store.Related(project.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[int]bool{}
		for _, row := range rows {
			if seen[row.Number] {
				t.Fatalf("request %d shows twice in %+v", row.Number, rows)
			}
			seen[row.Number] = true
			if row.Kind != want[row.Number] || len(row.Mentions) != mentions[row.Number] {
				t.Fatalf("row %+v, want kind %s with %d mentions", row, want[row.Number], mentions[row.Number])
			}
		}
		if len(seen) != len(want) {
			t.Fatalf("rows %+v, want %v", rows, want)
		}
	})
}
