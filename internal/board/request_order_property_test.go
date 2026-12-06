package board

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// runningRequests files two to six requests that start running and hands
// some of the later ones back; it returns those still running, oldest first.
func runningRequests(t *testing.T, r *rand.Rand) (Store, Project, []Request) {
	t.Helper()
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	var running []Request
	for n := 1; n <= 2+r.Intn(5); n++ {
		request, err := store.CreateRequest(project.ID, "person", fmt.Sprintf("Request %d", n), "Body")
		if err != nil {
			t.Fatal(err)
		}
		if request, err = store.Reconcile(project.ID, n, request.Session, "live"); err != nil {
			t.Fatal(err)
		}
		if n > 2 && r.Intn(3) == 0 {
			if _, err := store.Complete(project.ID, n, request.Session, request.Agent, "Report", proptest.Pick(r, Resolved, NeedsYou)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		running = append(running, request)
	}
	return store, project, running
}

// Running requests list newest filed first, and their output never reorders
// them.
func TestPropertyRunningOrderFollowsFilingNotOutput(t *testing.T) {
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		store, project, running := runningRequests(t, r)
		var want []int
		for i := len(running) - 1; i >= 0; i-- {
			want = append(want, running[i].Number)
		}
		for step := 0; step <= 1+r.Intn(4); step++ {
			if step > 0 {
				request := proptest.Pick(r, running...)
				if _, err := store.Progress(project.ID, request.Number, request.Session, request.Agent, proptest.Word(r, 12)); err != nil {
					t.Fatal(err)
				}
			}
			page, err := store.RequestIndex(project.ID, 0, "", 0)
			if err != nil {
				t.Fatal(err)
			}
			var got []int
			for _, item := range page.Items {
				if item.Status == Working {
					got = append(got, item.Number)
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("step %d: running listed %v, want newest filed first %v", step, got, want)
			}
		}
	})
}

// Output from running requests leaves the request index revision unchanged,
// so a paged read under way never conflicts.
func TestPropertyRequestIndexRevisionIgnoresRunningOutput(t *testing.T) {
	proptest.Run(t, 6, func(t *testing.T, r *rand.Rand) {
		store, project, running := runningRequests(t, r)
		first, err := store.RequestIndex(project.ID, 0, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		for step := 0; step < 1+r.Intn(4); step++ {
			request := proptest.Pick(r, running...)
			if _, err := store.Progress(project.ID, request.Number, request.Session, request.Agent, proptest.Word(r, 12)); err != nil {
				t.Fatal(err)
			}
			again, err := store.RequestIndex(project.ID, 0, first.Revision, 0)
			if err != nil || again.Revision != first.Revision {
				t.Fatalf("output of %d changed the revision: %v (%s then %s)", request.Number, err, first.Revision, again.Revision)
			}
		}
	})
}
