package board

import (
	"errors"
	"testing"
)

func unconfirmedRun(t *testing.T) (Store, Project, Request) {
	t.Helper()
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "new-run")}
	p, err := store.CreateProject(Project{Name: "Confirm"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.CreateRequest(p.ID, "me", "Question", "")
	if err != nil || r.Session != "calm-fox" {
		t.Fatal(r, err)
	}
	if r, err = store.FailInput(p.ID, r.Number, "calm-fox"); err != nil || r.Status != Unknown {
		t.Fatal(r.Status, err)
	}
	return store, p, r
}

func TestWorkingAgentConfirmsUnconfirmedInput(t *testing.T) {
	store, p, r := unconfirmedRun(t)
	if _, err := store.ConfirmStarted(p.ID, r.Number, "other-run"); !errors.Is(err, ErrConflict) {
		t.Fatal("confirmed a different run", err)
	}
	got, err := store.ConfirmStarted(p.ID, r.Number, "calm-fox")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Working || got.Failure != "" || got.Runs[len(got.Runs)-1].State != "running" || got.Runs[len(got.Runs)-1].Finished != nil {
		t.Fatalf("not running: %+v", got)
	}
	if _, err = store.ConfirmStarted(p.ID, r.Number, "calm-fox"); !errors.Is(err, ErrConflict) {
		t.Fatal("confirmed twice", err)
	}
}

func TestAgentReplyClearsUnconfirmedInputNote(t *testing.T) {
	store, p, r := unconfirmedRun(t)
	got, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Done", Resolved)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Review || got.Failure != "" {
		t.Fatalf("stale failure kept: %q %q", got.Status, got.Failure)
	}
}

// FEN-11: a launch that failed before any input was sent is not an
// unconfirmed input delivery, even when the thread has images.
func TestLaunchFailureOnImageThreadIsNotUnconfirmedInput(t *testing.T) {
	s := testStore(t)
	a, err := s.SaveAttachment(attachmentFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.CreateProject(Project{Name: "Input"})
	s.RunID = RunIDs("calm-fox")
	r, err := s.CreateRequestWithAttachments(p.ID, "me", "Check image", "", []Attachment{a})
	if err != nil || r.Session != "calm-fox" {
		t.Fatal(r, err)
	}
	if r, err = s.Fail(p.ID, r.Number, "calm-fox"); err != nil || r.Status != Unknown {
		t.Fatal(r.Status, err)
	}
	if state := r.Runs[len(r.Runs)-1].State; state == "input_unknown" {
		t.Fatalf("launch failure awaits input confirmation: %q", state)
	}
}

func TestFailWithShowsTheReasonAndStaysUnknown(t *testing.T) {
	s := testStore(t)
	p, _ := s.CreateProject(Project{Name: "Reason"})
	s.RunID = RunIDs("calm-fox")
	r, err := s.CreateRequest(p.ID, "me", "Build", "")
	if err != nil || r.Session != "calm-fox" {
		t.Fatal(r, err)
	}
	if r, err = s.FailWith(p.ID, r.Number, "calm-fox", "The session could not start: boom"); err != nil || r.Status != Unknown {
		t.Fatal(r.Status, err)
	}
	if r.Failure != "The session could not start: boom" || r.Runs[len(r.Runs)-1].State != Unknown {
		t.Fatal(r.Failure, r.Runs[len(r.Runs)-1].State)
	}
	if _, err = s.Continue(p.ID, r.Number, "me", ""); !errors.Is(err, ErrConflict) {
		t.Fatal("retried an uncertain run", err)
	}
}
