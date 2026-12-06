package board

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// Local boards of different cloud computers under one home never see each
// other's projects, and a board reopened under its own namespace sees all of
// its own.
func TestPropertyBoardNamespacesIsolateProjects(t *testing.T) {
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		namespaces := []string{"local", fmt.Sprintf("%064x", r.Int63()), fmt.Sprintf("%064x", r.Int63()+1)}
		want := map[string][]string{}
		for op := range 1 + r.Intn(5) {
			ns := proptest.Pick(r, namespaces...)
			p, err := Store{Home: home, Role: "local", Namespace: ns}.CreateProject(Project{Name: fmt.Sprintf("Project %d", op)})
			if err != nil {
				t.Fatal(err)
			}
			want[ns] = append(want[ns], p.ID)
		}
		for _, ns := range namespaces {
			projects, err := Store{Home: home, Role: "local", Namespace: ns}.Projects()
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, p := range projects {
				got = append(got, p.ID)
			}
			slices.Sort(got)
			slices.Sort(want[ns])
			if !slices.Equal(got, want[ns]) {
				t.Fatalf("namespace %s lists %v, want %v (all: %v)", ns, got, want[ns], want)
			}
		}
	})
}
