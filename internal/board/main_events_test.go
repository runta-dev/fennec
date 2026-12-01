package board

import (
	"strings"
	"testing"
)

// FEN-312: a thread's run ending posts one system line to its project's
// channel, which is pending for the owner agent like a person's message.
func TestMainEventsFromFinishedRuns(t *testing.T) {
	s := testStore(t)
	p, _ := s.CreateProject(Project{Name: "Fennec"})
	old, _ := s.CreateRequest(p.ID, "shiqi", "Old work", "", "done long ago")
	s.Claim(p.ID, old.Number, "quiet-elk", "claude")
	s.Complete(p.ID, old.Number, "quiet-elk", "claude", "old", Resolved)
	a, _ := s.CreateRequest(p.ID, "shiqi", "Remove the toast", "", "body")
	b, _ := s.CreateRequest(p.ID, "shiqi", "Ask something", "", "body")
	s.Claim(p.ID, a.Number, "calm-fox", "claude")
	s.Claim(p.ID, b.Number, "bold-owl", "claude")

	// The first look only records where things are: no flood of old news.
	if n, err := s.NoteMainEvents(p.ID); err != nil || n != 0 {
		t.Fatalf("first note = %d, %v", n, err)
	}
	if _, err := s.Complete(p.ID, a.Number, "calm-fox", "claude", "Removed it in abc123; installed 0.5.30-dev.", Resolved); err != nil {
		t.Fatal(err)
	}
	s.Complete(p.ID, b.Number, "bold-owl", "claude", "Which colour?", NeedsYou)
	if n, err := s.NoteMainEvents(p.ID); err != nil || n != 2 {
		t.Fatalf("note = %d, %v", n, err)
	}
	if n, _ := s.NoteMainEvents(p.ID); n != 0 {
		t.Fatalf("noted twice: %d", n)
	}
	c, _ := s.Main(p.ID)
	pending := c.MainPending()
	if len(pending) != 2 || HasPersonMessage(pending) {
		t.Fatalf("pending = %+v", pending)
	}
	e := pending[0]
	if !e.System || e.Author != MainEventAuthor || e.Body != "FEN-2 → review · Remove the toast" || e.Event == nil ||
		e.Event.Status != Review || !strings.Contains(e.Event.Summary, "abc123") {
		t.Fatalf("event = %+v %+v", e, e.Event)
	}
	if pending[1].Body != "FEN-3 → needs you · Ask something" {
		t.Fatal(pending[1].Body)
	}

	// The person's own Mark done or Reopen is not a run ending.
	s.Change(p.ID, a.Number, nil, Resolved)
	if n, _ := s.NoteMainEvents(p.ID); n != 0 {
		t.Fatalf("person's mark done noted: %d", n)
	}
	// The same run answering again is a new end.
	s.Complete(p.ID, b.Number, "bold-owl", "claude", "Blue it is, done.", Resolved)
	if n, _ := s.NoteMainEvents(p.ID); n != 1 {
		t.Fatalf("second reply of a run: %d", n)
	}
	// A person's message alongside events still counts as the person's.
	s.PostMain(p.ID, "shiqi", "thanks", false)
	c, _ = s.Main(p.ID)
	if !HasPersonMessage(c.MainPending()) {
		t.Fatal("person's message lost among events")
	}
}

// FEN-312 (second part): an agent waiting on a question in its session is
// an event carrying the question; one that stalls is too.
func TestMainEventsForAskingAndStalled(t *testing.T) {
	s := testStore(t)
	p, _ := s.CreateProject(Project{Name: "Fennec"})
	a, _ := s.CreateRequest(p.ID, "shiqi", "Warm pool", "", "body")
	b, _ := s.CreateRequest(p.ID, "shiqi", "Quiet one", "", "body")
	for _, x := range []struct {
		n       int
		session string
	}{{a.Number, "calm-fox"}, {b.Number, "bold-owl"}} {
		s.Claim(p.ID, x.n, x.session, "claude")
		if _, err := s.Reconcile(p.ID, x.n, x.session, "live"); err != nil {
			t.Fatal(err)
		}
	}
	s.NoteMainEvents(p.ID)
	if _, err := s.Ask(p.ID, a.Number, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	// The question is read out of the session a moment later: wait for it.
	if n, _ := s.NoteMainEvents(p.ID); n != 0 {
		t.Fatalf("asking event before its question: %d", n)
	}
	q := Question{ID: "toolu_1", App: "claude-code", Kind: "question", Items: []QuestionItem{{Question: "Pool size?", Options: []QuestionOption{{Label: "1"}, {Label: "2", Description: "recommended"}}}}}
	if _, err := s.SetQuestion(p.ID, a.Number, "calm-fox", q); err != nil {
		t.Fatal(err)
	}
	s.Stall(p.ID, b.Number, "bold-owl")
	if n, _ := s.NoteMainEvents(p.ID); n != 2 {
		t.Fatalf("events = %d", n)
	}
	c, _ := s.Main(p.ID)
	var asking, stalled *MainEvent
	for _, m := range c.Messages {
		switch m.Event.Number {
		case a.Number:
			asking = m.Event
		case b.Number:
			stalled = m.Event
		}
	}
	if asking == nil || asking.State != "asking" || asking.Question == nil || asking.Question.Items[0].Question != "Pool size?" {
		t.Fatalf("asking = %+v", asking)
	}
	if stalled == nil || stalled.State != "stalled" || stalled.Status != NeedsYou {
		t.Fatalf("stalled = %+v", stalled)
	}
	if n, _ := s.NoteMainEvents(p.ID); n != 0 {
		t.Fatalf("noted twice: %d", n)
	}
}
