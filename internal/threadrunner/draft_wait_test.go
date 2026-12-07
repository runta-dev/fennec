package threadrunner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/runtime"
)

type draftWaitExecutor struct {
	*executorFixture
	t     *testing.T
	sends int
}

func (e *draftWaitExecutor) Query(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if method == "terminal.list" {
		return e.terminals()
	}
	if method == "terminal.send" {
		e.sends++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < runtime.HerdrSendTimeout {
			e.t.Fatal("send deadline does not leave room for the draft hold")
		}
		return nil, context.DeadlineExceeded
	}
	return json.RawMessage(`{"state":"live","status":{"state":"idle"}}`), nil
}

func TestSteerTimeoutIsNotSilentlyRecordedAsDelivered(t *testing.T) {
	s, store, project, request := steerFixture(t, &fakeAgent{status: "working", readable: true})
	request, _ = store.Request(project.ID, request.Number)
	executor := &draftWaitExecutor{
		executorFixture: &executorFixture{
			sessions: []Session{{ID: request.ExecutionSession(), Address: "t1", State: "live"}},
			handle:   board.RunHandle{Project: project.ID, Number: request.Number, Agent: request.Agent, Session: request.ExecutionSession()},
		},
		t: t,
	}
	s.Executor = executor
	err := s.steer(context.Background(), project, request, "t1")
	if !errors.Is(err, ErrInputUnconfirmed) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected send result: %v", err)
	}
	current, _ := store.Request(project.ID, request.Number)
	if current.Status != board.Unknown || !current.HasPendingFollowUp() || !strings.Contains(current.Failure, "deadline exceeded") {
		t.Fatalf("uncertain steer was lost: %+v", current)
	}
	if err := s.steer(context.Background(), project, request, "t1"); !errors.Is(err, ErrInputUnconfirmed) {
		t.Fatalf("pending marker was accepted as delivered: %v", err)
	}
	if executor.sends != 1 {
		t.Fatalf("uncertain send repeated %d times", executor.sends)
	}
}

func TestPendingSteerAfterRestartNeedsConfirmation(t *testing.T) {
	s, store, project, request := steerFixture(t, &fakeAgent{status: "working", readable: true})
	request, _ = store.Request(project.ID, request.Number)
	messages := request.PendingFollowUps()
	marker := filepath.Join(store.Home, ".fen/board/deliveries", request.Session+"-steer-"+messages[len(messages)-1].UID+".json")
	if err := os.MkdirAll(filepath.Dir(marker), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.steer(context.Background(), project, request, "t1"); !errors.Is(err, ErrInputUnconfirmed) {
		t.Fatalf("pending marker was accepted as delivered: %v", err)
	}
	current, _ := store.Request(project.ID, request.Number)
	if current.Status != board.Unknown || !current.HasPendingFollowUp() {
		t.Fatalf("pending steer was lost: %+v", current)
	}
}

func TestAnswerTimeoutRecordsUnconfirmedInput(t *testing.T) {
	fastKeys(t)
	s, fixture, project, request := runningOnCloud(t)
	executor := &draftWaitExecutor{executorFixture: fixture, t: t}
	s.Executor = executor
	askingAgent(fixture, request, "question", "answer: Ship it? (Yes · No)")
	step(t, s)
	request, _ = s.Store.Request(project.ID, request.Number)
	if _, err := s.Store.Answer(project.ID, request.Number, board.Answer{Author: "me", Question: request.Question.ID, Text: "Wait for my draft"}); err != nil {
		t.Fatal(err)
	}
	step(t, s)
	current, _ := s.Store.Request(project.ID, request.Number)
	if executor.sends != 1 || current.Status != board.Unknown || !strings.Contains(current.Failure, "deadline exceeded") {
		t.Fatalf("answer failure was lost: sends=%d request=%+v", executor.sends, current)
	}
}
