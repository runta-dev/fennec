package board

import (
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// However often a login screen is presented again below newer messages, its
// screen ID stays on exactly one channel message, the latest presentation,
// so the browser service's completion reaches that message.
func TestPropertyMovedLoginScreenKeepsOneOwner(t *testing.T) {
	proptest.Run(t, 6, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		project, request := needsYouRequest(t, store, "Please sign in to Discord")
		screenID := fmt.Sprintf("%032x", r.Int63())
		screen, err := store.PostComputer(project.ID, "Please sign in", screenID)
		if err != nil {
			t.Fatal(err)
		}
		current := screen.ID
		for step := 0; step < 1+r.Intn(4); step++ {
			if r.Intn(2) == 0 {
				if _, err := store.PostMain(project.ID, "person", "Any update? "+proptest.Word(r, 8), false); err != nil {
					t.Fatal(err)
				}
			}
			entry := &ActionEntry{ComputerMessage: current}
			var posted MainMessage
			if r.Intn(2) == 0 {
				posted, err = store.PostDecision(project.ID, request.Number, "Sign in here", Decision{Kind: DecisionAction, Reply: "Done", Entry: entry}, 0)
			} else {
				posted, err = store.PostForm(project.ID, "Sign in here", MessageForm{Kind: "task", Number: request.Number, Entry: entry})
			}
			if err != nil {
				t.Fatalf("step %d: present screen at message %d: %v", step, current, err)
			}
			current = posted.ID
		}
		channel, err := store.Main(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		var owners []int
		for _, message := range channel.Messages {
			if message.Computer != nil && message.Computer.ID == screenID {
				owners = append(owners, message.ID)
			}
		}
		if len(owners) != 1 || owners[0] != current {
			t.Fatalf("screen %s is on messages %v, latest presentation is %d", screenID, owners, current)
		}
		if err := store.FinishComputer(project.ID, screenID, "done"); err != nil {
			t.Fatal(err)
		}
		if got := decisionMessage(t, store, project.ID, current); got.Computer == nil || got.Computer.State != "done" {
			t.Fatalf("completion did not reach the latest presentation: %+v", got.Computer)
		}
	})
}
