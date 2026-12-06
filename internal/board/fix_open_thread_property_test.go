package board

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// However a standing fix's failures change between fires, and whenever its
// threads are marked done, it never has two open threads at once.
func TestPropertyFixWatcherKeepsOneOpenThread(t *testing.T) {
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		store, project := watcherProject(t)
		doneFirst(t, store, project.ID)
		if _, err := store.ProposeWatcher(project.ID, ProposeCreate, ciFix(), "Inspect hourly.", 0); err != nil {
			t.Fatal(err)
		}
		pool := []string{"go test ./internal/alpha TestAlpha", "go test ./internal/beta TestBeta", "make check: gofmt", "check-english: docs/guide.md", "go vet ./internal/gamma"}
		var filed []int
		for fire := 0; fire < 2+r.Intn(5); fire++ {
			var lines []string
			for _, line := range pool {
				if r.Intn(2) == 0 {
					lines = append(lines, line)
				}
			}
			if len(lines) == 0 {
				lines = append(lines, proptest.Pick(r, pool...))
			}
			res, err := store.FileFix(project.ID, "ci-main", strings.Join(lines, "\n")+"\n1\n")
			if err != nil {
				t.Fatal(err)
			}
			if res.Filed != 0 {
				filed = append(filed, res.Filed)
			}
			var open []int
			for _, n := range filed {
				req, err := store.Request(project.ID, n)
				if err != nil {
					t.Fatal(err)
				}
				if req.Status == Working || req.Status == NeedsYou || req.Status == Review {
					open = append(open, n)
				}
			}
			if len(open) > 1 {
				t.Fatalf("fire %d with %q: open threads %v", fire, lines, open)
			}
			if len(open) == 1 && r.Intn(3) == 0 {
				if _, err := store.Stop(project.ID, open[0], "person", StopDone); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}
