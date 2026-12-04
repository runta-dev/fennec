package threadrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"fennec/internal/board"
)

type endingExecutor struct {
	executorFixture
	ended []string
}

func (e *endingExecutor) End(_ context.Context, address string) error {
	e.ended = append(e.ended, address)
	for i := range e.sessions {
		if e.sessions[i].Address == address {
			e.sessions[i].State = "finished"
		}
	}
	return nil
}

// finishedRequest is a cloud request whose agent replied and that a person
// has not marked done yet; its session is live on terminal t1.
func finishedRequest(t *testing.T, status string) (board.Store, board.Project, board.Request, *endingExecutor) {
	t.Helper()
	store := board.Store{Home: t.TempDir(), RunID: board.RunIDs("calm-fox")}
	p, err := store.CreateProject(board.Project{Name: "Reclaim"})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := store.CreateRequest(p.ID, "me", "Question", "")
	if r, err = store.Complete(p.ID, r.Number, "calm-fox", "claude", "Done", board.Resolved); err != nil {
		t.Fatal(err)
	}
	store.Role = "cloud"
	ex := &endingExecutor{executorFixture: executorFixture{sessions: []Session{{ID: "calm-fox", Address: "t1", State: "live", Status: status}}}}
	return store, p, r, ex
}

func reclaimStep(t *testing.T, s Runner) {
	t.Helper()
	listed, err := s.Executor.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.reclaim(context.Background(), listed)
}

func TestMarkDoneEndsTheThreadSession(t *testing.T) {
	store, p, r, ex := finishedRequest(t, "done")
	ex.sessions[0].Project, ex.sessions[0].Request, ex.sessions[0].StatusAt = p.ID, r.Number, r.Updated
	s := Runner{Store: store, Executor: ex, Now: func() time.Time { return r.Updated.Add(24 * time.Hour) }}
	reclaimStep(t, s)
	if len(ex.ended) != 0 {
		t.Fatal("ended a session of a request awaiting review")
	}
	if _, err := store.Change(p.ID, r.Number, board.Resolved); err != nil {
		t.Fatal(err)
	}
	if err := s.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(ex.ended) != 1 || ex.ended[0] != "t1" {
		t.Fatal("session not ended", ex.ended)
	}
	if got, _ := store.Request(p.ID, r.Number); got.Reclaim {
		t.Fatal("reclaim flag kept after the session ended")
	}
	reclaimStep(t, s)
	if len(ex.ended) != 1 {
		t.Fatal("ended twice", ex.ended)
	}
}

func TestMarkDoneWaitsForAWorkingAgent(t *testing.T) {
	store, p, r, ex := finishedRequest(t, "working")
	s := Runner{Store: store, Executor: ex}
	store.Change(p.ID, r.Number, board.Resolved)
	reclaimStep(t, s)
	if len(ex.ended) != 0 {
		t.Fatal("ended a working agent")
	}
	if got, _ := store.Request(p.ID, r.Number); !got.Reclaim {
		t.Fatal("gave up on a session that is still open")
	}
	ex.sessions[0].Status = "done"
	reclaimStep(t, s)
	if len(ex.ended) != 1 {
		t.Fatal("session not ended after the turn", ex.ended)
	}
}

// THI-107: Claude Code keeps reporting "working" while a background shell it
// started is open, even after its turn ended; a wait loop whose pgrep matches
// itself never exits, so the session of a done request stayed forever.
func TestMarkDoneEndsAnAgentIdleBehindBackgroundShells(t *testing.T) {
	store, p, r, ex := finishedRequest(t, "working")
	ex.sessions[0].Background = BackgroundOnly(json.RawMessage(`{"app":"claude-code","msg":"2 shells still running","state":"working"}`))
	s := Runner{Store: store, Executor: ex}
	store.Change(p.ID, r.Number, board.Resolved)
	reclaimStep(t, s)
	if len(ex.ended) != 1 || ex.ended[0] != "t1" {
		t.Fatal("kept a session that only has background shells open", ex.ended)
	}
	if got, _ := store.Request(p.ID, r.Number); got.Reclaim {
		t.Fatal("reclaim flag kept after the session ended")
	}
}

func TestBackgroundOnly(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"msg":"1 shell still running","state":"working"}`:                   true,
		`{"msg":"12 shells still running","state":"working"}`:                 true,
		`{"msg":"Writing desktop/src/app/thread_links.rs","state":"working"}`: false,
		`{"msg":"1 shell still running","state":"done"}`:                      false,
		`{"state":"working"}`: false,
		``:                    false,
	} {
		if got := BackgroundOnly(json.RawMessage(raw)); got != want {
			t.Errorf("BackgroundOnly(%s) = %v, want %v", raw, got, want)
		}
	}
}

func TestReopenedSessionIsKeptAndResolvedSessionIsReclaimedAgain(t *testing.T) {
	store, p, r, ex := finishedRequest(t, "done")
	s := Runner{Store: store, Executor: ex}
	store.Change(p.ID, r.Number, board.Resolved)
	// Reopened before the scheduler got to it.
	if got, _ := store.Change(p.ID, r.Number, board.NeedsYou); got.Reclaim {
		t.Fatal("reopen kept the reclaim flag")
	}
	reclaimStep(t, s)
	if len(ex.ended) != 0 {
		t.Fatal("ended a reopened request", ex.ended)
	}
	// Marking an already-done request done again is not a new mark.
	store.Change(p.ID, r.Number, board.Resolved)
	store.Reclaimed(p.ID, r.Number)
	store.Change(p.ID, r.Number, board.Resolved)
	reclaimStep(t, s)
	if len(ex.ended) != 1 {
		t.Fatal("kept a live session after its reclaim flag cleared", ex.ended)
	}
}

func TestDeletedOwnersReclaimOnlyTheirIdleSessions(t *testing.T) {
	for _, projectDeleted := range []bool{false, true} {
		t.Run(fmt.Sprint(projectDeleted), func(t *testing.T) {
			store, project, request, executor := finishedRequest(t, "working")
			executor.sessions[0].Project = project.ID
			executor.sessions[0].Request = request.Number
			if _, err := store.CreateProject(board.Project{Name: "Keep"}); err != nil {
				t.Fatal(err)
			}
			var err error
			if projectDeleted {
				err = store.DeleteProject(project.ID)
			} else {
				err = store.DeleteRequest(project.ID, request.Number)
			}
			if err != nil {
				t.Fatal(err)
			}
			executor.sessions = append(executor.sessions,
				Session{ID: "manual", Address: "t2", State: "live", Status: "idle"},
				Session{ID: "unrelated", Address: "t3", State: "live", Status: "idle", Project: project.ID, Request: request.Number})
			scheduler := Runner{Store: store, Executor: executor}
			reclaimStep(t, scheduler)
			if len(executor.ended) != 0 {
				t.Fatal("ended busy, manual, or unrelated session", executor.ended)
			}
			executor.sessions[0].Status = "done"
			scheduler.Store.Role = "local"
			reclaimStep(t, scheduler)
			if len(executor.ended) != 0 {
				t.Fatal("ended another computer's session", executor.ended)
			}
			scheduler.Store.Role = "cloud"
			reclaimStep(t, scheduler)
			if len(executor.ended) != 1 || executor.ended[0] != "t1" {
				t.Fatal("did not reclaim exactly the deleted owner's session", executor.ended)
			}
		})
	}
}

func TestSessionSharedWithAnOpenRequestIsKept(t *testing.T) {
	store, p, r, ex := finishedRequest(t, "done")
	store.Role = ""
	store.RunID = board.RunIDs("calm-fox")
	if other, err := store.CreateRequest(p.ID, "me", "Other", ""); err != nil || other.Session != "calm-fox" {
		t.Fatal(other, err)
	}
	store.Role = "cloud"
	store.Change(p.ID, r.Number, board.Resolved)
	reclaimStep(t, Runner{Store: store, Executor: ex})
	if len(ex.ended) != 0 {
		t.Fatal("ended a session an unfinished request uses")
	}
}

func TestOtherSideKeepsTheReclaimFlag(t *testing.T) {
	// The Mac sees a Mark done first (it is written to its replica), but the
	// request ran in the cloud. Clearing the flag there would leave the cloud
	// session open forever (THI-87: THI-77's terminal outlived its Mark done).
	store, p, r, ex := finishedRequest(t, "done")
	store.Change(p.ID, r.Number, board.Resolved)
	store.Role = "local"
	reclaimStep(t, Runner{Store: store, Executor: ex})
	if got, _ := store.Request(p.ID, r.Number); !got.Reclaim {
		t.Fatal("the side that did not run the request cleared the reclaim flag")
	}
	store.Role = "cloud"
	reclaimStep(t, Runner{Store: store, Executor: ex})
	if len(ex.ended) != 1 || ex.ended[0] != "t1" {
		t.Fatal("cloud session not ended", ex.ended)
	}
	if got, _ := store.Request(p.ID, r.Number); got.Reclaim {
		t.Fatal("reclaim flag kept after the session ended")
	}
}

func TestSupersededSessionIsEnded(t *testing.T) {
	// A request first ran in session calm-fox and then moved to bold-owl. Its
	// earlier terminal is an extra sidebar session without a thread of its own.
	store, p, r, ex := finishedRequest(t, "done")
	store.Role = ""
	store.RunID = board.RunIDs("bold-owl")
	r, err := store.FollowUp(p.ID, r.Number, "me", "Again", nil)
	if err != nil || r.Session != "bold-owl" {
		t.Fatal(r, err)
	}
	store.Role = "cloud"
	ex.sessions = append(ex.sessions, Session{ID: "bold-owl", Address: "t2", State: "live", Status: "working"})
	reclaimStep(t, Runner{Store: store, Executor: ex})
	if len(ex.ended) != 1 || ex.ended[0] != "t1" {
		t.Fatal("expected only the superseded session t1 to end", ex.ended)
	}
}
