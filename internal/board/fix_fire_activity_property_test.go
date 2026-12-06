package board

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Every standing-fix fire with failures adds one activity row and one fired
// count to the ledger, whether it filed a thread or handed the failures on.
func TestPropertyEveryFixFireIsRecorded(t *testing.T) {
	proptest.Run(t, 6, func(t *testing.T, r *rand.Rand) {
		store, project := watcherProject(t)
		if r.Intn(2) == 0 {
			doneFirst(t, store, project.ID)
		}
		w := ciFix()
		w.Fix.Known = nil
		if _, err := store.ProposeWatcher(project.ID, ProposeCreate, w, "Inspect hourly.", 0); err != nil {
			t.Fatal(err)
		}
		pool := []string{"go test ./internal/alpha TestAlpha", "make check: gofmt", "go vet ./internal/gamma"}
		for fire := 1; fire <= 1+r.Intn(4); fire++ {
			var lines []string
			for _, line := range pool {
				if r.Intn(2) == 0 {
					lines = append(lines, line)
				}
			}
			if len(lines) == 0 {
				lines = append(lines, proptest.Pick(r, pool...))
			}
			res, err := store.FileFixDetail(project.ID, "ci-main", strings.Join(lines, "\n")+"\n1\n", "run "+proptest.Word(r, 6))
			if err != nil {
				t.Fatal(err)
			}
			feed, err := store.Ingestions(project.ID)
			if err != nil {
				t.Fatal(err)
			}
			rows := 0
			for _, e := range feed.Events {
				if e.Ingestion == "ci-main" && e.Code == "fix" {
					rows++
				}
			}
			book, err := store.WatcherBook(project.ID)
			if err != nil {
				t.Fatal(err)
			}
			fired := 0
			if l := book.Ledger["ci-main"]; l != nil {
				fired = l.Fired
			}
			if rows != fire || fired != fire {
				verb, n := res.Outcome()
				t.Fatalf("after fire %d (%s %d, %q): %d activity rows, ledger fired %d", fire, verb, n, lines, rows, fired)
			}
		}
	})
}
