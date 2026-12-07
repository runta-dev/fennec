package owner

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestPostReplaceReviewListAndNoDuplicateBatch(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	p, err := store.CreateProject(board.Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	newReview := func(title string) int {
		store.RunID = board.RunIDs("calm-fox")
		r, err := store.CreateRequest(p.ID, "jordan", title, "details")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Fixed on main.", board.Resolved); err != nil {
			t.Fatal(err)
		}
		return r.Number
	}
	n1 := newReview("Priority 1")
	n2 := newReview("Priority 2")

	tools := Tools{Store: store, Author: "jordan", Project: p.ID}
	callPost := func(payload map[string]any) string {
		raw, _ := json.Marshal(payload)
		out, err := tools.Call("post", raw)
		if err != nil {
			t.Fatalf("post(%v): %v", payload, err)
		}
		return out
	}

	out1 := callPost(map[string]any{
		"text":   "Review checklist:",
		"items":  []map[string]any{{"ref": "FEN-1", "text": "**FEN-1 · Priority 1**"}},
		"notify": true,
	})
	if !strings.Contains(out1, "Posted") {
		t.Fatalf("first post: %q", out1)
	}

	out2 := callPost(map[string]any{
		"text":    "Review checklist:",
		"replace": "review_list",
		"items": []map[string]any{
			{"ref": "FEN-1", "text": "**FEN-1 · Priority 1**"},
			{"ref": "FEN-2", "text": "**FEN-2 · Priority 2**"},
		},
		"notify": true,
	})
	if !strings.Contains(out2, "Posted") {
		t.Fatalf("second post with new item should post fresh at bottom: %q", out2)
	}

	ch, err := store.Main(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Messages) != 2 {
		t.Fatalf("expected 2 stored messages (hidden old + new bottom), got %d", len(ch.Messages))
	}
	if !ch.Messages[0].Hidden || ch.Messages[0].Body != "" || len(ch.Messages[0].Reviews) != 0 || len(ch.Messages[0].ReviewItems) != 0 {
		t.Fatalf("expected old checklist hidden without body or buttons: %+v", ch.Messages[0])
	}
	vis := store.VisibleMain(p.ID, ch)
	if len(vis.Messages) != 1 || vis.Messages[0].ID != ch.Messages[1].ID || !slices.Equal(vis.Removed, []int{ch.Messages[0].ID}) {
		t.Fatalf("expected only active checklist visible and old ID in Removed: messages=%+v removed=%v", vis.Messages, vis.Removed)
	}
	if len(ch.Messages[1].ReviewItems) != 2 || ch.Messages[1].ReviewItems[0].Number != n1 || ch.Messages[1].ReviewItems[1].Number != n2 {
		t.Fatalf("unexpected review items on new checklist: %+v", ch.Messages[1].ReviewItems)
	}

	out3 := callPost(map[string]any{
		"text":    "Review checklist (trimmed):",
		"replace": "review_list",
		"items":   []map[string]any{{"ref": "FEN-2", "text": "**FEN-2 · Priority 2**"}},
		"notify":  false,
	})
	if !strings.Contains(out3, "Edited message #2 in place.") {
		t.Fatalf("post without new item should edit latest checklist in place: %q", out3)
	}
	ch, err = store.Main(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Messages) != 2 || len(ch.Messages[1].ReviewItems) != 1 || ch.Messages[1].ReviewItems[0].Number != n2 {
		t.Fatalf("expected 2 messages with active #2 edited in place: %+v", ch.Messages)
	}
}

func TestSelfAcceptedRecordedForDailySummaryWithReopen(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	p, err := store.CreateProject(board.Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	store.RunID = board.RunIDs("calm-fox")
	r, err := store.CreateRequest(p.ID, "jordan", "Fix typo", "body")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Fixed on main, CI green.", board.Resolved); err != nil {
		t.Fatal(err)
	}

	// Event-only run (Given is empty): owner agent self-accepts the review thread.
	given := []int{}
	tools := Tools{Store: store, Author: "jordan", Project: p.ID, Given: &given}
	raw, _ := json.Marshal(map[string]any{"action": "status", "ref": "FEN-1", "status": "done"})
	if _, err := tools.Call("thread", raw); err != nil {
		t.Fatal(err)
	}

	runner := Runner{Store: store}
	activity := runner.triggerActivity(p.ID, time.Now().Add(-time.Hour), time.Now().Add(time.Minute))
	found := false
	for _, ev := range activity {
		if ev.Code == "self_accepted" && ev.Number == r.Number {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected self_accepted event in daily summary activity, got %+v", activity)
	}
	digest := digestSection(activity, time.UTC)
	for _, want := range []string{`action="reopen"`, "2–3 sentence", "Omit CI fixes", "View all N items"} {
		if !strings.Contains(digest, want) {
			t.Fatalf("digest section missing %q: %q", want, digest)
		}
	}

	// Posting the daily summary with action="reopen" anchors Reopen: true on the resolved thread.
	postRaw, _ := json.Marshal(map[string]any{
		"text":   "Daily self-accepted summary:",
		"items":  []map[string]any{{"ref": "FEN-1", "text": "**FEN-1 · Fix typo**: merged to main, CI green.", "action": "reopen"}},
		"notify": false,
	})
	if _, err := tools.Call("post", postRaw); err != nil {
		t.Fatal(err)
	}
	ch, _ := store.Main(p.ID)
	if len(ch.Messages) != 1 || len(ch.Messages[0].ReviewItems) != 1 || !ch.Messages[0].ReviewItems[0].Reopen {
		t.Fatalf("expected 1 reopenable summary item, got %+v", ch.Messages)
	}
}

func TestSystemPromptIncludesSelfAcceptanceAndInPlaceChecklistRules(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	p, err := store.CreateProject(board.Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	runner := Runner{Store: store}
	prompt := runner.systemPrompt(p.ID)
	for _, want := range []string{
		"default to self-acceptance",
		`replace="review_list"`,
		"Do not resend unanswered questions",
		`action="reopen"`,
		"2–3 sentence",
		"View all N items",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("system prompt missing %q", want)
		}
	}
}
