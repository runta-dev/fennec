package board

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// While the one-off thread a fix trigger was learned from is open, every
// firing files nothing and hands each failure to that thread; once it is
// done, the trigger files the failures itself.
func TestPropertyFixTriggerWaitsForItsSourceThread(t *testing.T) {
	pool := []string{
		"make check: gofmt",
		"check-english: desktop/src/app/segment_slide.rs:14",
		"go test ./internal/cloudops TestOperationsGolden",
		"go vet ./internal/board",
		"build: desktop link failed",
	}
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		s, p := watcherProject(t)
		w := ciFix()
		if r.Intn(2) == 0 {
			w.Fix.Known = nil
		}
		if _, err := s.ProposeWatcher(p.ID, ProposeCreate, w, "why", 0); err != nil {
			t.Fatal(err)
		}
		fire := func() FixResult {
			var b strings.Builder
			for _, line := range pool {
				if r.Intn(2) == 0 {
					b.WriteString(line + "\thttps://github.com/o/n/actions/runs/" + proptest.Pick(r, "1", "2") + "\n")
				}
			}
			b.WriteString(proptest.Pick(r, "1\n", "2\n", ""))
			res, err := s.FileFix(p.ID, "ci-main", b.String())
			if err != nil {
				t.Fatal(err)
			}
			return res
		}
		for i := 1 + r.Intn(3); i > 0; i-- {
			res := fire()
			if res.Filed != 0 || len(res.New) != 0 {
				t.Fatalf("filed %d for %+v while FEN-1 is open", res.Filed, res.New)
			}
			for _, x := range res.Seen {
				if res.Covered[x.Line] != 1 {
					t.Fatalf("%q covered by %d, not by the open FEN-1", x.Line, res.Covered[x.Line])
				}
			}
			if list, _ := s.Requests(p.ID); len(list) != 1 {
				t.Fatalf("%d threads while FEN-1 is open", len(list))
			}
		}
		doneFirst(t, s, p.ID)
		for {
			if res := fire(); len(res.Seen) > 0 {
				if res.Filed == 0 {
					t.Fatalf("FEN-1 is done but %+v filed nothing", res.Seen)
				}
				return
			}
		}
	})
}
