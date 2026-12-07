package threadrunner

import (
	"context"
	"testing"

	"fennec/internal/board"
)

func TestSteerRejectsAnotherThreadBeforeTypingOrAcknowledging(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "local"}
	project, err := store.CreateProject(board.Project{Name: "Isolation", Workers: []board.Worker{{Agent: "claude", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	store.SetPrimary(true)
	request, err := store.CreateRequest(project.ID, "me", "First", "Start")
	if err != nil {
		t.Fatal(err)
	}
	executor := &steerExecutor{}
	runner := Runner{Store: store, Executor: executor, Command: "fen"}
	step(t, runner)
	request, err = store.FollowUp(project.ID, request.Number, "me", "Only for first thread", nil)
	if err != nil {
		t.Fatal(err)
	}
	executor.sessions = []Session{{ID: request.ExecutionSession(), Address: "t1", State: "live"}}
	for _, change := range []func(*board.RunHandle){
		func(handle *board.RunHandle) { handle.Number++ },
		func(handle *board.RunHandle) { handle.Project = "another-project" },
		func(handle *board.RunHandle) { handle.Agent = "agy" },
	} {
		original := executor.handle
		change(&executor.handle)
		if err := runner.steer(context.Background(), project, request, "t1"); err == nil {
			t.Fatal("foreign delivery accepted")
		}
		executor.handle = original
	}
	current, err := store.Request(project.ID, request.Number)
	if err != nil || !current.HasPendingFollowUp() || len(executor.sent) != 0 {
		t.Fatalf("delivery changed: %+v %v %v", current, executor.sent, err)
	}
}
