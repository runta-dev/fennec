package board

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// The cloud numbers each new request one past the highest so far, and a local
// replica filing on its own only ever takes an odd number past it.
func TestPropertyRequestNumbersCountOnByOne(t *testing.T) {
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		cloud := testStore(t)
		cloud.Role = "cloud"
		local := cloud
		local.Role = "local"
		project, err := cloud.CreateProject(Project{Name: "Fennec"})
		if err != nil {
			t.Fatal(err)
		}
		highest := 0
		for i := 0; i < 2+r.Intn(5); i++ {
			store := cloud
			if r.Intn(4) == 0 {
				store = local
			}
			req, err := store.CreateRequest(project.ID, "person", proptest.Word(r, 8), "")
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case store.Role == "cloud" && req.Number != highest+1:
				t.Fatalf("cloud filed %d after %d", req.Number, highest)
			case store.Role == "local" && (req.Number <= highest || req.Number%2 == 0 || req.Number > highest+2):
				t.Fatalf("local replica filed %d after %d", req.Number, highest)
			}
			highest = req.Number
		}
	})
}
