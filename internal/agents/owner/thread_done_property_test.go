package owner

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// The owner agent can mark any open thread done, running or not, and the
// thread then stays done however often done is repeated.
func TestPropertyOwnerMarksAnyOpenThreadDone(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		s, p := setup(t)
		tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
		request, err := s.CreateRequest(p.ID, "jordanlee", "Thread "+proptest.Word(r, 8), "Work on it.")
		if err != nil {
			t.Fatal(err)
		}
		state := board.Working
		if r.Intn(2) == 0 {
			state = proptest.Pick(r, board.NeedsYou, board.Resolved, board.Failed, "stopped")
		}
		switch state {
		case board.NeedsYou, board.Resolved, board.Failed:
			_, err = s.Complete(p.ID, request.Number, request.Session, request.Agent, "Report", state)
		case "stopped":
			_, err = s.Stop(p.ID, request.Number, "jordanlee", board.StopOnly)
		}
		if err != nil {
			t.Fatal(err)
		}
		args := json.RawMessage(fmt.Sprintf(`{"action":"status","ref":"NR-%d","status":"done"}`, request.Number))
		for attempt := 0; attempt < 1+r.Intn(2); attempt++ {
			if out, err := tools.Call("thread", args); err != nil {
				t.Fatalf("done on a %s thread (attempt %d): %q, %v", state, attempt, out, err)
			}
			got, err := s.Request(p.ID, request.Number)
			if err != nil || got.Status != board.Resolved {
				t.Fatalf("done on a %s thread left it %s: %v", state, got.Status, err)
			}
		}
	})
}
