package board

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A session is reported for reclaiming exactly when its run is on the given
// location and its request or project was deleted, however reads and
// deletions interleave.
func TestPropertyDeletedSessionSeesDeletedOwners(t *testing.T) {
	sessions := []string{"amber", "cedar", "maple"}
	locations := []string{"cloud", "local"}
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		store.RunID = func() string { return proptest.Pick(r, sessions...) }
		project, err := store.CreateProject(Project{Name: "Fennec"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.CreateProject(Project{Name: "Spare"}); err != nil {
			t.Fatal(err)
		}
		count := 1 + r.Intn(3)
		runs := map[int]Run{}
		deleted := map[int]bool{}
		for n := 1; n <= count; n++ {
			request, err := store.CreateRequestWith(project.ID, "person", proptest.Word(r, 8), "", nil, Choice{Location: proptest.Pick(r, locations...)})
			if err != nil {
				t.Fatal(err)
			}
			runs[n] = request.Runs[0]
		}
		projectDeleted := false
		check := func() {
			for n := 1; n <= count; n++ {
				for _, session := range sessions {
					for _, location := range locations {
						want := (projectDeleted || deleted[n]) && runs[n].Session == session && runs[n].Location == location
						got, err := store.DeletedSession(project.ID, n, session, location)
						if err != nil || got != want {
							t.Fatalf("request %d session %s on %s: got %v, %v; want %v (request deleted %v, project deleted %v)", n, session, location, got, err, want, deleted[n], projectDeleted)
						}
					}
				}
			}
		}
		check()
		for step := 0; step < 1+r.Intn(3); step++ {
			if r.Intn(4) == 0 && !projectDeleted {
				if err := store.DeleteProject(project.ID); err != nil {
					t.Fatal(err)
				}
				projectDeleted = true
			} else if n := 1 + r.Intn(count); !deleted[n] && !projectDeleted {
				if err := store.DeleteRequest(project.ID, n); err != nil {
					t.Fatal(err)
				}
				deleted[n] = true
			}
			check()
		}
	})
}
