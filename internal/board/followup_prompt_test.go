package board

import (
	"strings"
	"testing"
)

func TestFollowUpPromptIsOnlyTheNewMessages(t *testing.T) {
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "green-leaf")}
	p, _ := store.CreateProject(Project{Name: "Thread"})
	r, _ := store.CreateRequest(p.ID, "me", "Question", "First ask, long")
	if r.Session != "calm-fox" || FollowUpPrompt(p, r, "fen") != "" {
		t.Fatal("the first run must get the full prompt")
	}
	store.Complete(p.ID, r.Number, "calm-fox", "claude", "A very long agent reply", NeedsYou)
	r, err := store.FollowUp(p.ID, r.Number, "me", "\u53d1\u65b0\u7684 testflight", nil)
	if err != nil || r.Session != "green-leaf" {
		t.Fatal(r, err)
	}
	got := FollowUpPrompt(p, r, "fen")
	if !strings.HasPrefix(got, "\u53d1\u65b0\u7684 testflight\n\n") || !strings.Contains(got, "fen reply "+p.ID+" 1 claude green-leaf resolved|you|failed") {
		t.Fatalf("%q", got)
	}
	for _, old := range []string{"First ask", "agent reply", "Queue knowledge"} {
		if strings.Contains(got, old) {
			t.Fatalf("resent %q: %q", old, got)
		}
	}
	prompts := RunPrompts(p, r, "fen")
	if prompts.For(true) != got || prompts.For(false) != RunPrompt(p, r, "fen") {
		t.Fatal("For must pick the follow-up only for a continued conversation")
	}
}

func TestFollowUpPromptRepeatsInputTheAgentNeverAnswered(t *testing.T) {
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "green-leaf", "blue-sky")}
	p, _ := store.CreateProject(Project{Name: "Thread"})
	r, _ := store.CreateRequest(p.ID, "me", "Question", "Ask")
	store.Complete(p.ID, r.Number, "calm-fox", "claude", "Reply", NeedsYou)
	store.FollowUp(p.ID, r.Number, "me", "one", nil)
	store.Reconcile(p.ID, r.Number, "green-leaf", "live")
	if f, err := store.Reconcile(p.ID, r.Number, "green-leaf", "finished"); err != nil || f.Status != Failed {
		t.Fatal(f.Status, err)
	}
	r, err := store.FollowUp(p.ID, r.Number, "me", "two", nil)
	if err != nil || r.Session != "blue-sky" {
		t.Fatal(r, err)
	}
	if got := FollowUpPrompt(p, r, "fen"); !strings.HasPrefix(got, "one\n\ntwo\n\n") || strings.Contains(got, "Ask") {
		t.Fatalf("%q", got)
	}
}

func TestFollowUpPromptNeedsAReplyFromThisAgentAndLocation(t *testing.T) {
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "green-leaf")}
	p, _ := store.CreateProject(Project{Name: "Thread"})
	r, _ := store.CreateRequest(p.ID, "me", "Question", "Ask")
	store.Complete(p.ID, r.Number, "calm-fox", "claude", "Reply", NeedsYou)
	// The agent now runs on the Mac: the next run starts there.
	if err := store.SetRouting(Routing{Locations: map[string]string{"claude": "local"}}); err != nil {
		t.Fatal(err)
	}
	r, err := store.FollowUp(p.ID, r.Number, "me", "more", nil)
	if err != nil || r.Session != "green-leaf" || r.RunLocation != "local" {
		t.Fatal(r, err)
	}
	if got := FollowUpPrompt(p, r, "fen"); got != "" {
		t.Fatalf("another location has none of the thread: %q", got)
	}
	// Likewise a run of another agent.
	other := r
	other.Runs = append([]Run(nil), r.Runs...)
	other.Agent, other.RunLocation = "codex", "cloud"
	other.Runs[len(other.Runs)-1].Agent, other.Runs[len(other.Runs)-1].Location = "codex", "cloud"
	if got := FollowUpPrompt(p, other, "fen"); got != "" {
		t.Fatalf("another agent has none of the thread: %q", got)
	}
}
