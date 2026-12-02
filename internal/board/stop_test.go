package board

import (
	"errors"
	"testing"
)

func TestStopStatuses(t *testing.T) {
	s := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox")}
	p, _ := s.CreateProject(Project{Name: "Stop"})
	r, _ := s.CreateRequest(p.ID, "me", "Job", "Do it.")
	if _, err := s.Stop(p.ID, r.Number, "me", "later"); !errors.Is(err, ErrInvalid) {
		t.Fatal("unknown then accepted", err)
	}
	// Starting counts as running: stopping it records the session.
	got, err := s.Stop(p.ID, r.Number, "me", StopDone)
	if err != nil || got.Status != Resolved || !got.Reclaim || got.Stop == nil || got.Stop.Session != "calm-fox" || got.Stop.Then != StopDone {
		t.Fatalf("%+v %v", got, err)
	}
	if again, err := s.Stop(p.ID, r.Number, "me", StopDone); err != nil || again.Status != Resolved {
		t.Fatal("done twice", err)
	}
	if _, err := s.Stop(p.ID, r.Number, "me", StopOnly); !errors.Is(err, ErrConflict) {
		t.Fatal("stopped a done thread", err)
	}
	// A stale Stopped (another session) changes nothing.
	if got, _ := s.Stopped(p.ID, r.Number, "other"); got.Stop == nil {
		t.Fatal("stale Stopped cleared the stop")
	}
	if got, _ := s.Stopped(p.ID, r.Number, "calm-fox"); got.Stop != nil || got.Status != Resolved {
		t.Fatalf("%+v", got)
	}
	// A thread awaiting review is not running: done just closes it.
	r2, _ := s.CreateRequest(p.ID, "me", "Two", "Do it.")
	s.Complete(p.ID, r2.Number, r2.Session, r2.Agent, "Finished", Resolved)
	if _, err := s.Stop(p.ID, r2.Number, "me", StopOnly); !errors.Is(err, ErrConflict) {
		t.Fatal("stopped a thread awaiting review", err)
	}
	if got, err := s.Stop(p.ID, r2.Number, "me", StopDone); err != nil || got.Status != Resolved || got.Stop != nil {
		t.Fatalf("%+v %v", got, err)
	}
	// A new run drops a stop that was not carried out yet.
	r3, _ := s.CreateRequest(p.ID, "me", "Three", "Do it.")
	s.Stop(p.ID, r3.Number, "me", StopOnly)
	if got, _ := s.FollowUp(p.ID, r3.Number, "me", "Again.", nil); got.Stop != nil || got.Status != Working {
		t.Fatalf("%+v", got)
	}
}
