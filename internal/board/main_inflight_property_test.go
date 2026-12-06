package board

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// However many takes an interrupted owner run made, releasing to the
// recorded in-flight mark makes every person message taken since the last
// finished run pending again.
func TestPropertyInterruptedTakesStayRecoverable(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		post := func() int {
			m, err := store.PostMain("p1", "person", proptest.Word(r, 8), false)
			if err != nil {
				t.Fatal(err)
			}
			return m.ID
		}
		last := 0
		for i := 0; i < 1+r.Intn(3); i++ {
			last = post()
		}
		if r.Intn(2) == 0 {
			if _, err := store.TakeMainThrough("p1", last, true); err != nil {
				t.Fatal(err)
			}
			if err := store.SetMainWorking("p1", false); err != nil {
				t.Fatal(err)
			}
		}
		before, err := store.Main("p1")
		if err != nil {
			t.Fatal(err)
		}
		finished := before.Handled
		took := false
		for take := 0; take < 1+r.Intn(3); take++ {
			for i := 0; i < 1+r.Intn(2); i++ {
				last = post()
			}
			taken, err := store.TakeMainThrough("p1", last-r.Intn(2), r.Intn(2) == 0)
			if err != nil {
				t.Fatal(err)
			}
			took = took || len(taken) > 0
		}
		c, err := store.Main("p1")
		if err != nil {
			t.Fatal(err)
		}
		if !took {
			return
		}
		if c.InFlight == nil || *c.InFlight != finished {
			t.Fatalf("in-flight mark %v after takes from handled %d", c.InFlight, finished)
		}
		if err := store.ReleaseMain("p1", *c.InFlight, c.Handled); err != nil {
			t.Fatal(err)
		}
		c, err = store.Main("p1")
		if err != nil {
			t.Fatal(err)
		}
		pending := map[int]bool{}
		for _, m := range c.MainPending() {
			pending[m.ID] = true
		}
		for _, m := range c.Messages {
			if !m.Agent && m.ID > finished && !pending[m.ID] {
				t.Fatalf("person message %d is lost after recovery (handled %d)", m.ID, c.Handled)
			}
		}
	})
}
