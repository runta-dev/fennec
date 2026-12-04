package owner

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"fennec/internal/board"
)

// enterReview finishes n threads into review and notes their events.
func enterReview(t *testing.T, s board.Store, p board.Project, n int) []board.MainMessage {
	t.Helper()
	s.NoteMainEvents(p.ID)
	names := []string{"calm-fox", "bold-owl", "wise-elk", "shy-cat", "red-ant", "big-yak", "old-emu"}
	start := 0
	if l, err := s.Requests(p.ID); err == nil {
		start = len(l)
	}
	for i := 0; i < n; i++ {
		finish(t, s, p, "Thread "+string(rune('A'+start+i)), names[start+i], "Did it; installed 0.3.1-dev.", board.Resolved)
	}
	if _, err := s.NoteMainEvents(p.ID); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Main(p.ID)
	var out []board.MainMessage
	for _, m := range c.MainPending() {
		if board.IsReviewEvent(m) {
			out = append(out, m)
		}
	}
	return out
}

func TestReviewListOnlyAtTheCap(t *testing.T) {
	if ReviewCap != 3 {
		t.Fatalf("the review list starts at %d threads in review; the user asked for 3", ReviewCap)
	}
	s, p := setup(t)
	r := Runner{Store: s}
	events := enterReview(t, s, p, ReviewCap-1)
	text := r.firstPromptIn(p.ID, mustMain(t, s, p), events)
	if strings.Contains(text, "List every thread in review") {
		t.Fatalf("a list below the cap:\n%s", text)
	}
	if !strings.Contains(text, "What the threads that went to review were asked") {
		t.Fatalf("no background for the review message:\n%s", text)
	}
	s.TakeMain(p.ID)
	more := enterReview(t, s, p, 1)
	text = r.firstPromptIn(p.ID, mustMain(t, s, p), more)
	if !strings.Contains(text, "List every thread in review") || strings.Count(text, " · in review for ") != ReviewCap {
		t.Fatalf("no list at the cap:\n%s", text)
	}
	for _, bad := range []string{"cap is", "上限"} {
		if strings.Contains(text, bad) {
			t.Fatalf("the prompt names the cap (%q):\n%s", bad, text)
		}
	}
	f, _ := s.Ingestions(p.ID)
	if len(f.Events) != 1 || f.Events[0].Kind != board.IngestionReview {
		t.Fatalf("feed %+v", f.Events)
	}
	// No list when nothing entered review in this run (e.g. a person's message).
	s.TakeMain(p.ID)
	s.PostMain(p.ID, "jordanlee", "hi", false)
	c := mustMain(t, s, p)
	if text := r.firstPromptIn(p.ID, c, c.MainPending()); strings.Contains(text, "List every thread") {
		t.Fatal("listed without a review event")
	}
}

func mustMain(t *testing.T, s board.Store, p board.Project) board.MainChannel {
	t.Helper()
	c, err := s.Main(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestActionOnAFindingIsRecorded(t *testing.T) {
	s, p := setup(t)
	ref := finish(t, s, p, "Stuck one", "calm-fox", "working on it", board.Resolved)
	n, _ := refNumber(ref, p.Key)
	tools := Tools{Store: s, Project: p.ID, Author: "jordanlee", Findings: map[int]board.OwnerWake{n: {Ref: ref, Kind: "stuck", Finding: "stuck 25 min", Minutes: 25}}}
	raw, _ := json.Marshal(map[string]any{"action": "follow_up", "ref": ref, "text": "Where are you? Carry on or report."})
	if _, err := tools.Call("thread", raw); err != nil {
		t.Fatal(err)
	}
	f, _ := s.Ingestions(p.ID)
	if len(f.Events) != 1 || !strings.Contains(f.Events[0].Text, ref+" stuck 25 min → follow-up sent") || f.Events[0].Verb != "follow_up" || f.Events[0].Minutes != 25 {
		t.Fatalf("feed %+v", f.Events)
	}
}

func TestQuietWakesAreHiddenButPrompted(t *testing.T) {
	s, p := setup(t)
	if _, err := s.WakeOwner(p.ID, board.OwnerWake{Ingestion: "board-patrol", Kind: "stuck", Ref: p.Key + "-1", Number: 1, Finding: "stuck 12 min"}, "## Board patrol: stuck"); err != nil {
		t.Fatal(err)
	}
	c := mustMain(t, s, p)
	if len(c.Visible().Messages) != 0 || len(c.MainPending()) != 1 {
		t.Fatalf("visible %d pending %d", len(c.Visible().Messages), len(c.MainPending()))
	}
	text := Runner{Store: s}.firstPromptIn(p.ID, c, c.MainPending())
	if !strings.Contains(text, "Ingestion findings") || strings.Contains(text, "Threads that just finished") {
		t.Fatalf("prompt:\n%s", text)
	}
	if f := findingsOf(c.MainPending()); f[1].Finding != "stuck 12 min" {
		t.Fatalf("findings %v", f)
	}
}

// FEN-410: a reply from a run that only a watcher's findings woke carries
// that watcher, so the channel can tag it; once the person (or a thread
// event) is part of the run, its replies carry none.
func TestWatcherWokenReplyIsTagged(t *testing.T) {
	quiet := func(name string) board.MainMessage {
		return board.MainMessage{System: true, Quiet: true, Wake: &board.OwnerWake{Ingestion: name, Kind: "stuck"}}
	}
	names, ok := watchersOf(nil, []board.MainMessage{quiet("board-patrol"), quiet("board-patrol"), quiet("inbox")})
	if !ok || !slices.Equal(names, []string{"board-patrol", "inbox"}) {
		t.Fatalf("watchers %v %v", names, ok)
	}
	if _, ok := watchersOf(names, []board.MainMessage{quiet("x"), {Author: "jordanlee", Body: "hi"}}); ok {
		t.Fatal("a run the person joined is not a watcher's")
	}
	if _, ok := watchersOf(nil, []board.MainMessage{{System: true, Event: &board.MainEvent{}}}); ok {
		t.Fatal("a thread event is not a watcher")
	}

	s, p := setup(t)
	watchers := []string{"board-patrol"}
	tools := Tools{Store: s, Project: p.ID, Author: "jordanlee", Watchers: &watchers}
	m, _ := post(t, tools, map[string]any{"text": "Noticed FEN-1 was stuck and nudged it."})
	if !slices.Equal(m.Watchers, []string{"board-patrol"}) {
		t.Fatalf("watchers %v", m.Watchers)
	}
	watchers = nil // the person wrote in the same run
	m, _ = post(t, tools, map[string]any{"text": "Sure."})
	if len(m.Watchers) != 0 {
		t.Fatalf("watchers %v", m.Watchers)
	}
	m, _ = post(t, Tools{Store: s, Project: p.ID, Author: "jordanlee"}, map[string]any{"text": "plain"})
	if len(m.Watchers) != 0 {
		t.Fatalf("watchers %v", m.Watchers)
	}
}

// FEN-642: comparing fresh vs reused prompt in direct.go calls both
// firstPromptIn and nextPrompt; only one review_list event may be recorded.
func TestReviewListNotDuplicatedOnSessionReuse(t *testing.T) {
	s, p := setup(t)
	r := Runner{Store: s}
	events := enterReview(t, s, p, ReviewCap)
	c := mustMain(t, s, p)
	_ = r.firstPromptIn(p.ID, c, events)
	_ = r.nextPrompt(p.ID, &ownerSession{seen: 0}, c, events, "")
	f, err := s.Ingestions(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	reviews := 0
	for _, e := range f.Events {
		if e.Kind == board.IngestionReview {
			reviews++
		}
	}
	if reviews != 1 {
		t.Fatalf("expected 1 review_list event, got %d: %+v", reviews, f.Events)
	}
}

// FEN-642: Work progress (agenda) wakes record thread create, follow-up, and
// close actions in the agenda routine's feed without duplicating trigger closes.
func TestAgendaWakeRecordsCreateFollowUpAndClose(t *testing.T) {
	s, p := setup(t)
	wakes := []board.OwnerWake{{Ingestion: board.AgendaName, Kind: "agenda"}}
	watchers := []string{board.AgendaName}
	tools := Tools{Store: s, Project: p.ID, Author: "jordanlee", Watchers: &watchers, Wakes: &wakes}

	// 1. Create a thread during an agenda wake.
	if _, err := tools.thread("create", "Fix routine results", "Do the fix", "", "", "", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	// 2. Follow up on that thread.
	ref := p.Key + "-1"
	if _, err := tools.thread("follow_up", "", "", "", ref, "", "Add tests too", nil, nil); err != nil {
		t.Fatal(err)
	}
	// 3. Close that agenda-triggered thread (must record once, not twice).
	if _, err := tools.thread("status", "", "", "", ref, "done", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	// 4. Close a person-opened thread during an agenda wake (must also record).
	r2, err := s.CreateRequest(p.ID, "jordanlee", "User task", "Body")
	if err != nil {
		t.Fatal(err)
	}
	ref2 := fmt.Sprintf("%s-%d", p.Key, r2.Number)
	if _, err := tools.thread("status", "", "", "", ref2, "done", "", nil, nil); err != nil {
		t.Fatal(err)
	}

	f, err := s.Ingestions(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range f.Events {
		if e.Ingestion == board.AgendaName {
			got = append(got, fmt.Sprintf("%s:%s:%s", e.Ref, e.Verb, e.Detail))
		}
	}
	want := []string{
		ref + ":create:Fix routine results",
		ref + ":follow_up:Add tests too",
		ref + ":done:Fix routine results",
		ref2 + ":done:User task",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("agenda events = %#v, want %#v", got, want)
	}
}
