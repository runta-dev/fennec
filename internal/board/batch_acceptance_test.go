package board

import (
	"errors"
	"strings"
	"testing"
)

func batchReview(t *testing.T) (Store, Project, Request, BatchAcceptance) {
	t.Helper()
	store, project, request := runningRequest(t)
	request, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "Merged; pending batch assignment", Resolved)
	if err != nil {
		t.Fatal(err)
	}
	return store, project, request, BatchAcceptance{BuildID: "batch-1", SourceSHA: strings.Repeat("a", 40), Session: request.Session, Status: "passed", Body: "Installed batch passed"}
}

func TestBatchAcceptanceClosesOnceAndProtectsNewRuns(t *testing.T) {
	store, project, request, result := batchReview(t)
	stale := result
	stale.Session = "other-run"
	if _, err := store.AcceptBatchThread(project.ID, request.Number, stale, true); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	accepted, err := store.AcceptBatchThread(project.ID, request.Number, result, true)
	if err != nil || accepted.Status != Resolved || accepted.DoneAt == nil {
		t.Fatalf("%+v %v", accepted, err)
	}
	repeated, err := store.AcceptBatchThread(project.ID, request.Number, result, true)
	if err != nil || len(repeated.Messages) != len(accepted.Messages) {
		t.Fatalf("duplicate publication: %+v %v", repeated, err)
	}
}

func TestBatchAcceptanceBlockedAndHumanReviewRemainOpen(t *testing.T) {
	for _, status := range []string{"blocked", "human_review", "passed"} {
		t.Run(status, func(t *testing.T) {
			store, project, request, result := batchReview(t)
			result.Status = status
			accepted, err := store.AcceptBatchThread(project.ID, request.Number, result, status != "passed")
			if err != nil || accepted.Status != Review || accepted.DoneAt != nil {
				t.Fatalf("%+v %v", accepted, err)
			}
		})
	}
}

func TestBatchAcceptanceFailureRetriesOnlyItsThreadOnce(t *testing.T) {
	store, project, request, result := batchReview(t)
	result.Status = "failed"
	retried, err := store.AcceptBatchThread(project.ID, request.Number, result, true)
	if err != nil || retried.Session == request.Session || retried.Status != Working {
		t.Fatalf("%+v %v", retried, err)
	}
	again, err := store.AcceptBatchThread(project.ID, request.Number, result, true)
	if err != nil || again.Session != retried.Session || len(again.Messages) != len(retried.Messages) {
		t.Fatalf("duplicate retry: %+v %v", again, err)
	}
}
