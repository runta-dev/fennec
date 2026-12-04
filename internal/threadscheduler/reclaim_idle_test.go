package threadscheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"fennec/internal/board"
)

type reviewRefreshExecutor struct {
	endingExecutor
	refresh func() ([]Session, error)
}

func (executor *reviewRefreshExecutor) List(context.Context) ([]Session, error) {
	return executor.refresh()
}

func TestIdleReviewRefreshesActivityBeforeEnding(t *testing.T) {
	for _, scenario := range []string{"new turn", "listing failed", "request reopened"} {
		t.Run(scenario, func(t *testing.T) {
			store, project, request, original := finishedRequest(t, "done")
			original.sessions[0].Project, original.sessions[0].Request, original.sessions[0].StatusAt = project.ID, request.Number, request.Updated
			listed := append([]Session(nil), original.sessions...)
			executor := &reviewRefreshExecutor{endingExecutor: *original}
			executor.refresh = func() ([]Session, error) {
				switch scenario {
				case "new turn":
					executor.sessions[0].Status = "working"
				case "listing failed":
					return nil, errors.New("unavailable")
				case "request reopened":
					if _, err := store.Change(project.ID, request.Number, board.Resolved); err != nil {
						t.Fatal(err)
					}
					if _, err := store.Change(project.ID, request.Number, board.NeedsYou); err != nil {
						t.Fatal(err)
					}
				}
				return executor.sessions, nil
			}
			scheduler := Scheduler{Store: store, Executor: executor, Now: func() time.Time { return request.Updated.Add(reviewIdleGrace) }}
			scheduler.reclaim(context.Background(), listed)
			if len(executor.ended) != 0 {
				t.Fatal("ended a changed or uncertain session")
			}
		})
	}
}

func TestIdleReviewReleasesTerminalWithoutClosingRequest(t *testing.T) {
	store, project, request, executor := finishedRequest(t, "done")
	finished := request.Runs[len(request.Runs)-1].Finished
	executor.sessions[0].Project = project.ID
	executor.sessions[0].Request = request.Number
	executor.sessions[0].StatusAt = *finished
	scheduler := Scheduler{Store: store, Executor: executor, Now: func() time.Time { return request.Updated.Add(reviewIdleGrace) }}
	reclaimStep(t, scheduler)
	if len(executor.ended) != 1 {
		t.Fatalf("idle review terminal not released: %v", executor.ended)
	}
	got, err := store.Request(project.ID, request.Number)
	if err != nil || got.Status != board.Review || got.Closed != nil || got.ExecutionSession() != request.ExecutionSession() || len(got.Runs) != len(request.Runs) {
		t.Fatalf("release changed request or conversation identity: %+v, %v", got, err)
	}
	reclaimStep(t, scheduler)
	if len(executor.ended) != 1 {
		t.Fatal("released a terminal twice")
	}
}

func TestIdleReviewPreservesActiveAndUncertainTerminals(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*Session)
	}{
		{"working", func(terminal *Session) { terminal.Status = "working" }},
		{"background", func(terminal *Session) { terminal.Background = true }},
		{"question", func(terminal *Session) { terminal.Status = "blocked" }},
		{"unknown", func(terminal *Session) { terminal.Status = "" }},
		{"recent activity", func(terminal *Session) { terminal.StatusAt = terminal.StatusAt.Add(reviewIdleGrace) }},
		{"missing timestamp", func(terminal *Session) { terminal.StatusAt = time.Time{} }},
		{"manual", func(terminal *Session) { terminal.Project = "" }},
		{"other request", func(terminal *Session) { terminal.Request++ }},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, project, request, executor := finishedRequest(t, "done")
			terminal := &executor.sessions[0]
			terminal.Project, terminal.Request, terminal.StatusAt = project.ID, request.Number, request.Updated
			test.change(terminal)
			reclaimStep(t, Scheduler{Store: store, Executor: executor, Now: func() time.Time { return request.Updated.Add(reviewIdleGrace) }})
			if len(executor.ended) != 0 {
				t.Fatal("released protected terminal", executor.ended)
			}
		})
	}
}

func TestIdleReviewRequiresFinishedResumableRun(t *testing.T) {
	_, _, request, _ := finishedRequest(t, "done")
	now := request.Updated.Add(reviewIdleGrace)
	for _, test := range []struct {
		name   string
		change func(*board.Request)
	}{
		{"grace", func(request *board.Request) { request.Updated = now }},
		{"waiting for user", func(request *board.Request) { request.Status = board.NeedsYou }},
		{"reopened", func(request *board.Request) { request.Status = board.Working }},
		{"unfinished", func(request *board.Request) { request.Runs[0].Finished = nil }},
		{"running", func(request *board.Request) { request.Runs[0].State = "running" }},
		{"unsupported resume", func(request *board.Request) { request.Runs[0].Agent = "agy" }},
		{"missing runs", func(request *board.Request) { request.Runs = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			copy := request
			copy.Runs = append([]board.Run(nil), request.Runs...)
			test.change(&copy)
			if idleReview(copy, now) {
				t.Fatal("accepted unsafe review")
			}
		})
	}
}

func TestIdleReviewKeepsReopenedRequest(t *testing.T) {
	store, project, request, executor := finishedRequest(t, "done")
	executor.sessions[0].Project, executor.sessions[0].Request, executor.sessions[0].StatusAt = project.ID, request.Number, request.Updated
	if _, err := store.Change(project.ID, request.Number, board.Resolved); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Change(project.ID, request.Number, board.NeedsYou); err != nil {
		t.Fatal(err)
	}
	reclaimStep(t, Scheduler{Store: store, Executor: executor, Now: func() time.Time { return request.Updated.Add(reviewIdleGrace) }})
	if len(executor.ended) != 0 {
		t.Fatal("released reopened request")
	}
}
