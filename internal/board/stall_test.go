package board

import (
	"errors"
	"testing"
	"time"
)

func runningRequest(t *testing.T) (Store, Project, Request) {
	t.Helper()
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "green-leaf")}
	p, err := store.CreateProject(Project{Name: "Stall"})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := store.CreateRequest(p.ID, "me", "Tag threads", "")
	if r, err = store.Reconcile(p.ID, r.Number, "calm-fox", "live"); err != nil || r.Status != Working || r.Runs[len(r.Runs)-1].State != "running" {
		t.Fatal(r.Status, err)
	}
	return store, p, r
}

func TestStalledRunLeavesRunningAndFreesItsSlot(t *testing.T) {
	store, p, r := runningRequest(t)
	if _, err := store.Stall(p.ID, r.Number, "other-run"); !errors.Is(err, ErrConflict) {
		t.Fatal("stalled a different run", err)
	}
	got, err := store.Stall(p.ID, r.Number, "calm-fox")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != NeedsYou || got.Failure != StalledFailure || !got.Stalled() || got.Runs[len(got.Runs)-1].Finished == nil {
		t.Fatalf("not stalled: %+v", got)
	}
	if _, err = store.Stall(p.ID, r.Number, "calm-fox"); !errors.Is(err, ErrConflict) {
		t.Fatal("stalled twice", err)
	}
	running, err := store.Running()
	if err != nil {
		t.Fatal(err)
	}
	if q := running[0]; q.Working != 0 || len(q.Active) != 0 || len(q.Stalled) != 1 || q.Stalled[0].Number != r.Number {
		t.Fatalf("stalled run still holds a slot: %+v", q)
	}
}

func TestLateReplyAfterStallIsKept(t *testing.T) {
	store, p, r := runningRequest(t)
	if _, err := store.Stall(p.ID, r.Number, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	got, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Done after the build", Resolved)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Review || got.Failure != "" || got.Runs[len(got.Runs)-1].State != Resolved {
		t.Fatalf("late reply lost: %+v", got)
	}
}

func TestResumedAgentPutsStalledRunBackToRunning(t *testing.T) {
	store, p, r := runningRequest(t)
	if _, err := store.Stall(p.ID, r.Number, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	got, err := store.ConfirmStarted(p.ID, r.Number, "calm-fox")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Working || got.Failure != "" || got.Runs[len(got.Runs)-1].State != "running" || got.Runs[len(got.Runs)-1].Finished != nil {
		t.Fatalf("not running again: %+v", got)
	}
}

func TestReplyToStalledRequestStartsAFreshRun(t *testing.T) {
	store, p, r := runningRequest(t)
	if _, err := store.Stall(p.ID, r.Number, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	got, err := store.FollowUp(p.ID, r.Number, "me", "Please finish and report", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Working || got.Failure != "" || got.Session != "green-leaf" || !got.Starting() || got.Stalled() {
		t.Fatalf("reply did not start a fresh run: %+v", got)
	}
	// The old run can no longer complete the request.
	if _, err = store.Complete(p.ID, r.Number, "calm-fox", "claude", "late", Resolved); !errors.Is(err, ErrConflict) {
		t.Fatal("old run completed a restarted request", err)
	}
}

// TASK-14: a Cursor agent at work in its live session kept its thread's
// updated time where its last message left it.
func TestTouchKeepsARunningRequestFreshAtMostEveryActivityEvery(t *testing.T) {
	store, p, r := runningRequest(t)
	at := r.Updated.Add(ActivityEvery / 2)
	store.Now = func() time.Time { return at }
	got, err := store.Touch(p.ID, r.Number, "calm-fox")
	if err != nil || !got.Updated.Equal(r.Updated) {
		t.Fatalf("touched within ActivityEvery: %v %v", got.Updated, err)
	}
	at = r.Updated.Add(ActivityEvery)
	if got, err = store.Touch(p.ID, r.Number, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Request(p.ID, r.Number); !got.Updated.Equal(at) || got.Status != Working || got.Failure != "" ||
		len(got.Runs) != len(r.Runs) || got.Runs[len(got.Runs)-1].State != "running" || got.Runs[len(got.Runs)-1].Finished != nil {
		t.Fatalf("not touched, or more than Updated changed: %+v", got)
	}
	if _, err = store.Touch(p.ID, r.Number, "other-run"); !errors.Is(err, ErrConflict) {
		t.Fatal("touched for a different run", err)
	}
	if _, err = store.Stall(p.ID, r.Number, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	at = at.Add(time.Hour)
	if _, err = store.Touch(p.ID, r.Number, "calm-fox"); !errors.Is(err, ErrConflict) {
		t.Fatal("touched a run that is not running", err)
	}
}
