package board

import (
	"errors"
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Whatever projects are created and deleted, the board keeps at least one:
// deleting the only live project is refused with ErrLastProject.
func TestPropertyBoardAlwaysKeepsAProject(t *testing.T) {
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		s := testStore(t)
		if added, err := s.AddStarterProject("My tasks", "Send what you need here."); err != nil || !added {
			t.Fatalf("starter on a new board: %v %v", added, err)
		}
		live := []string{StarterProjectID}
		for op := range 1 + r.Intn(10) {
			if r.Intn(3) == 0 {
				p, err := s.CreateProject(Project{Name: fmt.Sprintf("Project %d", op)})
				if err != nil {
					t.Fatal(err)
				}
				live = append(live, p.ID)
				continue
			}
			i := r.Intn(len(live))
			err := s.DeleteProject(live[i])
			if len(live) == 1 {
				if !errors.Is(err, ErrLastProject) {
					t.Fatalf("deleting the only project %s: %v", live[i], err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("deleting %s of %v: %v", live[i], live, err)
			}
			live = append(live[:i], live[i+1:]...)
		}
		projects, err := s.Projects()
		if err != nil || len(projects) != len(live) {
			t.Fatalf("projects %+v, want %v: %v", projects, live, err)
		}
		if added, err := s.AddStarterProject("My tasks", ""); err != nil || added {
			t.Fatalf("starter added beside %v: %v", live, err)
		}
	})
}
