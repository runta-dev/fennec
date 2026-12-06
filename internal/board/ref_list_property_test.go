package board

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// A reference followed by a list of request numbers mentions every number in
// it, whatever separators and prefixes the list uses, and a count after the
// list is not read as a request.
func TestPropertyReferenceListsMentionEveryItem(t *testing.T) {
	const others = 7
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= others; n++ {
		if _, err := store.CreateRequest(project.ID, "person", fmt.Sprintf("Request %d", n), "Body"); err != nil {
			t.Fatal(err)
		}
	}
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		listed := map[int]bool{}
		text := proptest.Pick(r, "", "See ", "Fixed in (") + project.Key + "-"
		for i := 0; i < 1+r.Intn(5); i++ {
			n := 1 + r.Intn(others)
			for listed[n] {
				n = 1 + r.Intn(others)
			}
			if i > 0 {
				sep := proptest.Pick(r, ", ", ",", " / ", "/", " & ", " and ", " or ", "~", " ~ ")
				text += sep
				if sep != "/" {
					text += proptest.Pick(r, "", "", project.Key+"-", "#")
				} else if r.Intn(3) == 0 {
					text += project.Key + "-"
				}
			}
			text += fmt.Sprint(n)
			listed[n] = true
		}
		text += proptest.Pick(r, "", ".", ") is done", ", 3 files", ", 2026-11-25", ", 0.1.13")
		citing, err := store.CreateRequest(project.ID, "person", "Follow-up", text)
		if err != nil {
			t.Fatal(err)
		}
		for n := 1; n <= others; n++ {
			rows, err := store.Related(project.ID, n)
			if err != nil {
				t.Fatal(err)
			}
			mentioned := slices.ContainsFunc(rows, func(row Related) bool { return row.Number == citing.Number })
			if mentioned != listed[n] {
				t.Fatalf("%q: request %d mentioned %v, listed %v", text, n, mentioned, listed[n])
			}
		}
	})
}
