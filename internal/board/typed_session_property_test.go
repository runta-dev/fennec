package board

import (
	"math/rand"
	"slices"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A message typed into the session of a request in any state joins its
// thread once as input of the session's run, and a handed-back request is
// working again.
func TestPropertyTypedMessageRestartsHandedBackRequest(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		store, project, req := runningRequest(t)
		status := proptest.Pick(r, Working, Review, NeedsYou, Failed, Resolved)
		if status != Working {
			outcome := status
			if status == Review || status == Resolved {
				outcome = Resolved
			}
			if _, err := store.Complete(project.ID, req.Number, req.Session, req.Agent, "Report", outcome); err != nil {
				t.Fatal(err)
			}
		}
		if status == Resolved {
			if _, err := store.Change(project.ID, req.Number, Resolved); err != nil {
				t.Fatal(err)
			}
		}
		body := proptest.Word(r, 12)
		typed := []Typed{{Body: body, At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
		for round := 0; round < 1+r.Intn(2); round++ {
			if _, _, err := store.TypedInSession(project.ID, req.Number, req.Session, typed); err != nil {
				t.Fatal(err)
			}
		}
		got, err := store.Request(project.ID, req.Number)
		if err != nil {
			t.Fatal(err)
		}
		var joined []Message
		for _, m := range got.Messages {
			if m.InSession {
				joined = append(joined, m)
			}
		}
		if len(joined) != 1 || joined[0].Body != body {
			t.Fatalf("from %s: joined %+v", status, joined)
		}
		if got.Status != Working {
			t.Fatalf("from %s: status %s after a typed message", status, got.Status)
		}
		run := got.Runs[len(got.Runs)-1]
		if !slices.Contains(run.InputUIDs, joined[0].UID) || run.Session != req.Session {
			t.Fatalf("from %s: typed message is not input of the session's run: %+v", status, run)
		}
	})
}
