package threadrunner

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// However replies and runner passes interleave while a run works, each reply
// is typed into the live session exactly once, no other run starts, and none
// is left waiting for the run to end.
func TestPropertyRepliesWhileWorkingReachTheSessionOnce(t *testing.T) {
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		store := board.Store{Home: t.TempDir(), Role: "local"}
		p, _ := store.CreateProject(board.Project{Name: "Thread", Workers: []board.Worker{{Agent: "claude", On: true}}})
		store.SetPrimary(true)
		request, err := store.CreateRequest(p.ID, "me", "Question", "Start")
		if err != nil {
			t.Fatal(err)
		}
		e := &steerExecutor{}
		s := Runner{Store: store, Executor: e, Command: "fen"}
		step(t, s)
		request, _ = store.Request(p.ID, request.Number)
		if request.Status != board.Working {
			t.Fatal(request.Status)
		}
		e.sessions = []Session{{ID: request.Session, State: "live", Status: "working", Address: "t1"}}
		var replies []string
		for i := 1 + r.Intn(4); i > 0; i-- {
			reply := fmt.Sprintf("reply-%d %s", len(replies), proptest.Word(r, 12))
			if _, err := store.FollowUp(p.ID, request.Number, "me", reply, nil); err != nil {
				t.Fatal(err)
			}
			replies = append(replies, reply)
			for j := r.Intn(3); j > 0; j-- {
				step(t, s)
			}
		}
		step(t, s)
		step(t, s)
		typed := strings.Join(e.sent, "\n")
		for _, reply := range replies {
			if n := strings.Count(typed, reply); n != 1 {
				t.Fatalf("%q typed %d times into the session: %q", reply, n, e.sent)
			}
		}
		current, _ := store.Request(p.ID, request.Number)
		if e.starts != 1 || current.HasPendingFollowUp() {
			t.Fatalf("starts=%d pending=%v after %d replies", e.starts, current.HasPendingFollowUp(), len(replies))
		}
	})
}
