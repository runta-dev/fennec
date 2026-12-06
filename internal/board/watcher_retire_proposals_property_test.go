package board

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Once a routine is retired or stopped, none of its proposals is left
// waiting for an answer, and other routines' proposals keep their state.
func TestPropertyRetiredRoutineLeavesNoPendingProposal(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		s, p := watcherProject(t)
		a, b := recheck("a"), recheck("b")
		b.Watch.Ref = "FEN-2"
		for _, w := range []Watcher{a, b} {
			if _, err := s.ProposeWatcher(p.ID, ProposeCreate, w, "watch "+w.Name, 0); err != nil {
				t.Fatal(err)
			}
		}
		for range 1 + r.Intn(4) {
			w := proptest.Pick(r, a, b)
			w.Every = Span(time.Duration(1+r.Intn(48)) * time.Hour)
			if _, err := s.ProposeWatcher(p.ID, ProposeUpdate, w, proptest.Word(r, 12), 0); err != nil {
				t.Fatal(err)
			}
		}
		pendingOf := func() map[int]string {
			c, err := s.Main(p.ID)
			if err != nil {
				t.Fatal(err)
			}
			out := map[int]string{}
			for _, m := range c.Messages {
				if m.Proposal != nil && m.Proposal.State == ProposalPending {
					out[m.ID] = m.Proposal.Watcher.Name
				}
			}
			return out
		}
		before := pendingOf()
		how := proptest.Pick(r, "retire", "stop")
		if how == "retire" {
			if done, err := s.RetireWatcher(p.ID, "a", "fired"); err != nil || !done {
				t.Fatalf("retire: %v %v", done, err)
			}
		} else if err := s.StopWatcher(p.ID, "a", "jordan"); err != nil {
			t.Fatal(err)
		}
		after := pendingOf()
		for id, name := range after {
			if name == "a" {
				t.Fatalf("after %s, proposal #%d for a still pending (pending before: %v)", how, id, before)
			}
		}
		for id, name := range before {
			if name == "b" && after[id] != "b" {
				t.Fatalf("after %s of a, b's proposal #%d is no longer pending", how, id)
			}
		}
	})
}
