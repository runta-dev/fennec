package owner

import (
	"os"
	"sort"
	"testing"
	"time"

	"fennec/internal/board"
)

// TestDemandOnRealBoard runs the cheap pass on a copy of a real board and
// prints what it found (FENNEC_DEMAND_REAL=<home> FENNEC_DEMAND_PROJECT=id).
// It never writes the board.
func TestDemandOnRealBoard(t *testing.T) {
	home, project := os.Getenv("FENNEC_DEMAND_REAL"), os.Getenv("FENNEC_DEMAND_PROJECT")
	if home == "" || project == "" {
		t.Skip("set FENNEC_DEMAND_REAL and FENNEC_DEMAND_PROJECT")
	}
	r := Runner{Store: board.Store{Home: home, Role: "cloud"}}
	book := board.DemandBook{}
	if b, err := r.Store.WatcherBook(project); err == nil && b.Demand != nil {
		book = *b.Demand
	}
	now := time.Now()
	found, err := r.scanDemand(project, book, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	var list []*board.DemandCandidate
	for _, c := range found {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Score > list[j].Score })
	book.Candidates = found
	give := pickDemand(book, 10, now)
	t.Logf("%d candidates; %d would go to the owner agent", len(list), len(give))
	for _, c := range list {
		t.Logf("%-5.2f %-8s %-9s %s (%d refs) %s", c.Score, c.Source, c.State, c.Key, c.Refs(), c.Note)
		for _, e := range c.Evidence[:min(3, len(c.Evidence))] {
			t.Logf("        %s: %s", e.Ref, oneLine(e.Text, 150))
		}
	}
	t.Logf("\n%s", r.demandBody(project, []board.WatcherTrigger{{Kind: "timer"}}, give, book, now))
}
