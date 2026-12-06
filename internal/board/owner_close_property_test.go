package board

import (
	"errors"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// An agent may close a request only when its first message came through a
// channel, however much feedback joined it later; a refused close changes
// nothing.
func TestPropertyAgentClosesOnlyChannelRequests(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "green-leaf")}
		p, err := store.CreateProject(Project{Name: "Close"})
		if err != nil {
			t.Fatal(err)
		}
		fromChannel := r.Intn(2) == 0
		var req Request
		if fromChannel {
			req, err = store.PostFeedback(p.ID, External{Name: proptest.Word(r, 6), Channel: "discord"}, "Spins after login", proptest.Word(r, 12))
		} else {
			req, err = store.CreateRequestWith(p.ID, "me", "Why is the sky blue?", proptest.Word(r, 12), nil, Choice{})
		}
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < r.Intn(3); i++ {
			if req, err = store.AddFeedback(p.ID, req.Number, External{Name: proptest.Word(r, 6), Channel: proptest.Pick(r, "discord", "slack", "widget")}, proptest.Word(r, 10)); err != nil {
				t.Fatal(err)
			}
		}
		before, err := store.Request(p.ID, req.Number)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.Close(p.ID, req.Number, "calm-fox", "claude", proptest.Word(r, 8), "Answered")
		after, _ := store.Request(p.ID, req.Number)
		switch {
		case fromChannel && err != nil:
			t.Fatalf("channel request refused: %v", err)
		case !fromChannel && !errors.Is(err, ErrOwnerRequest):
			t.Fatalf("owner request closed by its agent: %v (status %s)", err, after.Status)
		case !fromChannel && (after.Status != before.Status || after.Closed != nil || len(after.Messages) != len(before.Messages)):
			t.Fatalf("refused close changed the request: %s %+v", after.Status, after.Closed)
		}
	})
}
