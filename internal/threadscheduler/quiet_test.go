package threadscheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/board"
)

type countingExecutor struct {
	lists atomic.Int32
	live  atomic.Bool
}

func (e *countingExecutor) List(context.Context) ([]Session, error) {
	e.lists.Add(1)
	if e.live.Load() {
		return []Session{{ID: "cone-leaf", Address: "t1", State: "live"}}, nil
	}
	return nil, nil
}
func (e *countingExecutor) Start(context.Context, board.Project, board.Request, board.Prompt) error {
	return nil
}

// FEN-468: a Mac with nothing running here steps only when its board
// changes (or after QuietStep), not every 2 s; a live session keeps it
// stepping.
func TestQuietMacStepsOnlyOnBoardChanges(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "local"}
	p, err := store.CreateProject(board.Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	exec := &countingExecutor{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Scheduler{Store: store, Executor: exec}.Run(ctx)
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// The Mac's view of a cloud session (a live terminal for a run that is
	// not on this computer) doesn't keep it stepping.
	exec.live.Store(true)
	waitFor("no first step", func() bool { return exec.lists.Load() >= 1 })
	time.Sleep(4500 * time.Millisecond)
	if n := exec.lists.Load(); n != 1 {
		t.Fatalf("a quiet Mac stepped %d times in 4.5 s", n)
	}
	// A board change that routes nothing here (the cloud's own work) is
	// checked against the running requests without listing terminals.
	if _, err := store.CreateProject(board.Project{Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := exec.lists.Load(); n != 1 {
		t.Fatalf("a change routing nothing here listed terminals (%d)", n)
	}
	// A request (routed to this Mac, as the test store's default) wakes it
	// at once.
	if _, err := store.CreateRequest(p.ID, "me", "Hello", ""); err != nil {
		t.Fatal(err)
	}
	waitFor("a request routed here didn't wake the scheduler", func() bool { return exec.lists.Load() >= 2 })
	// A request running here keeps it stepping every 2 s.
	store.CreateRequest(p.ID, "me", "Again", "")
	n := exec.lists.Load()
	waitFor("a Mac with a live session stopped stepping", func() bool { return exec.lists.Load() >= n+3 })
}
