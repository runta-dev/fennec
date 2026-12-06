package threadrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
	r "fennec/internal/runtime"
)

// Whatever prompt is sent, a request whose run refuses input as finished says
// to start a new session, and any other refusal shows its own reason.
func TestPropertyFinishedRefusalAlwaysSaysRecreate(t *testing.T) {
	proptest.Run(t, 20, func(t *testing.T, rng *rand.Rand) {
		kind := proptest.Pick(rng, "finished", "finished", "blocked", "dialog", strings.ToLower(proptest.Word(rng, 10)))
		store := board.Store{Home: t.TempDir(), Role: "cloud", RunID: board.RunIDs("calm-fox")}
		p, request := startingRequest(t, store)
		query := func(context.Context, string, any) (json.RawMessage, error) {
			return nil, r.HerdrRefusal(kind)
		}
		err := SendRequest(context.Background(), store, query, "terminal-1", request, proptest.Text(rng, 200))
		if err == nil {
			t.Fatal("a refused send reported success")
		}
		for i := rng.Intn(3); i > 0; i-- {
			err = fmt.Errorf("%s: %w", proptest.Word(rng, 8), err)
		}
		if err := startFailed(store, p.ID, request.Number, request.Session, err); err != nil {
			t.Fatal(err)
		}
		want := board.NotSubmittedPrefix + r.HerdrRefusal(kind).Error()
		if kind == "finished" {
			want = board.NotSubmittedPrefix + board.SessionFinishedFailure
		}
		if got, _ := lastRunState(t, store, p, request.Number); got.Failure != want {
			t.Fatalf("%s refusal shown as %q, want %q", kind, got.Failure, want)
		}
	})
}
