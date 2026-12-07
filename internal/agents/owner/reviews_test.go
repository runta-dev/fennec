package owner

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"fennec/internal/board"
)

// reviewEvents finishes threads (each goes to review), notes their events
// and returns them as the channel shows them.
func reviewEvents(t *testing.T, s board.Store, p board.Project, titles ...string) []board.MainMessage {
	t.Helper()
	s.NoteMainEvents(p.ID) // the first look only baselines
	for i, title := range titles {
		finish(t, s, p, title, []string{"calm-fox", "bold-owl", "wise-elk"}[i], "Done in abc123.", board.Resolved)
	}
	if _, err := s.NoteMainEvents(p.ID); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Main(p.ID)
	var out []board.MainMessage
	for _, m := range c.Messages {
		if board.IsReviewEvent(m) {
			out = append(out, m)
		}
	}
	if len(out) != len(titles) {
		t.Fatalf("%d review events for %d threads: %+v", len(out), len(titles), c.Messages)
	}
	return out
}

func post(t *testing.T, tools Tools, args map[string]any) (board.MainMessage, string) {
	t.Helper()
	raw, _ := json.Marshal(args)
	out, err := tools.Call("post", raw)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := tools.Store.Main(tools.Project)
	return c.Messages[len(c.Messages)-1], out
}

// FEN-338: the reply a review event started carries that thread for Mark
// done; a reply that only mentions threads carries none.
func TestReplyToReviewEventCarriesTheThread(t *testing.T) {
	s, p := setup(t)
	events := reviewEvents(t, s, p, "Fix the loading dots")
	n := events[0].Event.Number
	reviews := &Reviews{}
	reviews.Add(events)
	tools := Tools{Store: s, Project: p.ID, Reviews: reviews}
	m, _ := post(t, tools, map[string]any{"text": fmt.Sprintf("**%s-%d → in review**", p.Key, n)})
	if !slices.Equal(m.Reviews, []int{n}) || !slices.Equal(m.ReplyTo, []int{events[0].ID}) {
		t.Fatalf("reviews %v reply_to %v", m.Reviews, m.ReplyTo)
	}
	// A second reply of the same run mentions it again: no second button.
	m, _ = post(t, tools, map[string]any{"text": fmt.Sprintf("%s-%d may also explain the delay.", p.Key, n)})
	if len(m.Reviews) != 0 {
		t.Fatalf("a passing mention carries %v", m.Reviews)
	}
}

// FEN-338: the screenshot's case. A run for the person's message mentions
// a thread that is in review: no Mark done, whatever the text says.
func TestPassingMentionCarriesNoReview(t *testing.T) {
	s, p := setup(t)
	events := reviewEvents(t, s, p, "Send latency")
	n := events[0].Event.Number
	person, _ := s.PostMain(p.ID, "jordanlee", "the loading dots are gone", false)
	reviews := &Reviews{}
	reviews.Add([]board.MainMessage{person})
	tools := Tools{Store: s, Project: p.ID, Reviews: reviews}
	m, _ := post(t, tools, map[string]any{"text": fmt.Sprintf("I opened FEN-99; %s-%d may be the cause.", p.Key, n)})
	if len(m.Reviews) != 0 {
		t.Fatalf("passing mention carries %v", m.Reviews)
	}
	// Naming it explicitly doesn't help either: its event wasn't given.
	m, out := post(t, tools, map[string]any{"text": "again", "review": []string{fmt.Sprintf("%s-%d", p.Key, n)}})
	if len(m.Reviews) != 0 || !strings.Contains(out, "No Mark done") {
		t.Fatalf("reviews %v, tool said %q", m.Reviews, out)
	}
}

// FEN-338: a reply covering several threads carries only those it reports
// in review; a run that also has the person's message needs them named.
func TestReplyNamingSomeOfSeveralThreads(t *testing.T) {
	s, p := setup(t)
	events := reviewEvents(t, s, p, "One", "Two")
	a, b := events[0].Event.Number, events[1].Event.Number
	other, _ := s.CreateRequest(p.ID, "jordanlee", "Three", "body") // working, not in review
	person, _ := s.PostMain(p.ID, "jordanlee", "and file a thread for X", false)
	reviews := &Reviews{}
	reviews.Add(append(events, person))
	tools := Tools{Store: s, Project: p.ID, Reviews: reviews}
	ref := func(n int) string { return fmt.Sprintf("%s-%d", p.Key, n) }
	text := fmt.Sprintf("Filed %s. %s and %s are mentioned; %s is ready.", ref(other.Number), ref(a), ref(other.Number), ref(b))
	m, _ := post(t, tools, map[string]any{"text": "Filed it."})
	if len(m.Reviews) != 0 {
		t.Fatalf("the person's run gave %v without naming any", m.Reviews)
	}
	m, out := post(t, tools, map[string]any{"text": text, "review": []string{ref(b), ref(other.Number)}})
	if !slices.Equal(m.Reviews, []int{b}) || !slices.Equal(m.ReplyTo, []int{events[1].ID}) {
		t.Fatalf("reviews %v reply_to %v", m.Reviews, m.ReplyTo)
	}
	if !strings.Contains(out, ref(other.Number)) {
		t.Fatalf("tool didn't say %s was refused: %q", ref(other.Number), out)
	}
	// Events only, no review given: adding a new review item posts a fresh
	// checklist at the bottom covering both threads and collapses the previous one (FEN-1139).
	reviews = &Reviews{}
	reviews.Add(events)
	m, _ = post(t, Tools{Store: s, Project: p.ID, Reviews: reviews}, map[string]any{"text": "both done"})
	if len(m.Reviews) != 2 || !slices.Contains(m.Reviews, a) || !slices.Contains(m.Reviews, b) {
		t.Fatalf("event-only reply carries %v", m.Reviews)
	}
	// review: [] means none.
	reviews = &Reviews{}
	reviews.Add(events)
	m, _ = post(t, Tools{Store: s, Project: p.ID, Reviews: reviews}, map[string]any{"text": "fyi", "review": []string{}})
	if len(m.Reviews) != 0 {
		t.Fatalf("review [] carries %v", m.Reviews)
	}
}

// FEN-338: a review list gets one Mark done per item, anchored right after
// that item's text; a thread not in review keeps its text but no button.
func TestReviewListAnchorsEachItem(t *testing.T) {
	s, p := setup(t)
	events := reviewEvents(t, s, p, "One", "Two")
	a, b := events[0].Event.Number, events[1].Event.Number
	filed, _ := s.CreateRequest(p.ID, "jordanlee", "Three", "body")
	ref := func(n int) string { return fmt.Sprintf("%s-%d", p.Key, n) }
	// A patrol run (FEN-334) was given no events: items still count.
	tools := Tools{Store: s, Project: p.ID, Reviews: &Reviews{}}
	m, out := post(t, tools, map[string]any{
		"text": "Awaiting your review:",
		"items": []map[string]any{
			{"ref": ref(a), "text": "**" + ref(a) + "** · One\nDone in abc123."},
			{"ref": ref(filed.Number), "text": "**" + ref(filed.Number) + "** · Three"},
			{"ref": ref(b), "text": "**" + ref(b) + "** · Two"},
		},
		"after": "Reply here if one is wrong.",
	})
	if !slices.Equal(m.Reviews, []int{a, b}) || len(m.ReviewItems) != 2 {
		t.Fatalf("reviews %v items %+v", m.Reviews, m.ReviewItems)
	}
	if !strings.Contains(out, ref(filed.Number)) {
		t.Fatalf("tool said %q", out)
	}
	for _, it := range m.ReviewItems {
		if !strings.HasSuffix(m.Body[:it.End], fmt.Sprintf("**%s** · %s", ref(it.Number), map[int]string{a: "One\nDone in abc123.", b: "Two"}[it.Number])) {
			t.Fatalf("item %d ends at %d: %q", it.Number, it.End, m.Body[:it.End])
		}
	}
	if !strings.HasPrefix(m.Body, "Awaiting your review:\n\n") || !strings.HasSuffix(m.Body, "\n\nReply here if one is wrong.") {
		t.Fatalf("body %q", m.Body)
	}
	// The channel keeps them (clients read channel.json).
	c, _ := s.Main(p.ID)
	if got := c.Messages[len(c.Messages)-1].ReviewItems; len(got) != 2 {
		t.Fatalf("stored %+v", got)
	}
}

// FEN-412: the user's report (#348). A review list names a thread the
// person already marked done from an earlier message: its item keeps its
// anchor (shown as "✓ Done"), and the tool says so instead of leaving the
// agent to think the button is missing. A thread working again still gets
// nothing.
func TestReviewListKeepsAnAlreadyDoneThread(t *testing.T) {
	s, p := setup(t)
	events := reviewEvents(t, s, p, "Scroll button", "Input corners", "Image radius")
	a, done, b := events[0].Event.Number, events[1].Event.Number, events[2].Event.Number
	if _, err := s.Change(p.ID, done, board.Resolved); err != nil {
		t.Fatal(err)
	}
	working, _ := s.CreateRequest(p.ID, "jordanlee", "Working again", "body")
	ref := func(n int) string { return fmt.Sprintf("%s-%d", p.Key, n) }
	item := func(n int) map[string]any { return map[string]any{"ref": ref(n), "text": "**" + ref(n) + "** · item"} }
	tools := Tools{Store: s, Project: p.ID, Reviews: &Reviews{}}
	m, out := post(t, tools, map[string]any{
		"text":  "Ready for review:",
		"items": []map[string]any{item(a), item(done), item(working.Number), item(b)},
	})
	if !slices.Equal(m.Reviews, []int{a, done, b}) {
		t.Fatalf("reviews %v", m.Reviews)
	}
	var anchored []int
	for _, it := range m.ReviewItems {
		anchored = append(anchored, it.Number)
		if !strings.HasSuffix(m.Body[:it.End], "**"+ref(it.Number)+"** · item") {
			t.Fatalf("item %d ends at %d: %q", it.Number, it.End, m.Body[:it.End])
		}
	}
	if !slices.Equal(anchored, []int{a, done, b}) {
		t.Fatalf("anchored %v", anchored)
	}
	if !strings.Contains(out, ref(done)+" already done") || strings.Contains(out, "No Mark done for "+ref(done)) {
		t.Fatalf("tool said %q", out)
	}
	if !strings.Contains(out, "No Mark done for "+ref(working.Number)) {
		t.Fatalf("tool didn't refuse the working thread: %q", out)
	}
}

// FEN-412: review: [ref] also takes a thread that was done before the
// reply went out, when its review event was given to the run.
func TestReviewOfAThreadDoneBeforeTheReply(t *testing.T) {
	s, p := setup(t)
	events := reviewEvents(t, s, p, "Input corners")
	n := events[0].Event.Number
	if _, err := s.Change(p.ID, n, board.Resolved); err != nil {
		t.Fatal(err)
	}
	reviews := &Reviews{}
	reviews.Add(events)
	m, out := post(t, Tools{Store: s, Project: p.ID, Reviews: reviews},
		map[string]any{"text": "ready", "review": []string{fmt.Sprintf("%s-%d", p.Key, n)}})
	if !slices.Equal(m.Reviews, []int{n}) || !strings.Contains(out, "already done") {
		t.Fatalf("reviews %v, tool said %q", m.Reviews, out)
	}
}
