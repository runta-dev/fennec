package threadscheduler

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"fennec/internal/board"
)

func TestAppActionsEndBusySessions(t *testing.T) {
	for _, action := range []struct{ suffix, body, status, note string }{
		{"actions", `{"action":"done"}`, board.Resolved, ""},
		{"stop", `{"session":"calm-fox"}`, board.NeedsYou, board.StoppedNote},
	} {
		t.Run(action.suffix, func(t *testing.T) {
			store, project, request, executor := runningRequest(t)
			response := httptest.NewRecorder()
			store.Handler().ServeHTTP(response, httptest.NewRequest("POST", fmt.Sprintf("http://board.fennec/v1/projects/%s/requests/%d/%s", project.ID, request.Number, action.suffix), strings.NewReader(action.body)))
			if response.Code != 200 {
				t.Fatalf("%d: %s", response.Code, response.Body.String())
			}
			scheduler := Scheduler{Store: store, Executor: executor}
			for range 2 {
				if err := scheduler.Step(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			got, err := store.Request(project.ID, request.Number)
			if err != nil || got.Status != action.status || got.Failure != action.note || got.Stop != nil || len(executor.ended) != 1 {
				t.Fatalf("request %+v, ended %v: %v", got, executor.ended, err)
			}
		})
	}
}

// runningRequest is a cloud request whose agent is in the middle of a turn
// on terminal t1 (FEN-615).
func runningRequest(t *testing.T) (board.Store, board.Project, board.Request, *endingExecutor) {
	t.Helper()
	store := board.Store{Home: t.TempDir(), RunID: board.RunIDs("calm-fox", "bold-owl")}
	p, err := store.CreateProject(board.Project{Name: "Stop"})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := store.CreateRequest(p.ID, "me", "Long job", "Run it.")
	if r, err = store.Reconcile(p.ID, r.Number, "calm-fox", "live"); err != nil || r.Status != board.Working {
		t.Fatal(r.Status, err)
	}
	store.Role = "cloud"
	ex := &endingExecutor{executorFixture: executorFixture{sessions: []Session{{ID: "calm-fox", Address: "t1", State: "live", Status: "working", Project: p.ID, Request: r.Number}}}}
	return store, p, r, ex
}

// Done on a running thread ends its session mid-turn, and the thread stays
// done: the ended session is not read as a failure.
func TestStopDoneEndsABusySessionAndStaysDone(t *testing.T) {
	store, p, r, ex := runningRequest(t)
	s := Scheduler{Store: store, Executor: ex}
	if _, err := store.Stop(p.ID, r.Number, "Fennec", board.StopDone); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(ex.ended) != 1 || ex.ended[0] != "t1" {
		t.Fatal("busy session not ended", ex.ended)
	}
	got, _ := store.Request(p.ID, r.Number)
	if got.Status != board.Resolved || got.Failure != "" || got.Stop != nil || got.Reclaim {
		t.Fatalf("after stop: status %s, failure %q, stop %+v, reclaim %v", got.Status, got.Failure, got.Stop, got.Reclaim)
	}
	if run := got.Runs[len(got.Runs)-1]; run.State != "stopped" || run.Finished == nil {
		t.Fatalf("run %+v", run)
	}
}

// Stop alone leaves the thread needs-you with a note, not failed, and the
// agent's late reply from the stopped run is refused.
func TestStopOnlyLeavesItNeedsYou(t *testing.T) {
	store, p, r, ex := runningRequest(t)
	s := Scheduler{Store: store, Executor: ex}
	if _, err := store.Stop(p.ID, r.Number, "Fennec", board.StopOnly); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "late", board.Resolved); err == nil {
		t.Fatal("a stopped run's reply was taken")
	}
	for range 2 {
		if err := s.Step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := store.Request(p.ID, r.Number)
	if len(ex.ended) != 1 || got.Status != board.NeedsYou || got.Failure != board.StoppedNote || got.Stop != nil {
		t.Fatalf("ended %v, status %s, failure %q, stop %+v", ex.ended, got.Status, got.Failure, got.Stop)
	}
	// A reply starts it again, as for any needs-you thread.
	if got, err := store.FollowUp(p.ID, r.Number, "me", "Go on.", nil); err != nil || got.Status != board.Working {
		t.Fatal(got.Status, err)
	}
}

// Retry on a running thread ends the session first, then starts a new run.
func TestStopRetryStartsANewRunAfterTheSessionEnds(t *testing.T) {
	store, p, r, ex := runningRequest(t)
	s := Scheduler{Store: store, Executor: ex}
	if _, err := store.Stop(p.ID, r.Number, "Fennec", board.StopRetry); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Request(p.ID, r.Number); got.Status != board.NeedsYou || len(got.Runs) != 1 {
		t.Fatalf("retried before the session ended: %s, %d runs", got.Status, len(got.Runs))
	}
	if err := s.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Request(p.ID, r.Number)
	if len(ex.ended) != 1 || got.Status != board.Working || len(got.Runs) != 2 || got.Session != "bold-owl" || got.Stop != nil {
		t.Fatalf("ended %v, status %s, runs %d, session %s, stop %+v", ex.ended, got.Status, len(got.Runs), got.Session, got.Stop)
	}
}

// The Mac's scheduler leaves a cloud run's stop to the cloud.
func TestStopIsCarriedOutWhereTheRunIs(t *testing.T) {
	store, p, r, ex := runningRequest(t)
	store.Role = "local"
	if _, err := store.Stop(p.ID, r.Number, "Fennec", board.StopDone); err != nil {
		t.Fatal(err)
	}
	reclaimStep(t, Scheduler{Store: store, Executor: ex})
	if got, _ := store.Request(p.ID, r.Number); len(ex.ended) != 0 || got.Stop == nil {
		t.Fatalf("the Mac acted on a cloud run: ended %v", ex.ended)
	}
}
