package board

import (
	"strings"
	"testing"
)

// FEN-312: a thread's run ending posts one system line to its project's
// channel, which is pending for the owner agent like a person's message.
func TestMainEventsFromFinishedRuns(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("quiet-elk", "calm-fox", "bold-owl")
	p, _ := s.CreateProject(Project{Name: "Fennec"})
	old, _ := s.CreateRequest(p.ID, "jordan", "Old work", "done long ago")
	s.Complete(p.ID, old.Number, "quiet-elk", "claude", "old", Resolved)
	a, _ := s.CreateRequest(p.ID, "jordan", "Remove the toast", "body")
	b, _ := s.CreateRequest(p.ID, "jordan", "Ask something", "body")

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
	if a.Trace.MessageID == "" || e.Trace != a.Trace || pending[1].Trace != b.Trace {
		t.Fatalf("thread event traces lost: request=%+v events=%+v", a.Trace, pending)
	}
	if !e.System || e.Author != MainEventAuthor || e.Body != "FEN-2 → review · Remove the toast" || e.Event == nil ||
		e.Event.Status != Review || !strings.Contains(e.Event.Summary, "abc123") {
		t.Fatalf("event = %+v %+v", e, e.Event)
	}
	if pending[1].Body != "FEN-3 → needs you · Ask something" {
		t.Fatal(pending[1].Body)
	}

	// The person's own Mark done or Reopen is not a run ending.
	s.Change(p.ID, a.Number, Resolved)
	if n, _ := s.NoteMainEvents(p.ID); n != 0 {
		t.Fatalf("person's mark done noted: %d", n)
	}
	// The same run answering again is a new end.
	s.Complete(p.ID, b.Number, "bold-owl", "claude", "Blue it is, done.", Resolved)
	if n, _ := s.NoteMainEvents(p.ID); n != 1 {
		t.Fatalf("second reply of a run: %d", n)
	}
	// A person's message alongside events still counts as the person's.
	s.PostMain(p.ID, "jordan", "thanks", false)
	c, _ = s.Main(p.ID)
	if !HasPersonMessage(c.MainPending()) {
		t.Fatal("person's message lost among events")
	}
}

// FEN-312 (second part): an agent waiting on a question in its session is
// an event carrying the question; one that stalls is too.
func TestMainEventsForAskingAndStalled(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("calm-fox", "bold-owl")
	p, _ := s.CreateProject(Project{Name: "Fennec"})
	a, _ := s.CreateRequest(p.ID, "jordan", "Warm pool", "body")
	b, _ := s.CreateRequest(p.ID, "jordan", "Quiet one", "body")
	for _, x := range []struct {
		n       int
		session string
	}{{a.Number, "calm-fox"}, {b.Number, "bold-owl"}} {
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

// FEN-548: routine-opened threads post quiet events (waking the owner agent,
// hidden from people), historical routine events are filtered by VisibleMain,
// and consecutive same-thread same-status events collapse to the latest one.
func TestMainEventsRoutineHiddenAndConsecutiveDedup(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("run-1", "run-2", "run-3", "run-4")
	p, _ := s.CreateProject(Project{Name: "Fennec"})
	human, _ := s.CreateRequest(p.ID, "jordan", "Fix login", "body")
	routine, _ := s.CreateRequest(p.ID, "jordan", "Fix main CI", "body")
	if err := s.SetRequestTrigger(p.ID, routine.Number, "ci-main-standing-fix"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NoteMainEvents(p.ID); err != nil {
		t.Fatal(err)
	}

	// Human thread fails twice in a row (unconfirmed -> retry -> unconfirmed).
	if _, err := s.FailInput(p.ID, human.Number, "run-1"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.NoteMainEvents(p.ID); err != nil || n != 1 {
		t.Fatalf("first unknown note = %d, %v", n, err)
	}
	if _, err := s.Retry(p.ID, human.Number); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FailInput(p.ID, human.Number, "run-3"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.NoteMainEvents(p.ID); err != nil || n != 1 {
		t.Fatalf("second unknown note = %d, %v", n, err)
	}

	// Routine thread completes: event is written as quiet with Trigger set.
	if _, err := s.Complete(p.ID, routine.Number, "run-2", "claude", "CI green", Resolved); err != nil {
		t.Fatal(err)
	}
	if n, err := s.NoteMainEvents(p.ID); err != nil || n != 1 {
		t.Fatalf("routine note = %d, %v", n, err)
	}

	raw, err := s.Main(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Owner agent still receives all three events in MainPending.
	if pending := raw.MainPending(); len(pending) != 3 {
		t.Fatalf("pending = %d, want 3: %+v", len(pending), pending)
	}
	if !raw.Messages[2].Quiet || raw.Messages[2].Event == nil || raw.Messages[2].Event.Trigger != "ci-main-standing-fix" {
		t.Fatalf("routine message = %+v", raw.Messages[2])
	}

	// Visible collapses the two consecutive unknown events for the human thread
	// to the latest one (ID 2) and hides the routine thread event (ID 3).
	vis := s.VisibleMain(p.ID, raw)
	if len(vis.Messages) != 1 || vis.Messages[0].ID != raw.Messages[1].ID || vis.Messages[0].Event.Number != human.Number {
		t.Fatalf("visible = %+v", vis.Messages)
	}

	// Historical routine events (Quiet=false, Trigger="") are also hidden by
	// VisibleMain, and repeated events for one thread within a contiguous run
	// of thread-event rows collapse to its newest position (even across
	// interleaved threads or differing stored statuses).
	other, _ := s.CreateRequest(p.ID, "jordan", "VNC frame", "body")
	third, _ := s.CreateRequest(p.ID, "jordan", "Browser profile", "body")
	legacy := MainChannel{
		Messages: []MainMessage{
			{ID: 10, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: "FEN-1", Number: human.Number, Status: Unknown, Title: human.Title}},
			{ID: 11, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: "FEN-2", Number: routine.Number, Status: Unknown, Title: routine.Title}},
			{ID: 12, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: "FEN-1", Number: human.Number, Status: Unknown, Title: human.Title}},
			{ID: 13, Author: "jordan", Body: "hello"},
			{ID: 14, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: "FEN-1", Number: human.Number, Status: Failed, Title: human.Title}},
			{ID: 15, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: "FEN-4", Number: third.Number, Status: Failed, Title: third.Title}},
			{ID: 16, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: "FEN-3", Number: other.Number, Status: Review, Title: other.Title}},
			{ID: 17, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: "FEN-4", Number: third.Number, Status: Working, Title: third.Title}},
			{ID: 18, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: "FEN-1", Number: human.Number, Status: Working, Title: human.Title}},
		},
	}
	got := s.VisibleMain(p.ID, legacy)
	wantIDs := []int{12, 13, 16, 17, 18}
	if len(got.Messages) != len(wantIDs) {
		t.Fatalf("legacy visible len = %d, want %d: %+v", len(got.Messages), len(wantIDs), got.Messages)
	}
	for i, want := range wantIDs {
		if got.Messages[i].ID != want {
			t.Fatalf("legacy visible[%d].ID = %d, want %d", i, got.Messages[i].ID, want)
		}
	}
}
