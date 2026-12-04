package board

import (
	"errors"
	"testing"
)

func TestRequestsStartAtOnceWithNoLimit(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("calm-fox", "blue-bird", "green-leaf", "quiet-elk")
	p, _ := s.CreateProject(Project{Name: "Delivery", Workers: []Worker{{Agent: "codex", On: true}}})
	for _, title := range []string{"First", "Second", "Third"} {
		if _, err := s.CreateRequest(p.ID, "me", title, ""); err != nil {
			t.Fatal(err)
		}
	}
	// No concurrency limit (FEN-306) and no waiting status (FEN-332): every request
	// is running as soon as it is filed.
	q, _ := s.Running()
	if q[0].Working != 3 || len(q[0].Active) != 3 {
		t.Fatal(q)
	}
	if r, _ := s.Request(p.ID, 3); r.Session != "green-leaf" || r.Agent != "codex" || !r.Starting() {
		t.Fatal(r)
	}
	if _, err := s.Complete(p.ID, 3, "green-leaf", "codex", "Please check", NeedsYou); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Complete(p.ID, 1, "green-leaf", "codex", "Late result", Resolved); !errors.Is(err, ErrConflict) {
		t.Fatal("stale session accepted", err)
	}
	if _, err := s.Fail(p.ID, 1, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	q, _ = s.Running()
	if q[0].Working != 2 {
		t.Fatal(q)
	}
	if _, err := s.Continue(p.ID, 1, "me", ""); !errors.Is(err, ErrConflict) {
		t.Fatal("retried uncertain run", err)
	}
	if _, err := s.Reconcile(p.ID, 1, "calm-fox", "finished"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Continue(p.ID, 1, "me", "")
	if err != nil || r.Status != Working || r.Session != "quiet-elk" || len(r.Runs) != 2 || !r.Starting() {
		t.Fatal(r, err)
	}
	q, _ = s.Running()
	if q[0].Working != 2 {
		t.Fatal(q)
	}
}

func TestAgentResultAwaitsUserReview(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("calm-fox", "green-leaf")
	p, _ := s.CreateProject(Project{Name: "Review", Workers: []Worker{{Agent: "codex", On: true}}})
	if _, err := s.CreateRequest(p.ID, "me", "Fix it", ""); err != nil {
		t.Fatal(err)
	}
	r, err := s.CompleteWithKey(p.ID, 1, "calm-fox", "codex", "Fixed", Resolved, "reply-1")
	if err != nil || r.Status != Review || r.Runs[0].State != Resolved {
		t.Fatal("agent result skipped review", r.Status, err)
	}
	// A retried command (same idempotency key) changes nothing (FEN-937).
	n := len(r.Messages)
	if r, err = s.CompleteWithKey(p.ID, 1, "calm-fox", "codex", "Fixed", Resolved, "reply-1"); err != nil || r.Status != Review || len(r.Messages) != n {
		t.Fatal("duplicate completion", r.Status, len(r.Messages), err)
	}
	if r, err = s.FollowUp(p.ID, 1, "me", "Not quite", nil); err != nil || r.Status != Working || r.Session != "green-leaf" || !r.Starting() {
		t.Fatal("reply did not send it back", r.Status, err)
	}
	if _, err := s.Complete(p.ID, 1, "green-leaf", "codex", "Fixed again", Resolved); err != nil {
		t.Fatal(err)
	}
	if r, err = s.Change(p.ID, 1, Resolved); err != nil || r.Status != Resolved {
		t.Fatal("mark done from review", r.Status, err)
	}
}
